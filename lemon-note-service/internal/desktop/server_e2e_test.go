package desktop_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/accounts"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/app"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/config"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop/rpctest"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/persist"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

type testServer struct {
	down *atomic.Bool // 为真时连接一律掐断（模拟断网）
	// pullDelay 每次 /api/sync/pull 先等这么久（纳秒；模拟慢服务器、慢运行器）
	pullDelay *atomic.Int64
	url       string
	svc       *app.Services
	user      *model.User
	space     string
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	discard := slog.New(slog.DiscardHandler)
	boot, err := config.Load(filepath.Join(dir, "lemon-note.toml"), config.UserMode)
	if err != nil {
		t.Fatal(err)
	}
	boot.DataDir, boot.CacheDir = filepath.Join(dir, "data"), filepath.Join(dir, "cache")
	pc := persist.Config{DataDir: boot.DataDir, CacheDir: boot.CacheDir, HostID: "srv", Version: "test", Logger: discard}
	if err := persist.Initialize(ctx, pc, store.SQLite); err != nil {
		t.Fatal(err)
	}
	inst, err := persist.Open(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(boot, config.UserMode, discard)
	svc, err := a.BuildServices(ctx, inst)
	if err != nil {
		t.Fatal(err)
	}
	u, err := svc.Accounts.CreateUser(ctx, "", accounts.NewUser{Username: "alice", DisplayName: "爱丽丝", Password: "Alice-Pass-2026!x", Role: model.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	sp, err := svc.Accounts.CreateSharedSpace(ctx, u.ID, "团队", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Pages.Create(ctx, u.ID, pages.CreateInput{SpaceID: sp.ID, Title: "服务器上的页面"}); err != nil {
		t.Fatal(err)
	}
	down := &atomic.Bool{}
	pullDelay := &atomic.Int64{}
	h := svc.Web.Handler()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			panic(http.ErrAbortHandler)
		}
		if d := pullDelay.Load(); d > 0 && r.URL.Path == "/api/sync/pull" {
			// 等待期间断网：这个请求也掐断
			for end := time.Now().Add(time.Duration(d)); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				if down.Load() {
					panic(http.ErrAbortHandler)
				}
			}
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		down.Store(false)
		hs.CloseClientConnections()
		hs.Close()
		_ = svc.Close(context.Background())
	})
	return &testServer{down: down, pullDelay: pullDelay, url: hs.URL, svc: svc, user: u, space: sp.ID}
}

func waitReady(t *testing.T, c *rpctest.Client, ws string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := c.WaitEvent(ctx, "ws.state", 0, func(p json.RawMessage) bool {
		var x struct{ WS, State string }
		_ = json.Unmarshal(p, &x)
		return x.WS == ws && x.State == "ready"
	}); err != nil {
		t.Fatal(err)
	}
}

func TestServerWorkspaceLoginAndSync(t *testing.T) {
	srv := newTestServer(t)
	for _, mode := range []string{"ondemand", "full"} {
		t.Run(mode, func(t *testing.T) {
			c, dir := startCore(t)
			folder := filepath.Join(dir, "公司笔记")
			var add struct {
				WS struct {
					ID string `json:"id"`
				} `json:"ws"`
				NeedsLogin bool `json:"needs_login"`
			}
			call(t, c, "ws.add_server", map[string]any{"url": srv.url, "cache_mode": mode, "folder": folder}, &add)
			if !add.NeedsLogin || add.WS.ID == "" {
				t.Fatalf("ws.add_server 返回不对：%+v", add)
			}
			ws := add.WS.ID
			var login struct {
				Stage string `json:"stage"`
			}
			call(t, c, "server.login", map[string]any{"ws": ws, "username": "alice", "password": "Alice-Pass-2026!x"}, &login)
			if login.Stage != "done" {
				t.Fatalf("登录阶段：%s", login.Stage)
			}
			waitReady(t, c, ws)
			// 设备令牌在服务器上可见
			var n int
			_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*) FROM api_tokens WHERE kind = 'device' AND revoked_at IS NULL").Scan(&n)
			if n == 0 {
				t.Fatal("服务器上应有设备令牌")
			}
			call(t, c, "sync.now", map[string]any{"ws": ws}, nil)
			// 经副本引擎读页面树
			var tree json.RawMessage
			call(t, c, "api", map[string]any{"ws": ws, "path": "/api/spaces/" + srv.space + "/tree"}, &tree)
			if !strings.Contains(string(tree), "服务器上的页面") {
				t.Fatalf("副本里应有服务器上的页面：%s", tree)
			}
			// 本机新建页面 → 外箱 → 推到服务器
			title := "客户端新建-" + mode
			call(t, c, "api", map[string]any{"ws": ws, "method": "POST", "path": "/api/pages", "body": map[string]any{"space_id": srv.space, "title": title}}, nil)
			call(t, c, "sync.now", map[string]any{"ws": ws}, nil)
			var got int
			_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*) FROM pages WHERE title = ?", title).Scan(&got)
			if got != 1 {
				t.Fatalf("服务器上应有客户端新建的页面")
			}
			var st struct {
				State   string `json:"state"`
				Pending int    `json:"pending"`
			}
			call(t, c, "sync.status", map[string]any{"ws": ws}, &st)
			if st.Pending != 0 {
				t.Fatalf("推完后外箱应为空：%+v", st)
			}
			if mode == "full" {
				// 完整副本投影成文件夹：每个空间一个顶层文件夹
				deadline := time.Now().Add(10 * time.Second)
				want := filepath.Join(folder, "团队", "服务器上的页面.md")
				for {
					if _, err := os.Stat(want); err == nil {
						break
					}
					if time.Now().After(deadline) {
						ents, _ := os.ReadDir(folder)
						t.Fatalf("完整副本应投影出 %s（文件夹里：%v）", want, ents)
					}
					time.Sleep(100 * time.Millisecond)
				}
			}
			call(t, c, "server.logout", map[string]any{"ws": ws}, nil)
			_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*) FROM api_tokens WHERE kind = 'device' AND revoked_at IS NULL").Scan(&n)
			if n != 0 && mode == "full" {
				t.Fatalf("退出登录后设备令牌应被撤销，还剩 %d", n)
			}
		})
	}
}

func TestHostAndUnhostVault(t *testing.T) {
	for _, kind := range []string{"new_space", "space", "page"} {
		t.Run(kind, func(t *testing.T) { testHostUnhost(t, kind) })
	}
}

func testHostUnhost(t *testing.T, kind string) {
	srv := newTestServer(t)
	var serverPage string
	_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT id FROM pages WHERE title = '服务器上的页面'").Scan(&serverPage)
	c, dir := startCore(t)
	// 本地仓库：一个页面带一个子页面
	vaultDir := filepath.Join(dir, "我的库")
	var ov struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.open_vault", map[string]any{"path": vaultDir, "create": true}, &ov)
	vws := ov.WS.ID
	var spaces struct {
		Body struct {
			Spaces []struct {
				Space struct {
					ID string `json:"id"`
				} `json:"space"`
			} `json:"spaces"`
		} `json:"body"`
	}
	call(t, c, "api", map[string]any{"ws": vws, "path": "/api/spaces"}, &spaces)
	localSpace := spaces.Body.Spaces[0].Space.ID
	var top struct {
		Body struct {
			Page struct {
				ID string `json:"id"`
			} `json:"page"`
		} `json:"body"`
	}
	call(t, c, "api", map[string]any{"ws": vws, "method": "POST", "path": "/api/pages", "body": map[string]any{"space_id": localSpace, "title": "本地写的"}}, &top)
	call(t, c, "api", map[string]any{"ws": vws, "method": "POST", "path": "/api/pages", "body": map[string]any{"parent_id": top.Body.Page.ID, "title": "子页"}}, nil)
	page := filepath.Join(vaultDir, "本地写的.md")
	child := filepath.Join(vaultDir, "本地写的", "子页.md")
	waitFile(t, page)
	waitFile(t, child)
	// 服务器工作区并登录
	var add struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.add_server", map[string]any{"url": srv.url, "cache_mode": "ondemand"}, &add)
	call(t, c, "server.login", map[string]any{"ws": add.WS.ID, "username": "alice", "password": "Alice-Pass-2026!x"}, nil)
	target := map[string]any{"kind": kind}
	switch kind {
	case "new_space":
		target["name"] = "托管库"
	case "space":
		target["space_id"] = srv.space
	case "page":
		target["page_id"] = serverPage
	}
	var hr struct {
		Task    string `json:"task"`
		SpaceID string `json:"space_id"`
	}
	call(t, c, "ws.host", map[string]any{"ws": vws, "server_ws": add.WS.ID, "target": target}, &hr)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ev, err := c.WaitEvent(ctx, "ws.task", 0, func(p json.RawMessage) bool {
		var x struct{ Task, Status string }
		_ = json.Unmarshal(p, &x)
		return x.Task == hr.Task && (x.Status == "done" || x.Status == "failed")
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ev.P), `"done"`) {
		t.Fatalf("托管失败：%s", ev.P)
	}
	if kind == "space" && hr.SpaceID != srv.space {
		t.Fatalf("目标空间不对：%s", hr.SpaceID)
	}
	var parent *string
	var n int
	_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*) FROM pages WHERE title = '本地写的' AND space_id = ?", hr.SpaceID).Scan(&n)
	if n != 1 {
		t.Fatalf("托管后服务器目标空间里应有仓库的页面")
	}
	_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT parent_id FROM pages WHERE title = '本地写的'").Scan(&parent)
	switch kind {
	case "page":
		if parent == nil || *parent != serverPage {
			t.Fatalf("托管到页面下：仓库的顶层页面应挂在目标页面下，实际 %v", parent)
		}
	default:
		if parent != nil {
			t.Fatalf("托管到空间：仓库的顶层页面应在空间根，实际 %v", *parent)
		}
	}
	_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*) FROM pages WHERE title = '子页' AND parent_id = ?", top.Body.Page.ID).Scan(&n)
	if n != 1 {
		t.Fatal("子页面应一起上传并保持父子关系")
	}
	for _, f := range []string{page, child} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("托管后仓库文件应保留原位：%v", err)
		}
	}
	// 目标页面本身与空间里别的页面不写进仓库
	if _, err := os.Stat(filepath.Join(vaultDir, "服务器上的页面.md")); err == nil && kind == "page" {
		t.Fatal("目标页面本身不应写进仓库")
	}
	// 托管后在仓库里改：推到服务器
	call(t, c, "api", map[string]any{"ws": vws, "method": "POST", "path": "/api/pages", "body": map[string]any{"parent_id": top.Body.Page.ID, "title": "托管后新建"}}, nil)
	call(t, c, "sync.now", map[string]any{"ws": vws}, nil)
	_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*) FROM pages WHERE title = '托管后新建'").Scan(&n)
	if n != 1 {
		t.Fatal("托管后在仓库里新建的页面应推到服务器")
	}
	waitFile(t, filepath.Join(vaultDir, "本地写的", "托管后新建.md"))
	var st struct {
		State string `json:"state"`
	}
	call(t, c, "sync.status", map[string]any{"ws": vws}, &st)
	if st.State == "local" {
		t.Fatal("托管后仓库应显示同步状态")
	}
	// 取消托管：变回纯本地，文件不动
	call(t, c, "ws.unhost", map[string]any{"ws": vws}, nil)
	call(t, c, "sync.status", map[string]any{"ws": vws}, &st)
	if st.State != "local" {
		t.Fatalf("取消托管后应是纯本地：%s", st.State)
	}
	for _, f := range []string{page, child, filepath.Join(vaultDir, "本地写的", "托管后新建.md")} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("取消托管后仓库文件应保留：%v", err)
		}
	}
	var tree json.RawMessage
	call(t, c, "api", map[string]any{"ws": vws, "path": "/api/spaces/" + localSpace + "/tree"}, &tree)
	if !strings.Contains(string(tree), "本地写的") {
		t.Fatalf("取消托管后页面应回到仓库自己的空间：%s", tree)
	}
}

func waitFile(t *testing.T, p string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(p); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("文件没有写出：%s", p)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// §5.2：离线且有外箱的云端工作区照样空闲关闭；联网后核心在后台短暂打开、推送完再关。
func TestOfflineOutboxBackgroundFlush(t *testing.T) {
	srv := newTestServer(t)
	dir := t.TempDir()
	c, _ := rpctest.StartCore(t, desktop.Options{DataDir: filepath.Join(dir, "data"), Methods: desktop.EngineMethods(),
		IdleClose: 300 * time.Millisecond, OutboxInterval: 200 * time.Millisecond})
	call(t, c, "core.hello", map[string]any{"ui": "macos", "lang": "zh-CN"}, nil)
	var add struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.add_server", map[string]any{"url": srv.url, "cache_mode": "ondemand"}, &add)
	ws := add.WS.ID
	call(t, c, "server.login", map[string]any{"ws": ws, "username": "alice", "password": "Alice-Pass-2026!x"}, nil)
	waitReady(t, c, ws)
	call(t, c, "sync.now", map[string]any{"ws": ws}, nil)
	// 切到另一个工作区，再断网，在云端工作区里新建页面（进外箱）
	var ov struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.open_vault", map[string]any{"path": filepath.Join(dir, "库"), "create": true}, &ov)
	srv.down.Store(true)
	call(t, c, "api", map[string]any{"ws": ws, "method": "POST", "path": "/api/pages", "body": map[string]any{"space_id": srv.space, "title": "离线新建"}}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	seq := c.LastSeq()
	// 离线：引擎照样空闲关闭，外箱条数记进工作区
	if _, err := c.WaitEvent(ctx, "ws.state", seq, func(p json.RawMessage) bool {
		var x struct{ WS, State string }
		_ = json.Unmarshal(p, &x)
		return x.WS == ws && x.State == "closed"
	}); err != nil {
		t.Fatal("离线有外箱的工作区应空闲关闭：", err)
	}
	var list struct {
		Workspaces []struct {
			ID     string `json:"id"`
			Outbox int    `json:"outbox"`
		} `json:"workspaces"`
	}
	call(t, c, "ws.list", nil, &list)
	found := false
	for _, w := range list.Workspaces {
		if w.ID == ws && w.Outbox > 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("关闭时应记下外箱条数：%+v", list)
	}
	// 联网：后台打开推送，推完再关
	seq = c.LastSeq()
	srv.down.Store(false)
	deadline := time.Now().Add(30 * time.Second)
	for {
		var n int
		_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*) FROM pages WHERE title = '离线新建'").Scan(&n)
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("联网后外箱应在后台推到服务器")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if _, err := c.WaitEvent(ctx, "ws.state", seq, func(p json.RawMessage) bool {
		var x struct{ WS, State string }
		_ = json.Unmarshal(p, &x)
		return x.WS == ws && x.State == "closed"
	}); err != nil {
		t.Fatal("推完后应再关掉引擎：", err)
	}
}

// 移动端的机密主钥由宿主交来（configJSON 的 secrets_key，§19.5）：不生成 master.key；同一把主钥重启后令牌照用，
// 换了主钥（换机、重装）令牌解不开，工作区回到要登录。ws.list 的 Workspace 带 server 状态。
func TestMobileSecretsKey(t *testing.T) {
	srv := newTestServer(t)
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	key := bytes.Repeat([]byte{7}, 32)
	c, wait := rpctest.StartCore(t, desktop.Options{DataDir: data, Methods: desktop.EngineMethods(), Mobile: true, SecretsKey: key})
	call(t, c, "core.hello", map[string]any{"ui": "ios", "lang": "zh-CN"}, nil)
	var add struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.add_server", map[string]any{"url": srv.url, "cache_mode": "full"}, &add)
	type wsList struct {
		Workspaces []struct {
			ID     string `json:"id"`
			Server *struct {
				State    string         `json:"state"`
				Stage    string         `json:"stage"`
				User     map[string]any `json:"user"`
				Username string         `json:"username"`
			} `json:"server"`
		} `json:"workspaces"`
	}
	serverOf := func(c *rpctest.Client) (string, string) {
		var l wsList
		call(t, c, "ws.list", nil, &l)
		for _, w := range l.Workspaces {
			if w.ID == add.WS.ID && w.Server != nil {
				return w.Server.State, fmt.Sprint(w.Server.User["username"])
			}
		}
		t.Fatal("ws.list 的服务器工作区缺 server 字段")
		return "", ""
	}
	if st, _ := serverOf(c); st != "auth_required" {
		t.Fatalf("没登录时 server.state 应为 auth_required：%s", st)
	}
	call(t, c, "server.login", map[string]any{"ws": add.WS.ID, "username": "alice", "password": "Alice-Pass-2026!x", "device_name": "测试的 iPhone"}, nil)
	if st, u := serverOf(c); st != "connected" || u != "alice" {
		t.Fatalf("登录后应为 connected 且带用户：%s %s", st, u)
	}
	if _, err := os.Stat(filepath.Join(data, "secrets", "master.key")); err == nil {
		t.Fatal("有 secrets_key 时不应生成 master.key")
	}
	b, err := os.ReadFile(filepath.Join(data, "secrets", "secrets.json"))
	if err != nil || !strings.Contains(string(b), add.WS.ID) {
		t.Fatalf("令牌应加密写进 secrets/secrets.json：%v", err)
	}
	var n int
	_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*) FROM api_tokens WHERE kind = 'device' AND name LIKE '%测试的 iPhone%'").Scan(&n)
	if n != 1 {
		t.Fatal("设备令牌名称应带界面给的设备名")
	}
	waitReady(t, c, add.WS.ID)
	_ = wait()
	// 同一把主钥重启：不用重新登录
	c2, wait2 := rpctest.StartCore(t, desktop.Options{DataDir: data, Methods: desktop.EngineMethods(), Mobile: true, SecretsKey: key})
	call(t, c2, "core.hello", map[string]any{"ui": "ios", "lang": "zh-CN"}, nil)
	var me map[string]any
	call(t, c2, "server.me", map[string]any{"ws": add.WS.ID}, &me)
	if !strings.Contains(fmt.Sprint(me), "alice") {
		t.Fatalf("同一把主钥重启后令牌应能直接用：%v", me)
	}
	_ = wait2()
	// 换了主钥：令牌解不开，要重新登录
	c3, _ := rpctest.StartCore(t, desktop.Options{DataDir: data, Methods: desktop.EngineMethods(), Mobile: true, SecretsKey: bytes.Repeat([]byte{9}, 32)})
	call(t, c3, "core.hello", map[string]any{"ui": "android", "lang": "zh-CN"}, nil)
	if st, _ := serverOf(c3); st != "auth_required" {
		t.Fatalf("换了主钥应回到 auth_required：%s", st)
	}
}

// §8.4 去重：本地仓库托管到某个账号后，这个账号的云端工作区借用仓库的引擎，自己的副本（外箱推完后）删掉；
// 经云端工作区写其他空间的页面照常推到服务器，其他空间的附件放本机缓存、不进仓库文件夹。
func TestHostedVaultCoversAccount(t *testing.T) {
	srv := newTestServer(t)
	// 慢服务器：每次拉取都要等一会儿（CI 慢运行器上托管完成时仓库引擎还没把别的空间拉下来）
	srv.pullDelay.Store(int64(400 * time.Millisecond))
	c, dir := startCore(t)
	data := filepath.Join(dir, "data")
	var add struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.add_server", map[string]any{"url": srv.url, "cache_mode": "ondemand"}, &add)
	sws := add.WS.ID
	call(t, c, "server.login", map[string]any{"ws": sws, "username": "alice", "password": "Alice-Pass-2026!x"}, nil)
	waitReady(t, c, sws)
	replica := filepath.Join(data, "replicas", sws)
	if _, err := os.Stat(replica); err != nil {
		t.Fatal("登录后云端工作区应有自己的副本")
	}
	vaultDir := filepath.Join(dir, "我的库")
	var ov struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.open_vault", map[string]any{"path": vaultDir, "create": true}, &ov)
	var hr struct {
		Task string `json:"task"`
	}
	call(t, c, "ws.host", map[string]any{"ws": ov.WS.ID, "server_ws": sws, "target": map[string]any{"kind": "new_space", "name": "托管库"}}, &hr)
	type item struct {
		ID         string `json:"id"`
		State      string `json:"state"`
		HostServer string `json:"host_server"`
	}
	var list struct {
		Workspaces []item `json:"workspaces"`
	}
	find := func(id string) item {
		call(t, c, "ws.list", nil, &list)
		for _, w := range list.Workspaces {
			if w.ID == id {
				return w
			}
		}
		return item{}
	}
	// 托管刚完成、仓库引擎还没完整拉一轮时，经账号工作区在别的空间建页也不能被拒（这时还用它自己的副本）
	hctx, hcancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer hcancel()
	if _, err := c.WaitEvent(hctx, "ws.task", 0, func(p json.RawMessage) bool {
		var x struct{ Task, Status string }
		_ = json.Unmarshal(p, &x)
		return x.Task == hr.Task && x.Status == "done"
	}); err != nil {
		t.Fatal(err)
	}
	call(t, c, "api", map[string]any{"ws": sws, "method": "POST", "path": "/api/pages", "body": map[string]any{"space_id": srv.space, "title": "切换期间建的页"}}, nil)
	// 等明确的状态：仓库引擎完整同步一轮后，仓库条目才记下绑定（之后账号工作区借用仓库引擎）
	deadline := time.Now().Add(30 * time.Second)
	for find(ov.WS.ID).HostServer != sws {
		if time.Now().After(deadline) {
			t.Fatal("托管完成后仓库条目应记下绑定的服务器工作区")
		}
		time.Sleep(100 * time.Millisecond)
	}
	// 经云端工作区在原来的空间里新建页面：交给仓库引擎，推到服务器
	var pg struct {
		Body struct {
			Page struct {
				ID string `json:"id"`
			} `json:"page"`
		} `json:"body"`
	}
	call(t, c, "api", map[string]any{"ws": sws, "method": "POST", "path": "/api/pages", "body": map[string]any{"space_id": srv.space, "title": "别的空间的页"}}, &pg)
	if _, err := os.Stat(replica); err == nil {
		t.Fatal("被代管后云端工作区自己的副本应删掉")
	}
	if w := find(sws); w.State != "ready" {
		t.Fatalf("被代管的云端工作区应显示仓库引擎的状态：%+v", w)
	}
	local := filepath.Join(dir, "附件.txt")
	if err := os.WriteFile(local, []byte("其他空间的附件内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	call(t, c, "api.upload", map[string]any{"ws": sws, "local_path": local, "page_id": pg.Body.Page.ID}, nil)
	call(t, c, "sync.now", map[string]any{"ws": sws}, nil)
	deadline = time.Now().Add(30 * time.Second)
	for {
		var n int
		_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*) FROM pages WHERE title = '别的空间的页'").Scan(&n)
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("经云端工作区写的页面应推到服务器")
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = filepath.WalkDir(vaultDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (d.Name() == "附件.txt" || d.Name() == "别的空间的页.md") {
			t.Errorf("其他空间的内容不应写进仓库文件夹：%s", p)
		}
		return nil
	})
	blobs, _ := filepath.Glob(filepath.Join(data, "cache", "engines", "*", "outside-blobs", "*"))
	if len(blobs) == 0 {
		t.Fatal("其他空间的附件应放在本机缓存")
	}
}

// §4.3：刚登录、副本首轮完整同步还没完成时，路由到副本引擎的请求先等首轮完成（慢服务器上登录后立刻建页也要成功）；
// 离线且从未完成过首轮时回 not_cached。
func TestReplicaFirstSyncGate(t *testing.T) {
	srv := newTestServer(t)
	srv.pullDelay.Store(int64(400 * time.Millisecond))
	c, _ := startCore(t)
	var add struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.add_server", map[string]any{"url": srv.url, "cache_mode": "ondemand"}, &add)
	call(t, c, "server.login", map[string]any{"ws": add.WS.ID, "username": "alice", "password": "Alice-Pass-2026!x"}, nil)
	call(t, c, "api", map[string]any{"ws": add.WS.ID, "method": "POST", "path": "/api/pages", "body": map[string]any{"space_id": srv.space, "title": "登录后立刻建的页"}}, nil)

	// 另一个工作区：登录后首轮拉取还在路上时断网
	srv2 := newTestServer(t)
	srv2.pullDelay.Store(int64(5 * time.Second))
	var add2 struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.add_server", map[string]any{"url": srv2.url, "cache_mode": "ondemand"}, &add2)
	call(t, c, "server.login", map[string]any{"ws": add2.WS.ID, "username": "alice", "password": "Alice-Pass-2026!x"}, nil)
	srv2.down.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	_, err := c.Call(ctx, "api", map[string]any{"ws": add2.WS.ID, "path": "/api/spaces/" + srv2.space + "/tree"})
	if err == nil || !strings.Contains(err.Error(), "not_cached") {
		t.Fatalf("离线且从未完成首轮同步时应回 not_cached：%v", err)
	}
}
