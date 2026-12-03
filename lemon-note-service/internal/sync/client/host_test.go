package client_test

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/accounts"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/comments"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
)

// 托管：本地仓库整体上传到服务器的新空间（保留 id、块、评论、附件），中途断开后接着传，完成后就是副本。
func TestHostResume(t *testing.T) {
	defer client.SetPushBatch(3)()
	srv := newServer(t)
	ctx := context.Background()
	vault := openEngine(t, t.TempDir(), false)
	defer vault.close()
	me, err := vault.svc.Accounts.CreateUser(ctx, "", accounts.NewUser{Username: "local-me", DisplayName: "我", Password: "Local-Pass-2026!x", Role: model.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	var space string
	for _, sp := range vault.svc.Cat.VisibleSpaces(me.ID) {
		space = sp.ID
	}
	var allPages, allBlocks []string
	root, err := vault.svc.Pages.Create(ctx, me.ID, pages.CreateInput{SpaceID: space, Title: "仓库首页", Blocks: []pages.BlockDoc{paragraphBlock(ids.New(), "首页正文")}})
	if err != nil {
		t.Fatal(err)
	}
	allPages = append(allPages, root.ID)
	parent := root.ID
	for i := 0; i < 5; i++ {
		var bs []pages.BlockDoc
		for j := 0; j < 3; j++ {
			id := ids.New()
			allBlocks = append(allBlocks, id)
			bs = append(bs, paragraphBlock(id, "内容"))
		}
		p, err := vault.svc.Pages.Create(ctx, me.ID, pages.CreateInput{SpaceID: space, ParentID: parent, Title: "子页面", Blocks: bs})
		if err != nil {
			t.Fatal(err)
		}
		allPages = append(allPages, p.ID)
		parent = p.ID
	}
	f, err := vault.svc.Files.Save(ctx, me.ID, space, root.ID, "图.png", bytes.NewReader(bytes.Repeat([]byte{1, 2, 3}, 50000)), 0)
	if err != nil {
		t.Fatal(err)
	}
	cs := comments.New(vault.st, vault.svc.Cat)
	if _, err := cs.Add(ctx, me.ID, root.ID, comments.AddInput{Body: "本地评论"}); err != nil {
		t.Fatal(err)
	}
	net := &flaky{}
	net.failAfter.Store(9) // 推了几批之后断网
	cfg := client.Config{BaseURL: srv.http.URL, Token: srv.token(srv.alice), Store: vault.st, HTTPClient: &http.Client{Transport: net},
		Blobs: client.DirBlobs{Dir: vault.svc.Inst.Dir, TmpDir: filepath.Join(vault.dir, "tmp")}, Mode: client.ModeFull,
		PullInterval: time.Hour, Log: discard}
	sy, err := client.Host(ctx, cfg, client.HostTarget{Kind: "new_space", Name: "托管的仓库"})
	if err != nil {
		t.Fatal(err)
	}
	_ = sy.SyncNow(ctx)
	sy.Close()
	var remaining int
	_ = vault.st.QueryRow(ctx, "SELECT count(*) FROM sync_dirty").Scan(&remaining)
	if remaining == 0 {
		t.Fatal("测试前提：应在中途断开")
	}
	var onServer int
	_ = srv.st.QueryRow(ctx, "SELECT count(*) FROM pages WHERE id IN (?, ?)", allPages[0], allPages[1]).Scan(&onServer)
	if onServer == 0 {
		t.Fatal("断开前应已推上去一部分")
	}
	// 断开期间本地继续编辑
	extra := ids.New()
	if _, err := vault.svc.Pages.ApplyOps(ctx, me.ID, "", root.ID, []pages.BlockOp{{Op: "put", ID: extra, Type: "paragraph", Data: paragraphBlock(extra, "托管中写的").Data}}); err != nil {
		t.Fatal(err)
	}
	// 再次托管：接着传
	net2 := &flaky{}
	cfg.HTTPClient = &http.Client{Transport: net2}
	sy, err = client.Host(ctx, cfg, client.HostTarget{Kind: "new_space", Name: "托管的仓库"})
	if err != nil {
		t.Fatal(err)
	}
	defer sy.Close()
	if err := sy.SyncNow(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sy.HostDone():
	case <-time.After(10 * time.Second):
		t.Fatal("托管没有完成")
	}
	var spaces int
	_ = srv.st.QueryRow(ctx, "SELECT count(*) FROM spaces WHERE name = ?", "托管的仓库").Scan(&spaces)
	if spaces != 1 {
		t.Fatalf("应只建一个空间：%d", spaces)
	}
	var target string
	_ = srv.st.QueryRow(ctx, "SELECT id FROM spaces WHERE name = ?", "托管的仓库").Scan(&target)
	for _, p := range allPages {
		var sp, by string
		if err := srv.st.QueryRow(ctx, "SELECT space_id, created_by FROM pages WHERE id = ?", p).Scan(&sp, &by); err != nil {
			t.Fatalf("页面 %s 没上传：%v", p, err)
		}
		if sp != target || by != srv.alice.ID {
			t.Fatalf("页面空间或创建者不对：%s %s", sp, by)
		}
	}
	for _, b := range append(allBlocks, extra) {
		if blockText(t, srv.st, b) == "" {
			t.Fatalf("块 %s 没上传", b)
		}
	}
	if !srv.svc.Inst.Dir.HasBlob(f.SHA256) {
		t.Fatal("附件内容没上传")
	}
	var n int
	_ = srv.st.QueryRow(ctx, "SELECT count(*) FROM comments WHERE body = ?", "本地评论").Scan(&n)
	if n != 1 {
		t.Fatal("评论没上传")
	}
	// 之后就是副本：服务器上的改动能拉回来
	title := "服务器上改名"
	if _, err := srv.svc.Pages.Update(ctx, srv.alice.ID, root.ID, pages.Patch{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if err := sy.SyncNow(ctx); err != nil {
		t.Fatal(err)
	}
	var got string
	_ = vault.st.QueryRow(ctx, "SELECT title FROM pages WHERE id = ?", root.ID).Scan(&got)
	if got != title {
		t.Fatalf("托管后应是副本：%q", got)
	}
	// 取消托管
	sy.Close()
	if err := client.Unhost(ctx, vault.st); err != nil {
		t.Fatal(err)
	}
	if vault.st.SyncRole() != "" {
		t.Fatal("取消托管后应不再是副本")
	}
}
