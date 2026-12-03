// Package graphviz 解析 DOT 语言并排版（docs/desktop.md §12.3 render.graphviz），输出绘制指令。
// 引擎：dot（分层布局，复用 layout 包）、neato / fdp（力导向）、circo（环形）、twopi（放射）。
package graphviz

import (
	"fmt"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// Error 是语法错误。Line 从 1 开始。
type Error struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("第 %d 行：%s", e.Line, e.Message) }

// Render 解析并排版。engine 为空或不认识时按 dot（图里写了 layout= 属性时以属性为准）。
// 场景背景为空（透明），W/H 为自然大小。语法错误时 scene 画出错误信息，同时返回 *Error。
func Render(code, engine string, th *theme.Theme, maxWidth float64) (*scene.Scene, *Error) {
	if th == nil {
		th = theme.Get("light", nil)
	}
	e := &Error{Line: 1, Message: "尚未实现"}
	sc := scene.New(200, 40, "")
	sc.Add(&scene.Text{X: 8, Y: 20, S: e.Message, Size: 13, Color: th.Danger, Baseline: "middle"})
	return sc, e
}
