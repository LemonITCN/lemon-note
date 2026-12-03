package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/vault"
)

// 工作区方法（docs/desktop.md §4.2、§5）。

// wsView 是 ws.list 返回的一个工作区：持久化字段 + 运行时字段（state、sync、spaces）。
type wsView struct {
	wsItem
	State  string `json:"state"`
	Error  *Error `json:"error,omitempty"`
	Sync   any    `json:"sync,omitempty"`
	Spaces any    `json:"spaces,omitempty"`
	MCPOn  bool   `json:"mcp_enabled"`
	Exists *bool  `json:"exists,omitempty"` // 本地仓库文件夹是否还在
	// Server 服务器工作区的连接状态（与 server.state 事件同形，§4.2）
	Server *serverView `json:"server,omitempty"`
}

func (c *Core) wsView(ctx context.Context, it wsItem) wsView {
	st, err := c.engineState(it.ID)
	if it.Kind == wsServer && st == engClosed {
		if vw, ok := c.coverOf(it); ok {
			st, err = c.engineState(vw.ID)
		}
	}
	v := wsView{wsItem: it, State: st, MCPOn: it.MCP}
	if err != nil {
		v.Error = toRPCError(err)
	}
	switch it.Kind {
	case wsVault:
		_, serr := os.Stat(it.Path)
		ex := serr == nil
		v.Exists = &ex
	case wsServer:
		v.Sync = c.syncStatus(it)
		v.Spaces = c.serverSpacesSummary(it)
		sv := c.serverViewOf(it, "", "")
		v.Server = &sv
	}
	return v
}

func (c *Core) wsViews(ctx context.Context, items []wsItem) []wsView {
	out := make([]wsView, 0, len(items))
	for _, it := range items {
		out = append(out, c.wsView(ctx, it))
	}
	return out
}

// ws.list {} → {workspaces, active}
func (c *Core) mWSList(ctx context.Context, p json.RawMessage) (any, error) {
	list, active := c.ws.list()
	return map[string]any{"workspaces": c.wsViews(ctx, list), "active": active}, nil
}

// ws.open_vault {path, create?, take_over?, activate?} → {ws}
//
// 打开或新建本地仓库：已在列表里就直接用那个工作区；文件夹是 Obsidian 库且没有 .lemon/ 时回 obsidian_vault；
// 被另一台机器占用时回 vault_locked（extra.hostname），界面确认后带 take_over 再调一次即接管。
// create = false 时文件夹必须存在；create = true 时不存在就新建。默认打开后设为当前工作区（activate: false 不切换）。
func (c *Core) mWSOpenVault(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Path     string `json:"path"`
		Create   bool   `json:"create"`
		TakeOver bool   `json:"take_over"`
		Name     string `json:"name"`
		Activate *bool  `json:"activate"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	path := strings.TrimSpace(in.Path)
	if path == "" || !filepath.IsAbs(path) {
		return nil, badRequest("path 必须是绝对路径")
	}
	path = filepath.Clean(path)
	st, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist) && in.Create:
		if err := os.MkdirAll(path, 0o755); err != nil {
			return nil, Errf(CodeIOError, "无法创建文件夹：%v", err)
		}
	case errors.Is(err, os.ErrNotExist):
		return nil, Errf(CodeVaultInvalid, "文件夹不存在：%s", path)
	case err != nil:
		return nil, Errf(CodeIOError, "%v", err)
	case !st.IsDir():
		return nil, Errf(CodeVaultInvalid, "%s 不是文件夹", path)
	}
	if vault.IsObsidian(path) {
		return nil, &Error{Code: CodeObsidianVault, Message: "这是一个 Obsidian 库，请用「导入 Obsidian 库」转换成 Lemon Note 仓库", Extra: map[string]any{"path": path}}
	}
	it, ok := c.ws.findVault(path)
	if !ok {
		// 托管后的仓库与云端工作区合并成一个条目（§8.4）
		if sv, ok2 := c.ws.findFolder(path); ok2 {
			it, ok = sv, true
		}
	}
	if !ok {
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = vaultName(path)
		}
		it, err = c.ws.add(wsItem{Kind: wsVault, Name: name, Path: path})
		if err != nil {
			return nil, err
		}
	}
	if it.Kind == wsVault {
		if _, err := c.openVaultEngine(ctx, it, in.TakeOver); err != nil {
			if !ok {
				// 新加进列表的仓库没打开成功：从列表拿掉，免得留下一个打不开的条目（占用时保留，方便接管）
				var e *Error
				if !errors.As(err, &e) || e.Code != CodeVaultLocked {
					_ = c.ws.remove(it.ID)
				}
			}
			return nil, err
		}
		c.client.addRecentVault(path)
	}
	if in.Activate == nil || *in.Activate {
		if err := c.ws.setActive(it.ID); err != nil {
			return nil, err
		}
	}
	it, _ = c.ws.get(it.ID)
	return map[string]any{"ws": c.wsView(ctx, it)}, nil
}

// ws.take_over {ws} → {ws}：接管被另一台机器占用的仓库（界面在 vault_locked 提示后确认）。
func (c *Core) mWSTakeOver(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, ok := c.ws.get(in.WS)
	if !ok || it.Kind != wsVault {
		return nil, Errf(CodeWSUnknown, "没有这个本地仓库")
	}
	if _, err := c.openVaultEngine(ctx, it, true); err != nil {
		return nil, err
	}
	return map[string]any{"ws": c.wsView(ctx, it)}, nil
}

// ws.activate {ws} → {}：切换当前工作区（启动它的引擎；启动失败时仍切换，错误经 ws.state 告诉界面）。
func (c *Core) mWSActivate(ctx context.Context, p json.RawMessage) (any, error) {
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
	prev := c.ws.active()
	if err := c.ws.setActive(it.ID); err != nil {
		return nil, err
	}
	// 刚切走的工作区从现在开始计空闲时间
	if prev != "" && prev != it.ID {
		c.engMu.Lock()
		if s := c.engines[prev]; s != nil {
			s.touch()
		}
		c.engMu.Unlock()
	}
	switch it.Kind {
	case wsVault:
		if _, err := c.openVaultEngine(ctx, it, false); err != nil {
			return map[string]any{"error": toRPCError(err)}, nil
		}
	case wsServer:
		c.activateServer(ctx, it)
	}
	return map[string]any{}, nil
}

// ws.update {ws, name?, icon?, cache_mode?, folder?, cache_limit_mb?} → {ws}
func (c *Core) mWSUpdate(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS           string          `json:"ws"`
		Name         *string         `json:"name"`
		Icon         json.RawMessage `json:"icon"`
		CacheMode    *string         `json:"cache_mode"`
		Folder       *string         `json:"folder"`
		CacheLimitMB json.RawMessage `json:"cache_limit_mb"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	old, ok := c.ws.get(in.WS)
	if !ok {
		return nil, Errf(CodeWSUnknown, "没有这个工作区")
	}
	it, err := c.ws.update(in.WS, func(it *wsItem) error {
		if in.Name != nil {
			n := strings.TrimSpace(*in.Name)
			if n == "" {
				return badRequest("名称不能为空")
			}
			it.Name = n
		}
		if len(in.Icon) > 0 {
			if string(in.Icon) == "null" {
				it.Icon = nil
			} else {
				var s string
				if json.Unmarshal(in.Icon, &s) != nil {
					return badRequest("icon 应为字符串或 null")
				}
				it.Icon = &s
			}
		}
		if it.Kind == wsServer {
			if in.CacheMode != nil {
				if *in.CacheMode != "full" && *in.CacheMode != "ondemand" {
					return badRequest("cache_mode 只能是 full 或 ondemand")
				}
				it.CacheMode = *in.CacheMode
			}
			if in.Folder != nil {
				f := strings.TrimSpace(*in.Folder)
				if f != "" && !filepath.IsAbs(f) {
					return badRequest("folder 必须是绝对路径")
				}
				it.Folder = f
			}
			if it.CacheMode == "full" && it.Folder == "" {
				return badRequest("完整副本模式需要选择一个本机文件夹")
			}
			if len(in.CacheLimitMB) > 0 {
				if string(in.CacheLimitMB) == "null" {
					it.CacheLimitMB = nil
				} else {
					var n int64
					if json.Unmarshal(in.CacheLimitMB, &n) != nil || n < 64 {
						return badRequest("cache_limit_mb 应为不小于 64 的整数，或 null 表示不限")
					}
					it.CacheLimitMB = &n
				}
			}
		} else if in.CacheMode != nil || in.Folder != nil || len(in.CacheLimitMB) > 0 {
			return badRequest("本地仓库没有缓存模式")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if it.Kind == wsServer && (old.CacheMode != it.CacheMode || old.Folder != it.Folder) {
		c.cacheModeChanged(old, it)
	}
	return map[string]any{"ws": c.wsView(ctx, it)}, nil
}

// ws.remove {ws, delete_files?} → {}
//
// 从列表移除；本地仓库文件默认不删（delete_files = true 时把仓库文件夹移进系统回收站）。
// 云端副本还有未上传的改动时回 pending_changes（extra.count），界面确认后带 force 再调。
func (c *Core) mWSRemove(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS          string `json:"ws"`
		DeleteFiles bool   `json:"delete_files"`
		Force       bool   `json:"force"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, ok := c.ws.get(in.WS)
	if !ok {
		return nil, Errf(CodeWSUnknown, "没有这个工作区")
	}
	if it.Kind == wsServer && !in.Force {
		if n := c.pendingCount(it.ID); n > 0 {
			return nil, &Error{Code: CodePendingChanges, Message: "还有改动没有上传到服务器", Extra: map[string]any{"count": n}}
		}
	}
	c.setMCP(it.ID, false)
	c.closeEngine(it.ID, "remove")
	c.forgetServer(it)
	if err := c.ws.remove(it.ID); err != nil {
		return nil, err
	}
	if in.DeleteFiles {
		target := it.Path
		if it.Kind == wsServer {
			target = it.Folder
			if it.CacheMode == "ondemand" {
				target = filepath.Join(c.dataDir, replicasDirName, it.ID)
			}
		}
		if target != "" {
			if err := vault.MoveToTrash(target); err != nil {
				return nil, Errf(CodeIOError, "移到回收站失败：%v", err)
			}
		}
	} else if it.Kind == wsServer && it.CacheMode == "ondemand" {
		_ = os.RemoveAll(filepath.Join(c.dataDir, replicasDirName, it.ID))
	}
	return map[string]any{}, nil
}

// resolvePath 把 {ws, page_id?|path?} 换成本机路径：page_id 取页面文件（文件夹页取文件夹），path 是仓库内相对路径。
func (c *Core) resolvePath(ctx context.Context, ws, pageID, rel string) (string, error) {
	it, ok := c.ws.get(ws)
	if !ok {
		return "", Errf(CodeWSUnknown, "没有这个工作区")
	}
	root := it.Path
	if it.Kind == wsServer {
		root = it.Folder
	}
	if root == "" {
		return "", badRequest("这个工作区没有本机文件夹")
	}
	if pageID != "" {
		v, _, err := c.vaultOf(ctx, ws)
		if err != nil {
			return "", err
		}
		p, ok := v.PagePath(pageID)
		if !ok {
			return "", Errf("not_found", "页面没有对应的文件")
		}
		return filepath.Join(root, filepath.FromSlash(p)), nil
	}
	if rel == "" {
		return root, nil
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", badRequest("path 必须是仓库内的相对路径")
	}
	return filepath.Join(root, clean), nil
}

// ws.reveal {ws, page_id?|path?} → {path}：在访达 / 资源管理器 / 文件管理器里显示。
func (c *Core) mWSReveal(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS     string `json:"ws"`
		PageID string `json:"page_id"`
		Path   string `json:"path"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	path, err := c.resolvePath(ctx, in.WS, in.PageID, in.Path)
	if err != nil {
		return nil, err
	}
	if err := revealInFileManager(path); err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	return map[string]any{"path": path}, nil
}

// ws.open_external {ws, page_id?|path?} → {path}：用系统默认程序打开。
func (c *Core) mWSOpenExternal(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS     string `json:"ws"`
		PageID string `json:"page_id"`
		Path   string `json:"path"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	path, err := c.resolvePath(ctx, in.WS, in.PageID, in.Path)
	if err != nil {
		return nil, err
	}
	if err := openWithDefault(path); err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	return map[string]any{"path": path}, nil
}
