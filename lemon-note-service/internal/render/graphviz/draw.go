package graphviz

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// pad 是图四周的留白（Graphviz 的 pad 缺省 4 磅）。
const pad = 4.0

func dashOf(st styleSet) []float64 {
	switch {
	case st.dashed:
		return []float64{5, 2}
	case st.dotted:
		return []float64{1, 5}
	}
	return nil
}

// ---------- 文字 ----------

// drawText 把文字块画在以 (cx, cy) 为中心、可用宽度 space 的框里。
func (r *renderer) drawText(out *[]scene.Item, tb *textBlock, cx, cy, space float64, color string) {
	if tb == nil || tb.empty() {
		return
	}
	space = math.Max(space, tb.w)
	y := cy - tb.h/2
	for _, l := range tb.lines {
		if l.h == 0 {
			continue
		}
		maxSize := 0.0
		for _, s := range l.spans {
			maxSize = math.Max(maxSize, s.f.size)
		}
		base := r.m.BaselineLH(y, "top", maxSize, 1, l.h)
		var x float64
		anchor := "middle"
		switch l.just {
		case 'l':
			x, anchor = cx-space/2, "start"
		case 'r':
			x, anchor = cx+space/2, "end"
		default:
			x = cx
		}
		if len(l.spans) == 1 {
			*out = append(*out, r.spanText(l.spans[0], x, base, anchor, color))
		} else {
			// 多段：从左端起逐段画
			left := x
			switch anchor {
			case "middle":
				left = x - l.w/2
			case "end":
				left = x - l.w
			}
			for _, s := range l.spans {
				if s.s != "" {
					*out = append(*out, r.spanText(s, left, base, "start", color))
				}
				left += r.m.Width(s.s, scene.Font{Size: s.f.size, Bold: s.f.bold, Mono: s.f.mono})
			}
		}
		y += l.h
	}
}

func (r *renderer) spanText(s span, x, base float64, anchor, color string) *scene.Text {
	t := &scene.Text{X: x, Y: base, S: s.s, Size: s.f.size, Color: color, Anchor: anchor}
	if anchor == "start" {
		t.Anchor = ""
	}
	if s.f.color != "" {
		t.Color = s.f.color
	}
	if s.f.bold {
		t.Weight = 700
	}
	if s.f.mono {
		t.Font = "mono"
	}
	t.Italic = s.f.italic
	if s.f.under {
		t.Deco = "underline"
	} else if s.f.strike {
		t.Deco = "line-through"
	}
	return t
}

// ---------- 节点 ----------

func ellipsePath(cx, cy, rx, ry float64) []scene.Seg {
	k := 0.5522847498
	return scene.P().M(cx+rx, cy).
		C(cx+rx, cy+float64(ry*k), cx+float64(rx*k), cy+ry, cx, cy+ry).
		C(cx-float64(rx*k), cy+ry, cx-rx, cy+float64(ry*k), cx-rx, cy).
		C(cx-rx, cy-float64(ry*k), cx-float64(rx*k), cy-ry, cx, cy-ry).
		C(cx+float64(rx*k), cy-ry, cx+rx, cy-float64(ry*k), cx+rx, cy).Z().D
}

func shift(ps []pt, x, y float64) []pt {
	out := make([]pt, len(ps))
	for i, p := range ps {
		out[i] = pt{p[0] + x, p[1] + y}
	}
	return out
}

// roundedPoly 圆角多边形（style=rounded 的多边形）。
func roundedPoly(ps []pt, rad float64) []scene.Seg {
	n := len(ps)
	b := scene.P()
	for i := 0; i < n; i++ {
		prev, cur, next := ps[(i+n-1)%n], ps[i], ps[(i+1)%n]
		l1 := fmath.Hypot(cur[0]-prev[0], cur[1]-prev[1])
		l2 := fmath.Hypot(next[0]-cur[0], next[1]-cur[1])
		rr := math.Min(rad, math.Min(l1, l2)/2)
		a := pt{cur[0] + float64((prev[0]-cur[0])/l1*rr), cur[1] + float64((prev[1]-cur[1])/l1*rr)}
		c := pt{cur[0] + float64((next[0]-cur[0])/l2*rr), cur[1] + float64((next[1]-cur[1])/l2*rr)}
		if i == 0 {
			b.M(a[0], a[1])
		} else {
			b.L(a[0], a[1])
		}
		b.Q(cur[0], cur[1], c[0], c[1])
	}
	return b.Z().D
}

func (r *renderer) drawNode(out *[]scene.Item, gn *gnode) {
	if gn.st.invis {
		return
	}
	cx, cy := gn.x, gn.y
	pen, fill, sw := gn.pen, gn.fill, gn.penW
	if sw <= 0 {
		pen = ""
	}
	dash := dashOf(gn.st)
	d := gn.desc
	periph := 1
	if v, ok := gn.n.attr["peripheries"]; ok {
		periph = int(math.Max(0, math.Min(10, num(v, 1))))
	} else {
		periph = d.peripheries
	}
	strokeOf := func(i int) string {
		if periph == 0 {
			return ""
		}
		return pen
	}
	g := &gn.g
	switch {
	case gn.rec != nil:
		x0, y0 := cx-gn.w/2, cy-gn.h/2
		rad := 0.0
		if gn.shape == "mrecord" || gn.st.rounded {
			rad = math.Min(12, math.Min(gn.w, gn.h)/4)
		}
		*out = append(*out, &scene.Rect{X: x0, Y: y0, W: gn.w, H: gn.h, R: rad, Fill: fill, Stroke: strokeOf(0), SW: sw, Dash: dash})
		r.drawRecord(out, gn.rec, x0, y0, pen, sw, gn.fontColor)
		return
	case d.special == "point":
		for i := len(g.radii) - 1; i >= 0; i-- {
			f := ""
			if i == 0 {
				f = fill
			}
			*out = append(*out, &scene.Circle{CX: cx, CY: cy, R: g.radii[i][0], Fill: f, Stroke: pen, SW: sw})
		}
		r.drawXLabel(out, gn)
		return
	case g.ellipse:
		if periph == 0 && fill != "" {
			rr := g.radii[0]
			*out = append(*out, &scene.Path{D: ellipsePath(cx, cy, rr[0], rr[1]), Fill: fill})
		}
		for i := len(g.radii) - 1; i >= 0 && periph > 0; i-- {
			rr := g.radii[i]
			f := ""
			if i == 0 {
				f = fill
			}
			if rr[0] == rr[1] {
				c := &scene.Circle{CX: cx, CY: cy, R: rr[0], Fill: f, Stroke: pen, SW: sw}
				if dash != nil {
					*out = append(*out, &scene.Path{D: ellipsePath(cx, cy, rr[0], rr[1]), Fill: f, Stroke: pen, SW: sw, Dash: dash})
				} else {
					*out = append(*out, c)
				}
			} else {
				*out = append(*out, &scene.Path{D: ellipsePath(cx, cy, rr[0], rr[1]), Fill: f, Stroke: pen, SW: sw, Dash: dash})
			}
		}
		if d.special == "diagonals" && periph > 0 {
			// Mcircle：上下各一条弦
			rr := g.radii[0]
			for _, s := range []float64{-1, 1} {
				yy := cy + float64(float64(s*rr[1])*0.75)
				dx := float64(rr[0] * math.Sqrt(1-0.75*0.75))
				*out = append(*out, &scene.Line{X1: cx - dx, Y1: yy, X2: cx + dx, Y2: yy, Stroke: pen, SW: sw})
			}
		}
	case d.special == "cylinder":
		w, h := g.inner[0], g.inner[1]
		x0, y0 := cx-w/2, cy-h/2
		ry := h / 11
		k := 0.5522847498
		rx := w / 2
		top, bot := y0+ry, y0+h-ry
		body := scene.P().M(x0, top).
			C(x0, top-float64(ry*k), cx-float64(rx*k), top-ry, cx, top-ry).
			C(cx+float64(rx*k), top-ry, x0+w, top-float64(ry*k), x0+w, top).
			L(x0+w, bot).
			C(x0+w, bot+float64(ry*k), cx+float64(rx*k), bot+ry, cx, bot+ry).
			C(cx-float64(rx*k), bot+ry, x0, bot+float64(ry*k), x0, bot).Z()
		*out = append(*out, &scene.Path{D: body.D, Fill: fill, Stroke: strokeOf(0), SW: sw, Dash: dash})
		front := scene.P().M(x0, top).
			C(x0, top+float64(ry*k), cx-float64(rx*k), top+ry, cx, top+ry).
			C(cx+float64(rx*k), top+ry, x0+w, top+float64(ry*k), x0+w, top)
		*out = append(*out, &scene.Path{D: front.D, Stroke: strokeOf(0), SW: sw, Dash: dash})
	default:
		if len(g.rings) == 0 {
			break
		}
		if periph == 0 && fill != "" {
			*out = append(*out, &scene.Path{D: scene.P().Poly(shift(g.rings[0], cx, cy), true).D, Fill: fill})
		}
		for i := len(g.rings) - 1; i >= 0 && periph > 0; i-- {
			ps := shift(g.rings[i], cx, cy)
			f := ""
			if i == 0 {
				f = fill
			}
			if d.special == "underline" {
				if f != "" {
					*out = append(*out, &scene.Path{D: scene.P().Poly(ps, true).D, Fill: f})
				}
				*out = append(*out, &scene.Line{X1: ps[3][0], Y1: ps[3][1], X2: ps[2][0], Y2: ps[2][1], Stroke: pen, SW: sw, Dash: dash})
				continue
			}
			if d.special == "note" && len(ps) == 4 {
				k := math.Min(12, math.Min(gn.g.inner[0], gn.g.inner[1])/3)
				ps = []pt{ps[0], {ps[1][0] - k, ps[1][1]}, {ps[1][0], ps[1][1] + k}, ps[2], ps[3]}
			}
			var dd []scene.Seg
			if gn.st.rounded && i == 0 {
				dd = roundedPoly(ps, 12)
			} else {
				dd = scene.P().Poly(ps, true).D
			}
			*out = append(*out, &scene.Path{D: dd, Fill: f, Stroke: pen, SW: sw, Dash: dash, Join: "miter"})
		}
		if periph > 0 {
			r.decorate(out, gn, shift(g.rings[0], cx, cy), pen, sw)
		}
	}
	// 标签
	if gn.html != nil {
		r.drawHTML(out, gn.html, cx-gn.html.w/2, cy-gn.html.h/2, gn.fontColor, pen, gn.fontSet)
	} else if gn.text != nil {
		ty := cy
		switch gn.labelLoc {
		case 't':
			ty = cy - gn.h/2 + gn.text.h/2 + 4
		case 'b':
			ty = cy + gn.h/2 - gn.text.h/2 - 4
		}
		r.drawText(out, gn.text, cx, ty, gn.textSpace, gn.fontColor)
	}
	r.drawXLabel(out, gn)
}

// decorate 画 note、tab、folder、box3d、component、Msquare / Mdiamond 的装饰线。
func (r *renderer) decorate(out *[]scene.Item, gn *gnode, ps []pt, pen string, sw float64) {
	if len(ps) < 4 {
		return
	}
	line := func(a, b pt) {
		*out = append(*out, &scene.Line{X1: a[0], Y1: a[1], X2: b[0], Y2: b[1], Stroke: pen, SW: sw})
	}
	poly := func(p []pt, fill string) {
		*out = append(*out, &scene.Path{D: scene.P().Poly(p, false).D, Fill: fill, Stroke: pen, SW: sw})
	}
	x0, y0 := ps[0][0], ps[0][1]
	x1, y1 := ps[2][0], ps[2][1]
	switch gn.desc.special {
	case "note":
		k := math.Min(12, math.Min(gn.g.inner[0], gn.g.inner[1])/3)
		poly([]pt{{x1 - k, y0}, {x1 - k, y0 + k}, {x1, y0 + k}}, "")
	case "tab":
		poly([]pt{{x0, y0}, {x0, y0 - 4}, {x0 + 12, y0 - 4}, {x0 + 12, y0}}, "")
	case "folder":
		w := x1 - x0
		poly([]pt{{x1 - float64(w*0.45), y0}, {x1 - float64(w*0.4), y0 - 4}, {x1 - 6, y0 - 4}, {x1, y0}}, "")
	case "box3d":
		k := 4.0
		poly([]pt{{x0, y0}, {x0 + k, y0 - k}, {x1 + k, y0 - k}, {x1 + k, y1 - k}, {x1, y1}}, "")
		line(pt{x1, y0}, pt{x1 + k, y0 - k})
	case "component":
		for _, yy := range []float64{y0 + float64((y1-y0)*0.25), y0 + float64((y1-y0)*0.6)} {
			*out = append(*out, &scene.Rect{X: x0 - 4, Y: yy, W: 8, H: 6, Fill: gn.fill, Stroke: pen, SW: sw})
		}
	case "diagonals":
		k := 0.2
		if gn.shape == "mdiamond" {
			// 四个角各一条短线
			for i := range ps {
				a, b, c := ps[(i+len(ps)-1)%len(ps)], ps[i], ps[(i+1)%len(ps)]
				p1 := pt{b[0] + float64((a[0]-b[0])*k), b[1] + float64((a[1]-b[1])*k)}
				p2 := pt{b[0] + float64((c[0]-b[0])*k), b[1] + float64((c[1]-b[1])*k)}
				line(p1, p2)
			}
			return
		}
		d := float64(math.Min(x1-x0, y1-y0) * 0.25)
		line(pt{x0, y0 + d}, pt{x0 + d, y0})
		line(pt{x1 - d, y0}, pt{x1, y0 + d})
		line(pt{x1, y1 - d}, pt{x1 - d, y1})
		line(pt{x0 + d, y1}, pt{x0, y1 - d})
	}
}

func (r *renderer) drawRecord(out *[]scene.Item, f *rfield, x0, y0 float64, pen string, sw float64, color string) {
	if f.text != nil {
		r.drawText(out, f.text, x0+f.x+f.fw/2, y0+f.y+f.fh/2, f.fw-16, color)
		return
	}
	for i, k := range f.kids {
		if i > 0 && pen != "" {
			if f.horiz {
				*out = append(*out, &scene.Line{X1: x0 + k.x, Y1: y0 + k.y, X2: x0 + k.x, Y2: y0 + k.y + k.fh, Stroke: pen, SW: sw})
			} else {
				*out = append(*out, &scene.Line{X1: x0 + k.x, Y1: y0 + k.y, X2: x0 + k.x + k.fw, Y2: y0 + k.y, Stroke: pen, SW: sw})
			}
		}
		r.drawRecord(out, k, x0, y0, pen, sw, color)
	}
}

// drawHTML 画 HTML 标签：左上角在 (x, y)。
// fixed 为真时 color 是写明的 fontcolor；否则深色主题下在有底色的表格、单元格里按底色的明暗换成黑色。
func (r *renderer) drawHTML(out *[]scene.Item, l *hlabel, x, y float64, color, pen string, fixed bool) {
	if l.text != nil {
		r.drawText(out, l.text, x+l.w/2, y+l.h/2, l.w, color)
		return
	}
	t := l.table
	tpen := pen
	if t.color != "" {
		tpen = t.color
	}
	rad := 0.0
	if t.rounded {
		rad = 6
	}
	if t.bg != "" || t.border > 0 {
		st := ""
		if t.border > 0 {
			st = tpen
		}
		*out = append(*out, &scene.Rect{X: x + t.border/2, Y: y + t.border/2, W: t.w - t.border, H: t.h - t.border, R: rad, Fill: t.bg, Stroke: st, SW: t.border})
	}
	for _, row := range t.rows {
		for _, c := range row {
			cpen := tpen
			if c.color != "" {
				cpen = c.color
			}
			if c.bg != "" || c.border > 0 {
				st := ""
				if c.border > 0 {
					st = cpen
				}
				if t.spacing == 0 {
					// 单元格紧挨着：边框画在格线上，相邻两格的边框重合成一条
					*out = append(*out, &scene.Rect{X: x + c.x, Y: y + c.y, W: c.w, H: c.h, Fill: c.bg, Stroke: st, SW: c.border})
				} else {
					*out = append(*out, &scene.Rect{X: x + c.x + c.border/2, Y: y + c.y + c.border/2, W: c.w - c.border, H: c.h - c.border, Fill: c.bg, Stroke: st, SW: c.border})
				}
			}
			if c.content == nil {
				continue
			}
			cx, cy := cellContentPos(c)
			ccolor := color
			if bg := firstNonEmpty(c.bg, t.bg); !fixed && r.th.Dark && bg != "" {
				ccolor = scene.Contrast(bg, "#000000", color)
			}
			if c.content.text != nil {
				tx := x + cx + c.content.w/2
				if c.align == "" || c.align == "center" {
					tx = x + c.x + c.w/2
				}
				r.drawText(out, c.content.text, tx, y+cy+c.content.h/2, c.content.w, ccolor)
			} else {
				r.drawHTML(out, c.content, x+cx, y+cy, ccolor, cpen, fixed)
			}
		}
	}
	// 分隔线
	for row := range t.hrRows {
		if row <= 0 || row >= t.nrow {
			continue
		}
		yy := y + t.border + t.spacing/2
		for k := 0; k < row; k++ {
			yy += t.rowH[k] + t.spacing
		}
		*out = append(*out, &scene.Line{X1: x + t.border, Y1: yy, X2: x + t.w - t.border, Y2: yy, Stroke: tpen, SW: 1})
	}
	for col := range t.vrCols {
		if col <= 0 || col >= t.ncol {
			continue
		}
		xx := x + t.border + t.spacing/2
		for k := 0; k < col; k++ {
			xx += t.colW[k] + t.spacing
		}
		*out = append(*out, &scene.Line{X1: xx, Y1: y + t.border, X2: xx, Y2: y + t.h - t.border, Stroke: tpen, SW: 1})
	}
}

func (r *renderer) drawXLabel(out *[]scene.Item, gn *gnode) {
	if gn.xlabel == nil {
		return
	}
	// 放在节点左上角外侧
	x := gn.x - gn.w/2 - gn.xlabel.w/2
	y := gn.y - gn.h/2 - gn.xlabel.h/2
	r.drawText(out, gn.xlabel, x, y, gn.xlabel.w, gn.fontColor)
}

// xlabelBox 是节点 xlabel 占的范围（求包围盒用）。
func (gn *gnode) xlabelBox() (x0, y0, x1, y1 float64, ok bool) {
	if gn.xlabel == nil {
		return
	}
	x1 = gn.x - gn.w/2
	y1 = gn.y - gn.h/2
	return x1 - gn.xlabel.w, y1 - gn.xlabel.h, x1, y1, true
}

// ---------- 子图框 ----------

func (r *renderer) drawCluster(out *[]scene.Item, c *gcluster) {
	if c.st.invis {
		return
	}
	rad := 0.0
	if c.st.rounded {
		rad = 12
	}
	pen := c.pen
	if c.penW <= 0 {
		pen = ""
	}
	*out = append(*out, &scene.Rect{X: c.x, Y: c.y, W: c.w, H: c.h, R: rad, Fill: c.fill, Stroke: pen, SW: c.penW, Dash: dashOf(c.st)})
	if c.label == nil {
		return
	}
	var tx float64
	switch c.labelJust {
	case 'l':
		tx = c.x + 8 + c.label.w/2
	case 'r':
		tx = c.x + c.w - 8 - c.label.w/2
	default:
		tx = c.x + c.w/2
	}
	ty := c.y + 4 + c.label.h/2
	if c.labelLoc == 'b' {
		ty = c.y + c.h - 4 - c.label.h/2
	}
	r.drawText(out, c.label, tx, ty, c.label.w, c.fontColor)
}

// ---------- 连线 ----------

// portAnchor 求连线在节点 gn 上的落点：port 可以是字段名、字段名:方位或方位。返回端口中心、落在外框上的点（方位给定时）
// 以及端口框（相对画布）。
type anchor struct {
	center pt
	fixed  bool // 落点已确定（写了方位）
	at     pt
	box    [4]float64
	hasBox bool
}

var compass = map[string][2]float64{
	"n": {0, -1}, "ne": {1, -1}, "e": {1, 0}, "se": {1, 1}, "s": {0, 1}, "sw": {-1, 1}, "w": {-1, 0}, "nw": {-1, -1},
}

func (r *renderer) portAnchor(gn *gnode, port string) anchor {
	a := anchor{center: pt{gn.x, gn.y}}
	if port == "" {
		return a
	}
	name, cp := port, ""
	if i := strings.LastIndexByte(port, ':'); i >= 0 {
		name, cp = port[:i], strings.ToLower(port[i+1:])
	}
	if rc, ok := gn.ports[name]; ok {
		x0, y0 := gn.x-gn.w/2+rc[0], gn.y-gn.h/2+rc[1]
		a.box = [4]float64{x0, y0, rc[2], rc[3]}
		a.hasBox = true
		a.center = pt{x0 + rc[2]/2, y0 + rc[3]/2}
	} else if cp == "" {
		cp = strings.ToLower(name)
	}
	if d, ok := compass[cp]; ok {
		if a.hasBox {
			b := a.box
			a.at = pt{b[0] + b[2]/2 + float64(d[0]*b[2])/2, b[1] + b[3]/2 + float64(d[1]*b[3])/2}
			// 字段在节点内部时，把落点推到节点外框上
			if !onRectEdge(a.at, gn) {
				a.at = rectBoundary(gn.x, gn.y, gn.w, gn.h, a.at[0]-gn.x+float64(d[0]*1e-3), a.at[1]-gn.y+float64(d[1]*1e-3))
				if d[0] == 0 {
					a.at[0] = b[0] + b[2]/2
				}
				if d[1] == 0 {
					a.at[1] = b[1] + b[3]/2
				}
			}
		} else {
			a.at = gn.g.boundaryPoint(gn.x, gn.y, float64(d[0]*gn.w)/2, float64(d[1]*gn.h)/2)
		}
		a.fixed = true
	}
	return a
}

func onRectEdge(p pt, gn *gnode) bool {
	return math.Abs(math.Abs(p[0]-gn.x)-gn.w/2) < 0.5 || math.Abs(math.Abs(p[1]-gn.y)-gn.h/2) < 0.5
}

// clipEnd 把折线从节点内部的部分去掉，起点落到外形（或端口框）边上。pts[0] 在节点里。
func (r *renderer) clipStart(pts []pt, gn *gnode, an anchor) []pt {
	if len(pts) < 2 {
		return pts
	}
	out := append([]pt(nil), pts...)
	out[0] = an.center
	if an.fixed {
		// 去掉还在节点里的中间点
		i := 1
		for i < len(out)-1 && gn.g.contains(out[i][0]-gn.x, out[i][1]-gn.y) {
			i++
		}
		return append([]pt{an.at}, out[i:]...)
	}
	i := 1
	for i < len(out)-1 && gn.g.contains(out[i][0]-gn.x, out[i][1]-gn.y) {
		i++
	}
	nx := out[i]
	if an.hasBox {
		fx, fy, fw, fh := gn.x-gn.w/2, gn.y-gn.h/2, gn.w, gn.h
		if gn.html != nil {
			fx, fy, fw, fh = gn.x-gn.html.w/2, gn.y-gn.html.h/2, gn.html.w, gn.html.h
		}
		dx, dy := nx[0]-an.center[0], nx[1]-an.center[1]
		if r.engine == "dot" && !r.fastMode {
			// 分层图里连线沿层间方向离开端口：上下（左右）边上、端口的横（纵）坐标处
			vert := r.rankdir == "TB" || r.rankdir == "BT"
			if vert && math.Abs(dy) > float64(math.Abs(dx)*0.2) {
				y := fy
				if dy > 0 {
					y = fy + fh
				}
				return append([]pt{{an.center[0], y}}, out[i:]...)
			}
			if !vert && math.Abs(dx) > float64(math.Abs(dy)*0.2) {
				x := fx
				if dx > 0 {
					x = fx + fw
				}
				return append([]pt{{x, an.center[1]}}, out[i:]...)
			}
		}
		// 从端口中心射向下一点，取离开节点外框的点
		p := exitRect(an.center, dx, dy, fx, fy, fw, fh)
		return append([]pt{p}, out[i:]...)
	}
	p := gn.g.boundaryPoint(gn.x, gn.y, nx[0]-gn.x, nx[1]-gn.y)
	return append([]pt{p}, out[i:]...)
}

// shiftInterior 端口让连线的端点离开了节点中心时，中间点按位置比例跟着挪（分层图只挪层内方向），曲线不至于扭成 S 形。
func shiftInterior(p []pt, a, b pt, layered, horiz bool) []pt {
	n := len(p)
	if n < 3 {
		return p
	}
	da := pt{a[0] - p[0][0], a[1] - p[0][1]}
	db := pt{b[0] - p[n-1][0], b[1] - p[n-1][1]}
	if layered {
		if horiz {
			da[0], db[0] = 0, 0
		} else {
			da[1], db[1] = 0, 0
		}
	}
	if da == (pt{}) && db == (pt{}) {
		return p
	}
	out := append([]pt(nil), p...)
	for k := 1; k < n-1; k++ {
		t := float64(k) / float64(n-1)
		out[k] = pt{p[k][0] + float64((1-t)*da[0]) + float64(t*db[0]), p[k][1] + float64((1-t)*da[1]) + float64(t*db[1])}
	}
	return out
}

// exitRect 从框内点 a 沿 (dx, dy) 射出，求离开矩形 (x, y, w, h) 的点。
func exitRect(a pt, dx, dy, x, y, w, h float64) pt {
	t := math.Inf(1)
	if dx > 0 {
		t = math.Min(t, (x+w-a[0])/dx)
	} else if dx < 0 {
		t = math.Min(t, (x-a[0])/dx)
	}
	if dy > 0 {
		t = math.Min(t, (y+h-a[1])/dy)
	} else if dy < 0 {
		t = math.Min(t, (y-a[1])/dy)
	}
	if math.IsInf(t, 0) || t < 0 {
		return a
	}
	return pt{a[0] + float64(dx*t), a[1] + float64(dy*t)}
}

func reversePts(p []pt) []pt {
	out := make([]pt, len(p))
	for i := range p {
		out[i] = p[len(p)-1-i]
	}
	return out
}

func unit(a, b pt) (float64, float64) {
	dx, dy := b[0]-a[0], b[1]-a[1]
	d := fmath.Hypot(dx, dy)
	if d < 1e-9 {
		return 0, 1
	}
	return dx / d, dy / d
}

// shortenEnd 把折线终点沿最后一段往回缩 d。
func shortenEnd(p []pt, d float64) []pt {
	if len(p) < 2 || d <= 0 {
		return p
	}
	out := append([]pt(nil), p...)
	n := len(out)
	ux, uy := unit(out[n-2], out[n-1])
	l := fmath.Hypot(out[n-1][0]-out[n-2][0], out[n-1][1]-out[n-2][1])
	d = math.Min(d, float64(l*0.95))
	out[n-1] = pt{out[n-1][0] - float64(ux*d), out[n-1][1] - float64(uy*d)}
	return out
}

// basis 是三次 B 样条（经过首尾点、中间点作控制点），与 Mermaid 的连线一致。
func basis(p []pt) []scene.Seg {
	b := scene.P()
	switch len(p) {
	case 0:
		return nil
	case 1:
		return b.M(p[0][0], p[0][1]).D
	case 2:
		return b.M(p[0][0], p[0][1]).L(p[1][0], p[1][1]).D
	}
	b.M(p[0][0], p[0][1])
	x0, y0 := p[0][0], p[0][1]
	x1, y1 := p[1][0], p[1][1]
	b.L((float64(5*x0)+x1)/6, (float64(5*y0)+y1)/6)
	seg := func(x, y float64) {
		b.C((float64(2*x0)+x1)/3, (float64(2*y0)+y1)/3, (x0+float64(2*x1))/3, (y0+float64(2*y1))/3, (x0+float64(4*x1)+x)/6, (y0+float64(4*y1)+y)/6)
		x0, y0, x1, y1 = x1, y1, x, y
	}
	for i := 2; i < len(p); i++ {
		seg(p[i][0], p[i][1])
	}
	seg(x1, y1)
	b.L(x1, y1)
	return b.D
}

// edgeGeometry 求连线的画法：路径、两端箭头的尖端与方向。
type edgeGeom struct {
	path             []scene.Seg
	line             []pt // 未缩短的折线（端点在外框上）
	headTip, tailTip pt
	headDir, tailDir [2]float64
	ok               bool
}

func (r *renderer) edgeGeometry(ge *gedge) edgeGeom {
	var eg edgeGeom
	pts := ge.pts
	if len(pts) < 2 {
		return eg
	}
	if !ge.loop {
		ta, ha := r.portAnchor(ge.t, ge.e.tailPort), r.portAnchor(ge.h, ge.e.headPort)
		pts = shiftInterior(pts, ta.center, ha.center, r.engine == "dot" && !r.fastMode, r.rankdir == "LR" || r.rankdir == "RL")
		pts = r.clipStart(pts, ge.t, ta)
		pts = reversePts(r.clipStart(reversePts(pts), ge.h, ha))
	}
	if len(pts) < 2 {
		return eg
	}
	n := len(pts)
	if fmath.Hypot(pts[n-1][0]-pts[0][0], pts[n-1][1]-pts[0][1]) < 0.01 && n == 2 {
		return eg
	}
	eg.line = pts
	eg.headTip, eg.tailTip = pts[n-1], pts[0]
	hx, hy := unit(pts[n-2], pts[n-1])
	tx, ty := unit(pts[1], pts[0])
	eg.headDir, eg.tailDir = [2]float64{hx, hy}, [2]float64{tx, ty}
	line := pts
	if len(ge.head) > 0 {
		line = shortenEnd(line, arrowLength(ge.head, ge.arrowSize))
	}
	if len(ge.tail) > 0 {
		line = reversePts(shortenEnd(reversePts(line), arrowLength(ge.tail, ge.arrowSize)))
	}
	if ge.curved && len(line) > 2 {
		eg.path = basis(line)
	} else {
		eg.path = scene.P().Poly(line, false).D
	}
	eg.ok = true
	return eg
}

func (r *renderer) drawEdge(out *[]scene.Item, ge *gedge, eg edgeGeom) {
	if ge.st.invis || !eg.ok {
		return
	}
	pen := ge.pen
	sw := ge.penW
	if pen == "" {
		return
	}
	if sw > 0 {
		*out = append(*out, &scene.Path{D: eg.path, Stroke: pen, SW: sw, Dash: dashOf(ge.st)})
	}
	if len(ge.head) > 0 {
		drawArrow(out, ge.head, eg.headTip, eg.headDir[0], eg.headDir[1], ge.arrowSize, math.Max(sw, 1), pen)
	}
	if len(ge.tail) > 0 {
		drawArrow(out, ge.tail, eg.tailTip, eg.tailDir[0], eg.tailDir[1], ge.arrowSize, math.Max(sw, 1), pen)
	}
}

// portLabelPos 求 headlabel / taillabel 的中心：从端点沿连线方向转 labelangle 度、距离 10 × labeldistance，
// 再往外让出文字半径，不压在线上。
func portLabelPos(tip pt, away [2]float64, ang, dist float64, tb *textBlock) pt {
	a := float64(-ang*math.Pi) / 180
	d := float64(10 * dist)
	along := float64(d * fmath.Cos(a))
	side := float64(d * fmath.Sin(a))
	// 法向（labelangle 为负时在线的右侧，y 向下的坐标里即逆时针）
	nx, ny := -away[1], away[0]
	sgn := 1.0
	if side < 0 {
		sgn = -1
	}
	// 侧向再让出文字框在法向上的半宽，沿线方向让出半高，文字不压线、不压节点
	side += float64(sgn * (float64(math.Abs(nx)*tb.w)/2 + float64(math.Abs(ny)*tb.h)/2 + 1))
	along += float64(math.Abs(away[0])*tb.w)/2 + float64(math.Abs(away[1])*tb.h)/2
	return pt{tip[0] + float64(away[0]*along) + float64(nx*side), tip[1] + float64(away[1]*along) + float64(ny*side)}
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}
