package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// core.palette（docs/desktop.md §12.2、§14.3）：浅 / 深两套 × 7 种强调色的全部颜色令牌，与网页版
// lemon-note-console/src/styles/tokens.css、editor.css（代码着色）一致（palette_test.go 逐项核对）。
// 返回扁平对象：键是令牌名（去掉 -- 前缀），值是 #rrggbb 或 #rrggbbaa；阴影令牌是 CSS 原文。

var paletteBase = map[string]map[string]string{
	"light": {
		"bg": "#ffffff", "bg-elev": "#ffffff", "bg-soft": "#f8f8f7", "bg-sunken": "#f2f1ee",
		"bg-hover": "rgba(55, 53, 47, .06)", "bg-active": "rgba(55, 53, 47, .1)",
		"text": "#2b2b2a", "text-2": "#64635f", "text-3": "#9a9994", "text-inverse": "#ffffff",
		"border": "rgba(55, 53, 47, .1)", "border-strong": "rgba(55, 53, 47, .18)", "overlay": "rgba(15, 15, 15, .38)",
		"danger": "#d44c47", "danger-bg": "rgba(212, 76, 71, .1)", "success": "#2f8a5b", "warning": "#c27c0e",
		"code-bg": "rgba(135, 131, 120, .14)", "code-text": "#c4554d",
		"c-gray": "#787774", "c-brown": "#9f6b53", "c-orange": "#d9730d", "c-yellow": "#cb912f", "c-green": "#448361",
		"c-blue": "#337ea9", "c-purple": "#9065b0", "c-pink": "#c14c8a", "c-red": "#d44c47",
		"cb-gray": "#f1f1ef", "cb-brown": "#f4eeee", "cb-orange": "#fbecdd", "cb-yellow": "#fbf3db", "cb-green": "#edf3ec",
		"cb-blue": "#e7f3f8", "cb-purple": "#f4f0f7", "cb-pink": "#f9eef3", "cb-red": "#fdebec",
		"syntax.keyword": "#b5408a", "syntax.string": "#2f8a5b", "syntax.number": "#c05a17", "syntax.function": "#2f6fde",
		"syntax.type": "#b5408a", "syntax.comment": "#9a9994", "syntax.operator": "#2b2b2a", "syntax.punct": "#64635f", "syntax.variable": "#7b5bd6",
	},
	"dark": {
		"bg": "#191919", "bg-elev": "#252525", "bg-soft": "#202020", "bg-sunken": "#161616",
		"bg-hover": "rgba(255, 255, 255, .055)", "bg-active": "rgba(255, 255, 255, .09)",
		"text": "#e6e6e3", "text-2": "#a3a29e", "text-3": "#73726e", "text-inverse": "#191919",
		"border": "rgba(255, 255, 255, .09)", "border-strong": "rgba(255, 255, 255, .16)", "overlay": "rgba(0, 0, 0, .55)",
		"danger": "#e66a64", "danger-bg": "rgba(230, 106, 100, .14)", "success": "#4fb37f", "warning": "#e0a53a",
		"code-bg": "rgba(135, 131, 120, .2)", "code-text": "#e8837b",
		"c-gray": "#9b9b9b", "c-brown": "#ba856f", "c-orange": "#c77d48", "c-yellow": "#ca9849", "c-green": "#529e72",
		"c-blue": "#5e87c9", "c-purple": "#9d68d3", "c-pink": "#d15796", "c-red": "#df5452",
		"cb-gray": "#2f2f2f", "cb-brown": "#4a3229", "cb-orange": "#5c3b23", "cb-yellow": "#56452f", "cb-green": "#243d30",
		"cb-blue": "#143a4e", "cb-purple": "#3c2d49", "cb-pink": "#4e2c3c", "cb-red": "#522e2a",
		"syntax.keyword": "#e480c2", "syntax.string": "#7ccf9f", "syntax.number": "#f0a46b", "syntax.function": "#7aa7f0",
		"syntax.type": "#e480c2", "syntax.comment": "#73726e", "syntax.operator": "#e6e6e3", "syntax.punct": "#a3a29e", "syntax.variable": "#b39af0",
	},
}

var paletteShadow = map[string]map[string]string{
	"light": {
		"shadow-pop":  "0 0 0 1px rgba(15, 15, 15, .05), 0 3px 6px rgba(15, 15, 15, .08), 0 9px 24px rgba(15, 15, 15, .14)",
		"shadow-soft": "0 1px 2px rgba(15, 15, 15, .06)",
	},
	"dark": {
		"shadow-pop":  "0 0 0 1px rgba(255, 255, 255, .06), 0 3px 6px rgba(0, 0, 0, .3), 0 9px 24px rgba(0, 0, 0, .45)",
		"shadow-soft": "0 1px 2px rgba(0, 0, 0, .3)",
	},
}

// 强调色（accent、accent-hover、accent-soft）；graphite 深色另有一套。
var paletteAccent = map[string][3]string{
	"blue":     {"#2f6fde", "#2a62c4", "rgba(47, 111, 222, .12)"},
	"green":    {"#2f8a5b", "#287a50", "rgba(47, 138, 91, .13)"},
	"purple":   {"#7b5bd6", "#6c4ec4", "rgba(123, 91, 214, .13)"},
	"orange":   {"#d9730d", "#c2660b", "rgba(217, 115, 13, .13)"},
	"pink":     {"#c94f8b", "#b4457c", "rgba(201, 79, 139, .13)"},
	"lemon":    {"#b59a12", "#9f870f", "rgba(181, 154, 18, .15)"},
	"graphite": {"#4a4a48", "#3a3a38", "rgba(74, 74, 72, .13)"},
}

var paletteAccentDarkGraphite = [3]string{"#c9c9c5", "#e0e0dc", "rgba(201, 201, 197, .14)"}

// cssColor 把 #rgb / #rrggbb / rgba(r, g, b, a) 统一成 #rrggbb 或 #rrggbbaa。
func cssColor(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "#") {
		return strings.ToLower(s)
	}
	if strings.HasPrefix(s, "rgba(") || strings.HasPrefix(s, "rgb(") {
		inner := s[strings.IndexByte(s, '(')+1 : strings.LastIndexByte(s, ')')]
		parts := strings.Split(inner, ",")
		if len(parts) < 3 {
			return s
		}
		var out [4]int
		out[3] = 255
		for i, p := range parts {
			f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
			if err != nil {
				return s
			}
			if i == 3 {
				out[3] = int(math.Round(f * 255))
			} else if i < 3 {
				out[i] = int(f)
			}
		}
		if out[3] == 255 {
			return fmt.Sprintf("#%02x%02x%02x", out[0], out[1], out[2])
		}
		return fmt.Sprintf("#%02x%02x%02x%02x", out[0], out[1], out[2], out[3])
	}
	return s
}

// Palette 一套颜色（theme：light | dark；accent：blue | green | purple | orange | pink | lemon | graphite）。
func Palette(theme, accent string) map[string]any {
	if theme != "dark" {
		theme = "light"
	}
	ac, ok := paletteAccent[accent]
	if !ok {
		accent, ac = "blue", paletteAccent["blue"]
	}
	if theme == "dark" && accent == "graphite" {
		ac = paletteAccentDarkGraphite
	}
	out := map[string]any{"theme": theme, "accent_name": accent}
	for k, v := range paletteBase[theme] {
		out[k] = cssColor(v)
	}
	for k, v := range paletteShadow[theme] {
		out[k] = v
	}
	out["accent"], out["accent-hover"], out["accent-soft"] = cssColor(ac[0]), cssColor(ac[1]), cssColor(ac[2])
	// 选区（文本编辑视图用）：强调色淡底
	out["selection"] = cssColor(ac[2])
	return out
}

// core.palette {theme?, accent?} → 扁平颜色表（theme 缺省取 hello / set_theme 的主题，accent 缺省取设置）。
func (c *Core) mPalette(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Theme  string `json:"theme"`
		Accent string `json:"accent"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.Theme == "" {
		c.envMu.Lock()
		in.Theme = c.theme
		c.envMu.Unlock()
	}
	if in.Accent == "" {
		if ap, ok := c.client.get("appearance").(map[string]any); ok {
			in.Accent, _ = ap["accent"].(string)
		}
	}
	return Palette(in.Theme, in.Accent), nil
}
