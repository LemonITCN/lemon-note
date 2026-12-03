package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/fracidx"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	lnsync "github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync"
)

// Issue 是一条未能同步的改动（§9.6）。
type Issue struct {
	ID        string        `json:"id"`
	Table     string        `json:"t"`
	RowID     string        `json:"row_id"`
	PageID    string        `json:"page_id,omitempty"`
	Code      string        `json:"code"`
	Message   string        `json:"message"`
	Title     string        `json:"title,omitempty"` // 页面标题或内容摘要
	CreatedAt int64         `json:"created_at"`
	Change    lnsync.Change `json:"-"`
}

type issueRow struct {
	ID        string  `db:"id"`
	T         string  `db:"t"`
	RowID     string  `db:"row_id"`
	PageID    *string `db:"page_id"`
	Code      string  `db:"code"`
	Message   string  `db:"message"`
	Change    string  `db:"change"`
	CreatedAt int64   `db:"created_at"`
}

func (r issueRow) issue() Issue {
	is := Issue{ID: r.ID, Table: r.T, RowID: r.RowID, PageID: model.Deref(r.PageID), Code: r.Code, Message: r.Message, CreatedAt: r.CreatedAt}
	if chs, err := lnsync.DecodeChanges([]byte("[" + r.Change + "]")); err == nil && len(chs) == 1 {
		is.Change = chs[0]
	}
	switch r.T {
	case "pages":
		is.Title, _ = is.Change.Row["title"].(string)
	case "comments":
		is.Title, _ = is.Change.Row["body"].(string)
	}
	return is
}

// Issues 列出未能同步的改动。
func (s *Syncer) Issues(ctx context.Context) ([]Issue, error) {
	return listIssues(ctx, s.st)
}

func listIssues(ctx context.Context, st *store.Store) ([]Issue, error) {
	var rows []issueRow
	if err := st.Select(ctx, &rows, "SELECT * FROM sync_issues ORDER BY created_at"); err != nil {
		return nil, err
	}
	out := make([]Issue, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.issue())
	}
	return out, nil
}

// 处理方式
const (
	ResolveRetry      = "retry"         // 用保存的内容重新写回本地并重推
	ResolveDiscard    = "discard_local" // 丢弃（本地已是服务器的版本）
	ResolveSaveAsCopy = "save_as_copy"  // 另存为本地页面副本，放进「未能同步的内容」页面
)

// Resolve 处理一条未能同步的改动。
func (s *Syncer) Resolve(ctx context.Context, id, action string) error {
	var r issueRow
	if err := s.st.Get(ctx, &r, "SELECT * FROM sync_issues WHERE id = ?", id); err != nil {
		return errors.New("这条记录不存在")
	}
	is := r.issue()
	actor := s.User().ID
	_, err := s.st.Write(ctx, actor, func(tx *store.Tx) error {
		switch action {
		case ResolveDiscard:
		case ResolveRetry:
			if err := s.rewriteLocal(tx, is.Change); err != nil {
				return err
			}
		case ResolveSaveAsCopy:
			if err := s.saveAsCopy(tx, actor, is); err != nil {
				return err
			}
		default:
			return fmt.Errorf("未知的处理方式 %q", action)
		}
		return tx.Delete("sync_issues", id)
	})
	if err == nil {
		s.kick()
	}
	return err
}

// rewriteLocal 把保存的内容作为一次新的本地改动写回（字段时钟用新的，推送时会胜出）。
func (s *Syncer) rewriteLocal(tx *store.Tx, ch lnsync.Change) error {
	t, ok := store.TableByName(ch.T)
	if !ok {
		return nil
	}
	row, exists, err := tx.LoadRow(ch.T, ch.ID)
	if err != nil {
		return err
	}
	if !exists {
		row = store.Row{}
	}
	for _, c := range t.Columns {
		if v, has := ch.Row[c.Name]; has && c.Name != "clk" && c.Name != "crdt" && c.Name != "seq" {
			nv, err := store.NormalizeValue(c, v)
			if err != nil {
				return err
			}
			row[c.Name] = nv
		} else if _, has := row[c.Name]; !has {
			row[c.Name] = nil
		}
	}
	row["id"] = ch.ID
	return tx.Put(ch.T, row)
}

// saveAsCopy 把内容另存为页面：放在个人空间根下的「未能同步的内容」页面里，每条一个子页面。
func (s *Syncer) saveAsCopy(tx *store.Tx, actor string, is Issue) error {
	holder, err := s.issuesHolder(tx, actor)
	if err != nil {
		return err
	}
	var holderPage model.Page
	if err := tx.Get(&holderPage, "SELECT * FROM pages WHERE id = ?", holder); err != nil {
		return err
	}
	now := model.Now()
	title := is.Title
	if title == "" {
		if is.PageID != "" {
			var t string
			if tx.QueryRow("SELECT title FROM pages WHERE id = ?", is.PageID).Scan(&t) == nil && t != "" {
				title = t
			}
		}
	}
	if title == "" {
		title = "未命名"
	}
	title = fmt.Sprintf("%s（%s）", title, time.UnixMilli(is.CreatedAt).Format("2006-01-02 15:04"))
	var last string
	_ = tx.QueryRow("SELECT COALESCE(max(position), '') FROM pages WHERE parent_id = ?", holder).Scan(&last)
	pos, err := fracidx.Between(last, "")
	if err != nil {
		pos, _ = fracidx.Between("", "")
	}
	pid := ids.New()
	p := model.Page{ID: pid, SpaceID: holderPage.SpaceID, ParentID: model.StrPtr(holder), Kind: model.KindPage, Title: title,
		Props: "{}", Flags: "{}", Position: pos, CreatedAt: now, CreatedBy: actor, UpdatedAt: now, UpdatedBy: actor}
	if err := tx.Put("pages", p); err != nil {
		return err
	}
	var blocks []string
	switch is.Table {
	case "blocks":
		if d, _ := is.Change.Row["data"].(string); d != "" {
			blocks = append(blocks, d)
		}
	case "pages":
		// 页面本身的改动：内容在它自己的块里（块各自是一条记录），这里只记标题与属性
		blocks = append(blocks, paragraph("原页面："+model.Deref(strPtr(is.Change.Row["title"]))))
	case "comments":
		body, _ := is.Change.Row["body"].(string)
		blocks = append(blocks, paragraph("评论："+body))
	default:
		b, _ := json.MarshalIndent(is.Change.Row, "", "  ")
		blocks = append(blocks, codeBlock(string(b)))
	}
	keys, err := fracidx.NBetween("", "", len(blocks))
	if err != nil {
		return err
	}
	for i, data := range blocks {
		bid := ids.New()
		var node map[string]any
		if json.Unmarshal([]byte(data), &node) != nil {
			continue
		}
		attrs, _ := node["attrs"].(map[string]any)
		if attrs == nil {
			attrs = map[string]any{}
		}
		attrs["id"] = bid
		node["attrs"] = attrs
		typ, _ := node["type"].(string)
		b, _ := json.Marshal(node)
		if err := tx.Put("blocks", model.Block{ID: bid, PageID: pid, Position: keys[i], Type: typ, Data: string(b), Version: 1,
			CreatedAt: now, CreatedBy: actor, UpdatedAt: now, UpdatedBy: actor}); err != nil {
			return err
		}
	}
	return nil
}

func strPtr(v any) *string {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	return &s
}

func paragraph(text string) string {
	b, _ := json.Marshal(map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}})
	return string(b)
}

func codeBlock(text string) string {
	b, _ := json.Marshal(map[string]any{"type": "codeBlock", "attrs": map[string]any{"language": "json"}, "content": []any{map[string]any{"type": "text", "text": text}}})
	return string(b)
}

// issuesHolder 找到或建好「未能同步的内容」页面（个人空间根下）。
func (s *Syncer) issuesHolder(tx *store.Tx, actor string) (string, error) {
	var id string
	var raw string
	if tx.QueryRow("SELECT value FROM sync_state WHERE id = ?", keyIssues).Scan(&raw) == nil {
		_ = json.Unmarshal([]byte(raw), &id)
		var n int
		if id != "" && tx.QueryRow("SELECT count(*) FROM pages WHERE id = ? AND trashed_at IS NULL", id).Scan(&n) == nil && n > 0 {
			return id, nil
		}
	}
	var space string
	if err := tx.QueryRow("SELECT id FROM spaces WHERE owner_id = ? AND kind = ?", actor, model.SpacePersonal).Scan(&space); err != nil {
		if err := tx.QueryRow("SELECT id FROM spaces WHERE owner_id = ?", actor).Scan(&space); err != nil {
			return "", errors.New("找不到个人空间，无法另存")
		}
	}
	var last string
	_ = tx.QueryRow("SELECT COALESCE(max(position), '') FROM pages WHERE space_id = ? AND parent_id IS NULL", space).Scan(&last)
	pos, err := fracidx.Between(last, "")
	if err != nil {
		pos, _ = fracidx.Between("", "")
	}
	now := model.Now()
	id = ids.New()
	p := model.Page{ID: id, SpaceID: space, Kind: model.KindPage, Title: "未能同步的内容", Icon: "lucide:cloud-off", Props: "{}", Flags: "{}",
		Position: pos, CreatedAt: now, CreatedBy: actor, UpdatedAt: now, UpdatedBy: actor}
	if err := tx.Put("pages", p); err != nil {
		return "", err
	}
	return id, putState(tx, keyIssues, id)
}
