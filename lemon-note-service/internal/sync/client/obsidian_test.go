package client_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
)

// §13 新增的表与列也走同步：书签分组、书签扩展字段、空间级设置（日记 / 模板）、页面属性；别人的书签不下发。
func TestSyncObsidianTables(t *testing.T) {
	srv := newServer(t)
	ctx := context.Background()
	p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: "带属性"})
	if err != nil {
		t.Fatal(err)
	}
	r1 := srv.newReplica(t, "r1", srv.alice, client.ModeFull)
	r2 := srv.newReplica(t, "r2", srv.alice, client.ModeFull)
	rb := srv.newReplica(t, "bob", srv.bob, client.ModeFull)
	for _, r := range []*replica{r1, r2, rb} {
		r.sync()
	}
	gid := ids.New()
	now := model.Now()
	_, err = r1.st.Write(ctx, srv.alice.ID, func(tx *store.Tx) error {
		if err := tx.Put("bookmark_groups", model.BookmarkGroup{ID: gid, UserID: srv.alice.ID, Name: "常用", Position: "a0", CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.Put("favorites", model.Favorite{ID: ids.New(), UserID: srv.alice.ID, PageID: ids.New(), Position: "a0", CreatedAt: now,
			Kind: "search", Target: `{"query":"周报"}`, GroupID: gid}); err != nil {
			return err
		}
		return tx.Put("settings", model.Setting{ID: "space:" + srv.team + ":daily", Value: `{"format":"YYYY/MM/DD"}`, UpdatedAt: now})
	})
	if err != nil {
		t.Fatal(err)
	}
	title := "带属性"
	props, _ := json.Marshal(map[string]any{"tags": map[string]any{"type": "tags", "value": []string{"设计"}}})
	if _, err := r1.svc.Pages.Update(ctx, srv.alice.ID, p.ID, pages.Patch{Title: &title, Props: props}); err != nil {
		t.Fatal(err)
	}
	r1.sync()
	if is, _ := r1.sy.Issues(ctx); len(is) != 0 {
		t.Fatalf("不应有拒收：%+v", is)
	}
	r2.sync()
	rb.sync()
	var n int
	_ = r2.st.QueryRow(ctx, "SELECT count(*) FROM favorites WHERE group_id = ? AND kind = 'search'", gid).Scan(&n)
	if n != 1 {
		t.Fatal("书签没同步到同一账号的另一副本")
	}
	var v string
	_ = r2.st.QueryRow(ctx, "SELECT value FROM settings WHERE id = ?", "space:"+srv.team+":daily").Scan(&v)
	if v != `{"format":"YYYY/MM/DD"}` {
		t.Fatalf("空间设置没同步：%q", v)
	}
	_ = r2.st.QueryRow(ctx, "SELECT props FROM pages WHERE id = ?", p.ID).Scan(&v)
	if v != string(props) {
		t.Fatalf("页面属性没同步：%q", v)
	}
	_ = rb.st.QueryRow(ctx, "SELECT count(*) FROM bookmark_groups").Scan(&n)
	if n != 0 {
		t.Fatal("别人的书签分组不应下发")
	}
	_ = rb.st.QueryRow(ctx, "SELECT count(*) FROM settings WHERE id = ?", "space:"+srv.team+":daily").Scan(&n)
	if n != 1 {
		t.Fatal("空间设置应下发给空间成员")
	}
	// 普通成员改空间设置：拒收
	_, err = rb.st.Write(ctx, srv.bob.ID, func(tx *store.Tx) error {
		return tx.Put("settings", model.Setting{ID: "space:" + srv.team + ":daily", Value: `{"format":"X"}`, UpdatedAt: model.Now()})
	})
	if err != nil {
		t.Fatal(err)
	}
	rb.sync()
	if is, _ := rb.sy.Issues(ctx); len(is) != 1 || is[0].Code != "forbidden" {
		t.Fatalf("成员改空间设置应被拒收：%+v", is)
	}
}
