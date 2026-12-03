package theme

import "strings"

// 设计令牌（docs/desktop.md §14.3）：与网页版 lemon-note-console/src/styles/tokens.css 逐项对应，键名就是 CSS 变量名去掉
// 前面的 --（例如 bg-soft、text-2、c-blue、cb-blue、accent-soft）。rgba(…) 一律换成 #rrggbbaa（透明度 × 255 四舍五入）。
//
// core.palette 的返回里同时有：
//   - 这些令牌（带连字符的键）；
//   - Lemi 同名的语义键（accent、text_secondary、bg_alt 等，带下划线），从 lemi-desktop 复制来的界面代码直接可用；
//   - syntax.<类别>：代码着色 8 类（§12.6）的颜色；syntax.comment_italic 为 true 表示注释用斜体（同网页版）；
//   - chart.*：图表配色；
//   - shadow-pop、shadow-soft：阴影层数组 [{x, y, blur, spread, color}]，从下往上叠画。

type accentSet struct{ name, accent, hover, soft string }

// accents 是 7 种强调色（tokens.css 的 html[data-accent=…]）；graphite 在深色下另有一套。
var accents = map[string]accentSet{
	"blue":     {"blue", "#2f6fde", "#2a62c4", "#2f6fde1f"},
	"green":    {"green", "#2f8a5b", "#287a50", "#2f8a5b21"},
	"purple":   {"purple", "#7b5bd6", "#6c4ec4", "#7b5bd621"},
	"orange":   {"orange", "#d9730d", "#c2660b", "#d9730d21"},
	"pink":     {"pink", "#c94f8b", "#b4457c", "#c94f8b21"},
	"lemon":    {"lemon", "#b59a12", "#9f870f", "#b59a1226"},
	"graphite": {"graphite", "#4a4a48", "#3a3a38", "#4a4a4821"},
}

var graphiteDark = accentSet{"graphite", "#c9c9c5", "#e0e0dc", "#c9c9c524"}

// AccentNames 是强调色名字（界面「外观」里的顺序）。
var AccentNames = []string{"blue", "green", "purple", "orange", "pink", "lemon", "graphite"}

func accentOf(name string, dark bool) accentSet {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "graphite" && dark {
		return graphiteDark
	}
	if a, ok := accents[name]; ok {
		return a
	}
	return accents["blue"]
}

// Shadow 是一层阴影（CSS box-shadow 的一项）。
type Shadow struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Blur   float64 `json:"blur"`
	Spread float64 `json:"spread"`
	Color  string  `json:"color"`
}

var lightTokens = map[string]string{
	"bg": "#ffffff", "bg-elev": "#ffffff", "bg-soft": "#f8f8f7", "bg-sunken": "#f2f1ee",
	"bg-hover": "#37352f0f", "bg-active": "#37352f1a",
	"text": "#2b2b2a", "text-2": "#64635f", "text-3": "#9a9994", "text-inverse": "#ffffff",
	"border": "#37352f1a", "border-strong": "#37352f2e", "overlay": "#0f0f0f61",
	"danger": "#d44c47", "danger-bg": "#d44c471a", "success": "#2f8a5b", "warning": "#c27c0e",
	"code-bg": "#87837824", "code-text": "#c4554d",
	"c-gray": "#787774", "c-brown": "#9f6b53", "c-orange": "#d9730d", "c-yellow": "#cb912f", "c-green": "#448361",
	"c-blue": "#337ea9", "c-purple": "#9065b0", "c-pink": "#c14c8a", "c-red": "#d44c47",
	"cb-gray": "#f1f1ef", "cb-brown": "#f4eeee", "cb-orange": "#fbecdd", "cb-yellow": "#fbf3db", "cb-green": "#edf3ec",
	"cb-blue": "#e7f3f8", "cb-purple": "#f4f0f7", "cb-pink": "#f9eef3", "cb-red": "#fdebec",
}

var darkTokens = map[string]string{
	"bg": "#191919", "bg-elev": "#252525", "bg-soft": "#202020", "bg-sunken": "#161616",
	"bg-hover": "#ffffff0e", "bg-active": "#ffffff17",
	"text": "#e6e6e3", "text-2": "#a3a29e", "text-3": "#73726e", "text-inverse": "#191919",
	"border": "#ffffff17", "border-strong": "#ffffff29", "overlay": "#0000008c",
	"danger": "#e66a64", "danger-bg": "#e66a6424", "success": "#4fb37f", "warning": "#e0a53a",
	"code-bg": "#87837833", "code-text": "#e8837b",
	"c-gray": "#9b9b9b", "c-brown": "#ba856f", "c-orange": "#c77d48", "c-yellow": "#ca9849", "c-green": "#529e72",
	"c-blue": "#5e87c9", "c-purple": "#9d68d3", "c-pink": "#d15796", "c-red": "#df5452",
	"cb-gray": "#2f2f2f", "cb-brown": "#4a3229", "cb-orange": "#5c3b23", "cb-yellow": "#56452f", "cb-green": "#243d30",
	"cb-blue": "#143a4e", "cb-purple": "#3c2d49", "cb-pink": "#4e2c3c", "cb-red": "#522e2a",
}

var (
	lightShadowPop  = []Shadow{{0, 0, 0, 1, "#0f0f0f0d"}, {0, 3, 6, 0, "#0f0f0f14"}, {0, 9, 24, 0, "#0f0f0f24"}}
	lightShadowSoft = []Shadow{{0, 1, 2, 0, "#0f0f0f0f"}}
	darkShadowPop   = []Shadow{{0, 0, 0, 1, "#ffffff0f"}, {0, 3, 6, 0, "#0000004d"}, {0, 9, 24, 0, "#00000073"}}
	darkShadowSoft  = []Shadow{{0, 1, 2, 0, "#0000004d"}}
)

// ColorNames 是块颜色名（c-* 文字色与 cb-* 背景色的后缀，同网页版颜色菜单的顺序）。
var ColorNames = []string{"gray", "brown", "orange", "yellow", "green", "blue", "purple", "pink", "red"}

// Tokens 返回本主题的全部设计令牌（含强调色 accent、accent-hover、accent-soft 与阴影）。
func (t *Theme) Tokens() map[string]any {
	src := lightTokens
	pop, soft := lightShadowPop, lightShadowSoft
	if t.Dark {
		src = darkTokens
		pop, soft = darkShadowPop, darkShadowSoft
	}
	out := make(map[string]any, len(src)+8)
	for k, v := range src {
		out[k] = v
	}
	out["accent"] = t.Accent
	out["accent-hover"] = t.AccentHover
	out["accent-soft"] = t.AccentSoft
	out["shadow-pop"] = append([]Shadow(nil), pop...)
	out["shadow-soft"] = append([]Shadow(nil), soft...)
	out["syntax.comment_italic"] = true
	return out
}

// Token 取一个颜色令牌（没有返回空串）。
func (t *Theme) Token(name string) string {
	if name == "accent" {
		return t.Accent
	}
	src := lightTokens
	if t.Dark {
		src = darkTokens
	}
	return src[name]
}

// BlockColor 取块颜色名对应的文字色（red）或背景色（red_background）；名字不认识返回空串。
func (t *Theme) BlockColor(name string) string {
	if n, ok := strings.CutSuffix(name, "_background"); ok {
		return t.Token("cb-" + n)
	}
	return t.Token("c-" + name)
}
