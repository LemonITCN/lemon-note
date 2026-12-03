package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/accounts"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/app"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/config"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/persist"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
)

var discard = slog.New(slog.DiscardHandler)

// engine 是一个完整的 Lemon Note 内核实例（服务器或副本）。
type engine struct {
	t   *testing.T
	svc *app.Services
	st  *store.Store
	dir string
}

func openEngine(t *testing.T, dir string, replica bool) *engine {
	t.Helper()
	ctx := context.Background()
	boot, err := config.Load(filepath.Join(dir, "lemon-note.toml"), config.UserMode)
	if err != nil {
		t.Fatal(err)
	}
	boot.DataDir, boot.CacheDir = filepath.Join(dir, "data"), filepath.Join(dir, "cache")
	pc := persist.Config{DataDir: boot.DataDir, CacheDir: boot.CacheDir, HostID: "sync-test", Version: "test", Logger: discard}
	if err := persist.Initialize(ctx, pc, store.SQLite); err != nil && !strings.Contains(err.Error(), "已") {
		// 已初始化的目录直接打开
	}
	inst, err := persist.Open(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	if replica {
		if err := inst.Store.SetSyncRole(store.SyncReplica); err != nil {
			t.Fatal(err)
		}
	}
	a := app.New(boot, config.UserMode, discard)
	svc, err := a.BuildServices(ctx, inst)
	if err != nil {
		t.Fatal(err)
	}
	e := &engine{t: t, svc: svc, st: inst.Store, dir: dir}
	return e
}

func (e *engine) close() {
	_ = e.svc.Close(context.Background())
}

// server 是测试用的服务器：真实路由与中间件，跑在 httptest 上。
type server struct {
	*engine
	http       *httptest.Server
	alice      *model.User
	bob        *model.User
	team       string // 共享空间
	aliceSpace string
	bobSpace   string
}

func newServer(t *testing.T) *server {
	t.Helper()
	e := openEngine(t, t.TempDir(), false)
	ctx := context.Background()
	alice, err := e.svc.Accounts.CreateUser(ctx, "", accounts.NewUser{Username: "alice", DisplayName: "爱丽丝", Password: "Alice-Pass-2026!x", Role: model.RoleAdmin, Locale: "zh-CN"})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := e.svc.Accounts.CreateUser(ctx, "", accounts.NewUser{Username: "bob", DisplayName: "鲍勃", Password: "Bob-Pass-2026!xx", Role: model.RoleMember, Locale: "zh-CN"})
	if err != nil {
		t.Fatal(err)
	}
	sp, err := e.svc.Accounts.CreateSharedSpace(ctx, alice.ID, "团队", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Accounts.SetMember(ctx, alice.ID, sp.ID, bob.ID, model.RoleEditor); err != nil {
		t.Fatal(err)
	}
	s := &server{engine: e, alice: alice, bob: bob, team: sp.ID}
	for _, x := range e.svc.Cat.VisibleSpaces(alice.ID) {
		if x.Kind == model.SpacePersonal {
			s.aliceSpace = x.ID
		}
	}
	for _, x := range e.svc.Cat.VisibleSpaces(bob.ID) {
		if x.Kind == model.SpacePersonal {
			s.bobSpace = x.ID
		}
	}
	s.http = httptest.NewServer(e.svc.Web.Handler())
	t.Cleanup(func() {
		s.http.Close()
		e.close()
	})
	return s
}

func (s *server) token(u *model.User) string {
	raw, _, err := s.svc.Auth.CreateDeviceToken(context.Background(), u.ID, "测试设备")
	if err != nil {
		s.t.Fatal(err)
	}
	return raw
}

// flaky 是能模拟断网的传输层。
type flaky struct {
	down atomic.Bool
	// failAfter > 0 时，第 N 个请求之后全部失败（模拟上传中途断开）
	failAfter atomic.Int64
	count     atomic.Int64
}

var errNetDown = errors.New("模拟断网")

func (f *flaky) RoundTrip(r *http.Request) (*http.Response, error) {
	n := f.count.Add(1)
	if f.down.Load() {
		return nil, errNetDown
	}
	if fa := f.failAfter.Load(); fa > 0 && n > fa {
		return nil, errNetDown
	}
	return http.DefaultTransport.RoundTrip(r)
}

// replica 是一个副本引擎加同步引擎。
type replica struct {
	*engine
	name string
	sy   *client.Syncer
	net  *flaky
	user *model.User
	cfg  client.Config
}

func (s *server) newReplica(t *testing.T, name string, u *model.User, mode client.Mode) *replica {
	t.Helper()
	e := openEngine(t, t.TempDir(), true)
	r := &replica{engine: e, name: name, net: &flaky{}, user: u}
	r.cfg = client.Config{BaseURL: s.http.URL, Token: s.token(u), Store: e.st, HTTPClient: &http.Client{Transport: r.net},
		Blobs: client.DirBlobs{Dir: e.svc.Inst.Dir, TmpDir: filepath.Join(e.dir, "tmp")}, Mode: mode, DeviceName: name,
		PullInterval: time.Hour, Log: discard, TmpDir: filepath.Join(e.dir, "tmp")}
	sy, err := client.Start(context.Background(), r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.sy = sy
	t.Cleanup(func() {
		r.sy.Close()
		e.close()
	})
	return r
}

func (r *replica) sync() {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := r.sy.SyncNow(ctx); err != nil {
		r.t.Fatalf("%s 同步失败：%v", r.name, err)
	}
}

func (r *replica) offline(v bool) { r.net.down.Store(v) }

// snapshot 返回引擎里同步表的可比较内容（按表、按 id；去掉 clk、crdt、seq 等本机字段）。
func snapshot(t *testing.T, st *store.Store, tables ...string) map[string]string {
	t.Helper()
	ctx := context.Background()
	out := map[string]string{}
	for _, table := range tables {
		rows, err := st.LoadRows(ctx, table, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			delete(r, "clk")
			delete(r, "crdt")
			delete(r, "seq")
			delete(r, "version")
			b, _ := json.Marshal(r)
			out[table+":"+r["id"].(string)] = string(b)
		}
	}
	return out
}

func diffSnap(a, b map[string]string) string {
	var lines []string
	for k, v := range a {
		if w, ok := b[k]; !ok {
			lines = append(lines, "只在左边："+k)
		} else if v != w {
			lines = append(lines, fmt.Sprintf("不同 %s:\n  %s\n  %s", k, v, w))
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			lines = append(lines, "只在右边："+k)
		}
	}
	sort.Strings(lines)
	if len(lines) > 20 {
		lines = append(lines[:20], fmt.Sprintf("……共 %d 处", len(lines)))
	}
	return strings.Join(lines, "\n")
}

// pagesInSpace 只看某空间范围的快照（服务器上还有别人的个人空间）。
func spaceSnapshot(t *testing.T, st *store.Store, space string) map[string]string {
	t.Helper()
	all := snapshot(t, st, "pages", "blocks")
	ctx := context.Background()
	var ids []string
	_ = st.Select(ctx, &ids, "SELECT id FROM pages WHERE space_id = ?", space)
	in := map[string]bool{}
	for _, id := range ids {
		in[id] = true
	}
	out := map[string]string{}
	for k, v := range all {
		parts := strings.SplitN(k, ":", 2)
		if parts[0] == "pages" && in[parts[1]] {
			out[k] = v
			continue
		}
		if parts[0] == "blocks" {
			var m map[string]any
			_ = json.Unmarshal([]byte(v), &m)
			if pid, _ := m["page_id"].(string); in[pid] {
				out[k] = v
			}
		}
	}
	return out
}

func paragraphBlock(id, text string) pages.BlockDoc {
	data, _ := json.Marshal(map[string]any{"type": "paragraph", "attrs": map[string]any{"id": id},
		"content": []any{map[string]any{"type": "text", "text": text}}})
	return pages.BlockDoc{ID: id, Type: "paragraph", Data: data}
}

func blockText(t *testing.T, st *store.Store, id string) string {
	t.Helper()
	var data string
	if err := st.QueryRow(context.Background(), "SELECT data FROM blocks WHERE id = ?", id).Scan(&data); err != nil {
		return ""
	}
	var n struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	_ = json.Unmarshal([]byte(data), &n)
	var b strings.Builder
	for _, c := range n.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}
