// Package linkindex 是链接与标签索引（docs/desktop.md §13.2）：每个页面的出链（提及、页面链接块、
// lemon://page 链接、内嵌数据库、未解析链接）、标签（正文里的 #标签 与属性 tags）、别名（属性 aliases）、文件引用。
//
// 索引存在本机表 link_edges（不进日志，随时可从块重建）；块写入后经提交订阅增量更新（后台协程合并处理）。
// 反向链接、出链、未链接提及、标签树、图谱数据都从这里查。
package linkindex

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/catalog"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// 边的种类
const (
	KindPage       = "page"       // 指向页面（提及、页面链接块、站内链接、内嵌数据库）
	KindUnresolved = "unresolved" // 未解析链接（目标是原文）
	KindTag        = "tag"        // 标签（目标是小写规整后的标签路径）
	KindAlias      = "alias"      // 页面别名（属性 aliases，src_block 为 props:<页面>）
	KindFile       = "file"       // 附件引用
)

// version 变了就整体重建。
const version = "1"

// Index 是链接索引。
type Index struct {
	st  *store.Store
	cat *catalog.Catalog
	log *slog.Logger

	mu      sync.Mutex
	pending map[string]bool // 待重建的块（b:<id>）与页面属性（p:<id>）
	wake    chan struct{}
	quit    chan struct{}
	done    chan struct{}
	idle    *sync.Cond
	busy    bool
}

// Open 打开索引：版本不对或表是空的而有块时整体重建；之后订阅提交增量更新。
func Open(ctx context.Context, st *store.Store, cat *catalog.Catalog, log *slog.Logger) (*Index, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	ix := &Index{st: st, cat: cat, log: log, pending: map[string]bool{}, wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
	ix.idle = sync.NewCond(&ix.mu)
	v, _ := st.Meta(ctx, "linkindex_version")
	var edges, blocks int
	_ = st.QueryRow(ctx, "SELECT count(*) FROM link_edges").Scan(&edges)
	_ = st.QueryRow(ctx, "SELECT count(*) FROM blocks").Scan(&blocks)
	st.Subscribe(ix.onCommit)
	if v != version || (edges == 0 && blocks > 0) {
		ix.markAll(ctx)
		_ = st.SetMeta(ctx, "linkindex_version", version)
	}
	go ix.loop()
	return ix, nil
}

// Close 停止后台协程。
func (ix *Index) Close() {
	select {
	case <-ix.quit:
	default:
		close(ix.quit)
		<-ix.done
	}
}

func (ix *Index) markAll(ctx context.Context) {
	var ids []string
	_ = ix.st.Select(ctx, &ids, "SELECT id FROM blocks")
	var pids []string
	_ = ix.st.Select(ctx, &pids, "SELECT id FROM pages")
	_, _ = ix.st.ExecLocal(ctx, "DELETE FROM link_edges")
	ix.mu.Lock()
	for _, id := range ids {
		ix.pending["b:"+id] = true
	}
	for _, id := range pids {
		ix.pending["p:"+id] = true
	}
	ix.mu.Unlock()
	ix.kick()
}

func (ix *Index) kick() {
	select {
	case ix.wake <- struct{}{}:
	default:
	}
}

func (ix *Index) onCommit(c store.Commit) {
	n := 0
	ix.mu.Lock()
	for _, op := range c.Ops {
		switch op.T {
		case "blocks":
			ix.pending["b:"+op.ID] = true
			n++
		case "pages":
			ix.pending["p:"+op.ID] = true
			n++
		}
	}
	ix.mu.Unlock()
	if n > 0 {
		ix.kick()
	}
}

// Wait 等待待处理的更新全部完成（测试与需要立即读到结果的接口用）。
func (ix *Index) Wait() {
	ix.mu.Lock()
	for len(ix.pending) > 0 || ix.busy {
		ix.idle.Wait()
	}
	ix.mu.Unlock()
}

func (ix *Index) loop() {
	defer close(ix.done)
	for {
		select {
		case <-ix.quit:
			return
		case <-ix.wake:
		}
		for {
			ix.mu.Lock()
			if len(ix.pending) == 0 {
				ix.busy = false
				ix.idle.Broadcast()
				ix.mu.Unlock()
				break
			}
			batch := make([]string, 0, 500)
			for k := range ix.pending {
				batch = append(batch, k)
				delete(ix.pending, k)
				if len(batch) == 500 {
					break
				}
			}
			ix.busy = true
			ix.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			for _, k := range batch {
				var err error
				if strings.HasPrefix(k, "b:") {
					err = ix.reindexBlock(ctx, k[2:])
				} else {
					err = ix.reindexProps(ctx, k[2:])
				}
				if err != nil {
					ix.log.Warn("更新链接索引失败", "key", k, "err", err)
				}
			}
			cancel()
			select {
			case <-ix.quit:
				ix.mu.Lock()
				ix.busy = false
				ix.idle.Broadcast()
				ix.mu.Unlock()
				return
			default:
			}
		}
	}
}

// Edge 是一条索引边。
type Edge struct {
	Kind    string
	Target  string
	Snippet string
}

func (ix *Index) replace(ctx context.Context, src, page, space string, edges []Edge) error {
	if _, err := ix.st.ExecLocal(ctx, "DELETE FROM link_edges WHERE src_block = ?", src); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i, e := range edges {
		k := e.Kind + "\x00" + e.Target
		if seen[k] || e.Target == "" {
			continue
		}
		seen[k] = true
		if err := ix.st.PutLocal(ctx, "link_edges", store.Row{"id": src + ":" + strconv.Itoa(i), "src_page": page, "src_block": src,
			"space_id": space, "kind": e.Kind, "target": e.Target, "snippet": e.Snippet}); err != nil {
			return err
		}
	}
	return nil
}

func (ix *Index) reindexBlock(ctx context.Context, id string) error {
	var b struct {
		PageID string `db:"page_id"`
		Data   string `db:"data"`
	}
	if err := ix.st.Get(ctx, &b, "SELECT page_id, data FROM blocks WHERE id = ?", id); err != nil {
		_, err := ix.st.ExecLocal(ctx, "DELETE FROM link_edges WHERE src_block = ?", id)
		return err
	}
	space := ""
	if pm, ok := ix.cat.Page(b.PageID); ok {
		space = pm.SpaceID
	}
	return ix.replace(ctx, id, b.PageID, space, Extract(b.Data))
}

func (ix *Index) reindexProps(ctx context.Context, pageID string) error {
	pm, ok := ix.cat.Page(pageID)
	if !ok {
		_, err := ix.st.ExecLocal(ctx, "DELETE FROM link_edges WHERE src_page = ?", pageID)
		return err
	}
	// 页面移动到别的空间：跟着改
	if _, err := ix.st.ExecLocal(ctx, "UPDATE link_edges SET space_id = ? WHERE src_page = ? AND space_id <> ?", pm.SpaceID, pageID, pm.SpaceID); err != nil {
		return err
	}
	var raw string
	_ = ix.st.QueryRow(ctx, "SELECT props FROM pages WHERE id = ?", pageID).Scan(&raw)
	var edges []Edge
	if pm.DatabaseID == "" {
		props := lnmd.ParseProps(raw)
		for _, t := range lnmd.PropTagList(props) {
			if nt := NormalizeTag(t); nt != "" {
				edges = append(edges, Edge{Kind: KindTag, Target: nt})
			}
		}
		for _, a := range lnmd.PropAliasList(props) {
			if a = strings.TrimSpace(a); a != "" {
				edges = append(edges, Edge{Kind: KindAlias, Target: a})
			}
		}
	}
	return ix.replace(ctx, "props:"+pageID, pageID, pm.SpaceID, edges)
}

// ---------- 提取 ----------

// tagRe：# 前面是开头或不是字母数字（同 Obsidian：「#」后接非空白、非标点开头，可含 / - _ 与中日韩文字）。
var tagRe = regexp.MustCompile(`(^|[^\p{L}\p{N}_&#/])#([\p{L}\p{N}_][\p{L}\p{N}_\-/]*)`)

// Tags 返回文字里的 #标签（纯数字不算）。
func Tags(text string) []string {
	var out []string
	for _, m := range tagRe.FindAllStringSubmatch(text, -1) {
		t := strings.TrimRight(m[2], "/-")
		if t == "" || isDigits(t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func isDigits(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// NormalizeTag 规整标签：去掉 #、首尾的 /，小写（标签不区分大小写，同 Obsidian）。
func NormalizeTag(t string) string {
	t = strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#")), "/")
	return strings.ToLower(t)
}

// Extract 从块 JSON 里提取出链、标签与文件引用。
func Extract(data string) []Edge {
	var n map[string]any
	if json.Unmarshal([]byte(data), &n) != nil {
		return nil
	}
	snippet := snippetOf(data)
	var out []Edge
	add := func(kind, target string) {
		if target != "" {
			out = append(out, Edge{Kind: kind, Target: target, Snippet: snippet})
		}
	}
	href := func(h string) {
		switch {
		case strings.HasPrefix(h, hrefPage):
			id := strings.TrimPrefix(h, hrefPage)
			if i := strings.IndexByte(id, '#'); i >= 0 {
				id = id[:i]
			}
			add(KindPage, id)
		case strings.HasPrefix(h, hrefUnresolved):
			add(KindUnresolved, strings.TrimPrefix(h, hrefUnresolved))
		case strings.HasPrefix(h, hrefFile):
			add(KindFile, strings.TrimPrefix(h, hrefFile))
		}
	}
	var walk func(m map[string]any, inCode bool)
	walk = func(m map[string]any, inCode bool) {
		typ, _ := m["type"].(string)
		attrs, _ := m["attrs"].(map[string]any)
		str := func(k string) string { s, _ := attrs[k].(string); return s }
		switch typ {
		case "mention":
			if str("kind") == "page" {
				add(KindPage, str("id"))
			}
		case "linkToPage", "childDatabase":
			add(KindPage, str("pageId"))
		case "image", "fileBlock", "video", "audio":
			href(str("src"))
		case "codeBlock", "mermaid", "graphviz", "mathBlock":
			inCode = true
		case "text":
			code := inCode
			if marks, ok := m["marks"].([]any); ok {
				for _, mk := range marks {
					mm, _ := mk.(map[string]any)
					mt, _ := mm["type"].(string)
					if mt == "code" {
						code = true
					}
					if mt == "link" {
						if a, ok := mm["attrs"].(map[string]any); ok {
							h, _ := a["href"].(string)
							href(h)
						}
					}
				}
			}
			if !code {
				t, _ := m["text"].(string)
				for _, tag := range Tags(t) {
					add(KindTag, NormalizeTag(tag))
				}
			}
		}
		if c, ok := m["content"].([]any); ok {
			for _, x := range c {
				if cm, ok := x.(map[string]any); ok {
					walk(cm, inCode)
				}
			}
		}
	}
	walk(n, false)
	return out
}

func snippetOf(data string) string {
	var n lnmd.Node
	if json.Unmarshal([]byte(data), &n) != nil {
		return ""
	}
	s := strings.Join(strings.Fields(lnmd.PlainText(n)), " ")
	if utf8.RuneCountInString(s) > 160 {
		r := []rune(s)
		s = string(r[:160]) + "…"
	}
	return s
}

// 站内地址（与 lnmd 仓库写法一致）
const (
	hrefPage       = "lemon://page/"
	hrefFile       = "lemon://file/"
	hrefUnresolved = "lemon://unresolved/"
)
