package desktop

import (
	"context"
	"encoding/json"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render"
	"runtime"
	"runtime/debug"
	"time"
)

// 移动模式（docs/desktop.md §19.2）：手机与平板只连服务器作为数据源。

// desktopOnly 移动模式下不可用的方法（本地仓库、本机 MCP、在线升级）。
var desktopOnly = map[string]bool{
	"ws.open_vault": true, "ws.take_over": true, "ws.host": true, "ws.unhost": true, "ws.reveal": true, "ws.open_external": true,
	"vault.settings.get": true, "vault.settings.set": true, "vault.files": true, "vault.conflicts": true, "vault.resolve_conflict": true,
	"vault.recovery": true, "import.obsidian_to_vault": true,
	"mcp.status": true, "mcp.set": true, "mcp.reset_token": true,
	"update.check": true, "update.download": true, "update.apply": true,
}

func (c *Core) isMobile() bool { return c.opts.Mobile || c.mobile.Load() }

func (c *Core) desktopOnlyGuard(name string, h Handler) Handler {
	return func(ctx context.Context, p json.RawMessage) (any, error) {
		if c.isMobile() {
			return nil, Errf(CodeUnsupported, "移动端不支持 %s（手机与平板只连服务器，本地仓库请在电脑上托管到服务器）", name)
		}
		return h(ctx, p)
	}
}

// core.trim_memory {level?: "moderate"|"critical"} → {closed: [ws], freed_mb}
//
// 收到内存警告时调用（iOS didReceiveMemoryWarning、Android onTrimMemory）：关闭非当前工作区的引擎，
// 让公共引擎释放绘制结果的内存缓存，最后把空闲内存还给系统。
func (c *Core) mTrimMemory(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Level string `json:"level"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	active := c.ws.active()
	c.engMu.Lock()
	var others []string
	for ws := range c.engines {
		if ws != active {
			others = append(others, ws)
		}
	}
	c.engMu.Unlock()
	var closed []string
	for _, ws := range others {
		if c.tasks.busy(ws) || c.hasPending(ws) {
			continue
		}
		c.closeEngine(ws, "trim_memory")
		closed = append(closed, ws)
	}
	render.ClearCache() // 公共引擎的结果内存缓存（磁盘缓存 render/ 不动）
	debug.FreeOSMemory()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	freed := (int64(before.HeapSys) - int64(after.HeapSys) + int64(before.HeapReleased) - int64(after.HeapReleased)) / (1 << 20)
	if freed < 0 {
		freed = 0
	}
	return map[string]any{"closed": nonNil(closed), "heap_mb": after.HeapInuse >> 20, "freed_mb": freed}, nil
}

// sync.flush_all {timeout_ms?} → {done: bool, pending: n, errors: [{ws, message}]}
//
// 把所有云端工作区的外箱推到服务器（iOS 后台任务、Android WorkManager 用）；done 表示全部推完。
func (c *Core) mSyncFlushAll(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		TimeoutMS int64 `json:"timeout_ms"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.TimeoutMS <= 0 {
		in.TimeoutMS = 25000
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(in.TimeoutMS)*time.Millisecond)
	defer cancel()
	list, _ := c.ws.list()
	pending := 0
	var errs []map[string]any
	for _, it := range list {
		if it.Kind != wsServer {
			continue
		}
		n, err := c.flushOutbox(ctx, it)
		pending += n
		if err != nil {
			errs = append(errs, map[string]any{"ws": it.ID, "message": toRPCError(err).Message})
		}
	}
	if errs == nil {
		errs = []map[string]any{}
	}
	return map[string]any{"done": pending == 0 && len(errs) == 0, "pending": pending, "errors": errs}, nil
}
