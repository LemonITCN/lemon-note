package render

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 代码着色与网页版 editor.css 的 hljs 配色逐项一致（§12.6）：每一类取网页版对应 hljs 类名的颜色；
// 注释取 --text-3；运算符与标点网页版不着色，取代码块正文色 --text。
func TestSyntaxMatchesEditorCSS(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "lemon-note-console", "src", "styles", "editor.css"))
	if err != nil {
		t.Skip("没有网页版源码：", err)
	}
	css := string(b)
	if !strings.Contains(css, ".ln-editor pre code { background: none; color: var(--text);") {
		t.Fatal("网页版代码块正文色不再是 --text，核对这个测试")
	}
	rule := regexp.MustCompile(`(?m)^([^{}\n]*\.hljs-[^{}\n]*)\{\s*color:\s*([^;]+);`)
	// hljs 类名 → 类别
	cls := map[string]string{"keyword": "keyword", "type": "type", "string": "string", "number": "number", "title": "function", "built_in": "variable"}
	want := map[string]map[string]string{"light": {}, "dark": {}}
	for _, m := range rule.FindAllStringSubmatch(css, -1) {
		sel, col := m[1], strings.TrimSpace(m[2])
		th := "light"
		if strings.Contains(sel, `data-theme="dark"`) {
			th = "dark"
		}
		for _, part := range strings.Split(sel, ",") {
			part = strings.TrimSpace(part)
			i := strings.LastIndex(part, ".hljs-")
			if i < 0 {
				continue
			}
			name := part[i+len(".hljs-"):]
			if c, ok := cls[name]; ok && !strings.HasPrefix(col, "var(") {
				want[th][c] = strings.ToLower(col)
			}
		}
	}
	for _, th := range []string{"light", "dark"} {
		if th == "dark" {
			// 网页版深色没单独写的类沿用浅色（只有 type 跟着 keyword 写在同一行里）
			for k, v := range want["light"] {
				if _, ok := want["dark"][k]; !ok {
					want["dark"][k] = v
				}
			}
		}
		p := call(t, "core.palette", map[string]any{"theme": th})
		for c, col := range want[th] {
			if got, _ := p["syntax."+c].(string); got != col {
				t.Errorf("%s syntax.%s：%s ≠ 网页版 %s", th, c, got, col)
			}
		}
		if p["syntax.comment"] != p["text-3"] || p["syntax.punct"] != p["text"] || p["syntax.operator"] != p["text"] {
			t.Errorf("%s：注释应为 text-3、标点与运算符应为 text：%v %v %v", th, p["syntax.comment"], p["syntax.punct"], p["syntax.operator"])
		}
		if len(want[th]) < 6 {
			t.Errorf("%s 只核对了 %d 类", th, len(want[th]))
		}
	}
}
