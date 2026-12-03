package desktop

import (
	"context"
	"encoding/json"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render"
	"sort"
	"strings"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/version"
)

// injectedMethods 由公共引擎（internal/render、internal/editcore）提供的方法名（docs/desktop.md §11、§12）。
// 没有接上时回 not_implemented，方便三端在公共引擎合并前联调其他部分。
var injectedMethods = []string{
	"edit.apply", "edit.paste", "edit.copy", "edit.slash_items", "edit.trigger", "edit.offsets", "edit.leaves", "edit.config",
	"edit.html_to_blocks", "edit.merge3",
	"md.parse", "md.render",
	"render.mermaid", "render.graphviz", "render.math", "render.chart", "render.mindmap", "render.whiteboard", "render.graph", "render.icon_bitmap",
	"render.chart_svg", "render.scene_svg", "render.scene_png", "render.markdown", "selftest.samples",
	"mindmap.edit", "whiteboard.edit", "whiteboard.hit",
	"code.tokens", "core.icons", "core.palette",
}

func notImplemented(name string) Handler {
	return func(ctx context.Context, p json.RawMessage) (any, error) {
		return nil, Errf(CodeNotImplemented, "这个构建没有接上公共引擎（%s）", name)
	}
}

func (c *Core) registerMethods() {
	m := map[string]Handler{}
	for _, name := range injectedMethods {
		m[name] = notImplemented(name)
	}
	for name, h := range c.opts.Methods {
		if h != nil {
			if diskCachedRender[name] && c.rcache != nil {
				h = c.rcache.wrap(name, h)
			}
			m[name] = h
		}
	}
	builtin := map[string]Handler{
		"core.hello":             c.mHello,
		"core.strings":           c.mStrings,
		"core.settings.get":      c.mSettingsGet,
		"core.settings.set":      c.mSettingsSet,
		"core.set_theme":         c.mSetTheme,
		"core.logs":              c.mLogs,
		"qr.encode":              mQREncode,
		"edit.text":              c.mEditText,
		"page.open":              c.mPageOpen,
		"ws.send":                c.mWSSend,
		"agent.watch":            c.mAgentWatch,
		"agent.unwatch":          c.mAgentUnwatch,
		"api.save":               c.mAPISave,
		"server.change_password": c.mServerChangePassword,
		"page.close":             c.mPageClose,
		"presence.send":          c.mPresenceSend,
		"core.trim_memory":       c.mTrimMemory,
		"sync.flush_all":         c.mSyncFlushAll,
		"cmd.list":               c.mCmdList,

		"ws.list":          c.mWSList,
		"ws.open_vault":    c.mWSOpenVault,
		"ws.add_server":    c.mWSAddServer,
		"ws.activate":      c.mWSActivate,
		"ws.update":        c.mWSUpdate,
		"ws.remove":        c.mWSRemove,
		"ws.host":          c.mWSHost,
		"ws.unhost":        c.mWSUnhost,
		"ws.reveal":        c.mWSReveal,
		"ws.open_external": c.mWSOpenExternal,
		"ws.take_over":     c.mWSTakeOver,

		"server.login":        c.mServerLogin,
		"server.mfa":          c.mServerMFA,
		"server.logout":       c.mServerLogout,
		"server.me":           c.mServerMe,
		"server.trust":        c.mServerTrust,
		"server.totp_setup":   c.mServerTOTPSetup,
		"server.totp_confirm": c.mServerTOTPConfirm,
		"server.spaces":       c.mServerSpaces,
		"server.reconnect":    c.mServerReconnect,

		"api":          c.mAPI,
		"api.upload":   c.mAPIUpload,
		"api.download": c.mAPIDownload,

		"sync.status":  c.mSyncStatus,
		"sync.now":     c.mSyncNow,
		"sync.pause":   c.mSyncPause,
		"sync.resume":  c.mSyncResume,
		"sync.issues":  c.mSyncIssues,
		"sync.resolve": c.mSyncResolve,

		"vault.settings.get":     c.mVaultSettingsGet,
		"vault.settings.set":     c.mVaultSettingsSet,
		"vault.files":            c.mVaultFiles,
		"vault.conflicts":        c.mVaultConflicts,
		"vault.resolve_conflict": c.mVaultResolveConflict,
		"vault.recovery":         c.mVaultRecovery,
		"vault.secret.set":       c.mVaultSecretSet,
		"vault.secret.get":       c.mVaultSecretGet,

		"import.start":             c.mImportStart,
		"import.obsidian_to_vault": c.mImportObsidianToVault,
		"task.list":                c.mTaskList,
		"task.cancel":              c.mTaskCancel,

		"mcp.status":      c.mMCPStatus,
		"mcp.set":         c.mMCPSet,
		"mcp.reset_token": c.mMCPResetToken,

		"graph.get": c.mGraphGet,

		"update.check":    c.mUpdateCheck,
		"update.download": c.mUpdateDownload,
		"update.apply":    c.mUpdateApply,
	}
	for name, h := range builtin {
		if _, dup := c.opts.Methods[name]; dup {
			c.log.Warn("注入的方法与核心内置方法重名，以核心为准", "method", name)
		}
		if desktopOnly[name] {
			h = c.desktopOnlyGuard(name, h)
		}
		m[name] = h
	}
	c.methods = m
}

// methodNames 全部方法名（自测与 core.hello 用）。
func (c *Core) methodNames() []string {
	out := make([]string, 0, len(c.methods))
	for k := range c.methods {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var installKinds = map[string]bool{installAppBundle: true, installInstaller: true, installPortable: true, installDeb: true, installRPM: true,
	installTarball: true, installAppImage: true}

// core.hello {ui, ui_version, os_version, lang, theme, metrics, install_kind?} →
// {version, protocol, data_dir, cache_dir, settings, strings_hash, lang, timezone, workspaces, active_ws, methods, updated?, update_error?}
func (c *Core) mHello(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		UI          string          `json:"ui"`
		UIVersion   string          `json:"ui_version"`
		OSVersion   string          `json:"os_version"`
		Lang        string          `json:"lang"`
		Theme       string          `json:"theme"`
		Metrics     json.RawMessage `json:"metrics"`
		InstallKind string          `json:"install_kind"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	switch in.UI {
	case "macos", "windows", "linux", "":
	case "ios", "android":
		c.mobile.Store(true)
	default:
		return nil, badRequest("ui 只能是 macos、windows、linux、ios、android")
	}
	if in.InstallKind != "" && !installKinds[in.InstallKind] {
		return nil, badRequest("install_kind 只能是 app_bundle、installer、portable、deb、rpm、tarball、appimage（开发版不传）")
	}
	theme := in.Theme
	if theme != "dark" {
		theme = "light"
	}
	c.envMu.Lock()
	c.ui, c.uiVersion, c.osVersion = in.UI, strings.TrimSpace(in.UIVersion), cleanOS(in.OSVersion)
	c.installK = in.InstallKind
	if l := normalizeLang(in.Lang); l != "" {
		c.lang = l
	}
	c.theme = theme
	c.envMu.Unlock()
	render.SetEnv(theme, in.Metrics)
	c.rcache.setMetrics(in.Metrics)
	c.syncRenderAccent()
	if c.opts.SetEnv != nil {
		c.opts.SetEnv(theme, in.Metrics)
	}
	lang := c.effectiveLang()
	ss, err := c.strs.get(lang, in.UI)
	if err != nil {
		return nil, err
	}
	c.log.Info("界面已连接", "ui", in.UI, "ui_version", in.UIVersion, "lang", lang, "install_kind", in.InstallKind)
	tz, guessed := localTimezone()
	list, active := c.ws.list()
	out := map[string]any{"version": version.Version, "protocol": Protocol, "data_dir": c.dataDir, "cache_dir": c.cacheDir,
		"settings": c.client.settings(), "strings_hash": ss.Hash, "lang": lang, "ui": in.UI, "install_kind": in.InstallKind,
		"timezone": tz, "timezone_guessed": guessed, "mobile": c.isMobile(), "workspaces": c.wsViews(ctx, list), "active_ws": active, "methods": c.methodNames()}
	c.updater.helloFields(out)
	return out, nil
}

// cleanOS 用在 User-Agent 里的系统版本：只留可见 ASCII，限制长度。
func cleanOS(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '(' || r == ')' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

// core.strings {lang} → {lang, strings, hash}
func (c *Core) mStrings(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Lang string `json:"lang"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	lang := normalizeLang(in.Lang)
	if lang == "" {
		lang = c.effectiveLang()
	}
	ss, err := c.strs.get(lang, c.uiName())
	if err != nil {
		return nil, err
	}
	return map[string]any{"lang": lang, "strings": ss.Strings, "hash": ss.Hash}, nil
}

// core.settings.get {} → 客户端设置
func (c *Core) mSettingsGet(ctx context.Context, p json.RawMessage) (any, error) {
	return c.client.settings(), nil
}

// core.settings.set {部分字段} → 合并后的完整设置
func (c *Core) mSettingsSet(ctx context.Context, p json.RawMessage) (any, error) {
	var patch map[string]any
	if err := bind(p, &patch); err != nil {
		return nil, err
	}
	out, err := c.client.setSettings(patch, c.uiName())
	if err == nil {
		c.syncRenderAccent() // 换了强调色：公共引擎没给 accent 的方法（core.palette 等）跟着换
	}
	return out, err
}

// syncRenderAccent 把客户端设置里的强调色（appearance.accent）交给公共引擎。
func (c *Core) syncRenderAccent() {
	if ap, ok := c.client.get("appearance").(map[string]any); ok {
		if a, _ := ap["accent"].(string); a != "" {
			render.SetAccent(a)
		}
	}
}

// core.set_theme {theme, metrics?} → {}
func (c *Core) mSetTheme(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Theme   string          `json:"theme"`
		Metrics json.RawMessage `json:"metrics"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	theme := in.Theme
	if theme != "dark" {
		theme = "light"
	}
	c.envMu.Lock()
	c.theme = theme
	c.envMu.Unlock()
	render.SetEnv(theme, in.Metrics)
	c.rcache.setMetrics(in.Metrics)
	if c.opts.SetEnv != nil {
		c.opts.SetEnv(theme, in.Metrics)
	}
	return map[string]any{}, nil
}

// core.logs {tail?, follow?} → {lines}
func (c *Core) mLogs(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Tail   int   `json:"tail"`
		Follow *bool `json:"follow"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.Tail <= 0 || in.Tail > ringSize {
		in.Tail = 200
	}
	if in.Follow != nil {
		c.logRing.follow.Store(*in.Follow)
	}
	return map[string]any{"lines": c.logRing.tail(in.Tail), "data_dir": c.dataDir, "at": time.Now().UnixMilli()}, nil
}
