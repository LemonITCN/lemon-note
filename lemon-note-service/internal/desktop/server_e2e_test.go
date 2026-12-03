package desktop_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/accounts"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/app"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/config"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/persist"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop/rpctest"
)

type testServer struct {
	url   string
	svc   *app.Services
	user  *model.User
	space string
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
	hs := httptest.NewServer(svc.Web.Handler())
	t.Cleanup(func() {
		hs.Close()
		_ = svc.Close(context.Background())
	})
	return &testServer{url: hs.URL, svc: svc, user: u, space: sp.ID}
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
