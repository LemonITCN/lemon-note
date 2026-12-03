package client_test

import (
	"context"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	lnsync "github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
)

// 墓碑回收（§10.4）：服务器把块的 CRDT 重新生成为新纪元，客户端离线期间的改动迁移到新纪元上，不丢字。
func TestCompactEpochMigration(t *testing.T) {
	defer lnsync.SetCompactThresholds(0, 0)()
	srv := newServer(t)
	ctx := context.Background()
	b := ids.New()
	p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: "回收", Blocks: []pages.BlockDoc{paragraphBlock(b, "开头 要删掉的一大段 结尾")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.svc.Pages.ApplyOps(ctx, srv.alice.ID, "", p.ID, []pages.BlockOp{{Op: "put", ID: b, Type: "paragraph", Data: paragraphBlock(b, "开头 结尾").Data}}); err != nil {
		t.Fatal(err)
	}
	r := srv.newReplica(t, "r", srv.bob, client.ModeFull)
	r.sync()
	r.offline(true)
	var base string
	_ = r.st.QueryRow(ctx, "SELECT data FROM blocks WHERE id = ?", b).Scan(&base)
	if _, err := r.svc.Pages.ApplyOps(ctx, srv.bob.ID, "", p.ID, []pages.BlockOp{{Op: "put", ID: b, Type: "paragraph", Data: paragraphBlock(b, "开头 离线加的 结尾").Data}}); err != nil {
		t.Fatal(err)
	}
	n, err := srv.svc.Sync.CompactBlocks(ctx, -time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("应回收一个块：%d %v", n, err)
	}
	// 服务器上又有人改
	if _, err := srv.svc.Pages.ApplyOps(ctx, srv.alice.ID, "", p.ID, []pages.BlockOp{{Op: "put", ID: b, Type: "paragraph", Data: paragraphBlock(b, "新开头 结尾").Data}}); err != nil {
		t.Fatal(err)
	}
	r.offline(false)
	r.sync()
	r.sync()
	want := "新开头 离线加的 结尾"
	for _, e := range []*engine{srv.engine, r.engine} {
		if got := blockText(t, e.st, b); got != want {
			t.Fatalf("纪元迁移后内容不对：%q", got)
		}
	}
}
