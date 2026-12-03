package client_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
	"github.com/coder/websocket"
)

// 删除与修改并发：修改胜（不丢内容）。
func TestDeleteVsModify(t *testing.T) {
	srv := newServer(t)
	ctx := context.Background()
	b := ids.New()
	p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: "并发", Blocks: []pages.BlockDoc{paragraphBlock(b, "原文")}})
	if err != nil {
		t.Fatal(err)
	}
	r1 := srv.newReplica(t, "r1", srv.alice, client.ModeFull)
	r2 := srv.newReplica(t, "r2", srv.bob, client.ModeFull)
	r1.sync()
	r2.sync()
	r1.offline(true)
	r2.offline(true)
	// r1 先删
	if _, err := r1.svc.Pages.ApplyOps(ctx, srv.alice.ID, "", p.ID, []pages.BlockOp{{Op: "del", ID: b}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	// r2 之后改
	if _, err := r2.svc.Pages.ApplyOps(ctx, srv.bob.ID, "", p.ID, []pages.BlockOp{{Op: "put", ID: b, Type: "paragraph", Data: paragraphBlock(b, "原文加了字").Data, BaseVersion: 1}}); err != nil {
		t.Fatal(err)
	}
	r1.offline(false)
	r2.offline(false)
	r1.sync() // 删除先到服务器
	r2.sync() // 修改晚到：复活
	r1.sync()
	for _, e := range []*engine{srv.engine, r1.engine, r2.engine} {
		if got := blockText(t, e.st, b); got != "原文加了字" {
			t.Fatalf("修改应胜出：%q", got)
		}
	}
	// 反过来：先改后删（删除更晚）→ 删除胜
	r1.offline(true)
	r2.offline(true)
	if _, err := r2.svc.Pages.ApplyOps(ctx, srv.bob.ID, "", p.ID, []pages.BlockOp{{Op: "put", ID: b, Type: "paragraph", Data: paragraphBlock(b, "又改").Data}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := r1.svc.Pages.ApplyOps(ctx, srv.alice.ID, "", p.ID, []pages.BlockOp{{Op: "del", ID: b}}); err != nil {
		t.Fatal(err)
	}
	r1.offline(false)
	r2.offline(false)
	r1.sync()
	r2.sync() // r2 的修改早于删除：服务器拒收（deleted），内容另存进「未能同步」
	r1.sync()
	for _, e := range []*engine{srv.engine, r1.engine, r2.engine} {
		var n int
		_ = e.st.QueryRow(ctx, "SELECT count(*) FROM blocks WHERE id = ?", b).Scan(&n)
		if n != 0 {
			t.Fatal("删除更晚时应删除")
		}
	}
	is, _ := r2.sy.Issues(ctx)
	if len(is) != 1 || (is[0].Code != "deleted" && is[0].Code != "deleted_remotely") || !strings.Contains(is[0].Change.Row["data"].(string), "又改") {
		t.Fatalf("被删掉的修改应保存在未能同步列表里：%+v", is)
	}
	// 另存为页面副本，推上去
	if err := r2.sy.Resolve(ctx, is[0].ID, client.ResolveSaveAsCopy); err != nil {
		t.Fatal(err)
	}
	r2.sync()
	var found int
	_ = srv.st.QueryRow(ctx, "SELECT count(*) FROM blocks WHERE data LIKE ?", "%又改%").Scan(&found)
	if found != 1 {
		t.Fatal("另存的副本应同步到服务器（鲍勃的个人空间）")
	}
}

// 权限收回：外箱里未推的改动先另存，再删除该空间的数据。
func TestRevokeSpace(t *testing.T) {
	srv := newServer(t)
	ctx := context.Background()
	b := ids.New()
	p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: "团队页", Blocks: []pages.BlockDoc{paragraphBlock(b, "团队内容")}})
	if err != nil {
		t.Fatal(err)
	}
	r := srv.newReplica(t, "bob", srv.bob, client.ModeFull)
	r.sync()
	r.offline(true)
	if _, err := r.svc.Pages.ApplyOps(ctx, srv.bob.ID, "", p.ID, []pages.BlockOp{{Op: "put", ID: b, Type: "paragraph", Data: paragraphBlock(b, "鲍勃离线改的").Data}}); err != nil {
		t.Fatal(err)
	}
	// 管理员把鲍勃移出空间
	if err := srv.svc.Accounts.RemoveMember(ctx, srv.alice.ID, srv.team, srv.bob.ID); err != nil {
		t.Fatal(err)
	}
	r.offline(false)
	r.sync()
	var n int
	_ = r.st.QueryRow(ctx, "SELECT count(*) FROM pages WHERE space_id = ?", srv.team).Scan(&n)
	if n != 0 {
		t.Fatalf("收回后副本里不应再有该空间的页面：%d", n)
	}
	_ = r.st.QueryRow(ctx, "SELECT count(*) FROM blocks WHERE id = ?", b).Scan(&n)
	if n != 0 {
		t.Fatal("收回后块应删除")
	}
	is, _ := r.sy.Issues(ctx)
	if len(is) != 1 || is[0].Code != "revoked" {
		t.Fatalf("未推的改动应进未能同步列表：%+v", is)
	}
	if got := blockText(t, srv.st, b); got != "团队内容" {
		t.Fatalf("服务器内容不应被改：%q", got)
	}
}

// 拒收：降为只读后离线改的内容被拒收，保存原始改动，本地恢复成服务器的版本；可以重试（恢复权限后成功）。
func TestRejectAndRetry(t *testing.T) {
	srv := newServer(t)
	ctx := context.Background()
	b := ids.New()
	p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: "只读测试", Blocks: []pages.BlockDoc{paragraphBlock(b, "原文")}})
	if err != nil {
		t.Fatal(err)
	}
	r := srv.newReplica(t, "bob", srv.bob, client.ModeFull)
	r.sync()
	r.offline(true)
	if _, err := r.svc.Pages.ApplyOps(ctx, srv.bob.ID, "", p.ID, []pages.BlockOp{{Op: "put", ID: b, Type: "paragraph", Data: paragraphBlock(b, "鲍勃的修改").Data}}); err != nil {
		t.Fatal(err)
	}
	if err := srv.svc.Accounts.SetMember(ctx, srv.alice.ID, srv.team, srv.bob.ID, model.RoleViewer); err != nil {
		t.Fatal(err)
	}
	r.offline(false)
	r.sync()
	if got := blockText(t, r.st, b); got != "原文" {
		t.Fatalf("被拒收后本地应恢复成服务器版本：%q", got)
	}
	is, _ := r.sy.Issues(ctx)
	if len(is) != 1 || is[0].Code != "forbidden" {
		t.Fatalf("应有一条拒收：%+v", is)
	}
	if st := r.sy.Status(); st.Conflicts != 1 || st.Pending != 0 {
		t.Fatalf("状态不对：%+v", st)
	}
	// 恢复权限后重试
	if err := srv.svc.Accounts.SetMember(ctx, srv.alice.ID, srv.team, srv.bob.ID, model.RoleEditor); err != nil {
		t.Fatal(err)
	}
	if err := r.sy.Resolve(ctx, is[0].ID, client.ResolveRetry); err != nil {
		t.Fatal(err)
	}
	r.sync()
	if got := blockText(t, srv.st, b); got != "鲍勃的修改" {
		t.Fatalf("重试后服务器应收到：%q", got)
	}
}

// 整体重新同步：服务器的同步日志丢了（工作库重建）→ 客户端 reset，删掉服务器上已经没有的行，外箱里的照推。
func TestResetReconcile(t *testing.T) {
	srv := newServer(t)
	ctx := context.Background()
	b1, b2 := ids.New(), ids.New()
	p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: "重置", Blocks: []pages.BlockDoc{paragraphBlock(b1, "一"), paragraphBlock(b2, "二")}})
	if err != nil {
		t.Fatal(err)
	}
	r := srv.newReplica(t, "r", srv.alice, client.ModeFull)
	r.sync()
	r.offline(true)
	b3 := ids.New()
	if _, err := r.svc.Pages.ApplyOps(ctx, srv.alice.ID, "", p.ID, []pages.BlockOp{{Op: "put", ID: b3, Type: "paragraph", Data: paragraphBlock(b3, "离线新加").Data}}); err != nil {
		t.Fatal(err)
	}
	// 模拟服务器工作库重建：同步日志与墓碑全没了，块 b2 被直接删掉（客户端收不到删除）
	_, _ = srv.st.ExecLocal(ctx, "DELETE FROM sync_log")
	_, _ = srv.st.ExecLocal(ctx, "DELETE FROM blocks WHERE id = ?", b2)
	_ = srv.st.SetMeta(ctx, "sync_epoch", "rebuilt")
	r.offline(false)
	r.sync()
	var n int
	_ = r.st.QueryRow(ctx, "SELECT count(*) FROM blocks WHERE id = ?", b2).Scan(&n)
	if n != 0 {
		t.Fatal("重新同步后服务器上已经没有的块应从副本删除")
	}
	if got := blockText(t, srv.st, b3); got != "离线新加" {
		t.Fatalf("外箱里的改动应照常推上去：%q", got)
	}
	if got := blockText(t, r.st, b1); got != "一" {
		t.Fatal("其余内容应保留")
	}
}

// 按需缓存：只同步结构，打开页面时拉正文；超过上限按最近使用淘汰，有外箱的页面不淘汰。
func TestOnDemandCache(t *testing.T) {
	srv := newServer(t)
	ctx := context.Background()
	var pids, bids []string
	for i := 0; i < 4; i++ {
		b := ids.New()
		p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: "页" + string(rune('A'+i)),
			Blocks: []pages.BlockDoc{paragraphBlock(b, strings.Repeat("内容", 200))}})
		if err != nil {
			t.Fatal(err)
		}
		pids = append(pids, p.ID)
		bids = append(bids, b)
	}
	r := srv.newReplica(t, "od", srv.alice, client.ModeOnDemand)
	r.sync()
	var n int
	_ = r.st.QueryRow(ctx, "SELECT count(*) FROM pages WHERE space_id = ?", srv.team).Scan(&n)
	if n != 4 {
		t.Fatalf("页面树应全量：%d", n)
	}
	_ = r.st.QueryRow(ctx, "SELECT count(*) FROM blocks").Scan(&n)
	if n != 0 {
		t.Fatalf("没打开的页面不应有正文：%d", n)
	}
	if r.sy.IsCached(pids[0]) {
		t.Fatal("还没缓存")
	}
	if err := r.sy.EnsurePages(ctx, pids[:3]); err != nil {
		t.Fatal(err)
	}
	if !r.sy.IsCached(pids[0]) || blockText(t, r.st, bids[0]) == "" {
		t.Fatal("打开后应有正文")
	}
	// 服务器上改缓存过的页面：增量拉取能收到
	if _, err := srv.svc.Pages.ApplyOps(ctx, srv.alice.ID, "", pids[1], []pages.BlockOp{{Op: "put", ID: bids[1], Type: "paragraph", Data: paragraphBlock(bids[1], "服务器改了").Data}}); err != nil {
		t.Fatal(err)
	}
	r.sync()
	if got := blockText(t, r.st, bids[1]); got != "服务器改了" {
		t.Fatalf("缓存过的页面应收到增量：%q", got)
	}
	// 离线时没缓存的页面
	r.offline(true)
	if err := r.sy.EnsurePages(ctx, []string{pids[3]}); err != client.ErrNotCached {
		t.Fatalf("离线未缓存应返回 ErrNotCached：%v", err)
	}
	// 本地改页面 0（进外箱），然后用很小的上限触发淘汰
	if _, err := r.svc.Pages.ApplyOps(ctx, srv.alice.ID, "", pids[0], []pages.BlockOp{{Op: "put", ID: bids[0], Type: "paragraph", Data: paragraphBlock(bids[0], "本地改了").Data}}); err != nil {
		t.Fatal(err)
	}
	r.sy.Close()
	r.cfg.CacheLimit = 1
	sy, err := client.Start(ctx, r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.sy = sy
	r.offline(false)
	_ = r.sy.SyncNow(ctx) // 推完外箱后再淘汰
	if got := blockText(t, srv.st, bids[0]); got != "本地改了" {
		t.Fatalf("外箱应推上去：%q", got)
	}
	_ = r.st.QueryRow(ctx, "SELECT count(*) FROM sync_cache").Scan(&n)
	if n != 0 {
		// 外箱推完了，全部可以淘汰
		t.Fatalf("超过上限应淘汰：剩 %d", n)
	}
	_ = r.st.QueryRow(ctx, "SELECT count(*) FROM blocks").Scan(&n)
	if n != 0 {
		t.Fatalf("淘汰后正文应清掉：%d", n)
	}
}

// 设备令牌撤销：客户端状态变为 auth_required，外箱保留；换新令牌后继续。
func TestDeviceTokenRevoked(t *testing.T) {
	srv := newServer(t)
	ctx := context.Background()
	p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: "令牌"})
	if err != nil {
		t.Fatal(err)
	}
	r := srv.newReplica(t, "r", srv.alice, client.ModeFull)
	r.sync()
	_, err = srv.st.ExecLocal(ctx, "UPDATE api_tokens SET revoked_at = ? WHERE kind = 'device'", model.Now())
	if err != nil {
		t.Fatal(err)
	}
	title := "离线改标题"
	if _, err := r.svc.Pages.Update(ctx, srv.alice.ID, p.ID, pages.Patch{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if err := r.sy.SyncNow(ctx); err == nil {
		t.Fatal("令牌撤销后应失败")
	}
	if st := r.sy.Status(); st.State != client.StateError || st.Error != "auth_required" || st.Pending == 0 {
		t.Fatalf("状态不对：%+v", st)
	}
	r.sy.SetToken(srv.token(srv.alice))
	r.sync()
	var got string
	_ = srv.st.QueryRow(ctx, "SELECT title FROM pages WHERE id = ?", p.ID).Scan(&got)
	if got != title {
		t.Fatalf("换令牌后外箱应推上去：%q", got)
	}
}

// 附件：副本里上传的附件内容随行推上去（缺失查询 + 上传），另一副本下载。
func TestBlobs(t *testing.T) {
	srv := newServer(t)
	ctx := context.Background()
	p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: "附件"})
	if err != nil {
		t.Fatal(err)
	}
	r1 := srv.newReplica(t, "r1", srv.alice, client.ModeFull)
	r2 := srv.newReplica(t, "r2", srv.bob, client.ModeFull)
	r1.sync()
	content := bytes.Repeat([]byte("附件内容 "), 300000) // 约 3.9 MB
	f, err := r1.svc.Files.Save(ctx, srv.alice.ID, srv.team, p.ID, "大文件.txt", bytes.NewReader(content), 0)
	if err != nil {
		t.Fatal(err)
	}
	r1.sync()
	if !srv.svc.Inst.Dir.HasBlob(f.SHA256) {
		t.Fatal("服务器应收到附件内容")
	}
	r2.sync()
	if !r2.svc.Inst.Dir.HasBlob(f.SHA256) {
		t.Fatal("完整副本应下载附件")
	}
	sum := sha256.Sum256(content)
	if hex.EncodeToString(sum[:]) != f.SHA256 {
		t.Fatal("哈希不对")
	}
}

// 分段续传：HEAD 查已收到的字节数，从断点接着传。
func TestBlobResume(t *testing.T) {
	srv := newServer(t)
	tok := srv.token(srv.alice)
	content := bytes.Repeat([]byte("0123456789"), 100000)
	sum := sha256.Sum256(content)
	sha := hex.EncodeToString(sum[:])
	put := func(start, end int) int {
		req, _ := http.NewRequest("PUT", srv.http.URL+"/api/sync/blobs/"+sha, bytes.NewReader(content[start:end]))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Range", "bytes "+itoa(start)+"-"+itoa(end-1)+"/"+itoa(len(content)))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := put(0, 400000); c != 200 {
		t.Fatalf("第一段：%d", c)
	}
	req, _ := http.NewRequest("HEAD", srv.http.URL+"/api/sync/blobs/"+sha, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 404 || resp.Header.Get("X-Upload-Offset") != "400000" {
		t.Fatalf("续传位置不对：%d %s", resp.StatusCode, resp.Header.Get("X-Upload-Offset"))
	}
	if c := put(500000, 600000); c != 409 {
		t.Fatalf("跳段应拒绝：%d", c)
	}
	if c := put(400000, len(content)); c != 200 {
		t.Fatalf("续传：%d", c)
	}
	if !srv.svc.Inst.Dir.HasBlob(sha) {
		t.Fatal("收齐后应入库")
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// 在线状态：经实时连接转发给同页面的其他连接，离开时通知。
func TestPresence(t *testing.T) {
	srv := newServer(t)
	ctx := context.Background()
	p, err := srv.svc.Pages.Create(ctx, srv.alice.ID, pages.CreateInput{SpaceID: srv.team, Title: "协作"})
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan client.Event, 16)
	r1 := srv.newReplica(t, "r1", srv.alice, client.ModeFull)
	r1.sync()
	// 鲍勃用原始的 WebSocket 连接（模拟网页版）
	wsURL := "ws" + strings.TrimPrefix(srv.http.URL, "http") + "/api/ws"
	h := http.Header{}
	h.Set("Authorization", "Bearer "+srv.token(srv.bob))
	c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	send := func(v any) {
		b, _ := json.Marshal(v)
		if err := c.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	send(map[string]any{"type": "sub", "channel": "page:" + p.ID})
	r1.sy.Close()
	r1.cfg.OnEvent = func(e client.Event) {
		if strings.HasPrefix(e.Kind, "presence") {
			events <- e
		}
	}
	sy, err := client.Start(ctx, r1.cfg)
	if err != nil {
		t.Fatal(err)
	}
	r1.sy = sy
	r1.sync()
	deadline := time.Now().Add(5 * time.Second)
	for !r1.sy.Online() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	r1.sy.Watch(p.ID)
	time.Sleep(300 * time.Millisecond) // 等实时连接建好
	send(map[string]any{"type": "presence", "data": map[string]any{"page": p.ID, "state": map[string]any{"block": "x", "anchor": 1, "head": 3}}})
	got := false
	for !got && time.Now().Before(deadline) {
		select {
		case e := <-events:
			if e.Kind == "presence" {
				got = strings.Contains(mustJSON(e.Data), `"anchor":1`)
			}
		case <-time.After(100 * time.Millisecond):
			if !got {
				send(map[string]any{"type": "presence", "data": map[string]any{"page": p.ID, "state": map[string]any{"block": "x", "anchor": 1, "head": 3}}})
			}
		}
	}
	if !got {
		t.Fatal("没收到鲍勃的在线状态")
	}
	// 爱丽丝发光标，鲍勃收到
	r1.sy.SendPresence(p.ID, map[string]any{"block": "y", "anchor": 5, "head": 5})
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		_, data, err := c.Read(rctx)
		if err != nil {
			t.Fatalf("鲍勃没收到爱丽丝的在线状态：%v", err)
		}
		if strings.Contains(string(data), `"type":"presence"`) && strings.Contains(string(data), `"anchor":5`) {
			break
		}
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
