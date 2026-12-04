package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/app"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/datadir"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/vault"
)

// 引擎的生命周期（docs/desktop.md §5.2）：当前工作区的引擎常驻；切走的工作区没有外箱、没有进行中的任务、
// 没开 MCP 时，空闲 5 分钟关闭（刷投影、写快照、关数据库、释放缓存）；再用到时按需打开。

// 引擎状态（ws.state 事件）。
const (
	engClosed   = "closed"
	engStarting = "starting"
	engReady    = "ready"
	engError    = "error"
)

// engineSlot 是一个工作区的引擎位置。
type engineSlot struct {
	ws       string
	mu       sync.Mutex // 串行化打开与关闭
	state    string
	err      error
	v        *vault.Vault
	a        *app.App
	syncer   *client.Syncer // 云端工作区、托管后的仓库的同步引擎
	connID   string         // 引擎实时连接（进程内）的 id，填进 X-Lemon-Conn
	unsub    func()
	client   atomic.Pointer[http.Client] // 关闭时不清空；重新打开时换新的
	gate     *engineGate                 // 进程内请求的门（关闭时等进行中的请求做完）
	lastUsed atomic.Int64
	treeMu   sync.Mutex
	treeT    *time.Timer
	treeIDs  map[string]bool
}

func (s *engineSlot) touch() { s.lastUsed.Store(time.Now().UnixMilli()) }

func (c *Core) slot(ws string) *engineSlot {
	c.engMu.Lock()
	defer c.engMu.Unlock()
	s := c.engines[ws]
	if s == nil {
		s = &engineSlot{ws: ws, state: engClosed}
		c.engines[ws] = s
	}
	return s
}

func (c *Core) emitWSState(ws, state string, err error) {
	p := map[string]any{"ws": ws, "state": state}
	if err != nil {
		e := toRPCError(err)
		p["error"] = e
	}
	c.emit("ws.state", p)
}

// engineState 工作区引擎的当前状态（ws.list 用）。
func (c *Core) engineState(ws string) (string, error) {
	c.engMu.Lock()
	s := c.engines[ws]
	c.engMu.Unlock()
	if s == nil {
		return engClosed, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.err
}

// openVaultEngine 打开（或取已打开的）本地仓库引擎。
func (c *Core) openVaultEngine(ctx context.Context, it wsItem, takeOver bool) (*engineSlot, error) {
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
	s.state, s.err = engStarting, nil
	c.emitWSState(it.ID, engStarting, nil)
	var syncer *client.Syncer
	v, err := vault.Open(ctx, vault.Options{Root: it.Path, CacheRoot: c.cacheDir, TakeOver: takeOver, Locale: c.effectiveLang(), Log: c.log,
		NoWatch: c.isMobile(),
		OnServices: func(v *vault.Vault) error {
			sy, err := c.startHostedSync(ctx, it.ID, v)
			syncer = sy
			return err
		},
		OnExternal: func(pages, files []string) {
			c.emit("ws.external_change", map[string]any{"ws": it.ID, "pages": nonNil(pages), "files": nonNil(files)})
		},
		OnConflict: func(pageID, path string) {
			c.emit("ws.event", map[string]any{"ws": it.ID, "msg": map[string]any{"type": "vault.conflict", "data": map[string]any{"page_id": pageID, "path": path}}})
		},
	})
	if err != nil {
		err = vaultOpenError(err)
		s.state, s.err = engError, err
		c.emitWSState(it.ID, engError, err)
		return nil, err
	}
	s.v, s.a, s.syncer = v, v.App, syncer
	c.recordHostingWhenPulled(it.ID, v.Settings().Remote, syncer)
	if svc := v.Services(); svc != nil && svc.Agent != nil {
		vid := v.Info.VaultID
		svc.Agent.LocalKey = func(pid string) string { return c.secrets.get("key", vid+"/"+pid) }
	}
	s.gate = &engineGate{}
	s.client.Store(&http.Client{Transport: &inprocTransport{handler: v.Handler(), gate: s.gate}})
	if syncer != nil && syncer.HostDone() != nil {
		go func() {
			select {
			case <-syncer.HostDone():
				if syncer.Status().Pending == 0 {
					c.markHostDone(it.ID, v, syncer)
				}
			case <-c.stop:
			}
		}()
	}
	c.attachEvents(s)
	s.state = engReady
	s.touch()
	c.emitWSState(it.ID, engReady, nil)
	c.log.Info("仓库已打开", "ws", it.ID, "path", it.Path)
	return s, nil
}

// vaultOpenError 把打开仓库的错误转成 RPC 错误码。
func vaultOpenError(err error) error {
	var lk *datadir.ErrOwnedElsewhere
	switch {
	case errors.As(err, &lk):
		return &Error{Code: CodeVaultLocked, Message: lk.Error(), Extra: map[string]any{"hostname": lk.Owner.Hostname, "heartbeat": lk.Owner.Heartbeat}}
	case errors.Is(err, vault.ErrObsidianVault):
		return Errf(CodeObsidianVault, "%s", err.Error())
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return &Error{Code: CodeVaultInvalid, Message: err.Error()}
}

// attachEvents 订阅引擎的实时消息，转成 ws.event（另加页面树变化合并后的 tree 消息）。
func (c *Core) attachEvents(s *engineSlot) {
	svc := s.a.Services()
	owner := s.a.Owner()
	if svc == nil || owner == nil {
		return
	}
	ws := s.ws
	s.connID, s.unsub = svc.Hub.AddLocal(owner.ID, func(b []byte) {
		var m struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(b, &m) != nil {
			return
		}
		if m.Type == "client_tool" {
			if callID, kind, code, ok := renderCheckCall(m.Data); ok {
				// render_check 由核心直接检查，不转给界面
				go func() {
					res := renderCheck(context.Background(), kind, code)
					if svc.Agent != nil {
						d, _ := json.Marshal(map[string]any{"call_id": callID, "result": res})
						svc.Agent.ResolveClient(owner.ID, d)
					}
				}()
				return
			}
		}
		c.emit("ws.event", map[string]any{"ws": ws, "msg": json.RawMessage(b)})
		switch m.Type {
		case "page", "page_removed":
			var d struct {
				Meta struct {
					ID string `json:"id"`
				} `json:"meta"`
				ID string `json:"id"`
			}
			_ = json.Unmarshal(m.Data, &d)
			id := d.Meta.ID
			if id == "" {
				id = d.ID
			}
			c.treeChanged(s, id)
		}
	})
}

// treeChanged 页面树变化合并 100 ms 发一条 {type:"tree", data:{pages:[…]}}。
func (c *Core) treeChanged(s *engineSlot, id string) {
	s.treeMu.Lock()
	defer s.treeMu.Unlock()
	if s.treeIDs == nil {
		s.treeIDs = map[string]bool{}
	}
	if id != "" {
		s.treeIDs[id] = true
	}
	if s.treeT != nil {
		return
	}
	s.treeT = time.AfterFunc(100*time.Millisecond, func() {
		s.treeMu.Lock()
		list := make([]string, 0, len(s.treeIDs))
		for k := range s.treeIDs {
			list = append(list, k)
		}
		s.treeIDs, s.treeT = nil, nil
		s.treeMu.Unlock()
		c.emit("ws.event", map[string]any{"ws": s.ws, "msg": map[string]any{"type": "tree", "data": map[string]any{"pages": list}}})
	})
}

// closeEngine 关闭一个工作区的引擎（刷投影、写快照、释放全部缓存）。
func (c *Core) closeEngine(ws string, reason string) {
	c.engMu.Lock()
	s := c.engines[ws]
	c.engMu.Unlock()
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != engReady {
		if s.state == engError {
			s.state, s.err = engClosed, nil
		}
		return
	}
	if reason == "idle" && time.Since(time.UnixMilli(s.lastUsed.Load())) < c.opts.IdleClose {
		// 空闲判断是在锁外做的：这期间又有请求拿到了引擎（openXxxEngine 在锁内 touch），不关
		return
	}
	// 先关门等进行中的请求做完，再统计外箱、停引擎（否则刚写进外箱的改动会漏记，联网后不会在后台推送）
	if s.gate != nil {
		s.gate.shut(30 * time.Second)
	}
	if s.unsub != nil {
		s.unsub()
		s.unsub = nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if s.syncer != nil {
		// 在线时先尽量把外箱推完（最多 5 秒，§5.2）
		_ = s.syncer.Close()
		s.syncer = nil
		// 关之后还剩的外箱条数记进工作区：联网后核心在后台短暂打开推送（outboxLoop）
		pending := 0
		if s.a != nil {
			if svc := s.a.Services(); svc != nil {
				_ = svc.Inst.Store.QueryRow(ctx, "SELECT count(*) FROM sync_dirty").Scan(&pending)
			}
		}
		_, _ = c.ws.update(ws, func(it *wsItem) error { it.Outbox = pending; return nil })
	}
	if s.v != nil {
		if err := s.v.Close(ctx); err != nil {
			c.log.Warn("关闭仓库出错", "ws", ws, "err", err)
		}
	} else if s.a != nil {
		_ = s.a.Stop(ctx)
	}
	// client 不清空：关门后它只会回 errEngineClosed（不清空也免得和没加锁读它的请求竞争）
	s.v, s.a = nil, nil
	s.state = engClosed
	c.log.Info("引擎已关闭", "ws", ws, "reason", reason)
	if !c.closing.Load() {
		c.emitWSState(ws, engClosed, nil)
	}
}

func (c *Core) closeAllEngines() {
	c.engMu.Lock()
	list := make([]string, 0, len(c.engines))
	for ws := range c.engines {
		list = append(list, ws)
	}
	c.engMu.Unlock()
	var wg sync.WaitGroup
	for _, ws := range list {
		wg.Add(1)
		go func(ws string) {
			defer wg.Done()
			c.closeEngine(ws, "exit")
		}(ws)
	}
	wg.Wait()
}

// idleLoop 每 30 秒检查一次：不是当前工作区、空闲超过 IdleClose、没有进行中的任务、没开本机 MCP 的引擎关闭。
func (c *Core) idleLoop() {
	defer c.bg.Done()
	tick := 30 * time.Second
	if c.opts.IdleClose < time.Minute {
		tick = c.opts.IdleClose / 4
		if tick < 50*time.Millisecond {
			tick = 50 * time.Millisecond
		}
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-c.stop:
			return
		case <-t.C:
		}
		active := c.ws.active()
		c.engMu.Lock()
		var idle []string
		for ws, s := range c.engines {
			if ws == active || s.lastUsed.Load() == 0 {
				continue
			}
			if time.Since(time.UnixMilli(s.lastUsed.Load())) < c.opts.IdleClose {
				continue
			}
			idle = append(idle, ws)
		}
		c.engMu.Unlock()
		for _, ws := range idle {
			// 开了本机 MCP 的仓库照样空闲关闭：MCP 请求到来时再按需打开（§5.2）
			// 有外箱的：在线时保持打开直到推完；离线时照样关闭，联网后由 outboxLoop 在后台短暂打开推送
			if c.tasks.busy(ws) || (c.hasPending(ws) && c.syncOnline(ws)) || c.gateBusy(ws) {
				continue
			}
			c.closeEngine(ws, "idle")
		}
	}
}

// gateBusy 引擎上还有进行中的进程内请求（智能体事件流、下载等）：不算空闲。
func (c *Core) gateBusy(ws string) bool {
	c.engMu.Lock()
	s := c.engines[ws]
	c.engMu.Unlock()
	if s == nil {
		return false
	}
	s.mu.Lock()
	g := s.gate
	s.mu.Unlock()
	return g != nil && g.busy()
}

// engineFor 取工作区的本地引擎（本地仓库或云端副本），没打开就打开。
func (c *Core) engineFor(ctx context.Context, ws string) (*engineSlot, wsItem, error) {
	it, ok := c.ws.get(ws)
	if !ok {
		return nil, wsItem{}, Errf(CodeWSUnknown, "没有这个工作区")
	}
	switch it.Kind {
	case wsVault:
		s, err := c.openVaultEngine(ctx, it, false)
		return s, it, err
	case wsServer:
		s, err := c.openReplicaEngine(ctx, it)
		return s, it, err
	}
	return nil, it, Errf(CodeWSUnknown, "工作区类型不正确")
}

// vaultOf 取已打开（或打开）的本地仓库。
func (c *Core) vaultOf(ctx context.Context, ws string) (*vault.Vault, *engineSlot, error) {
	s, it, err := c.engineFor(ctx, ws)
	if err != nil {
		return nil, nil, err
	}
	if s.v == nil {
		return nil, nil, badRequest("工作区「%s」没有本机仓库", it.Name)
	}
	return s.v, s, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// vaultName 仓库默认名：文件夹名。
func vaultName(path string) string { return filepath.Base(filepath.Clean(path)) }
