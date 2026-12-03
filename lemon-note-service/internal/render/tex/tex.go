// Package tex 是公式排版（docs/desktop.md §12.5）：TeX 数学排版子集，输出绘制指令（字形用 Scene 的 glyph 扩展）。
//
// 排版算法逐条移植自 KaTeX 0.16（解析、宏展开、各命令的 htmlBuilder），字体用 KaTeX 自带的字体
// （SIL OFL 1.1，见 OFL.txt；KaTeX 本身是 MIT 许可，见 LICENSE-KaTeX.txt），尺寸与网页版 KaTeX 对齐。
// 流程：源码 → 语法树（parser.go）→ 与 KaTeX HTML 同构的排版树（build.go）→ 按 katex.css 摆放成绘制指令（layout.go）。
package tex

import (
	"fmt"
	"math"
	"strings"
	"time"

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
//
// 外框是 KaTeX 的盒子（宽 × 高 + 深）与实际墨迹的并集：斜体字母、大型积分号等会伸出 KaTeX 盒子一点，
// 并进来以免界面按外框裁剪时切掉。Width、Height、Depth 是 KaTeX 盒子本身的尺寸（像素），排版对齐用。
type Result struct {
	Scene    *scene.Scene
	Baseline float64
	Error    *Error

	Width, Height, Depth float64 // KaTeX 盒子：宽（含 \tag 编号）、基线以上、基线以下（像素）
	Left                 float64 // KaTeX 盒子左边在 Scene 里的横坐标（墨迹伸到左边外面时大于 0）
}

// 资源上限：超过时按语法错误处理（红色原文），保证任何输入都在有限时间内返回。
const (
	maxInput = 100000          // 源码最长字节数
	timeout  = 2 * time.Second // 单条公式排版的时间上限
)

// Render 排版一条公式。不会 panic：语法错误（含超出资源上限）时 Scene 里画出红色原文，同时给出 Error。
func Render(req Request, th *theme.Theme) Result {
	if th == nil {
		th = theme.Get("light", nil)
	}
	size := req.Size
	if size <= 0 || math.IsNaN(size) || math.IsInf(size, 0) {
		size = 16
	}
	color := req.Color
	if color == "" {
		color = th.Text
	}
	if len(req.Latex) > maxInput {
		return errorResult(req.Latex, size, th, &Error{Pos: maxInput, Message: "公式太长"})
	}
	root, tag, err := typeset(req.Latex, req.Display, time.Now().Add(timeout))
	if err != nil {
		return errorResult(req.Latex, size, th, err)
	}
	l := &layouter{m: th.M, size: size, color: color, danger: th.Danger, glyphs: map[string][]scene.Seg{}, display: req.Display}
	var w, h, d float64
	if lines := splitLines(root); len(lines) > 1 {
		// 环境之外的 \\：多行（编号对齐第一行）
		w, h, d = l.placeLines(lines, req.Display)
	} else {
		w = l.width(root, 1)
		h, d = root.height, root.depth
		if tag != nil {
			h, d = math.Max(h, tag.height), math.Max(d, tag.depth)
		}
		l.place(root, 0, h, 1, alignLeft, math.NaN(), "")
	}
	if tag != nil {
		// 公式编号（\tag）：KaTeX 网页版绝对定位到行的最右端；这里排在公式右边、隔 tagGap，
		// 包成 ID 为 "tag" 的组，界面要贴右边时可以按组单独平移
		start := len(l.items)
		tw := l.width(tag, 1)
		l.place(tag, w+tagGap, h, 1, alignLeft, math.NaN(), "")
		g := &scene.Group{Base: scene.Base{ID: "tag"}, Items: append([]scene.Item(nil), l.items[start:]...)}
		l.items = append(l.items[:start], g)
		w += tagGap + tw
	}
	return finish(l, w, h, d)
}

// line 是公式里用 \\ 断开的一行（环境之外的 \\，KaTeX 输出 newline 块）。
type line struct {
	nodes         []*dnode
	marginTop     float64 // 前一个 \\[长度] 指定的额外行距（em）
	w, h, d, base float64
}

// splitLines 按 newline 节点把 katex-html 的子节点分成行。
func splitLines(root *dnode) []*line {
	lines := []*line{{}}
	for _, c := range root.children {
		if c.hasClass("newline") {
			lines = append(lines, &line{marginTop: num(c.st.marginTop)})
			continue
		}
		cur := lines[len(lines)-1]
		cur.nodes = append(cur.nodes, c)
	}
	return lines
}

// lineSkip 是相邻两行基线的最小距离（em），对应 katex.css 的 line-height: 1.2；
// 行比较高（含分式等）时上一行的深度与下一行的高度之间至少留 lineGap（TeX 的 \lineskip 是 1pt，这里略放宽以免贴在一起）。
const (
	lineSkip = 1.2
	lineGap  = 0.2
)

// placeLines 把多行公式竖着排：块级公式各行居中，行内公式左对齐（与网页版 KaTeX 一致）。
// 返回总宽与第一行基线以上、以下的高度（em）。
func (l *layouter) placeLines(lines []*line, center bool) (w, h, d float64) {
	y := 0.0
	for i, ln := range lines {
		for _, n := range ln.nodes {
			ln.w += l.width(n, 1)
			ln.h = math.Max(ln.h, n.height)
			ln.d = math.Max(ln.d, n.depth)
		}
		if i == 0 {
			ln.base = ln.h
		} else {
			prev := lines[i-1]
			ln.base = prev.base + math.Max(lineSkip, prev.d+ln.h+lineGap) + ln.marginTop
		}
		y = ln.base + ln.d
		w = math.Max(w, ln.w)
	}
	for _, ln := range lines {
		x := 0.0
		if center {
			x = (w - ln.w) / 2
		}
		for _, n := range ln.nodes {
			x += l.place(n, x, ln.base, 1, alignLeft, math.NaN(), "")
		}
	}
	h = lines[0].h
	return w, h, y - h
}

// tagGap 是公式与编号之间的距离（em）。
const tagGap = 2.0

// typeset 解析并构建排版树（katex-html 节点）。解析错误、资源超限与意外的内部错误都变成 *Error。
var deadlineNone time.Time

func typeset(src string, display bool, deadline time.Time) (root, tag *dnode, err *Error) {
	defer func() {
		if r := recover(); r != nil {
			if pe, ok := r.(*parseError); ok {
				err = &Error{Pos: pe.pos, Message: pe.msg}
				return
			}
			err = &Error{Pos: 0, Message: fmt.Sprint("公式排版失败：", r)}
		}
	}()
	p := newParser(src, display)
	p.deadline = deadline
	tree := p.parse()
	var tagTree []*pnode
	if p.gullet.macros.get("\\df@tag") != nil {
		if !display {
			fail(0, "\\tag 只能用在块级公式里")
		}
		tagTree = p.subparse([]token{{text: "\\df@tag"}})
	}
	style := styleText
	if display {
		style = styleDisplay
	}
	b := &builder{deadline: deadline}
	o := newOptions(style)
	root = b.buildHTML(tree, o)
	if tagTree != nil {
		tag = makeSpan([]string{"tag"}, b.buildExpression(tagTree, o, groupTrue, [2]string{}), o)
	}
	return root, tag, nil
}

// finish 把摆好的元素装进场景：外框取 KaTeX 盒子与墨迹的并集，整体平移到左上角为原点。
func finish(l *layouter, w, h, d float64) Result {
	px := l.size
	x0, y0, x1, y1 := 0.0, 0.0, float64(w*px), float64((h+d)*px)
	if l.hasInk {
		x0 = math.Min(x0, math.Floor(float64(l.ink[0]*100))/100)
		y0 = math.Min(y0, math.Floor(float64(l.ink[1]*100))/100)
		x1 = math.Max(x1, math.Ceil(float64(l.ink[2]*100))/100)
		y1 = math.Max(y1, math.Ceil(float64(l.ink[3]*100))/100)
	}
	shiftItems(l.items, -x0, -y0)
	sc := scene.New(x1-x0, y1-y0, "")
	sc.Items = l.items
	if len(l.glyphs) > 0 {
		sc.Glyphs = l.glyphs
	}
	return Result{Scene: sc, Baseline: float64(h*px) - y0, Width: float64(w * px), Height: float64(h * px), Depth: float64(d * px), Left: -x0}
}

// errorResult 把整条原文画成危险色（与 KaTeX throwOnError=false 时一致）。
func errorResult(src string, size float64, th *theme.Theme, e *Error) Result {
	if len(src) > 2000 {
		src = strings.ToValidUTF8(src[:2000], "") + "…"
	}
	src = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(src)
	f := scene.Font{Size: size}
	w := th.M.Width(src, f)
	asc, desc := th.M.AscentAt(size), th.M.DescentAt(size)
	sc := scene.New(w, asc+desc, "")
	if src != "" {
		sc.Add(&scene.Text{X: 0, Y: asc, S: src, Size: size, Color: th.Danger})
	}
	return Result{Scene: sc, Baseline: asc, Error: e, Width: w, Height: asc, Depth: desc}
}
