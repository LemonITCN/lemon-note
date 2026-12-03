package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/dbs"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

func init() {
	projectDelay = 10 * time.Millisecond
	deleteGrace = 0
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func openTest(t *testing.T, root, cache string) *Vault {
	t.Helper()
	v, err := Open(context.Background(), Options{Root: root, CacheRoot: cache, NoWatch: true, Log: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// md 把增强 Markdown 解析成块。
func md(t *testing.T, s string) []pages.BlockDoc {
	t.Helper()
	ns, err := lnmd.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	var out []pages.BlockDoc
	for _, n := range ns {
		b, _ := json.Marshal(n)
		out = append(out, pages.BlockDoc{Type: n.Type, Data: b})
	}
	return out
}

func (v *Vault) mustCreate(t *testing.T, in pages.CreateInput) *model.Page {
	t.Helper()
	in.SpaceID = v.Info.SpaceID
	p, err := v.svc.Pages.Create(context.Background(), v.Info.OwnerID, in)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// pageMarkdown 页面正文的服务端写法（比较往返是否无损：不含块 id，提及按 id 写）。
func pageMarkdown(t *testing.T, v *Vault, id string) string {
	t.Helper()
	ns, err := v.bodyNodes(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var keep []lnmd.Node
	for _, n := range ns {
		if n.Type != "childPage" {
			delete(n.Attrs, "id")
			keep = append(keep, n)
		}
	}
	return lnmd.Render(keep, lnmd.RenderOptions{})
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// seed 造一个有代表性的仓库：页面层级、提及、页面链接块、标题锚点、附件图片、数据库与行、页面属性。
func seed(t *testing.T, v *Vault) map[string]string {
	t.Helper()
	ctx := context.Background()
	ids := map[string]string{}
	a := v.mustCreate(t, pages.CreateInput{Title: "项目 A: 二期", Icon: "🚀"})
	ids["a"] = a.ID
	req := v.mustCreate(t, pages.CreateInput{ParentID: a.ID, Title: "需求", Blocks: md(t, "# 背景\n\n第一段 **粗体** 与 *斜体*\n\n- 列表一\n- 列表二\n\n```go\nfmt.Println(1)\n```")})
	ids["req"] = req.ID
	// 带图片附件的页面（附件放在页面文件所在文件夹下的 _attachments 里；这个页面在仓库根）
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("x", 64))
	f, err := v.svc.Files.Save(ctx, v.Info.OwnerID, v.Info.SpaceID, a.ID, "截图 1.png", bytes.NewReader(png), 0)
	if err != nil {
		t.Fatal(err)
	}
	ids["file"] = f.ID
	body := "见 <mention-page id=\"" + req.ID + "\">需求</mention-page> 与 [背景小节](lemon://page/" + req.ID + "#" + firstBlock(t, v, req.ID) + ")\n\n" +
		"<link-to-page id=\"" + req.ID + "\"/>\n\n![示意](lemon://file/" + f.ID + "){width=320}\n\n> [!note] 不是标注\n\n[外部](https://example.com)"
	notes := v.mustCreate(t, pages.CreateInput{Title: "笔记", Blocks: md(t, body), Props: json.RawMessage(`{"tags":{"type":"tags","value":["设计","进行中"]},"评分":{"type":"number","value":4}}`)})
	ids["notes"] = notes.ID
	// 数据库
	var dbID string
	_, err = v.svc.Inst.Store.Write(ctx, v.Info.OwnerID, func(tx *store.Tx) error {
		sc := &dbs.Schema{Properties: []dbs.Property{
			{ID: "title", Name: "名称", Type: dbs.TTitle},
			{ID: "st", Name: "状态", Type: dbs.TSelect, Options: []dbs.Option{{ID: "o1", Name: "进行中"}, {ID: "o2", Name: "完成"}}},
			{ID: "n", Name: "工时", Type: dbs.TNumber},
			{ID: "d", Name: "日期", Type: dbs.TDate},
		}}
		p, _, err := v.svc.DBs.CreateTx(tx, v.Info.OwnerID, dbs.CreateInput{SpaceID: v.Info.SpaceID, ParentID: a.ID, Title: "任务看板", Schema: sc, Zh: true})
		if err != nil {
			return err
		}
		dbID = p.ID
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = v.svc.Inst.Store.Write(ctx, v.Info.OwnerID, func(tx *store.Tx) error {
		p := struct{ ID string }{dbID}
		r1, err := v.svc.DBs.CreateRowTx(tx, v.Info.OwnerID, p.ID, "修复登录", map[string]any{"状态": "进行中", "工时": 3.5, "日期": "2026-12-03"}, "", md(t, "行正文"), false)
		if err != nil {
			return err
		}
		ids["row1"] = r1.ID
		_, err = v.svc.DBs.CreateRowTx(tx, v.Info.OwnerID, p.ID, "新功能", map[string]any{"状态": "完成"}, r1.ID, nil, false)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	ids["db"] = dbID
	if err := v.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	return ids
}

func firstBlock(t *testing.T, v *Vault, pageID string) string {
	bs, err := v.svc.Pages.Blocks(context.Background(), pageID)
	if err != nil || len(bs) == 0 {
		t.Fatalf("页面没有块：%v", err)
	}
	return bs[0].ID
}

func TestProjectLayout(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "库")
	v := openTest(t, root, filepath.Join(dir, "cache"))
	defer v.Close(context.Background())
	ids := seed(t, v)
	a := filepath.Join(root, "项目 A： 二期.md")
	s := readFile(t, a)
	if !strings.Contains(s, "lemon-id: "+ids["a"]) || !strings.Contains(s, `title: "项目 A: 二期"`) || !strings.Contains(s, "icon: 🚀") {
		t.Fatalf("页面 front matter 不对：\n%s", s)
	}
	req := readFile(t, filepath.Join(root, "项目 A： 二期", "需求.md"))
	if !strings.Contains(req, "# 背景") || strings.Contains(req, "title:") {
		t.Fatalf("子页面内容不对：\n%s", req)
	}
	notes := readFile(t, filepath.Join(root, "笔记.md"))
	for _, want := range []string{"[[需求]]", "[[需求#背景|背景小节]]", "[[需求]]{block=link}", "![[截图 1.png|示意]]{width=320}", "tags: [设计, 进行中]", "评分: 4", "[外部](https://example.com)"} {
		if !strings.Contains(notes, want) {
			t.Errorf("笔记.md 里应有 %q：\n%s", want, notes)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "_attachments", "截图 1.png")); err != nil {
		t.Errorf("附件应在 _attachments 里：%v", err)
	}
	dbj := readFile(t, filepath.Join(root, "项目 A： 二期", "任务看板", "_database.json"))
	if !strings.Contains(dbj, `"lemon-id": "`+ids["db"]) || !strings.Contains(dbj, `"order"`) {
		t.Fatalf("_database.json 不对：\n%s", dbj)
	}
	row := readFile(t, filepath.Join(root, "项目 A： 二期", "任务看板", "修复登录.md"))
	for _, want := range []string{"状态: 进行中", "工时: 3.5", "日期: \"2026-12-03\"", "行正文"} {
		if !strings.Contains(row, want) {
			t.Errorf("行文件里应有 %q：\n%s", want, row)
		}
	}
}

// 引擎 → 文件 → 新引擎（只拿文件）无损。
func TestRoundTripFromFilesOnly(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "库")
	v := openTest(t, root, filepath.Join(dir, "cache"))
	ids := seed(t, v)
	want := map[string]string{}
	titles := map[string]string{}
	for _, k := range []string{"a", "req", "notes", "row1"} {
		want[k] = pageMarkdown(t, v, ids[k])
		p, _ := v.pageRow(context.Background(), ids[k])
		titles[k] = p.Title
	}
	if err := v.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 只复制 Markdown 与附件（不要 .lemon），当作一个普通文件夹打开
	root2 := filepath.Join(dir, "副本")
	if err := copyDirExcept(root, root2, MetaDir); err != nil {
		t.Fatal(err)
	}
	v2 := openTest(t, root2, filepath.Join(dir, "cache2"))
	defer v2.Close(context.Background())
	for k, w := range want {
		p, err := v2.pageRow(context.Background(), ids[k])
		if err != nil {
			t.Fatalf("%s：读回后页面 id 应保持（lemon-id）：%v", k, err)
		}
		if p.Title != titles[k] {
			t.Errorf("%s 标题 %q，应为 %q", k, p.Title, titles[k])
		}
		got := pageMarkdown(t, v2, ids[k])
		// 附件 id 在新仓库里重新分配，比较时把 lemon://file/<id> 统一掉
		norm := func(s string) string {
			// 块 id 不写进文件，标题锚点读回后指向新块 id：去掉锚点里的 id 再比
			for _, pre := range []string{"lemon://page/"} {
				var b strings.Builder
				for {
					i := strings.Index(s, pre)
					if i < 0 {
						b.WriteString(s)
						break
					}
					j := i + len(pre)
					for j < len(s) && s[j] != ')' && s[j] != '#' {
						j++
					}
					b.WriteString(s[:j])
					if j < len(s) && s[j] == '#' {
						k := j
						for k < len(s) && s[k] != ')' {
							k++
						}
						b.WriteString("#BLOCK")
						j = k
					}
					s = s[j:]
				}
				s = b.String()
			}
			for {
				i := strings.Index(s, "lemon://file/")
				if i < 0 {
					return s
				}
				j := i + len("lemon://file/")
				for j < len(s) && s[j] != ')' && s[j] != '"' {
					j++
				}
				s = s[:i] + "FILE" + s[j:]
			}
		}
		if norm(got) != norm(w) {
			t.Errorf("%s 正文往返不一致：\n--- 原\n%s\n--- 读回\n%s", k, w, got)
		}
	}
	row, _ := v2.pageRow(context.Background(), ids["row1"])
	if !strings.Contains(row.Props, `"o1"`) || !strings.Contains(row.Props, "3.5") {
		t.Errorf("行属性读回不对：%s", row.Props)
	}
	// 再次写出不应改动任何文件
	before := snapshotFiles(t, root2)
	v2.proj.markAll()
	if err := v2.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	after := snapshotFiles(t, root2)
	for p, b := range before {
		if after[p] != b {
			t.Errorf("读回后重新写出改动了 %s：\n--- 前\n%s\n--- 后\n%s", p, b, after[p])
		}
	}
}

func copyDirExcept(from, to, skip string) error {
	return filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if rel == skip || strings.HasPrefix(rel, skip+string(filepath.Separator)) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
}

func snapshotFiles(t *testing.T, root string) map[string]string {
	out := map[string]string{}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == MetaDir {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			b, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(root, p)
			out[rel] = string(b)
		}
		return nil
	})
	return out
}

func TestExternalEdits(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	root := filepath.Join(dir, "库")
	v := openTest(t, root, filepath.Join(dir, "cache"))
	defer v.Close(ctx)
	ids := seed(t, v)
	reqPath := filepath.Join(root, "项目 A： 二期", "需求.md")
	origIDs := blockIDs(t, v, ids["req"])

	// 1. 外部编辑正文：追加一段，其余块 id 不变
	s := readFile(t, reqPath)
	if err := os.WriteFile(reqPath, []byte(s+"\n外部追加的段落\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pagesChanged, _, err := v.Reconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(pagesChanged, ids["req"]) {
		t.Fatalf("应报告页面被外部改动：%v", pagesChanged)
	}
	if got := pageMarkdown(t, v, ids["req"]); !strings.Contains(got, "外部追加的段落") {
		t.Fatalf("外部编辑没有读回：\n%s", got)
	}
	now := blockIDs(t, v, ids["req"])
	for i, id := range origIDs {
		if now[i] != id {
			t.Fatalf("没改的块 id 应保留：%v → %v", origIDs, now)
		}
	}
	var n int
	_ = v.svc.Inst.Store.QueryRow(ctx, "SELECT count(*) FROM page_versions WHERE page_id = ? AND reason = 'external'", ids["req"]).Scan(&n)
	if n == 0 {
		t.Error("读回前应存一个历史版本（reason=external）")
	}

	// 2. 外部改名：标题跟着变，id 不变，引用它的笔记里的链接改写
	newPath := filepath.Join(root, "项目 A： 二期", "需求说明.md")
	if err := os.Rename(reqPath, newPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := v.pageRow(ctx, ids["req"])
	if err != nil || p.Title != "需求说明" || p.TrashedAt != nil {
		t.Fatalf("改名后应是同一个页面、标题跟着变：%+v %v", p, err)
	}

	// 3. 移动到仓库根
	movedPath := filepath.Join(root, "需求说明.md")
	if err := os.Rename(newPath, movedPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	p, _ = v.pageRow(ctx, ids["req"])
	if p.ParentID != nil {
		t.Fatalf("移到根目录后上级应为空：%v", model.Deref(p.ParentID))
	}

	// 4. 同步盘冲突副本：不当新页面
	conflict := filepath.Join(root, "需求说明 (1).md")
	if err := os.WriteFile(conflict, []byte(readFile(t, movedPath)+"\n另一台机器的改动\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := countPages(t, v)
	if _, _, err := v.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if countPages(t, v) != before {
		t.Fatal("冲突副本不应新建页面")
	}
	if cs := v.ConflictFiles(); len(cs) != 1 || cs[0].Path != "需求说明 (1).md" {
		t.Fatalf("应列出冲突副本：%+v", cs)
	}

	// 5. 外部新建：建页面并补写 lemon-id，正文字节不变
	fresh := filepath.Join(root, "外部新建.md")
	if err := os.WriteFile(fresh, []byte("# 标题\n\n正文 [[需求说明]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	fs := readFile(t, fresh)
	if !strings.HasPrefix(fs, "---\nlemon-id: ") || !strings.HasSuffix(fs, "---\n# 标题\n\n正文 [[需求说明]]\n") {
		t.Fatalf("应只在前面补 lemon-id：\n%s", fs)
	}
	id, ok := v.pageIDByPath("外部新建.md")
	if !ok {
		t.Fatal("外部新建的文件应有页面")
	}
	if got := pageMarkdown(t, v, id); !strings.Contains(got, `<mention-page id="`+ids["req"]+`"`) {
		t.Fatalf("[[需求说明]] 应解析成提及：\n%s", got)
	}

	// 6. 删除：页面进回收站
	if err := os.Remove(fresh); err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Reconcile(ctx); err != nil { // 宽限期后
		t.Fatal(err)
	}
	pg, _ := v.pageRow(ctx, id)
	if pg == nil || pg.TrashedAt == nil {
		t.Fatal("文件被删除后页面应进回收站")
	}

	// 7. 冲突：引擎有没写出的改动时文件又被外部改了 → 以文件为准，旧内容存历史 reason=conflict
	v.proj.mu.Lock()
	v.proj.dirty[ids["notes"]] = true
	v.proj.mu.Unlock()
	np := filepath.Join(root, "笔记.md")
	if err := os.WriteFile(np, []byte(readFile(t, np)+"\n冲突时外部写的\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	_ = v.svc.Inst.Store.QueryRow(ctx, "SELECT count(*) FROM page_versions WHERE page_id = ? AND reason = 'conflict'", ids["notes"]).Scan(&n)
	if n == 0 {
		t.Error("冲突时应存 reason=conflict 的历史版本")
	}
}

func TestEngineRenameUpdatesLinks(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	root := filepath.Join(dir, "库")
	v := openTest(t, root, filepath.Join(dir, "cache"))
	defer v.Close(ctx)
	ids := seed(t, v)
	title := "需求文档"
	if _, err := v.svc.Pages.Update(ctx, v.Info.OwnerID, ids["req"], pages.Patch{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if err := v.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "项目 A： 二期", "需求文档.md")); err != nil {
		t.Fatalf("改标题后文件应改名：%v", err)
	}
	notes := readFile(t, filepath.Join(root, "笔记.md"))
	if !strings.Contains(notes, "[[需求文档]]") || strings.Contains(notes, "[[需求]]") {
		t.Fatalf("引用它的页面应改写链接：\n%s", notes)
	}
	// 移进回收站：文件按 delete_to 处理（测试里用仓库 .trash）
	if _, err := v.SetSettings(func(s *Settings) { s.DeleteTo = "vault_trash" }); err != nil {
		t.Fatal(err)
	}
	if err := v.svc.Pages.Trash(ctx, v.Info.OwnerID, ids["req"]); err != nil {
		t.Fatal(err)
	}
	if err := v.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "项目 A： 二期", "需求文档.md")); err == nil {
		t.Fatal("进回收站的页面文件应移走")
	}
	if _, err := os.Stat(filepath.Join(root, ".trash", "项目 A： 二期", "需求文档.md")); err != nil {
		t.Fatalf("应在仓库 .trash 里：%v", err)
	}
	// 恢复：写回原路径
	if err := v.svc.Pages.Restore(ctx, v.Info.OwnerID, ids["req"]); err != nil {
		t.Fatal(err)
	}
	if err := v.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "项目 A： 二期", "需求文档.md")); err != nil {
		t.Fatalf("恢复后应写回原路径：%v", err)
	}
}

func TestReopenWithoutCacheKeepsFiles(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	root := filepath.Join(dir, "库")
	v := openTest(t, root, filepath.Join(dir, "cache"))
	seed(t, v)
	before := snapshotFiles(t, root)
	pagesBefore := countPages(t, v)
	_ = v.Close(ctx)
	// 缓存目录丢了（vault_files 也就没了）：重新打开不应产生任何改动
	_ = os.RemoveAll(filepath.Join(dir, "cache"))
	v2 := openTest(t, root, filepath.Join(dir, "cache"))
	defer v2.Close(ctx)
	if n := countPages(t, v2); n != pagesBefore {
		t.Fatalf("页面数 %d，应为 %d", n, pagesBefore)
	}
	after := snapshotFiles(t, root)
	for p, b := range before {
		if after[p] != b {
			t.Errorf("重新打开改动了 %s", p)
		}
	}
}

func blockIDs(t *testing.T, v *Vault, pageID string) []string {
	bs, err := v.svc.Pages.Blocks(context.Background(), pageID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, b := range bs {
		out = append(out, b.ID)
	}
	return out
}

func countPages(t *testing.T, v *Vault) int {
	var n int
	_ = v.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*) FROM pages WHERE trashed_at IS NULL").Scan(&n)
	return n
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// 外部编辑与同时到达的别人的改动（还没写出到文件）三方合并都保留（§7.3 基准）。
func TestReadbackKeepsConcurrentEngineEdits(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	root := filepath.Join(dir, "库")
	v := openTest(t, root, filepath.Join(dir, "cache"))
	defer v.Close(ctx)
	p := v.mustCreate(t, pages.CreateInput{Title: "合并", Blocks: md(t, "第一段 原文\n\n第二段 原文")})
	if err := v.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	ids := blockIDs(t, v, p.ID)
	// 引擎里第一段被别人改了（还没写出：投影暂停期间）
	v.proj.mu.Lock()
	v.proj.stopped = true
	v.proj.mu.Unlock()
	nd, _ := json.Marshal(lnmd.Node{Type: "paragraph", Content: []lnmd.Node{{Type: "text", Text: "第一段 原文 别人加的字"}}})
	if _, err := v.svc.Pages.ApplyOps(ctx, v.actor(), "", p.ID, []pages.BlockOp{{Op: "put", ID: ids[0], Type: "paragraph", Data: nd}}); err != nil {
		t.Fatal(err)
	}
	// 同时外部编辑器改了第二段
	f := filepath.Join(root, "合并.md")
	s := strings.Replace(readFile(t, f), "第二段 原文", "第二段 外部改过", 1)
	if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	got := pageMarkdown(t, v, p.ID)
	if !strings.Contains(got, "别人加的字") || !strings.Contains(got, "第二段 外部改过") {
		t.Fatalf("两边的改动都应保留：\n%s", got)
	}
	v.proj.mu.Lock()
	v.proj.stopped = false
	v.proj.mu.Unlock()
}
