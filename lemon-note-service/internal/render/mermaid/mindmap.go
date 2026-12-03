package mermaid

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 思维导图（mindmap）：按缩进分层；节点形状 [方] (圆角) ((圆)) ))爆炸(( )云( {{六边形}}，没有括号的是默认形状（圆角矩形）；
// ::icon(...) 与 :::class 忽略。排版是两侧树形：根在中间，一级分支按子树大小分到左右两边，各分支一种颜色（子孙同色），
// 连线是从父到子的平滑曲线、越往外越细（同 mermaid 的彩色分支）。

type mmNode struct {
	label    string
	shape    string // default rect round circle bang cloud hexagon
	indent   int
	children []*mmNode
	parent   *mmNode
	branch   int // 一级分支序号（根为 -1）
	depth    int
	no       int

	w, h     float64 // 节点框
	text     string  // 折好行的文字
	sub      float64 // 子树高度（含间距）
	x, y     float64 // 节点中心
	side     int     // 1 右，-1 左
	fontSize float64
}

func renderMindmap(c *ctx, lines []srcLine) (*scene.Scene, *Error) {
	var root *mmNode
	var stack []*mmNode
	for _, l := range lines[1:] {
		raw := l.s
		indent := indentOf(c.rawLine(l.no))
		s := strings.TrimSpace(raw)
		if strings.HasPrefix(s, "::icon(") || strings.HasPrefix(s, ":::") {
			continue // 图标、样式类：忽略
		}
		if low := strings.ToLower(s); strings.HasPrefix(low, "acctitle") || strings.HasPrefix(low, "accdescr") {
			continue
		}
		n, err := parseMindNode(s, l.no)
		if err != nil {
			return nil, err
		}
		n.indent = indent
		if root == nil {
			root = n
			stack = []*mmNode{n}
			continue
		}
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			return nil, &Error{Line: l.no, Message: "思维导图只能有一个根节点（这一行的缩进应比根节点多）"}
		}
		p := stack[len(stack)-1]
		n.parent = p
		p.children = append(p.children, n)
		stack = append(stack, n)
	}
	if root == nil {
		return nil, &Error{Line: lines[0].no, Message: "思维导图里没有节点"}
	}
	return mindLayout(c, root), nil
}

// rawLine 取原始代码的第 no 行（从 1 数），越界返回空串。
func (c *ctx) rawLine(no int) string {
	if no >= 1 && no <= len(c.raw) {
		return c.raw[no-1]
	}
	return ""
}

// indentOf 行首空白的宽度（制表符按 4 个空格）。
func indentOf(s string) int {
	n := 0
	for _, r := range s {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

var mindShapes = []struct{ open, close, kind string }{
	{"((", "))", "circle"}, {"))", "((", "bang"}, {"{{", "}}", "hexagon"},
	{")", "(", "cloud"}, {"(", ")", "round"}, {"[", "]", "rect"},
}

// parseMindNode 解析一行节点：可选 ID 后跟形状括号，或者整行就是文字；行尾的 :::class 去掉。
func parseMindNode(s string, no int) (*mmNode, *Error) {
	if i := strings.Index(s, ":::"); i >= 0 && !strings.Contains(s[:i], `"`) {
		s = strings.TrimSpace(s[:i])
	}
	n := &mmNode{shape: "default", no: no, branch: -1}
	// 找第一个形状开口（不在引号里）
	idEnd := -1
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == '[' || r == '(' || r == ')' || r == '{' {
			idEnd = i
			break
		}
		i += size
	}
	if idEnd < 0 {
		n.label = cleanLabel(s)
		return n, nil
	}
	body := s[idEnd:]
	for _, sh := range mindShapes {
		if !strings.HasPrefix(body, sh.open) {
			continue
		}
		inner := body[len(sh.open):]
		if !strings.HasSuffix(inner, sh.close) {
			continue
		}
		inner = inner[:len(inner)-len(sh.close)]
		n.shape = sh.kind
		n.label = cleanLabel(inner)
		if n.label == "" && idEnd > 0 {
			n.label = strings.TrimSpace(s[:idEnd])
		}
		return n, nil
	}
	return nil, &Error{Line: no, Message: "节点的括号没有配对：" + s}
}

func mindLayout(c *ctx, root *mmNode) *scene.Scene {
	th := c.th
	pl := c.p
	// 尺寸与分支序号
	var prep func(n *mmNode, depth, branch int)
	prep = func(n *mmNode, depth, branch int) {
		n.depth, n.branch = depth, branch
		n.fontSize = 14
		if depth == 0 {
			n.fontSize = 16
		}
		f := scene.Font{Size: n.fontSize}
		n.text = c.wrapText(n.label, f, 200)
		tw, tht := c.textBox(n.text, f)
		padX, padY := 14.0, 9.0
		switch n.shape {
		case "circle":
			dd := math.Max(tw, tht) + 28
			n.w, n.h = dd, dd
		case "hexagon":
			n.w, n.h = tw+float64(2*padX)+20, tht+float64(2*padY)+4
		case "cloud", "bang":
			n.w, n.h = tw+float64(2*padX)+28, tht+float64(2*padY)+20
		default:
			n.w, n.h = tw+float64(2*padX), tht+float64(2*padY)
		}
		if depth == 0 && n.shape == "default" {
			n.w, n.h = tw+40, tht+26
		}
		for i, ch := range n.children {
			b := branch
			if depth == 0 {
				b = i
			}
			prep(ch, depth+1, b)
		}
	}
	prep(root, 0, -1)
	const vgap, hgap = 14.0, 56.0
	var measure func(n *mmNode) float64
	measure = func(n *mmNode) float64 {
		sum := 0.0
		for i, ch := range n.children {
			if i > 0 {
				sum += vgap
			}
			sum += measure(ch)
		}
		n.sub = math.Max(n.h, sum)
		return n.sub
	}
	measure(root)
	// 一级分支分到两边：右边先放，按子树高度尽量均衡（顺序保持：右边从上到下是前一半，左边从上到下是后一半）
	kids := root.children
	total := 0.0
	for _, k := range kids {
		total += k.sub
	}
	split := len(kids)
	if len(kids) > 1 {
		acc := 0.0
		best := math.Inf(1)
		for i := 1; i <= len(kids); i++ {
			acc += kids[i-1].sub
			if d := math.Abs(acc - (total - acc)); d < best {
				best, split = d, i
			}
		}
	}
	right, left := kids[:split], kids[split:]
	// 左边的顺序反过来，让分支按顺时针方向排列
	leftRev := make([]*mmNode, len(left))
	for i := range left {
		leftRev[i] = left[len(left)-1-i]
	}
	root.x, root.y = 0, 0
	var place func(n *mmNode, side int)
	place = func(n *mmNode, side int) {
		n.side = side
		if len(n.children) == 0 {
			return
		}
		sum := 0.0
		for i, ch := range n.children {
			if i > 0 {
				sum += vgap
			}
			sum += ch.sub
		}
		y := n.y - sum/2
		for _, ch := range n.children {
			ch.y = y + ch.sub/2
			ch.x = n.x + float64(float64(side)*(n.w/2+hgap+ch.w/2))
			y += ch.sub + vgap
			place(ch, side)
		}
	}
	stackSide := func(list []*mmNode, side int) {
		sum := 0.0
		for i, ch := range list {
			if i > 0 {
				sum += vgap
			}
			sum += ch.sub
		}
		y := -sum / 2
		for _, ch := range list {
			ch.y = y + ch.sub/2
			ch.x = float64(float64(side) * (root.w/2 + hgap + 10 + ch.w/2))
			y += ch.sub + vgap
			place(ch, side)
		}
	}
	root.side = 1
	stackSide(right, 1)
	stackSide(leftRev, -1)
	// 包围盒
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	var all []*mmNode
	var walk func(n *mmNode)
	walk = func(n *mmNode) {
		all = append(all, n)
		x0, x1 = math.Min(x0, n.x-n.w/2), math.Max(x1, n.x+n.w/2)
		y0, y1 = math.Min(y0, n.y-n.h/2), math.Max(y1, n.y+n.h/2)
		for _, ch := range n.children {
			walk(ch)
		}
	}
	walk(root)
	b := scene.New(0, 0, "")
	colorOf := func(n *mmNode) (string, string) {
		if n.branch < 0 {
			return pl.ColorRoot, pl.ColorRootText
		}
		return pick(pl.Color, n.branch), pick(pl.ColorText, n.branch)
	}
	// 连线（在节点下面）
	for _, n := range all {
		if n.parent == nil {
			continue
		}
		p := n.parent
		col, _ := colorOf(n)
		if th.Dark {
			col = scene.Mix(col, "#ffffff", 0.15)
		} else {
			col = scene.Mix(col, "#000000", 0.12)
		}
		sw := math.Max(2, 10-float64(3*float64(p.depth)))
		sx := p.x
		ex := n.x - float64(float64(n.side)*n.w)/2
		if p.depth > 0 {
			sx = p.x + float64(float64(n.side)*p.w)/2
		}
		mx := (sx + ex) / 2
		d := scene.P().M(sx, p.y).C(mx, p.y, mx, n.y, ex, n.y).L(n.x, n.y).D
		b.Add(&scene.Path{D: d, Stroke: col, SW: sw, Cap: "round"})
	}
	for _, n := range all {
		fill, tc := colorOf(n)
		stroke := scene.Mix(fill, "#000000", 0.18)
		if th.Dark {
			stroke = scene.Mix(fill, "#ffffff", 0.25)
		}
		drawMindShape(b, n, fill, stroke)
		b.Add(&scene.Text{X: n.x, Y: n.y, S: n.text, Size: n.fontSize, Color: tc, Anchor: "middle", Baseline: "middle", Weight: boolWeight(n.depth == 0)})
	}
	g := &scene.Group{Items: b.Items, TX: -x0, TY: -y0}
	return c.finish([]scene.Item{g}, x1-x0, y1-y0, b.Tips)
}

func drawMindShape(b *scene.Scene, n *mmNode, fill, stroke string) {
	x, y, w, h := n.x-n.w/2, n.y-n.h/2, n.w, n.h
	switch n.shape {
	case "rect":
		b.Add(&scene.Rect{X: x, Y: y, W: w, H: h, Fill: fill, Stroke: stroke, SW: 1})
	case "round":
		b.Add(&scene.Rect{X: x, Y: y, W: w, H: h, R: math.Min(h/2, 12), Fill: fill, Stroke: stroke, SW: 1})
	case "circle":
		b.Add(&scene.Circle{CX: n.x, CY: n.y, R: w / 2, Fill: fill, Stroke: stroke, SW: 1})
	case "hexagon":
		k := h / 4
		poly := []pt{{x + k, y}, {x + w - k, y}, {x + w, n.y}, {x + w - k, y + h}, {x + k, y + h}, {x, n.y}}
		b.Add(&scene.Path{D: scene.P().Poly(poly, true).D, Fill: fill, Stroke: stroke, SW: 1, Join: "round"})
	case "cloud":
		b.Add(&scene.Path{D: cloudPath(x, y, w, h), Fill: fill, Stroke: stroke, SW: 1})
	case "bang":
		b.Add(&scene.Path{D: bangPath(x, y, w, h), Fill: fill, Stroke: stroke, SW: 1, Join: "round"})
	default:
		// 默认形状：圆角矩形，底边一条深色线（同 mermaid 的 defaultNode）
		b.Add(&scene.Rect{X: x, Y: y, W: w, H: h, R: 5, Fill: fill})
		if n.depth > 0 {
			b.Add(&scene.Line{X1: x, Y1: y + h, X2: x + w, Y2: y + h, Stroke: stroke, SW: 2})
		}
	}
}

// cloudPath 云朵：四周一圈向外凸的圆弧。
func cloudPath(x, y, w, h float64) []scene.Seg {
	nx := max(2, int(math.Round(w/36)))
	ny := max(1, int(math.Round(h/30)))
	var pts []pt
	for i := 0; i < nx; i++ {
		pts = append(pts, pt{x + float64(w*float64(i))/float64(nx), y})
	}
	for i := 0; i < ny; i++ {
		pts = append(pts, pt{x + w, y + float64(h*float64(i))/float64(ny)})
	}
	for i := 0; i < nx; i++ {
		pts = append(pts, pt{x + w - float64(w*float64(i))/float64(nx), y + h})
	}
	for i := 0; i < ny; i++ {
		pts = append(pts, pt{x, y + h - float64(h*float64(i))/float64(ny)})
	}
	cx, cy := x+w/2, y+h/2
	p := scene.P().M(pts[0][0], pts[0][1])
	for i := range pts {
		a, e := pts[i], pts[(i+1)%len(pts)]
		mx, my := (a[0]+e[0])/2, (a[1]+e[1])/2
		// 控制点沿中心到中点的方向外推
		dx, dy := mx-cx, my-cy
		d := fmath.Hypot(dx, dy)
		k := float64(fmath.Hypot(e[0]-a[0], e[1]-a[1]) * 0.45)
		p.Q(mx+float64(dx/d*k), my+float64(dy/d*k), e[0], e[1])
	}
	return p.Z().D
}

// bangPath 爆炸形：锯齿状的一圈。
func bangPath(x, y, w, h float64) []scene.Seg {
	cx, cy := x+w/2, y+h/2
	rx, ry := w/2, h/2
	const n = 14
	var pts []pt
	for i := 0; i < 2*n; i++ {
		a := float64(float64(i)*math.Pi) / n
		k := 1.0
		if i%2 == 1 {
			k = 0.82
		}
		pts = append(pts, pt{cx + float64(float64(fmath.Cos(a)*rx)*k), cy + float64(float64(fmath.Sin(a)*ry)*k)})
	}
	return scene.P().Poly(pts, true).D
}
