package client_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
)

// 服务器上建的页面拉到副本；副本里的改动推上服务器并到达另一个副本。
func TestBasicRoundTrip(t *testing.T) {
	srv := newServer(t)
	ctx := context.Background()
	b1 := ids.New()
	p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: "服务器上的页面",
		Blocks: []pages.BlockDoc{paragraphBlock(b1, "第一段")}})
	if err != nil {
		t.Fatal(err)
	}
	r1 := srv.newReplica(t, "r1", srv.alice, client.ModeFull)
	r2 := srv.newReplica(t, "r2", srv.bob, client.ModeFull)
	r1.sync()
	r2.sync()
	if got := blockText(t, r1.st, b1); got != "第一段" {
		t.Fatalf("副本没拉到块：%q", got)
	}
	// 副本 1 改块、加块、改标题
	b2 := ids.New()
	if _, err := r1.svc.Pages.ApplyOps(ctx, srv.alice.ID, "", p.ID, []pages.BlockOp{
		{Op: "put", ID: b1, Type: "paragraph", Data: paragraphBlock(b1, "第一段改过").Data, BaseVersion: 1},
		{Op: "put", ID: b2, Type: "paragraph", Data: paragraphBlock(b2, "新的一段").Data},
	}); err != nil {
		t.Fatal(err)
	}
	title := "改过的标题"
	if _, err := r1.svc.Pages.Update(ctx, srv.alice.ID, p.ID, pages.Patch{Title: &title}); err != nil {
		t.Fatal(err)
	}
	var dirty int
	_ = r1.st.QueryRow(ctx, "SELECT count(*) FROM sync_dirty").Scan(&dirty)
	_ = dirty // 后台可能已经推走了，不作断言
	r1.sync()
	if st := r1.sy.Status(); st.Pending != 0 {
		t.Fatalf("推完外箱应为空：%+v", st)
	}
	if got := blockText(t, srv.st, b1); got != "第一段改过" {
		t.Fatalf("服务器没收到改动：%q", got)
	}
	if got := blockText(t, srv.st, b2); got != "新的一段" {
		t.Fatalf("服务器没收到新块：%q", got)
	}
	r2.sync()
	if got := blockText(t, r2.st, b2); got != "新的一段" {
		t.Fatalf("副本 2 没收到新块：%q", got)
	}
	var gotTitle string
	_ = r2.st.QueryRow(ctx, "SELECT title FROM pages WHERE id = ?", p.ID).Scan(&gotTitle)
	if gotTitle != title {
		t.Fatalf("副本 2 标题不对：%q", gotTitle)
	}
	// 个人空间不互相可见
	var n int
	_ = r2.st.QueryRow(ctx, "SELECT count(*) FROM spaces WHERE id = ?", srv.aliceSpace).Scan(&n)
	if n != 0 {
		t.Fatal("别人的个人空间不应下发")
	}
	// 用户私密字段不下发
	var hash string
	_ = r2.st.QueryRow(ctx, "SELECT password_hash FROM users WHERE id = ?", srv.alice.ID).Scan(&hash)
	if hash != "" {
		t.Fatal("口令哈希不应下发")
	}
	// 三方一致
	want := spaceSnapshot(t, srv.st, srv.team)
	for _, r := range []*replica{r1, r2} {
		r.sync()
		if d := diffSnap(want, spaceSnapshot(t, r.st, srv.team)); d != "" {
			t.Fatalf("%s 与服务器不一致：\n%s", r.name, d)
		}
	}
	_ = json.Valid
}
