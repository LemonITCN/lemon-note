package desktop

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 颜色令牌与网页版 tokens.css 一致。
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
	for theme, sel := range map[string]string{"light": `html, html[data-theme="light"]`, "dark": `html[data-theme="dark"] {`} {
		for _, m := range re.FindAllStringSubmatch(block(sel), -1) {
			name, val := m[1], strings.TrimSpace(m[2])
			if strings.HasPrefix(name, "shadow") {
				if paletteShadow[theme][name] != val {
					t.Errorf("%s %s：%q ≠ %q", theme, name, paletteShadow[theme][name], val)
				}
				continue
			}
			if got, ok := paletteBase[theme][name]; !ok || cssColor(got) != cssColor(val) {
				t.Errorf("%s %s：%q ≠ %q", theme, name, got, val)
			}
		}
	}
	accRe := regexp.MustCompile(`data-accent="([a-z]+)"\] \{ --accent: ([^;]+); --accent-hover: ([^;]+); --accent-soft: ([^;]+); \}`)
	n := 0
	for _, ix := range accRe.FindAllStringSubmatchIndex(css, -1) {
		lineStart := strings.LastIndex(css[:ix[0]], "\n") + 1
		if strings.Contains(css[lineStart:ix[0]], `data-theme="dark"`) {
			continue
		}
		m := []string{css[ix[0]:ix[1]], css[ix[2]:ix[3]], css[ix[4]:ix[5]], css[ix[6]:ix[7]], css[ix[8]:ix[9]]}
		n++
		a := paletteAccent[m[1]]
		if cssColor(a[0]) != cssColor(m[2]) || cssColor(a[1]) != cssColor(m[3]) || cssColor(a[2]) != cssColor(m[4]) {
			t.Errorf("强调色 %s 不一致", m[1])
		}
	}
	if n < 6 {
		t.Errorf("只核对了 %d 种强调色", n)
	}
	if p := Palette("dark", "lemon"); p["accent"] != "#b59a12" || p["bg"] != "#191919" || p["bg-hover"] != "#ffffff0e" {
		t.Errorf("Palette 结果不对：%v %v %v", p["accent"], p["bg"], p["bg-hover"])
	}
}
