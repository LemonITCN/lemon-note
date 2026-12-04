package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/app"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/vault"
)

// 云端工作区的副本引擎（docs/desktop.md §8.2、§9）：一个桌面模式引擎（副本角色）+ 同步引擎（internal/sync/client）。
//
// 实现决定（写进契约 §8.2）：副本引擎的数据目录一律在客户端 replicas/<ws>/data（不论缓存模式），
// 换缓存模式不用搬数据、不丢外箱；完整副本选了文件夹时，那个文件夹只放投影出来的 Markdown 文件与附件。

func (c *Core) replicaDir(ws string) string { return filepath.Join(c.dataDir, replicasDirName, ws) }

// openReplicaEngine 取云端工作区的本地引擎：这个账号有托管完成的本地仓库时借用仓库的引擎（§8.4 去重，见 cover.go），
// 否则打开自己的副本引擎。
func (c *Core) openReplicaEngine(ctx context.Context, it wsItem) (*engineSlot, error) {
	if vw, ok := c.coverOf(it); ok {
		s, err := c.openVaultEngine(ctx, vw, false)
		if err == nil {
			c.retireReplica(it)
			return s, nil
		}
		c.log.Info("托管仓库打不开，云端工作区暂用自己的副本", "ws", it.ID, "vault", vw.ID, "err", err)
	}
	return c.openOwnReplica(ctx, it)
}

// openOwnReplica 打开（或取已打开的）云端工作区自己的副本引擎并启动同步。没有设备令牌时回 auth_required。
func (c *Core) openOwnReplica(ctx context.Context, it wsItem) (*engineSlot, error) {
	s := c.slot(it.ID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == engReady {
		s.touch()
		return s, nil
	}
	if c.closing.Load() {
		return nil, Errf(CodeCoreNotReady, "核心正在退出")
	}
	r, err := c.remoteFor(it)
	if err != nil {
		return nil, err
	}
	tok := r.token()
	if tok == "" || it.UserID == "" {
		return nil, Errf(CodeAuthRequired, "需要登录服务器")
	}
	s.state, s.err = engStarting, nil
	c.emitWSState(it.ID, engStarting, nil)
	dataDir := filepath.Join(c.replicaDir(it.ID), "data")
	cache := filepath.Join(c.cacheDir, "engines", it.ID)
	mode := client.ModeOnDemand
	if it.CacheMode == "full" {
		mode = client.ModeFull
	}
	limit := int64(0)
	if it.CacheLimitMB != nil {
		limit = *it.CacheLimitMB << 20
	}
	cfg := client.Config{BaseURL: r.origin, Token: tok, HTTPClient: &http.Client{Transport: r.tr}, Mode: mode, CacheLimit: limit,
		DeviceName: c.hostname(), Log: c.log.With("ws", it.ID), TmpDir: filepath.Join(cache, "tmp"),
		OnStatus: func(st client.Status) {
			p := map[string]any{"ws": it.ID}
			b, _ := json.Marshal(st)
			_ = json.Unmarshal(b, &p)
			p["ws"] = it.ID
			c.emit("sync.state", p)
		},
		OnEvent: func(ev client.Event) { c.syncEvent(it.ID, ev) },
	}
	fail := func(err error) (*engineSlot, error) {
		s.state, s.err = engError, err
		c.emitWSState(it.ID, engError, err)
		return nil, err
	}
	if mode == client.ModeFull && it.Folder != "" && !c.isMobile() {
		// 完整副本：投影成文件夹（每个空间一个顶层文件夹）
		var syncer *client.Syncer
		v, err := vault.Open(ctx, vault.Options{Root: it.Folder, CacheRoot: c.cacheDir, Locale: c.effectiveLang(), Log: c.log,
			MultiSpace: true, ReplicaUser: it.UserID, DataDir: dataDir,
			OnExternal: func(pages, files []string) {
				c.emit("ws.external_change", map[string]any{"ws": it.ID, "pages": nonNil(pages), "files": nonNil(files)})
			},
			OnServices: func(v *vault.Vault) error {
				cfg.Store, cfg.Blobs = v.Services().Inst.Store, v.SyncBlobs()
				sy, err := client.Start(ctx, cfg)
				syncer = sy
				return err
			},
		})
		if err != nil {
			return fail(vaultOpenError(err))
		}
		s.v, s.a, s.syncer = v, v.App, syncer
		s.gate = &engineGate{}
		s.client.Store(&http.Client{Transport: &inprocTransport{handler: v.Handler(), gate: s.gate}})
	} else {
		a, err := app.OpenDesktop(ctx, app.DesktopConfig{DataDir: dataDir, CacheDir: cache, HostDir: c.cacheDir, Log: c.log.With("ws", it.ID),
			Replica: true, Owner: app.DesktopOwner{UserID: it.UserID, SpaceID: "replica", Username: it.Username}})
		if err != nil {
			return fail(vaultOpenError(err))
		}
		svc := a.Services()
		cfg.Store, cfg.Blobs = svc.Inst.Store, client.DirBlobs{Dir: svc.Inst.Dir, TmpDir: filepath.Join(cache, "tmp")}
		sy, err := client.Start(ctx, cfg)
		if err != nil {
			_ = a.Stop(context.Background())
			return fail(err)
		}
		s.a, s.syncer = a, sy
		s.gate = &engineGate{}
		s.client.Store(&http.Client{Transport: &inprocTransport{handler: a, gate: s.gate}})
	}
	c.attachEvents(s)
	s.state = engReady
	s.touch()
	c.emitWSState(it.ID, engReady, nil)
	c.log.Info("云端工作区已打开", "ws", it.ID, "mode", mode)
	return s, nil
}

// syncEvent 同步引擎的事件：在线状态、块合并等转成 ws.event；托管进度转成 ws.task。
func (c *Core) syncEvent(ws string, ev client.Event) {
	switch ev.Kind {
	case "host.progress":
		p := map[string]any{"ws": ws, "task": "host:" + ws, "kind": "host", "status": "running"}
		if hp, ok := ev.Data.(client.HostProgress); ok {
			p["progress"] = map[string]any{"phase": hp.Phase, "done": hp.Done, "total": hp.Total, "bytes": hp.Bytes, "bytes_total": hp.BytesTotal}
			if hp.Phase == "done" {
				p["status"] = "done"
			}
		} else {
			p["progress"] = ev.Data
		}
		c.emit("ws.task", p)
	default:
		kind := ev.Kind
		if rest, ok := strings.CutPrefix(kind, "ws:"); ok {
			// 服务器实时连接上的其他消息：只转发副本引擎自己不会产生的（智能体的界面工具、收件箱）；
			// 页面、块、评论等变化由同步拉回副本后经引擎的实时消息推给界面，不重复转发
			if !forwardedServerMsgs[rest] {
				return
			}
			if rest == "client_tool" {
				raw, _ := json.Marshal(ev.Data)
				if callID, k, code, ok := renderCheckCall(raw); ok {
					// 服务器上的智能体要检查渲染：核心直接用公共引擎检查，经实时连接回报
					go func() {
						res := renderCheck(context.Background(), k, code)
						if s := c.syncerOf(ws); s != nil {
							s.SendWS(map[string]any{"type": "client_tool_result", "data": map[string]any{"call_id": callID, "result": res}})
						}
					}()
					return
				}
			}
			kind = rest
		}
		c.emit("ws.event", map[string]any{"ws": ws, "msg": map[string]any{"type": kind, "data": ev.Data}})
	}
}

var forwardedServerMsgs = map[string]bool{"client_tool": true, "notifications": true}

// firstSyncWait 副本首轮同步最多等多久（测试里改小）。
var firstSyncWait = 30 * time.Second

// waitFirstSync 刚登录的副本首轮完整推拉还没完成时，路由到副本引擎的请求（读写都算）先等它（§4.3）：
// 在线最多等 firstSyncWait，仍没完成回 timeout；离线且从未完成过首轮回 not_cached。完成过首轮的副本不等（照常离线可用）。
func (c *Core) waitFirstSync(ctx context.Context, s *engineSlot) error {
	s.mu.Lock()
	sy := s.syncer
	s.mu.Unlock()
	if sy == nil || sy.FirstSynced() {
		return nil
	}
	wctx, cancel := context.WithTimeout(ctx, firstSyncWait)
	defer cancel()
	err := sy.WaitFirstSync(wctx)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, client.ErrOffline):
		return Errf(CodeNotCached, "离线，这个云端工作区还没有完成首次同步")
	case ctx.Err() != nil:
		return toRPCError(ctx.Err()) // 界面取消了请求
	case errors.Is(err, context.DeadlineExceeded):
		return Errf(CodeTimeout, "正在首次同步这个云端工作区，请稍后再试")
	}
	return toRPCError(err)
}

func (c *Core) syncerOf(ws string) *client.Syncer {
	s := c.liveSlot(ws)
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.syncer
}

// stopSyncer 关同步引擎（退出登录）：引擎一起关，副本与外箱保留。
func (c *Core) stopSyncer(ws string) { c.closeEngine(ws, "logout") }

// dropReplica 删除副本数据（换了账号、移除工作区）。
func (c *Core) dropReplica(it wsItem) {
	_ = os.RemoveAll(c.replicaDir(it.ID))
	_ = os.RemoveAll(filepath.Join(c.cacheDir, "engines", it.ID))
}

func (c *Core) forgetServer(it wsItem) {
	if it.Kind != wsServer {
		return
	}
	_ = c.secrets.set("token", it.ID, "")
	_ = c.secrets.set("device", it.ID, "")
	c.srvMu.Lock()
	if r := c.remotes[it.ID]; r != nil {
		r.stop()
		delete(c.remotes, it.ID)
	}
	c.srvMu.Unlock()
	c.dropReplica(it)
}

// startRemotes 启动时：当前工作区是云端的就在后台打开。
func (c *Core) startRemotes() {
	act := c.ws.active()
	it, ok := c.ws.get(act)
	if !ok || it.Kind != wsServer {
		return
	}
	go func() {
		if _, err := c.openReplicaEngine(context.Background(), it); err != nil {
			c.log.Info("云端工作区暂时打不开", "ws", it.ID, "err", err)
		}
	}()
}

func (c *Core) activateServer(ctx context.Context, it wsItem) {
	go func() {
		if _, err := c.openReplicaEngine(context.Background(), it); err != nil {
			c.log.Info("云端工作区暂时打不开", "ws", it.ID, "err", err)
		}
	}()
}

// cacheModeChanged 换缓存模式：关引擎后按新模式重开（数据目录不变，外箱不丢；full 时同步引擎会补下载全部内容）。
func (c *Core) cacheModeChanged(old, cur wsItem) {
	c.closeEngine(cur.ID, "cache_mode")
	go func() {
		if _, err := c.openReplicaEngine(context.Background(), cur); err != nil {
			c.log.Warn("换缓存模式后重开失败", "ws", cur.ID, "err", err)
		}
	}()
}

func (c *Core) syncStatus(it wsItem) any {
	if s := c.syncerOf(it.ID); s != nil {
		return s.Status()
	}
	if c.secrets.get("token", it.ID) == "" {
		return client.Status{State: client.StateError, Error: "auth_required"}
	}
	return client.Status{State: client.StateOffline}
}

func (c *Core) hasPending(ws string) bool { return c.pendingCount(ws) > 0 }

func (c *Core) pendingCount(ws string) int {
	if s := c.syncerOf(ws); s != nil {
		return s.Status().Pending
	}
	return 0
}

func (c *Core) serverSpacesSummary(it wsItem) any {
	s := c.liveSlot(it.ID)
	if s == nil || s.a == nil {
		return nil
	}
	svc := s.a.Services()
	if svc == nil {
		return nil
	}
	type sp struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Kind string `json:"kind"`
		Icon string `json:"icon,omitempty"`
	}
	var out []sp
	_ = svc.Inst.Store.Select(context.Background(), &out, "SELECT id, name, kind, icon FROM spaces WHERE deleted_at IS NULL ORDER BY name")
	return out
}

// flushOutbox 把外箱推完（sync.flush_all）。
func (c *Core) flushOutbox(ctx context.Context, it wsItem) (int, error) {
	s := c.syncerOf(it.ID)
	if s == nil {
		return 0, nil
	}
	if err := s.SyncNow(ctx); err != nil {
		return s.Status().Pending, err
	}
	return s.Status().Pending, nil
}

// ---------- api 分流（§4.3） ----------

var (
	localPrefixes = []string{"/api/pages", "/api/databases", "/api/views", "/api/rows", "/api/charts/query", "/api/comment-threads", "/api/comments",
		"/api/favorites", "/api/files", "/api/search", "/api/recent", "/api/markdown/parse", "/api/links", "/api/tags", "/api/daily", "/api/templates",
		"/api/bookmark-groups", "/api/graph"}
	serverOnlyPage = regexp.MustCompile(`^/api/pages/[^/]+/(sharing|export)(/|$)`)
	spaceTree      = regexp.MustCompile(`^/api/spaces/[^/]+/(tree|trash)$`)
	pageIDOf       = regexp.MustCompile(`^/api/pages/([0-9a-z]{26})(/|$)`)
	fileIDOf       = regexp.MustCompile(`^/api/files/([0-9a-z]{26})$`)
)

// routeLocal 这个路径是否走副本引擎。
func routeLocal(method, path string) bool {
	p := path
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	if serverOnlyPage.MatchString(p) {
		return false
	}
	if spaceTree.MatchString(p) && method == "GET" {
		return true
	}
	for _, pre := range localPrefixes {
		if p == pre || strings.HasPrefix(p, pre+"/") || strings.HasPrefix(p, pre+"?") {
			return true
		}
	}
	return false
}

// serverAPI 云端工作区的 api：via=auto 时按路径分流；local 强制副本引擎；server 强制直连。
func (c *Core) serverAPI(ctx context.Context, it wsItem, call *apiCall, via string) (*http.Response, error) {
	r, err := c.remoteFor(it)
	if err != nil {
		return nil, err
	}
	local := via == "local" || (via != "server" && routeLocal(call.method, call.path))
	if local {
		s, err := c.openReplicaEngine(ctx, it)
		if err == nil {
			if werr := c.waitFirstSync(ctx, s); werr != nil {
				return nil, werr
			}
			if s.syncer != nil && call.method == "GET" {
				if m := pageIDOf.FindStringSubmatch(call.path); m != nil {
					// 打开页面：订阅块 CRDT 直推与在线状态（§9.5）
					s.syncer.Watch(m[1])
				}
			}
			if s.syncer != nil && it.CacheMode != "full" {
				if m := fileIDOf.FindStringSubmatch(call.path); m != nil && call.method == "GET" {
					// 按需缓存：附件内容打开前先取到本机
					var sha string
					if s.a.Services().Inst.Store.QueryRow(ctx, "SELECT sha256 FROM files WHERE id = ?", m[1]).Scan(&sha) == nil && sha != "" {
						if err := s.syncer.FetchBlob(ctx, sha); err != nil && !errors.Is(err, client.ErrNotCached) {
							c.log.Debug("取附件内容失败", "file", m[1], "err", err)
						} else if errors.Is(err, client.ErrNotCached) {
							return nil, Errf(CodeNotCached, "离线，附件未缓存")
						}
					}
				}
				if m := pageIDOf.FindStringSubmatch(call.path); m != nil {
					if err := s.syncer.EnsurePages(ctx, []string{m[1]}); err != nil {
						if errors.Is(err, client.ErrNotCached) {
							return nil, Errf(CodeNotCached, "离线，未缓存")
						}
						c.log.Debug("拉取页面失败，按缓存回答", "page", m[1], "err", err)
					}
				}
			}
			return c.engineDo(ctx, s, call)
		}
		if via == "local" {
			return nil, err
		}
		// 副本打不开（没登录等）：直连
	}
	var body io.Reader
	if call.reader != nil {
		body = call.reader
	} else if call.body != nil {
		body = strings.NewReader(string(call.body))
	}
	if r.token() == "" {
		return nil, Errf(CodeAuthRequired, "需要登录服务器")
	}
	hdr := map[string]string{}
	for k, v := range call.headers {
		hdr[http.CanonicalHeaderKey(k)] = v
	}
	// 直连请求带上同步引擎实时连接的 id：智能体的界面工具（client_tool）经这条连接发回来（§7.6）
	if sy := c.syncerOf(it.ID); sy != nil {
		if id := sy.ConnID(); id != "" {
			hdr["X-Lemon-Conn"] = id
		}
	}
	return r.do(ctx, call.method, call.path, call.query, body, call.ctype, hdr, false)
}

// ---------- sync.* ----------

func (c *Core) syncerFor(ctx context.Context, ws string) (*client.Syncer, error) {
	it, ok := c.ws.get(ws)
	if !ok {
		return nil, Errf(CodeWSUnknown, "没有这个工作区")
	}
	if it.Kind == wsVault {
		v, s, err := c.vaultOf(ctx, ws)
		if err != nil {
			return nil, err
		}
		if s.syncer == nil || v.Settings().Remote == nil {
			return nil, nil
		}
		return s.syncer, nil
	}
	s, err := c.openReplicaEngine(ctx, it)
	if err != nil {
		return nil, err
	}
	return s.syncer, nil
}

// sync.status {ws} → {state, pending, last_sync_at, error?, conflicts}；纯本地仓库回 state = "local"。
func (c *Core) mSyncStatus(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, ok := c.ws.get(in.WS)
	if !ok {
		return nil, Errf(CodeWSUnknown, "没有这个工作区")
	}
	if it.Kind == wsServer {
		return c.syncStatus(it), nil
	}
	s, err := c.syncerFor(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return map[string]any{"state": "local", "pending": 0, "last_sync_at": 0, "conflicts": 0}, nil
	}
	return s.Status(), nil
}

func (c *Core) withSyncer(ctx context.Context, p json.RawMessage, fn func(s *client.Syncer) error) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	s, err := c.syncerFor(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, badRequest("这个工作区没有连服务器")
	}
	if err := fn(s); err != nil {
		if client.IsOffline(err) {
			return nil, Errf(CodeServerOffline, "%s", err.Error())
		}
		return nil, err
	}
	return s.Status(), nil
}

// sync.now {ws} → 状态
func (c *Core) mSyncNow(ctx context.Context, p json.RawMessage) (any, error) {
	return c.withSyncer(ctx, p, func(s *client.Syncer) error {
		cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		return s.SyncNow(cctx)
	})
}

// sync.pause {ws} → 状态
func (c *Core) mSyncPause(ctx context.Context, p json.RawMessage) (any, error) {
	return c.withSyncer(ctx, p, func(s *client.Syncer) error { s.Pause(); return nil })
}

// sync.resume {ws} → 状态
func (c *Core) mSyncResume(ctx context.Context, p json.RawMessage) (any, error) {
	return c.withSyncer(ctx, p, func(s *client.Syncer) error { s.Resume(); return nil })
}

// sync.issues {ws} → {issues}：服务器拒收的改动（§9.6）。
func (c *Core) mSyncIssues(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	s, err := c.syncerFor(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return map[string]any{"issues": []any{}}, nil
	}
	list, err := s.Issues(ctx)
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []client.Issue{}
	}
	return map[string]any{"issues": list}, nil
}

// sync.resolve {ws, id, action: retry|discard_local|save_as_copy} → {}
func (c *Core) mSyncResolve(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS     string `json:"ws"`
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	switch in.Action {
	case "retry", "discard_local", "save_as_copy":
	default:
		return nil, badRequest("action 只能是 retry、discard_local、save_as_copy")
	}
	s, err := c.syncerFor(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, badRequest("这个工作区没有连服务器")
	}
	if err := s.Resolve(ctx, in.ID, in.Action); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}
