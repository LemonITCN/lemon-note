package graphviz

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// colorNone 表示透明（transparent / none / invis）。
const colorNone = "none"

// parseColor 解析 Graphviz 的颜色写法：X11 颜色名（大小写与空格不敏感，可带 /x11/ 前缀）、#rrggbb、#rrggbbaa、
// HSV 三个 0~1 的数（空格或逗号分隔），以及颜色列表 "red:blue" / "red;0.3:blue"（取第一个）。
// 返回 #rrggbb 或 #rrggbbaa；透明返回 colorNone；认不出返回 ok=false。
func parseColor(v string) (string, bool) {
	v = strings.TrimSpace(plainValue(v))
	if v == "" {
		return "", false
	}
	// 颜色列表取第一个（渐变、分段填充简化为单色）
	if i := strings.IndexByte(v, ':'); i >= 0 {
		v = v[:i]
	}
	if i := strings.IndexByte(v, ';'); i >= 0 {
		v = v[:i]
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return "", false
	}
	if v[0] == '#' {
		h := strings.TrimSpace(v[1:])
		// Graphviz 允许 "#ff 00 00" 之类带空格的写法
		h = strings.ReplaceAll(h, " ", "")
		switch len(h) {
		case 3:
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		case 6, 8:
		default:
			return "", false
		}
		if _, err := strconv.ParseUint(h, 16, 32); err != nil {
			return "", false
		}
		h = strings.ToLower(h)
		if len(h) == 8 {
			if h[6:] == "ff" {
				return "#" + h[:6], true
			}
			if h[6:] == "00" {
				return colorNone, true
			}
		}
		return "#" + h, true
	}
	// HSV
	if c := v[0]; c == '.' || c >= '0' && c <= '9' {
		parts := strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
		if len(parts) == 3 || len(parts) == 4 {
			var f [4]float64
			f[3] = 1
			for i, p := range parts {
				x, err := strconv.ParseFloat(p, 64)
				if err != nil {
					return "", false
				}
				f[i] = math.Max(0, math.Min(1, x))
			}
			r, g, b := hsvToRGB(f[0], f[1], f[2])
			s := fmt.Sprintf("#%02x%02x%02x", r, g, b)
			if f[3] < 1 {
				s += fmt.Sprintf("%02x", int(math.Round(float64(f[3]*255))))
			}
			return s, true
		}
		return "", false
	}
	name := strings.ToLower(v)
	if strings.HasPrefix(name, "/") {
		// /scheme/name：只认 X11（其余配色方案按名字在 X11 里找）
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		}
	}
	name = strings.ReplaceAll(name, " ", "")
	switch name {
	case "transparent", "none", "invis", "invisible":
		return colorNone, true
	}
	if c, ok := x11Colors[name]; ok {
		return c, true
	}
	// 兜底：rgb()、hsl() 等 CSS 写法
	if c, ok := scene.ParseColor(v); ok {
		return c.Hex(), true
	}
	return "", false
}

// hsvToRGB 把 0~1 的 HSV 换成 RGB。
func hsvToRGB(h, s, v float64) (uint8, uint8, uint8) {
	if s <= 0 {
		c := uint8(math.Round(float64(v * 255)))
		return c, c, c
	}
	h = math.Mod(float64(h*6), 6)
	i := math.Floor(h)
	f := h - i
	p := float64(v * (1 - s))
	q := float64(v * (1 - float64(s*f)))
	t := float64(v * (1 - float64(s*(1-f))))
	var r, g, b float64
	switch int(i) {
	case 0:
		r, g, b = v, t, p
	case 1:
		r, g, b = q, v, p
	case 2:
		r, g, b = p, v, t
	case 3:
		r, g, b = p, q, v
	case 4:
		r, g, b = t, p, v
	default:
		r, g, b = v, p, q
	}
	return uint8(math.Round(float64(r * 255))), uint8(math.Round(float64(g * 255))), uint8(math.Round(float64(b * 255)))
}
