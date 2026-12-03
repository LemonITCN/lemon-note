// Package tex 是公式排版（docs/desktop.md §12.5）：TeX 数学排版子集，输出绘制指令（字形用 Scene 的 glyph 扩展）。
package tex

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// Request 是一次排版请求。
type Request struct {
	Latex   string  // 公式源码（不含 $ 定界符）
	Display bool    // 块级公式（displaystyle，居中由界面负责）
	Size    float64 // 字号（逻辑像素，1 em），0 = 16
	Color   string  // 文字色，空 = 主题正文色
}

// Error 是语法错误（未闭合的括号等）。不认识的命令不算错误（红色原文显示）。
type Error struct {
	Pos     int    `json:"pos"` // 出错位置（源码里的字节偏移）
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// Result 是排版结果。Scene 的 W、H 是公式的外框；Baseline 是基线到外框上边的距离（行内公式与正文对齐用）。
type Result struct {
	Scene    *scene.Scene
	Baseline float64
	Error    *Error
}

// Render 排版一条公式。永不 panic 之外的失败：语法错误时 Scene 里画出红色原文，同时给出 Error。
func Render(req Request, th *theme.Theme) Result {
	if th == nil {
		th = theme.Get("light", nil)
	}
	size := req.Size
	if size <= 0 {
		size = 16
	}
	color := req.Color
	if color == "" {
		color = th.Text
	}
	// 占位实现：原文输出为红色文字（排版器完成后替换）
	w := th.M.Width(req.Latex, scene.Font{Size: size})
	sc := scene.New(w, size*1.25, "")
	sc.Add(&scene.Text{X: 0, Y: 0, S: req.Latex, Size: size, Color: th.Danger, Baseline: "top"})
	return Result{Scene: sc, Baseline: size}
}
