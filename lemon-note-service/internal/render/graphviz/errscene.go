package graphviz

import (
	"fmt"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// errorScene 画出错误信息：标题、行号与说明、出错的那一行代码（与 Mermaid 的错误图同一风格）。
func errorScene(th *theme.Theme, e *Error, code string) *scene.Scene {
	m := th.M
	const margin = 8.0
	head := "Graphviz 语法错误"
	msg := fmt.Sprintf("第 %d 行：%s", e.Line, e.Message)
	raw := strings.Split(strings.ReplaceAll(code, "\r\n", "\n"), "\n")
	src := ""
	if e.Line >= 1 && e.Line <= len(raw) {
		src = strings.TrimSpace(strings.ReplaceAll(raw[e.Line-1], "\t", " "))
		if r := []rune(src); len(r) > 80 {
			src = string(r[:79]) + "…"
		}
	}
	fh := scene.Font{Size: 14, Bold: true}
	fm := scene.Font{Size: 13}
	fc := scene.Font{Size: 12, Mono: true}
	w := max(m.Width(head, fh)+24, m.Width(msg, fm), m.Width(src, fc)) + 32
	w = max(w, 260)
	h := 16 + m.LineH(14) + 6 + m.LineH(13)
	if src != "" {
		h += 8 + m.LineH(12) + 8
	}
	h += 14
	sc := scene.New(w+2*margin, h+2*margin, "")
	x, y := margin, margin
	sc.Add(&scene.Rect{X: x, Y: y, W: w, H: h, R: 6, Fill: th.Diagram.ErrorBg, Stroke: th.Diagram.Error, SW: 1})
	cy := y + 16 + m.LineH(14)/2
	sc.Add(&scene.Circle{CX: x + 22, CY: cy, R: 8, Fill: th.Diagram.Error})
	sc.Add(&scene.Line{X1: x + 22, Y1: cy - 4, X2: x + 22, Y2: cy + 1, Stroke: th.Bg, SW: 1.8, Cap: "round"})
	sc.Add(&scene.Circle{CX: x + 22, CY: cy + 4.2, R: 1.1, Fill: th.Bg})
	sc.Add(&scene.Text{X: x + 36, Y: cy, S: head, Size: 14, Weight: 700, Color: th.Diagram.Error, Baseline: "middle"})
	yy := y + 16 + m.LineH(14) + 6
	sc.Add(&scene.Text{X: x + 16, Y: yy, S: msg, Size: 13, Color: th.Text, Baseline: "top"})
	yy += m.LineH(13)
	if src != "" {
		yy += 8
		sc.Add(&scene.Rect{X: x + 12, Y: yy - 3, W: w - 24, H: m.LineH(12) + 6, R: 3, Fill: scene.Alpha(th.Bg, 0.7)})
		sc.Add(&scene.Text{X: x + 16, Y: yy, S: src, Size: 12, Font: "mono", Color: th.Text2, Baseline: "top"})
	}
	return sc
}
