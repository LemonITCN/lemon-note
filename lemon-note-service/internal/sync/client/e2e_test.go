package client_test

import (
	"context"
	"os"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
)

// §17：一个服务器 + 三个副本，随机在线 / 离线编辑同一组页面，最终一致且无字丢失。
func TestRandomOfflineEditing(t *testing.T) {
	for seed := uint64(1); seed <= 5; seed++ {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) { randomEditing(t, seed, 150) })
	}
}

func randomEditing(t *testing.T, seed uint64, steps int) {
	rng := rand.New(rand.NewPCG(seed, seed*7919))
	srv := newServer(t)
	ctx := context.Background()
	var pageIDs []string
	var editable []string // 只改不删的块
	for i := 0; i < 3; i++ {
		var blocks []pages.BlockDoc
		for j := 0; j < 3; j++ {
			id := ids.New()
			blocks = append(blocks, paragraphBlock(id, fmt.Sprintf("页%d段%d", i, j)))
			editable = append(editable, id)
		}
		p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: fmt.Sprintf("页面 %d", i), Blocks: blocks})
		if err != nil {
			t.Fatal(err)
		}
		pageIDs = append(pageIDs, p.ID)
	}
	reps := []*replica{
		srv.newReplica(t, "r1", srv.alice, client.ModeFull),
		srv.newReplica(t, "r2", srv.alice, client.ModeFull),
		srv.newReplica(t, "r3", srv.bob, client.ModeFull),
	}
	for _, r := range reps {
		r.sync()
	}
	blockPage := map[string]string{}
	for i, b := range editable {
		blockPage[b] = pageIDs[i/3]
	}
	tokens := map[string]string{} // 词 → 所在块（新块里的词必须保留）
	editTokens := map[string]string{}
	var deletable []string
	deleted := map[string]bool{}
	word := 0
	newWord := func() string { word++; return fmt.Sprintf("w%04d", word) }
	for step := 0; step < steps; step++ {
		r := reps[rng.IntN(len(reps))]
		online := !r.net.down.Load()
		switch k := rng.IntN(10); {
		case k == 0:
			r.offline(online) // 切换在线状态
		case k <= 3:
			// 新加一个块
			pid := pageIDs[rng.IntN(len(pageIDs))]
			id := ids.New()
			w := newWord()
			if _, err := r.svc.Pages.ApplyOps(ctx, r.user.ID, "", pid, []pages.BlockOp{{Op: "put", ID: id, Type: "paragraph", Data: paragraphBlock(id, w).Data}}); err != nil {
				t.Fatal(err)
			}
			tokens[w] = id
			if rng.IntN(3) == 0 {
				deletable = append(deletable, id)
				delete(tokens, w)
			}
			blockPage[id] = pid
		case k <= 5:
			// 在已有块末尾追加一个词
			id := editable[rng.IntN(len(editable))]
			// 像界面一样：读到当时的内容，改完带上它作为基准（base_data）提交；
			// 期间后台同步合并进来的别人的字不会被这次提交覆盖
			var base string
			_ = r.st.QueryRow(ctx, "SELECT data FROM blocks WHERE id = ?", id).Scan(&base)
			cur := blockText(t, r.st, id)
			w := newWord()
			pid := blockPage[id]
			var ver int64
			_ = r.st.QueryRow(ctx, "SELECT version FROM blocks WHERE id = ?", id).Scan(&ver)
			if _, err := r.svc.Pages.ApplyOps(ctx, r.user.ID, "", pid, []pages.BlockOp{{Op: "put", ID: id, Type: "paragraph", Data: paragraphBlock(id, cur+" "+w).Data, BaseVersion: ver, BaseData: json.RawMessage(base)}}); err != nil {
				t.Fatal(err)
			}
			editTokens[w] = id
		case k == 6:
			// 改标题
			pid := pageIDs[rng.IntN(len(pageIDs))]
			title := "标题 " + newWord()
			if _, err := r.svc.Pages.Update(ctx, r.user.ID, pid, pages.Patch{Title: &title}); err != nil {
				t.Fatal(err)
			}
		case k == 7 && len(deletable) > 0:
			id := deletable[rng.IntN(len(deletable))]
			pid := blockPage[id]
			if _, err := r.svc.Pages.ApplyOps(ctx, r.user.ID, "", pid, []pages.BlockOp{{Op: "del", ID: id}}); err != nil {
				t.Fatal(err)
			}
			deleted[id] = true
		default:
			if online {
				r.sync()
			}
		}
	}
	// 全部上线，同步到稳定
	for _, r := range reps {
		r.offline(false)
	}
	for round := 0; round < 3; round++ {
		for _, r := range reps {
			r.sync()
		}
	}
	want := spaceSnapshot(t, srv.st, srv.team)
	for _, r := range reps {
		if st := r.sy.Status(); st.Pending != 0 || st.Conflicts != 0 {
			is, _ := r.sy.Issues(ctx)
			t.Fatalf("%s 状态不对：%+v %+v", r.name, st, is)
		}
		if d := diffSnap(want, spaceSnapshot(t, r.st, srv.team)); d != "" {
			if os.Getenv("SYNC_DEBUG") != "" {
				dumpDebug(t, srv, r)
			}
			t.Fatalf("%s 与服务器不一致：\n%s", r.name, d)
		}
	}
	// 新块里的词一个都不能少
	for w, id := range tokens {
		if got := blockText(t, srv.st, id); !strings.Contains(got, w) {
			t.Fatalf("新加的块 %s 丢了词 %s：%q", id, w, got)
		}
	}
	// 有 CRDT 时，追加到同一块里的词也一个都不能少（并发编辑字符级合并）
	if store.Codec() != nil {
		for w, id := range editTokens {
			if got := blockText(t, srv.st, id); !strings.Contains(got, w) {
				t.Fatalf("块 %s 丢了词 %s：%q", id, w, got)
			}
		}
	}
	_ = model.RoleEditor
}
