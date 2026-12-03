package sync_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/accounts"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/catalog"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	_ "github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync" // 注入块 CRDT
)

func para(id, text string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"type": "paragraph", "attrs": map[string]any{"id": id},
		"content": []any{map[string]any{"type": "text", "text": text}}})
	return b
}

func text(data json.RawMessage) string {
	var n struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	_ = json.Unmarshal(data, &n)
	var b strings.Builder
	for _, c := range n.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func setupPages(t *testing.T) (*pages.Service, *store.Store, string, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, store.Options{Engine: store.SQLite, WorkPath: filepath.Join(t.TempDir(), "w.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.SetSyncRole(store.SyncServer); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	u, err := accounts.New(st, cat).CreateUser(ctx, "", accounts.NewUser{Username: "alice", Password: "password-123", Role: model.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	sp := cat.VisibleSpaces(u.ID)[0]
	return pages.New(st, cat), st, u.ID, sp.ID
}

// §9.7：带 base_seq 的提交按基准做差异合并进当前状态，不覆盖别人已经合并进来的字。
func TestOpsBaseSeqMerge(t *testing.T) {
	ps, _, uid, space := setupPages(t)
	ctx := context.Background()
	bid := ids.New()
	p, err := ps.Create(ctx, uid, pages.CreateInput{SpaceID: space, Title: "合并", Blocks: []pages.BlockDoc{{ID: bid, Type: "paragraph", Data: para(bid, "hello")}}})
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := ps.Doc(ctx, p.ID)
	s1 := doc.Blocks[0].Seq
	if s1 <= 0 {
		t.Fatalf("新块应有序号：%d", s1)
	}
	if got := text(doc.Blocks[0].Data); got != "hello" {
		t.Fatalf("物化结果不对：%q", got)
	}
	// A 在末尾加字
	ra, err := ps.ApplyOps(ctx, uid, "", p.ID, []pages.BlockOp{{Op: "put", ID: bid, Type: "paragraph", Data: para(bid, "hello world"), BaseSeq: &s1}})
	if err != nil {
		t.Fatal(err)
	}
	if ra.Results[0].Seq <= s1 {
		t.Fatalf("合并后序号应增加：%+v", ra.Results[0])
	}
	// B 基于旧版本在开头加字
	rb, err := ps.ApplyOps(ctx, uid, "", p.ID, []pages.BlockOp{{Op: "put", ID: bid, Type: "paragraph", Data: para(bid, "hey hello"), BaseSeq: &s1}})
	if err != nil {
		t.Fatal(err)
	}
	if got := text(rb.Results[0].Data); got != "hey hello world" {
		t.Fatalf("应合并两边的字：%q", got)
	}
	if rb.Results[0].Conflict {
		t.Fatal("字符级合并不算冲突")
	}
	// 三方合并（base_data）
	cur, _ := ps.Doc(ctx, p.ID)
	base := cur.Blocks[0].Data
	if _, err := ps.ApplyOps(ctx, uid, "", p.ID, []pages.BlockOp{{Op: "put", ID: bid, Type: "paragraph", Data: para(bid, "hey hello world!")}}); err != nil {
		t.Fatal(err)
	}
	rc, err := ps.ApplyOps(ctx, uid, "", p.ID, []pages.BlockOp{{Op: "put", ID: bid, Type: "paragraph", Data: para(bid, "oh hey hello world"), BaseData: base}})
	if err != nil {
		t.Fatal(err)
	}
	if got := text(rc.Results[0].Data); got != "oh hey hello world!" {
		t.Fatalf("三方合并不对：%q", got)
	}
	// 块 id 保留在物化结果里
	var n map[string]any
	_ = json.Unmarshal(rc.Results[0].Data, &n)
	if a, _ := n["attrs"].(map[string]any); a["id"] != bid {
		t.Fatalf("物化结果丢了块 id：%v", n)
	}
	// 没带基准的旧客户端：以当前为基准
	rd, err := ps.ApplyOps(ctx, uid, "", p.ID, []pages.BlockOp{{Op: "put", ID: bid, Type: "paragraph", Data: para(bid, "全新内容")}})
	if err != nil {
		t.Fatal(err)
	}
	if rd.Results[0].Data != nil {
		if got := text(rd.Results[0].Data); got != "全新内容" {
			t.Fatalf("没带基准应以当前内容为基准：%q", got)
		}
	}
}

// 智能体等整块写入（ReplaceBlocksTx）也走 CRDT：旧数据（没有 crdt 列）第一次编辑时从 data 生成初始文档。
func TestLegacyBlockGetsCRDT(t *testing.T) {
	ps, st, uid, space := setupPages(t)
	ctx := context.Background()
	bid := ids.New()
	p, err := ps.Create(ctx, uid, pages.CreateInput{SpaceID: space, Title: "旧数据", Blocks: []pages.BlockDoc{{ID: bid, Type: "paragraph", Data: para(bid, "旧内容")}}})
	if err != nil {
		t.Fatal(err)
	}
	// 模拟旧数据：清掉 crdt 与序号
	if _, err := st.ExecLocal(ctx, "UPDATE blocks SET crdt = '', seq = 0 WHERE id = ?", bid); err != nil {
		t.Fatal(err)
	}
	zero := int64(0)
	r, err := ps.ApplyOps(ctx, uid, "", p.ID, []pages.BlockOp{{Op: "put", ID: bid, Type: "paragraph", Data: para(bid, "旧内容，新加"), BaseSeq: &zero}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Results[0].Seq < 2 {
		t.Fatalf("旧数据生成的初始内容是 1 号，第一次编辑应是 2 号以后：%d", r.Results[0].Seq)
	}
	// 用户基于旧版（seq 0）又提交了一次：不重复插入旧内容
	r2, err := ps.ApplyOps(ctx, uid, "", p.ID, []pages.BlockOp{{Op: "put", ID: bid, Type: "paragraph", Data: para(bid, "前缀旧内容"), BaseSeq: &zero}})
	if err != nil {
		t.Fatal(err)
	}
	if got := text(r2.Results[0].Data); got != "前缀旧内容，新加" {
		t.Fatalf("合并不对：%q", got)
	}
	var crdt string
	_ = st.QueryRow(ctx, "SELECT crdt FROM blocks WHERE id = ?", bid).Scan(&crdt)
	if crdt == "" {
		t.Fatal("编辑后应有 CRDT")
	}
}
