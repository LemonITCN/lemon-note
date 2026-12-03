package linkindex_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/accounts"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/app"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/config"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/persist"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

type env struct {
	t     *testing.T
	svc   *app.Services
	h     http.Handler
	tok   string
	bob   string
	user  *model.User
	space string
}

func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	discard := slog.New(slog.DiscardHandler)
	boot, err := config.Load(filepath.Join(root, "lemon-note.toml"), config.UserMode)
	if err != nil {
		t.Fatal(err)
	}
	boot.DataDir, boot.CacheDir = filepath.Join(root, "data"), filepath.Join(root, "cache")
	pc := persist.Config{DataDir: boot.DataDir, CacheDir: boot.CacheDir, HostID: "t", Version: "test", Logger: discard}
	if err := persist.Initialize(ctx, pc, store.SQLite); err != nil {
		t.Fatal(err)
	}
	inst, err := persist.Open(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := app.New(boot, config.UserMode, discard).BuildServices(ctx, inst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.Close(context.Background()) })
	u, err := svc.Accounts.CreateUser(ctx, "", accounts.NewUser{Username: "alice", DisplayName: "爱丽丝", Password: "Alice-Pass-2026!x", Role: model.RoleAdmin, Locale: "zh-CN"})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := svc.Accounts.CreateUser(ctx, "", accounts.NewUser{Username: "bob", Password: "Bob-Pass-2026!xx", Role: model.RoleMember})
	if err != nil {
		t.Fatal(err)
	}
	tok, _, err := svc.Auth.CreateDeviceToken(ctx, u.ID, "测试")
	if err != nil {
		t.Fatal(err)
	}
	btok, _, _ := svc.Auth.CreateDeviceToken(ctx, bob.ID, "测试")
	e := &env{t: t, svc: svc, h: svc.Web.Handler(), tok: tok, bob: btok, user: u}
	for _, sp := range svc.Cat.VisibleSpaces(u.ID) {
		e.space = sp.ID
	}
	return e
}

func (e *env) call(tok, method, path string, body any) (int, map[string]any) {
	e.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (e *env) ok(method, path string, body any) map[string]any {
	e.t.Helper()
	code, out := e.call(e.tok, method, path, body)
	if code != 200 {
		e.t.Fatalf("%s %s：%d %v", method, path, code, out)
	}
	return out
}

func para(id string, content ...any) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"type": "paragraph", "attrs": map[string]any{"id": id}, "content": content})
	return b
}

func text(s string) map[string]any { return map[string]any{"type": "text", "text": s} }

func mention(id string) map[string]any {
	return map[string]any{"type": "mention", "attrs": map[string]any{"kind": "page", "id": id}}
}

func (e *env) page(title, parent string, blocks ...json.RawMessage) string {
	e.t.Helper()
	var bs []pages.BlockDoc
	for _, b := range blocks {
		var n struct {
			Attrs struct {
				ID string `json:"id"`
			} `json:"attrs"`
		}
		_ = json.Unmarshal(b, &n)
		bs = append(bs, pages.BlockDoc{ID: n.Attrs.ID, Type: "paragraph", Data: b})
	}
	p, err := e.svc.Pages.Create(context.Background(), e.user.ID, pages.CreateInput{SpaceID: e.space, ParentID: parent, Title: title, Blocks: bs})
	if err != nil {
		e.t.Fatal(err)
	}
	return p.ID
}

// 反向链接、出链、标签、未链接提及。
func TestLinksAndTags(t *testing.T) {
	e := setup(t)
	target := e.page("项目计划", "")
	b1 := ids.New()
	src := e.page("周报", "", para(b1, text("本周推进了 "), mention(target), text(" #工作/周报 #进行中 #2026")))
	b2 := ids.New()
	other := e.page("随记", "", para(b2, text("想起了项目计划，还没链接"), map[string]any{"type": "text", "text": "#不是标签", "marks": []any{map[string]any{"type": "code"}}}))
	_ = other
	code := ids.New()
	e.page("代码", "", json.RawMessage(fmt.Sprintf(`{"type":"codeBlock","attrs":{"id":"%s"},"content":[{"type":"text","text":"#include <stdio.h>"}]}`, code)))
	// 属性里的标签与别名
	e.ok("PATCH", "/api/pages/"+target, map[string]any{"props_patch": map[string]any{"tags": []string{"工作"}, "aliases": []string{"计划书"}, "评分": 5}})
	e.svc.Links.Wait()

	l := e.ok("GET", "/api/links/"+target, nil)
	back := l["backlinks"].([]any)
	if len(back) != 1 || back[0].(map[string]any)["page"] != src {
		t.Fatalf("反向链接不对：%v", back)
	}
	if bl := back[0].(map[string]any)["blocks"].([]any); len(bl) != 1 || !strings.Contains(bl[0].(map[string]any)["snippet"].(string), "本周推进了") {
		t.Fatalf("反向链接的段落摘要不对：%v", bl)
	}
	un := l["unlinked"].([]any)
	if len(un) != 1 || un[0].(map[string]any)["block"] != b2 {
		t.Fatalf("未链接提及不对：%v", un)
	}
	if tags := l["tags"].([]any); len(tags) != 1 || tags[0] != "工作" {
		t.Fatalf("页面标签不对：%v", tags)
	}
	ol := e.ok("GET", "/api/links/"+src, nil)
	if out := ol["outgoing"].([]any); len(out) != 1 || out[0].(map[string]any)["target"] != target {
		t.Fatalf("出链不对：%v", out)
	}
	// 标签树：#工作 有两个页面（属性 + 子标签），#2026 纯数字不算，代码里的不算
	tg := e.ok("GET", "/api/tags?space="+e.space, nil)
	b, _ := json.Marshal(tg["tags"])
	got := string(b)
	if !strings.Contains(got, `"count":2,"name":"工作","tag":"工作"`) || !strings.Contains(got, `"tag":"工作/周报"`) || strings.Contains(got, "2026") ||
		strings.Contains(got, "include") || strings.Contains(got, "不是标签") {
		t.Fatalf("标签树不对：%s", got)
	}
	tp := e.ok("GET", "/api/tags/pages?tag=工作&space="+e.space, nil)
	if ps := tp["pages"].([]any); len(ps) != 2 {
		t.Fatalf("按标签找页面不对：%v", ps)
	}
	// 图谱
	g := e.ok("GET", "/api/graph?space="+e.space+"&show_tags=1", nil)
	if edges := g["edges"].([]any); len(edges) < 3 {
		t.Fatalf("图谱边太少：%v", edges)
	}
	lg := e.ok("GET", "/api/graph?page="+target+"&depth=1", nil)
	if ns := lg["nodes"].([]any); len(ns) != 2 {
		t.Fatalf("局部图谱应只有自己和周报：%v", ns)
	}
	// 只看某页面下：周报下面没有子页面，只剩它自己
	sub := e.page("子页", src)
	_ = sub
	ug := e.ok("GET", "/api/graph?under="+src, nil)
	if ns := ug["nodes"].([]any); len(ns) != 2 {
		t.Fatalf("只看某页面下应只有它和子页面：%v", ns)
	}
	pg := e.ok("GET", `/api/graph?page=`+target+`&pinned={"`+target+`":[10,20]}`, nil)
	for _, n := range pg["nodes"].([]any) {
		if m := n.(map[string]any); m["id"] == target && (m["x"] != 10.0 || m["y"] != 20.0) {
			t.Fatalf("固定位置没生效：%v", m)
		}
	}
	// 别人看不到
	if c, _ := e.call(e.bob, "GET", "/api/links/"+target, nil); c != 404 {
		t.Fatalf("无权页面应 404：%d", c)
	}
	// 删掉提及后反向链接消失
	if _, err := e.svc.Pages.ApplyOps(context.Background(), e.user.ID, "", src, []pages.BlockOp{{Op: "put", ID: b1, Type: "paragraph", Data: para(b1, text("改掉了"))}}); err != nil {
		t.Fatal(err)
	}
	e.svc.Links.Wait()
	l = e.ok("GET", "/api/links/"+target, nil)
	if len(l["backlinks"].([]any)) != 0 {
		t.Fatal("改掉提及后应没有反向链接")
	}
}

// 页面属性、快速切换、书签、散落文件。
func TestPropsSearchBookmarks(t *testing.T) {
	e := setup(t)
	p := e.page("会议纪要", "")
	e.page("项目 A", "")
	out := e.ok("PATCH", "/api/pages/"+p, map[string]any{"props": map[string]any{"状态": map[string]any{"type": "text", "value": "进行中"}, "tags": "a, b"}})
	_ = out
	var props string
	_ = e.svc.Inst.Store.QueryRow(context.Background(), "SELECT props FROM pages WHERE id = ?", p).Scan(&props)
	if !strings.Contains(props, `"tags":{"type":"tags","value":["a","b"]}`) || !strings.Contains(props, `"状态":{"type":"text","value":"进行中"}`) {
		t.Fatalf("属性不对：%s", props)
	}
	if c, _ := e.call(e.tok, "PATCH", "/api/pages/"+p, map[string]any{"props_patch": map[string]any{"title": 1}}); c == 200 {
		t.Fatal("保留字段不能当属性名")
	}
	// 快速切换：拼音首字母
	r := e.ok("GET", "/api/search?mode=titles&q=hyjy", nil)
	res := r["results"].([]any)
	if len(res) == 0 || res[0].(map[string]any)["meta"].(map[string]any)["id"] != p || res[0].(map[string]any)["match"] != "pinyin" {
		t.Fatalf("拼音首字母匹配不对：%v", res)
	}
	r = e.ok("GET", "/api/search?mode=titles&q=xma", nil)
	if res := r["results"].([]any); len(res) == 0 || res[0].(map[string]any)["meta"].(map[string]any)["title"] != "项目 A" {
		t.Fatalf("混合标题首字母匹配不对：%v", res)
	}
	// 书签与分组
	g := e.ok("POST", "/api/bookmark-groups", map[string]any{"name": "常用"})["group"].(map[string]any)
	e.ok("POST", "/api/bookmarks", map[string]any{"kind": "page", "target": map[string]any{"page_id": p}})
	e.ok("POST", "/api/bookmarks", map[string]any{"kind": "page", "target": map[string]any{"page_id": p}}) // 同一页面不重复
	s := e.ok("POST", "/api/bookmarks", map[string]any{"kind": "search", "target": map[string]any{"query": "纪要"}, "title": "找纪要", "group_id": g["id"]})["item"].(map[string]any)
	e.ok("POST", "/api/bookmarks", map[string]any{"kind": "search", "target": map[string]any{"query": "其他"}})
	bm := e.ok("GET", "/api/bookmarks", nil)
	items := bm["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("书签数量不对：%v", items)
	}
	if s["title"] != "找纪要" || s["group_id"] != g["id"] {
		t.Fatalf("搜索书签不对：%v", s)
	}
	fav := e.ok("GET", "/api/favorites", nil)
	if len(fav["pages"].([]any)) != 1 {
		t.Fatalf("旧收藏接口只列页面书签：%v", fav)
	}
	e.ok("DELETE", "/api/bookmark-groups/"+g["id"].(string), nil)
	bm = e.ok("GET", "/api/bookmarks", nil)
	for _, it := range bm["items"].([]any) {
		if it.(map[string]any)["group_id"] != "" {
			t.Fatal("删除分组后书签应回到未分组")
		}
	}
	// 散落文件
	f, err := e.svc.Files.Save(context.Background(), e.user.ID, e.space, p, "合同.pdf", strings.NewReader("%PDF-1.4"), 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Loose = true
	if _, err := e.svc.Inst.Store.Write(context.Background(), e.user.ID, func(tx *store.Tx) error { return tx.Put("files", f) }); err != nil {
		t.Fatal(err)
	}
	tree := e.ok("GET", "/api/spaces/"+e.space+"/tree?files=1", nil)
	if fs := tree["files"].([]any); len(fs) != 1 || fs[0].(map[string]any)["name"] != "合同.pdf" {
		t.Fatalf("散落文件不对：%v", tree["files"])
	}
}

// 日记与模板。
func TestDailyAndTemplates(t *testing.T) {
	e := setup(t)
	folder := e.page("日记", "")
	tplFolder := e.page("模板", "")
	tb := ids.New()
	tpl := e.page("日记模板", tplFolder, para(tb, text("{{title}} 的记录，创建于 {{date:YYYY年M月D日}} {{time}}")))
	e.ok("PUT", "/api/daily/settings?space="+e.space, map[string]any{"parent_id": folder, "format": "YYYY-MM-DD dddd", "template_id": tpl})
	e.ok("PUT", "/api/templates/settings?space="+e.space, map[string]any{"parent_id": tplFolder})
	d := e.ok("POST", "/api/daily", map[string]any{"space": e.space, "date": "2026-12-03", "tz": "Asia/Shanghai"})
	pg := d["page"].(map[string]any)
	if pg["title"] != "2026-12-03 星期四" || d["created"] != true {
		t.Fatalf("日记不对：%v", d)
	}
	doc, _ := e.svc.Pages.Doc(context.Background(), pg["id"].(string))
	if len(doc.Blocks) != 1 || !strings.Contains(string(doc.Blocks[0].Data), "2026-12-03 星期四 的记录，创建于 2026年12月3日") {
		t.Fatalf("模板替换不对：%s", doc.Blocks[0].Data)
	}
	again := e.ok("POST", "/api/daily", map[string]any{"space": e.space, "date": "2026-12-03", "tz": "Asia/Shanghai"})
	if again["created"] != false || again["page"].(map[string]any)["id"] != pg["id"] {
		t.Fatal("同一天应打开已有日记")
	}
	e.ok("POST", "/api/daily", map[string]any{"space": e.space, "date": "2026-11-28", "tz": "Asia/Shanghai"})
	prev := e.ok("POST", "/api/daily", map[string]any{"space": e.space, "date": "2026-12-03", "direction": "prev"})
	if prev["page"].(map[string]any)["title"] != "2026-11-28 星期六" {
		t.Fatalf("上一篇不对：%v", prev)
	}
	if c, _ := e.call(e.tok, "POST", "/api/daily", map[string]any{"space": e.space, "date": "2026-12-03", "direction": "next"}); c != 404 {
		t.Fatal("没有下一篇应 404")
	}
	// 模板列表与插入
	tl := e.ok("GET", "/api/templates?space="+e.space, nil)
	if ts := tl["templates"].([]any); len(ts) != 1 || ts[0].(map[string]any)["id"] != tpl {
		t.Fatalf("模板列表不对：%v", ts)
	}
	target := e.page("某页", "")
	e.ok("POST", "/api/templates/apply", map[string]any{"template": tpl, "page": target})
	doc, _ = e.svc.Pages.Doc(context.Background(), target)
	if len(doc.Blocks) != 1 || !strings.Contains(string(doc.Blocks[0].Data), "某页 的记录") {
		t.Fatalf("插入模板不对：%v", doc.Blocks)
	}
	np := e.ok("POST", "/api/templates/apply", map[string]any{"template": tpl, "new_page": map[string]any{"space_id": e.space, "title": "新页"}})
	if np["page"].(map[string]any)["title"] != "新页" {
		t.Fatalf("从模板新建不对：%v", np)
	}
	_ = time.Now
}
