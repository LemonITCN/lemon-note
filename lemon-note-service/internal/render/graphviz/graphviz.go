// Package graphviz 解析 DOT 语言并排版（docs/desktop.md §12.3 render.graphviz），输出绘制指令。
// 引擎：dot（分层布局，复用 layout 包）、neato（应力优化）、fdp（力导向，含子图框）、circo（按双连通分量放环）、
// twopi（放射）。全部结果确定（不用随机数）。
//
// 观感尽量接近 Graphviz：节点默认椭圆、字号 14、黑线黑字透明底；深色主题下没写颜色的线与字换成主题正文色，
// 写了颜色的保持原色。Graphviz 的 1 磅当 1 逻辑像素（1 英寸 = 72）。
package graphviz

import (
	"fmt"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// Error 是语法错误。Line 从 1 开始。
type Error struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("第 %d 行：%s", e.Line, e.Message) }

// Engines 是支持的引擎。
var Engines = []string{"dot", "neato", "fdp", "circo", "twopi"}

func normEngine(e string) string {
	e = strings.ToLower(strings.TrimSpace(plainValue(e)))
	switch e {
	case "dot", "neato", "fdp", "circo", "twopi":
		return e
	case "sfdp":
		return "fdp"
	case "osage", "patchwork":
		return "fdp"
	}
	return ""
}

// Render 解析并排版。engine 为空或不认识时按 dot（图里写了 layout= 属性时以属性为准）。
// 场景背景为空（透明，写了 bgcolor 时用它），W/H 为自然大小。语法错误时 scene 画出错误信息，同时返回 *Error。
// maxWidth > 0 时特别长的标签按它的 45% 折行。
func Render(code, engine string, th *theme.Theme, maxWidth float64) (*scene.Scene, *Error) {
	if th == nil {
		th = theme.Get("light", nil)
	}
	g, err := parse(code)
	if err != nil {
		return errorScene(th, err, code), err
	}
	eng := normEngine(engine)
	if v, ok := g.root.attr["layout"]; ok {
		if e := normEngine(v); e != "" {
			eng = e
		}
	}
	if eng == "" {
		eng = "dot"
	}
	r := newRenderer(g, th, eng, maxWidth)
	r.build()
	switch eng {
	case "neato":
		r.layoutNeato()
	case "fdp":
		r.layoutFdp()
	case "circo":
		r.layoutCirco()
	case "twopi":
		r.layoutTwopi()
	default:
		r.layoutDot()
	}
	return r.assemble(), nil
}

// SVG 导出单张图（报告内嵌用）：背景用 th.Bg（图里写了 bgcolor 时用它），idPrefix 传给 scene.SVGOptions。
func SVG(code, engine string, th *theme.Theme, idPrefix string) string {
	if th == nil {
		th = theme.Get("light", nil)
	}
	sc, _ := Render(code, engine, th, 0)
	if sc.Bg == "" {
		sc.Bg = th.Bg
	}
	return scene.SVG(sc, th.M, scene.SVGOptions{IDPrefix: idPrefix})
}

// bbox 是包围盒。
type bbox struct{ x0, y0, x1, y1 float64 }

func newBBox() bbox { return bbox{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)} }

func (b *bbox) add(x0, y0, x1, y1 float64) {
	if math.IsNaN(x0) || math.IsNaN(y0) || math.IsNaN(x1) || math.IsNaN(y1) {
		return
	}
	b.x0, b.y0 = math.Min(b.x0, x0), math.Min(b.y0, y0)
	b.x1, b.y1 = math.Max(b.x1, x1), math.Max(b.y1, y1)
}

func (b *bbox) addPt(p pt) { b.add(p[0], p[1], p[0], p[1]) }

func (b *bbox) empty() bool { return math.IsInf(b.x0, 0) }

// edgeLabelBox 求连线文字的中心：dot 给了位置时放在线的一侧，其余引擎放在线的中点旁边（不压线）。
func (r *renderer) edgeLabelCenter(ge *gedge, eg edgeGeom, tb *textBlock) pt {
	if ge.hasLabelPos {
		p := nearestOnPolyline(flattenPath(eg.path), ge.labelPos)
		horiz := r.rankdir == "LR" || r.rankdir == "RL"
		if r.engine == "dot" && !ge.loop {
			if horiz {
				return pt{p[0], p[1] - 4 - tb.h/2}
			}
			return pt{p[0] + 4 + tb.w/2, p[1]}
		}
		if ge.loop {
			return ge.labelPos
		}
	}
	// 线的中点，按法向让出文字半宽
	poly := flattenPath(eg.path)
	if len(poly) < 2 {
		return pt{}
	}
	mid, dir := pointAtHalf(poly)
	nx, ny := -dir[1], dir[0]
	if ny > 0 || (ny == 0 && nx < 0) {
		nx, ny = -nx, -ny
	}
	// 让文字框刚好不碰线
	off := float64(math.Abs(nx)*tb.w)/2 + float64(math.Abs(ny)*tb.h)/2 + 3
	return pt{mid[0] + float64(nx*off), mid[1] + float64(ny*off)}
}

func flattenPath(d []scene.Seg) []pt {
	var out []pt
	for _, poly := range scene.Flatten(d) {
		out = append(out, poly...)
	}
	return out
}

func nearestOnPolyline(poly []pt, p pt) pt {
	best, bestD := p, math.Inf(1)
	for i := 1; i < len(poly); i++ {
		a, b := poly[i-1], poly[i]
		dx, dy := b[0]-a[0], b[1]-a[1]
		l2 := float64(dx*dx) + float64(dy*dy)
		t := 0.0
		if l2 > 0 {
			t = math.Max(0, math.Min(1, (float64((p[0]-a[0])*dx)+float64((p[1]-a[1])*dy))/l2))
		}
		q := pt{a[0] + float64(t*dx), a[1] + float64(t*dy)}
		if d := fmath.Hypot(q[0]-p[0], q[1]-p[1]); d < bestD {
			best, bestD = q, d
		}
	}
	return best
}

// pointAtHalf 返回折线一半长度处的点与该处的方向。
func pointAtHalf(poly []pt) (pt, [2]float64) {
	total := 0.0
	for i := 1; i < len(poly); i++ {
		total += fmath.Hypot(poly[i][0]-poly[i-1][0], poly[i][1]-poly[i-1][1])
	}
	half := total / 2
	for i := 1; i < len(poly); i++ {
		l := fmath.Hypot(poly[i][0]-poly[i-1][0], poly[i][1]-poly[i-1][1])
		if half <= l && l > 0 {
			t := half / l
			ux, uy := (poly[i][0]-poly[i-1][0])/l, (poly[i][1]-poly[i-1][1])/l
			return pt{poly[i-1][0] + float64(float64(ux*l)*t), poly[i-1][1] + float64(float64(uy*l)*t)}, [2]float64{ux, uy}
		}
		half -= l
	}
	ux, uy := unit(poly[0], poly[len(poly)-1])
	return poly[len(poly)-1], [2]float64{ux, uy}
}

func tbBox(b *bbox, c pt, tb *textBlock) {
	if tb == nil {
		return
	}
	b.add(c[0]-tb.w/2, c[1]-tb.h/2, c[0]+tb.w/2, c[1]+tb.h/2)
}

// assemble 把排好的图画成场景：子图框（外层先画）、连线、节点、连线文字，整体平移到留白之内。
func (r *renderer) assemble() *scene.Scene {
	type placed struct {
		ge                *gedge
		eg                edgeGeom
		lab, xlab, hl, tl pt
	}
	var pe []placed
	pe2paths := func(ps []placed) [][]pt {
		var out [][]pt
		for _, p := range ps {
			if p.eg.ok && !p.ge.st.invis {
				out = append(out, flattenPath(p.eg.path))
			}
		}
		return out
	}
	box := newBBox()
	for _, gn := range r.nodes {
		box.add(gn.x-gn.w/2, gn.y-gn.h/2, gn.x+gn.w/2, gn.y+gn.h/2)
		if x0, y0, x1, y1, ok := gn.xlabelBox(); ok {
			box.add(x0, y0, x1, y1)
		}
	}
	for _, c := range r.clusters {
		if c.w > 0 || c.h > 0 {
			box.add(c.x, c.y, c.x+c.w, c.y+c.h)
		}
	}
	for _, ge := range r.edges {
		if r.splines == "none" {
			break
		}
		eg := r.edgeGeometry(ge)
		p := placed{ge: ge, eg: eg}
		if eg.ok {
			x0, y0, x1, y1, ok := scene.Bounds(eg.path)
			if ok {
				box.add(x0, y0, x1, y1)
			}
			box.addPt(eg.headTip)
			box.addPt(eg.tailTip)
			if ge.label != nil {
				p.lab = r.edgeLabelCenter(ge, eg, ge.label)
				tbBox(&box, p.lab, ge.label)
			}
			if ge.xlabel != nil {
				save := ge.hasLabelPos
				ge.hasLabelPos = false
				p.xlab = r.edgeLabelCenter(ge, eg, ge.xlabel)
				ge.hasLabelPos = save
				if ge.label != nil {
					// 与 label 错开：放在线的另一侧
					mid, _ := pointAtHalf(flattenPath(eg.path))
					p.xlab = pt{float64(2*mid[0]) - p.xlab[0], float64(2*mid[1]) - p.xlab[1]}
				}
				tbBox(&box, p.xlab, ge.xlabel)
			}
			if ge.headLabel != nil {
				p.hl = portLabelPos(eg.headTip, [2]float64{-eg.headDir[0], -eg.headDir[1]}, ge.labelAng, ge.labelDist, ge.headLabel)
				tbBox(&box, p.hl, ge.headLabel)
			}
			if ge.tailLab != nil {
				p.tl = portLabelPos(eg.tailTip, [2]float64{-eg.tailDir[0], -eg.tailDir[1]}, ge.labelAng, ge.labelDist, ge.tailLab)
				tbBox(&box, p.tl, ge.tailLab)
			}
		}
		pe = append(pe, p)
	}
	// 根图标题
	var gl *textBlock
	glLoc, glJust := byte('b'), byte('c')
	if v, ok := r.root["label"]; ok && plainValue(v) != "" {
		f := r.font(r.root, "fontsize", "fontname", fontSpec{size: 14})
		tb, hl := r.labelOf(v, escContext{graph: r.g.name}, f)
		if hl != nil {
			tb = hl.flatText(r.m)
		}
		gl = tb
		if strings.HasPrefix(strings.ToLower(plainValue(r.root["labelloc"])), "t") {
			glLoc = 't'
		}
		switch strings.ToLower(plainValue(r.root["labeljust"])) {
		case "l":
			glJust = 'l'
		case "r":
			glJust = 'r'
		}
	}
	if box.empty() {
		box = bbox{0, 0, 0, 0}
	}
	cw := box.x1 - box.x0
	ch := box.y1 - box.y0
	top := pad
	if gl != nil && glLoc == 't' {
		top += gl.h + 4
	}
	W := cw + 2*pad
	H := ch + top + pad
	if gl != nil {
		W = math.Max(W, gl.w+2*pad)
		if glLoc == 'b' {
			H += gl.h + 4
		}
	}
	bg := ""
	if hasColor(r.root, "bgcolor") {
		bg = r.color(r.root["bgcolor"], "")
	}
	sc := scene.New(math.Ceil(float64(W*100))/100, math.Ceil(float64(H*100))/100, bg)
	dx := (W-cw)/2 - box.x0
	dy := top - box.y0
	r.placeClusterTitles(pe2paths(pe))
	var items []scene.Item
	// 子图框：外层先画
	cls := append([]*gcluster(nil), r.clusters...)
	for i := 1; i < len(cls); i++ {
		for j := i; j > 0 && cls[j].depth < cls[j-1].depth; j-- {
			cls[j], cls[j-1] = cls[j-1], cls[j]
		}
	}
	for _, c := range cls {
		var out []scene.Item
		r.drawCluster(&out, c)
		if len(out) == 0 {
			continue
		}
		grp := &scene.Group{Items: out}
		grp.ID = c.id
		if c.tip != "" {
			grp.Tip = sc.AddTip(scene.Tip{Title: c.tip})
		}
		items = append(items, grp)
	}
	for _, p := range pe {
		var out []scene.Item
		r.drawEdge(&out, p.ge, p.eg)
		if len(out) == 0 {
			continue
		}
		grp := &scene.Group{Items: out}
		grp.ID = p.ge.id
		grp.Tip = sc.AddTip(scene.Tip{Title: p.ge.tip})
		items = append(items, grp)
	}
	for _, gn := range r.nodes {
		var out []scene.Item
		r.drawNode(&out, gn)
		if len(out) == 0 {
			continue
		}
		grp := &scene.Group{Items: out}
		grp.ID = gn.n.name
		grp.Tip = sc.AddTip(scene.Tip{Title: gn.tip})
		items = append(items, grp)
	}
	// 连线文字最后画（在节点之上）
	for _, p := range pe {
		ge := p.ge
		if ge.st.invis || !p.eg.ok {
			continue
		}
		var out []scene.Item
		if ge.label != nil {
			r.drawText(&out, ge.label, p.lab[0], p.lab[1], ge.label.w, ge.fontColor)
		}
		if ge.xlabel != nil {
			r.drawText(&out, ge.xlabel, p.xlab[0], p.xlab[1], ge.xlabel.w, ge.fontColor)
		}
		if ge.headLabel != nil {
			r.drawText(&out, ge.headLabel, p.hl[0], p.hl[1], ge.headLabel.w, ge.portColor)
		}
		if ge.tailLab != nil {
			r.drawText(&out, ge.tailLab, p.tl[0], p.tl[1], ge.tailLab.w, ge.portColor)
		}
		items = append(items, out...)
	}
	if len(items) > 0 {
		sc.Add(&scene.Group{Items: items, TX: round2(dx), TY: round2(dy)})
	}
	if gl != nil {
		var out []scene.Item
		var tx float64
		switch glJust {
		case 'l':
			tx = pad + gl.w/2
		case 'r':
			tx = W - pad - gl.w/2
		default:
			tx = W / 2
		}
		ty := pad + gl.h/2
		if glLoc == 'b' {
			ty = H - pad - gl.h/2
		}
		r.drawText(&out, gl, tx, ty, gl.w, r.textColor(r.root, ""))
		sc.Add(out...)
	}
	return sc
}

// placeClusterTitles 居中的子图标题压到穿过的连线时，依次试靠左、靠右（与 Mermaid 的子图标题同一做法）。
func (r *renderer) placeClusterTitles(paths [][]pt) {
	for _, c := range r.clusters {
		if c.label == nil || c.labelJust != 'c' {
			continue
		}
		ty0 := c.y + 2
		if c.labelLoc == 'b' {
			ty0 = c.y + c.h - 6 - c.label.h
		}
		ty1 := ty0 + c.label.h + 4
		free := func(x0, x1 float64) bool {
			for _, poly := range paths {
				for i := 1; i < len(poly); i++ {
					if segRect(poly[i-1], poly[i], x0-4, ty0, x1-x0+8, ty1-ty0) {
						return false
					}
				}
			}
			return true
		}
		cx := c.x + c.w/2
		if free(cx-c.label.w/2, cx+c.label.w/2) {
			continue
		}
		if free(c.x+8, c.x+8+c.label.w) {
			c.labelJust = 'l'
		} else if free(c.x+c.w-8-c.label.w, c.x+c.w-8) {
			c.labelJust = 'r'
		}
	}
}

func round2(v float64) float64 { return math.Round(float64(v*100)) / 100 }
