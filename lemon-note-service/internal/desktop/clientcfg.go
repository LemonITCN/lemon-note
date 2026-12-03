package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
)

// client.json（docs/desktop.md §14.7）：客户端设置、窗口与标签布局、最近打开的仓库。不含任何密钥。

type clientFile struct {
	Version  int            `json:"version"`
	Settings map[string]any `json:"settings"`
}

type clientConfig struct {
	path string
	mu   sync.Mutex
	f    clientFile
}

// 自由存放的设置键：界面自己的布局、标签、快捷键改动等，核心不解析内容，合并时只合并第一层（值为 null 删除该键）。
var freeformSettings = map[string]bool{"layouts": true, "ui": true, "shortcuts": true, "mcp_ports": true}

// 强调色（与网页版 tokens.css 一致，§14.3）。
var accentNames = []string{"blue", "green", "purple", "orange", "pink", "lemon", "graphite"}

func defaultSettings() map[string]any {
	return map[string]any{
		"lang":  "",       // "" 跟随系统 | zh-CN | en
		"theme": "system", // system | light | dark
		"appearance": map[string]any{
			"accent":         "blue",
			"density":        "comfortable", // compact | comfortable | spacious
			"font":           "default",     // default | serif | mono
			"font_size":      16.0,
			"reduce_motion":  false,
			"ui_font_family": "",
		},
		"editor": map[string]any{
			"spellcheck":         true,
			"auto_pair":          true,
			"smart_lists":        true,
			"tab_indent":         true,
			"show_block_handles": true,
			"default_full_width": false,
		},
		"close_action":   "",          // "" 按平台默认 | quit | dock | menubar | tray
		"startup_open":   "last_tabs", // last_tabs | daily | page
		"startup_page":   "",          // startup_open = page 时：{ws}:{page_id}
		"mcp_port":       47310.0,     // 本机 MCP 起始端口（§7.7）
		"update_channel": "stable",    // stable | beta | off
		"check_update":   true,
		"recent_vaults":  []any{},          // 最近打开的仓库路径（新的在前）
		"layouts":        map[string]any{}, // 各工作区的标签与分屏（界面自己的格式）
		"shortcuts":      map[string]any{}, // 用户改过的快捷键：命令 id → 快捷键（空串表示取消）
		"ui":             map[string]any{},
		"mcp_ports":      map[string]any{}, // 工作区 id → 实际使用的端口（核心写）
	}
}

const maxSettingsBytes = 4 << 20

func loadClientConfig(path string) (*clientConfig, error) {
	c := &clientConfig{path: path, f: clientFile{Version: 1, Settings: defaultSettings()}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	var f clientFile
	if err := json.Unmarshal(b, &f); err != nil {
		// 文件坏了：留一份备份，从默认值开始（不能因为设置文件坏了就打不开客户端）
		_ = os.Rename(path, path+".broken")
		return c, fmt.Errorf("client.json 格式错误，已改名为 client.json.broken 并使用默认设置：%w", err)
	}
	merged := defaultSettings()
	mergeSettings(merged, f.Settings)
	if err := validateSettings(merged, ""); err != nil {
		merged = defaultSettings()
	}
	c.f.Settings = merged
	return c, nil
}

func (c *clientConfig) saveLocked() error {
	b, err := json.MarshalIndent(c.f, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(c.path, b, 0o600)
}

// settings 返回设置的副本。
func (c *clientConfig) settings() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return deepCopy(c.f.Settings).(map[string]any)
}

// get 读一个顶层设置（副本）。
func (c *clientConfig) get(key string) any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return deepCopy(c.f.Settings[key])
}

// setSettings 部分更新：对象逐字段合并（自由键只合并第一层），数组整体替换，null 恢复默认。
func (c *clientConfig) setSettings(patch map[string]any, ui string) (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := deepCopy(c.f.Settings).(map[string]any)
	mergeSettings(next, deepCopy(patch).(map[string]any))
	if err := validateSettings(next, ui); err != nil {
		return nil, err
	}
	if b, _ := json.Marshal(next); len(b) > maxSettingsBytes {
		return nil, badRequest("设置内容太大（超过 %d MB）", maxSettingsBytes>>20)
	}
	old := c.f.Settings
	c.f.Settings = next
	if err := c.saveLocked(); err != nil {
		c.f.Settings = old
		return nil, err
	}
	return deepCopy(next).(map[string]any), nil
}

// addRecentVault 把仓库路径放到最近列表最前面（最多 20 个）。
func (c *clientConfig) addRecentVault(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	list, _ := c.f.Settings["recent_vaults"].([]any)
	out := []any{path}
	for _, v := range list {
		if s, _ := v.(string); s != "" && s != path {
			out = append(out, s)
		}
	}
	if len(out) > 20 {
		out = out[:20]
	}
	c.f.Settings["recent_vaults"] = out
	_ = c.saveLocked()
}

func mergeSettings(dst, patch map[string]any) {
	defs := defaultSettings()
	for k, v := range patch {
		if v == nil {
			if d, ok := defs[k]; ok {
				dst[k] = d
			} else {
				delete(dst, k)
			}
			continue
		}
		pm, isObj := v.(map[string]any)
		cur, curObj := dst[k].(map[string]any)
		switch {
		case isObj && curObj && freeformSettings[k]:
			for kk, vv := range pm {
				if vv == nil {
					delete(cur, kk)
				} else {
					cur[kk] = vv
				}
			}
		case isObj && curObj:
			mergeSettings(cur, pm)
		default:
			dst[k] = v
		}
	}
}

// validateSettings 校验已知字段（未知的顶层键原样保存，方便各端存自己的东西）。
func validateSettings(s map[string]any, ui string) error {
	str := func(m map[string]any, name, k string, allowed ...string) error {
		v, ok := m[k].(string)
		if !ok {
			return badRequest("设置项 %s 应为字符串", name)
		}
		if len(allowed) == 0 {
			return nil
		}
		for _, a := range allowed {
			if v == a {
				return nil
			}
		}
		return badRequest("设置项 %s 的值不正确：%s", name, v)
	}
	if err := str(s, "lang", "lang", "", "zh-CN", "en"); err != nil {
		return err
	}
	if err := str(s, "theme", "theme", "system", "light", "dark"); err != nil {
		return err
	}
	closeOK := []string{"", "quit", "dock", "menubar", "tray"}
	switch ui {
	case "macos":
		closeOK = []string{"", "quit", "dock", "menubar"}
	case "windows", "linux":
		closeOK = []string{"", "quit", "tray"}
	}
	if err := str(s, "close_action", "close_action", closeOK...); err != nil {
		return err
	}
	if err := str(s, "startup_open", "startup_open", "last_tabs", "daily", "page"); err != nil {
		return err
	}
	if err := str(s, "startup_page", "startup_page"); err != nil {
		return err
	}
	if err := str(s, "update_channel", "update_channel", "stable", "beta", "off"); err != nil {
		return err
	}
	if _, ok := s["check_update"].(bool); !ok {
		return badRequest("设置项 check_update 应为 true 或 false")
	}
	port, ok := toFloat(s["mcp_port"])
	if !ok || port < 1024 || port > 65535 || port != math.Trunc(port) {
		return badRequest("设置项 mcp_port 应为 1024–65535 的整数")
	}
	s["mcp_port"] = port
	if rv, ok := s["recent_vaults"].([]any); !ok {
		return badRequest("设置项 recent_vaults 应为数组")
	} else if len(rv) > 20 {
		s["recent_vaults"] = rv[:20]
	}
	for _, k := range []string{"appearance", "editor", "layouts", "shortcuts", "ui", "mcp_ports"} {
		if _, ok := s[k].(map[string]any); !ok {
			return badRequest("设置项 %s 应为对象", k)
		}
	}
	ap := s["appearance"].(map[string]any)
	if err := str(ap, "appearance.accent", "accent", accentNames...); err != nil {
		return err
	}
	if err := str(ap, "appearance.density", "density", "compact", "comfortable", "spacious"); err != nil {
		return err
	}
	if err := str(ap, "appearance.font", "font", "default", "serif", "mono"); err != nil {
		return err
	}
	if err := str(ap, "appearance.ui_font_family", "ui_font_family"); err != nil {
		return err
	}
	if v, ok := toFloat(ap["font_size"]); !ok || v < 10 || v > 32 {
		return badRequest("设置项 appearance.font_size 应为 10–32 的数字")
	} else {
		ap["font_size"] = v
	}
	if _, ok := ap["reduce_motion"].(bool); !ok {
		return badRequest("设置项 appearance.reduce_motion 应为 true 或 false")
	}
	ed := s["editor"].(map[string]any)
	for _, k := range []string{"spellcheck", "auto_pair", "smart_lists", "tab_indent", "show_block_handles", "default_full_width"} {
		if _, ok := ed[k].(bool); !ok {
			return badRequest("设置项 editor.%s 应为 true 或 false", k)
		}
	}
	for k, v := range s["shortcuts"].(map[string]any) {
		if _, ok := v.(string); !ok {
			return badRequest("快捷键 %s 应为字符串", k)
		}
	}
	return nil
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

// deepCopy 复制 JSON 形式的值（map / 切片 / 标量）。
func deepCopy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, vv := range x {
			m[k] = deepCopy(vv)
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, vv := range x {
			out[i] = deepCopy(vv)
		}
		return out
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
		return x.String()
	}
	return v
}

// normalizeLang 界面语言只有 zh-CN 与 en：中文（zh、zh-Hans、zh_CN …）用 zh-CN，其余用 en。
func normalizeLang(s string) string {
	l := strings.ToLower(strings.TrimSpace(s))
	switch {
	case l == "":
		return ""
	case strings.HasPrefix(l, "zh"):
		return "zh-CN"
	}
	return "en"
}
