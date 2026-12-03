package render

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// core.palette 的颜色令牌与网页版 tokens.css 逐项一致（阴影是结构化的，不在这里比）。
func TestPaletteMatchesTokensCSS(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "lemon-note-console", "src", "styles", "tokens.css"))
	if err != nil {
		t.Skip("没有网页版源码：", err)
	}
	css := string(b)
	block := func(sel string) string {
		i := strings.Index(css, sel)
		if i < 0 {
			t.Fatalf("tokens.css 里没有 %s", sel)
		}
		j := strings.Index(css[i:], "}")
		return css[i : i+j]
	}
	re := regexp.MustCompile(`--([a-z0-9-]+):\s*([^;]+);`)
	for th, sel := range map[string]string{"light": `html, html[data-theme="light"]`, "dark": `html[data-theme="dark"] {`} {
		p := call(t, "core.palette", map[string]any{"theme": th, "accent": "blue"})
		for _, m := range re.FindAllStringSubmatch(block(sel), -1) {
			name, val := m[1], strings.TrimSpace(m[2])
			if strings.HasPrefix(name, "shadow") || strings.HasPrefix(name, "font") || strings.HasPrefix(name, "radius") {
				continue
			}
			got, _ := p[name].(string)
			if got == "" || cssColor(got) != cssColor(val) {
				t.Errorf("%s %s：%q ≠ %q", th, name, got, val)
			}
		}
	}
	SetAccent("blue")
}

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
