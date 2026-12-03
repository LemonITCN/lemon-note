package whiteboard

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/rough"
)

// 本文件对应 Excalidraw 0.18 的 scene/Shape.ts：按元素生成手绘风图形（元素自身坐标系，原点在元素 x、y），
// 参数规则与 generateRoughOptions、getArrowheadPoints、generateElbowArrowShape 一致。

const (
	proportionalRadius = 0.25
	adaptiveRadius     = 32.0
	lineConfirm        = 8.0
	boundTextPadding   = 5.0
)

func dashDashed(sw float64) []float64 { return []float64{8, 8 + sw} }
func dashDotted(sw float64) []float64 { return []float64{1.5, 6 + sw} }

func canChangeRoundness(t string) bool {
	switch t {
	case "rectangle", "iframe", "embeddable", "line", "diamond", "image":
		return true
	}
	return false
}

func adjustRoughness(e *Elem) float64 {
	r := e.Roughness
	maxS := math.Max(e.W, e.H)
	minS := math.Min(e.W, e.H)
	if (minS >= 20 && maxS >= 50) || (minS >= 15 && e.Roundness != nil && canChangeRoundness(e.Type)) || (isLinear(e) && maxS >= 50) {
		return r
	}
	div := 2.0
	if maxS < 10 {
		div = 3
	}
	return math.Min(r/div, 2.5)
}

// cornerRadius 与 Excalidraw 的 getCornerRadius 相同。
func cornerRadius(x float64, e *Elem) float64 {
	if e.Roundness == nil {
		return 0
	}
	switch e.Roundness.Type {
	case 1, 2:
		return float64(x * proportionalRadius)
	case 3:
		fixed := adaptiveRadius
		if e.Roundness.Value != nil {
			fixed = *e.Roundness.Value
		}
		if x <= fixed/proportionalRadius {
			return float64(x * proportionalRadius)
		}
		return fixed
	}
	return 0
}

func isPathALoop(pts [][2]float64) bool {
	if len(pts) >= 3 {
		a, b := pts[0], pts[len(pts)-1]
		return fmath.Hypot(a[0]-b[0], a[1]-b[1]) <= lineConfirm
	}
	return false
}

// roughOptions 与 Excalidraw 的 generateRoughOptions 相同。
func roughOptions(e *Elem, continuous bool) rough.Options {
	o := rough.Defaults()
	o.Seed = e.Seed
	switch e.StrokeStyle {
	case "dashed":
		o.StrokeLineDash = dashDashed(e.StrokeWidth)
	case "dotted":
		o.StrokeLineDash = dashDotted(e.StrokeWidth)
	}
	o.DisableMultiStroke = e.StrokeStyle != "solid"
	o.StrokeWidth = e.StrokeWidth
	if e.StrokeStyle != "solid" {
		o.StrokeWidth = e.StrokeWidth + 0.5
	}
	o.FillWeight = e.StrokeWidth / 2
	o.HachureGap = float64(e.StrokeWidth * 4)
	o.Roughness = adjustRoughness(e)
	o.Stroke = e.StrokeColor
	o.PreserveVertices = continuous || e.Roughness < 2
	switch e.Type {
	case "rectangle", "iframe", "embeddable", "diamond", "ellipse":
		o.FillStyle = e.FillStyle
		if !isTransparent(e.BackgroundColor) {
			o.Fill = e.BackgroundColor
		}
		if e.Type == "ellipse" {
			o.CurveFitting = 1
		}
	case "line", "freedraw":
		if isPathALoop(e.Points) {
			o.FillStyle = e.FillStyle
			if e.BackgroundColor != "transparent" && e.BackgroundColor != "" {
				o.Fill = e.BackgroundColor
			}
		}
	}
	return o
}

// iframeLike 对应 modifyIframeLikeForRoughOptions（按导出处理：没有描边也没有填充时画灰底占位）。
func iframeLike(e *Elem) *Elem {
	if !isIframeLike(e) {
		return e
	}
	c := *e
	if isTransparent(e.BackgroundColor) && isTransparent(e.StrokeColor) {
		c.Roughness = 0
		c.BackgroundColor = "#d3d3d3"
		c.FillStyle = "solid"
	} else if e.Type == "iframe" {
		if isTransparent(c.StrokeColor) {
			c.StrokeColor = "#000000"
		}
		if isTransparent(c.BackgroundColor) {
			c.BackgroundColor = "#f4f4f6"
		}
	}
	return &c
}

func diamondPoints(e *Elem) (topX, topY, rightX, rightY, bottomX, bottomY, leftX, leftY float64) {
	topX = math.Floor(e.W/2) + 1
	topY = 0
	rightX = e.W
	rightY = math.Floor(e.H/2) + 1
	bottomX = topX
	bottomY = e.H
	leftX = 0
	leftY = rightY
	return
}

func roundRectPath(w, h, r float64) string {
	n := jsNum
	return "M " + n(r) + " 0 L " + n(w-r) + " 0 Q " + n(w) + " 0, " + n(w) + " " + n(r) + " L " + n(w) + " " + n(h-r) +
		" Q " + n(w) + " " + n(h) + ", " + n(w-r) + " " + n(h) + " L " + n(r) + " " + n(h) + " Q 0 " + n(h) + ", 0 " + n(h-r) +
		" L 0 " + n(r) + " Q 0 0, " + n(r) + " 0"
}

// shapes 生成元素的手绘图形（元素自身坐标系）。bg 是画布背景色（空心箭头头部的填充）。
func shapes(e *Elem, bg string) []*rough.Drawable {
	switch e.Type {
	case "rectangle", "iframe", "embeddable":
		m := iframeLike(e)
		if e.Roundness != nil {
			r := cornerRadius(math.Min(e.W, e.H), e)
			return []*rough.Drawable{rough.Path(roundRectPath(e.W, e.H, r), roughOptions(m, true))}
		}
		return []*rough.Drawable{rough.Rectangle(0, 0, e.W, e.H, roughOptions(m, false))}
	case "diamond":
		tx, ty, rx, ry, bx, by, lx, ly := diamondPoints(e)
		if e.Roundness != nil {
			vr := cornerRadius(math.Abs(tx-lx), e)
			hr := cornerRadius(math.Abs(ry-ty), e)
			n := jsNum
			var b strings.Builder
			b.WriteString("M " + n(tx+vr) + " " + n(ty+hr) + " L " + n(rx-vr) + " " + n(ry-hr) + "\n")
			b.WriteString("            C " + n(rx) + " " + n(ry) + ", " + n(rx) + " " + n(ry) + ", " + n(rx-vr) + " " + n(ry+hr) + "\n")
			b.WriteString("            L " + n(bx+vr) + " " + n(by-hr) + "\n")
			b.WriteString("            C " + n(bx) + " " + n(by) + ", " + n(bx) + " " + n(by) + ", " + n(bx-vr) + " " + n(by-hr) + "\n")
			b.WriteString("            L " + n(lx+vr) + " " + n(ly+hr) + "\n")
			b.WriteString("            C " + n(lx) + " " + n(ly) + ", " + n(lx) + " " + n(ly) + ", " + n(lx+vr) + " " + n(ly-hr) + "\n")
			b.WriteString("            L " + n(tx-vr) + " " + n(ty+hr) + "\n")
			b.WriteString("            C " + n(tx) + " " + n(ty) + ", " + n(tx) + " " + n(ty) + ", " + n(tx+vr) + " " + n(ty+hr))
			return []*rough.Drawable{rough.Path(b.String(), roughOptions(e, true))}
		}
		return []*rough.Drawable{rough.Polygon([]rough.Point{{tx, ty}, {rx, ry}, {bx, by}, {lx, ly}}, roughOptions(e, false))}
	case "ellipse":
		return []*rough.Drawable{rough.Ellipse(e.W/2, e.H/2, e.W, e.H, roughOptions(e, false))}
	case "line", "arrow":
		return linearShapes(e, bg)
	case "freedraw":
		if isPathALoop(e.Points) {
			pts := rough.Simplify(e.Points, 0.75)
			o := roughOptions(e, false)
			o.Stroke = "none"
			return []*rough.Drawable{rough.Curve(pts, o)}
		}
	}
	return nil
}

func linearShapes(e *Elem, bg string) []*rough.Drawable {
	o := roughOptions(e, false)
	pts := e.Points
	if len(pts) == 0 {
		pts = [][2]float64{{0, 0}}
	}
	var out []*rough.Drawable
	if e.Elbowed {
		for _, p := range pts {
			if math.Abs(p[0]) > 1e6 || math.Abs(p[1]) > 1e6 {
				return nil
			}
		}
		out = []*rough.Drawable{rough.Path(elbowPath(pts, 16), roughOptions(e, true))}
	} else if e.Roundness == nil {
		if o.Fill != "" {
			out = []*rough.Drawable{rough.Polygon(pts, o)}
		} else {
			out = []*rough.Drawable{rough.LinearPath(pts, o)}
		}
	} else {
		out = []*rough.Drawable{rough.Curve(pts, o)}
	}
	if e.Type == "arrow" {
		if e.StartArrowhead != "" {
			out = append(out, arrowheadShapes(e, out, "start", e.StartArrowhead, &o, bg)...)
		}
		if e.EndArrowhead != "" {
			out = append(out, arrowheadShapes(e, out, "end", e.EndArrowhead, &o, bg)...)
		}
	}
	return out
}

func headingHorizontal(p, q [2]float64) bool {
	// 与 headingForPointIsHorizontal（vectorToHeading）相同
	x, y := p[0]-q[0], p[1]-q[1]
	ay := math.Abs(y)
	return x > ay || x <= -ay
}

func elbowPath(points [][2]float64, radius float64) string {
	var sub [][2]float64
	for i := 1; i < len(points)-1; i++ {
		prev, next, point := points[i-1], points[i+1], points[i]
		prevH := headingHorizontal(point, prev)
		nextH := headingHorizontal(next, point)
		corner := math.Min(radius, math.Min(fmath.Hypot(point[0]-next[0], point[1]-next[1])/2, fmath.Hypot(point[0]-prev[0], point[1]-prev[1])/2))
		if prevH {
			if prev[0] < point[0] {
				sub = append(sub, [2]float64{point[0] - corner, point[1]})
			} else {
				sub = append(sub, [2]float64{point[0] + corner, point[1]})
			}
		} else if prev[1] < point[1] {
			sub = append(sub, [2]float64{point[0], point[1] - corner})
		} else {
			sub = append(sub, [2]float64{point[0], point[1] + corner})
		}
		sub = append(sub, point)
		if nextH {
			if next[0] < point[0] {
				sub = append(sub, [2]float64{point[0] - corner, point[1]})
			} else {
				sub = append(sub, [2]float64{point[0] + corner, point[1]})
			}
		} else if next[1] < point[1] {
			sub = append(sub, [2]float64{point[0], point[1] - corner})
		} else {
			sub = append(sub, [2]float64{point[0], point[1] + corner})
		}
	}
	n := jsNum
	d := []string{"M " + n(points[0][0]) + " " + n(points[0][1])}
	for i := 0; i+2 < len(sub); i += 3 {
		d = append(d, "L "+n(sub[i][0])+" "+n(sub[i][1]))
		d = append(d, "Q "+n(sub[i+1][0])+" "+n(sub[i+1][1])+", "+n(sub[i+2][0])+" "+n(sub[i+2][1]))
	}
	last := points[len(points)-1]
	d = append(d, "L "+n(last[0])+" "+n(last[1]))
	return strings.Join(d, " ")
}

// curvePathOps 与 getCurvePathOps 相同：第一个 path 类型的命令组。
func curvePathOps(d *rough.Drawable) []rough.Op {
	if d == nil {
		return nil
	}
	for _, s := range d.Sets {
		if s.Type == "path" {
			return s.Ops
		}
	}
	if len(d.Sets) > 0 {
		return d.Sets[0].Ops
	}
	return nil
}

func arrowheadSize(h string) float64 {
	switch h {
	case "arrow":
		return 25
	case "diamond", "diamond_outline":
		return 12
	case "crowfoot_many", "crowfoot_one", "crowfoot_one_or_many":
		return 20
	}
	return 15
}

func arrowheadAngle(h string) float64 {
	switch h {
	case "bar":
		return 90
	case "arrow":
		return 20
	}
	return 25
}

func rotPt(p, c [2]float64, a float64) [2]float64 {
	s, co := fmath.Sin(a), fmath.Cos(a)
	x, y := p[0]-c[0], p[1]-c[1]
	return [2]float64{float64(x*co) - float64(y*s) + c[0], float64(x*s) + float64(y*co) + c[1]}
}

// arrowheadPoints 与 getArrowheadPoints 相同；返回 nil 表示不画。
func arrowheadPoints(e *Elem, shape []*rough.Drawable, pos, head string) []float64 {
	if len(shape) < 1 {
		return nil
	}
	ops := curvePathOps(shape[0])
	if len(ops) < 1 {
		return nil
	}
	idx := len(ops) - 1
	if pos == "start" {
		idx = 1
	}
	if idx >= len(ops) || idx < 1 || ops[idx].Op != 'C' {
		return nil
	}
	data := ops[idx].Data
	p3 := [2]float64{data[4], data[5]}
	p2 := [2]float64{data[2], data[3]}
	p1 := [2]float64{data[0], data[1]}
	prev := ops[idx-1]
	p0 := [2]float64{0, 0}
	if prev.Op == 'M' {
		p0 = [2]float64{prev.Data[0], prev.Data[1]}
	} else if prev.Op == 'C' {
		p0 = [2]float64{prev.Data[4], prev.Data[5]}
	}
	eq := func(t float64, i int) float64 {
		return float64(fmath.Pow(1-t, 3)*p3[i]) + float64(float64(float64(3*t)*fmath.Pow(1-t, 2))*p2[i]) + float64(float64(float64(3*fmath.Pow(t, 2))*(1-t))*p1[i]) + float64(p0[i]*fmath.Pow(t, 3))
	}
	x2, y2 := p3[0], p3[1]
	if pos == "start" {
		x2, y2 = p0[0], p0[1]
	}
	x1, y1 := eq(0.3, 0), eq(0.3, 1)
	dist := fmath.Hypot(x2-x1, y2-y1)
	if dist == 0 {
		return nil
	}
	nx, ny := (x2-x1)/dist, (y2-y1)/dist
	size := arrowheadSize(head)
	pts := e.Points
	var length float64
	{
		var c, p [2]float64
		if pos == "end" {
			c = pts[len(pts)-1]
		} else {
			c = pts[0]
		}
		if len(pts) > 1 {
			if pos == "end" {
				p = pts[len(pts)-2]
			} else {
				p = pts[1]
			}
		}
		length = fmath.Hypot(c[0]-p[0], c[1]-p[1])
	}
	mult := 0.5
	if head == "diamond" || head == "diamond_outline" {
		mult = 0.25
	}
	minSize := math.Min(size, float64(length*mult))
	xs, ys := x2-float64(nx*minSize), y2-float64(ny*minSize)
	if head == "dot" || head == "circle" || head == "circle_outline" {
		diameter := fmath.Hypot(ys-y2, xs-x2) + e.StrokeWidth - 2
		return []float64{x2, y2, diameter}
	}
	ang := arrowheadAngle(head)
	if head == "crowfoot_many" || head == "crowfoot_one_or_many" {
		a := rotPt([2]float64{x2, y2}, [2]float64{xs, ys}, float64(-ang*math.Pi)/180)
		b := rotPt([2]float64{x2, y2}, [2]float64{xs, ys}, float64(ang*math.Pi)/180)
		return []float64{xs, ys, a[0], a[1], b[0], b[1]}
	}
	a := rotPt([2]float64{xs, ys}, [2]float64{x2, y2}, (float64(-ang*math.Pi))/180)
	b := rotPt([2]float64{xs, ys}, [2]float64{x2, y2}, float64(ang*math.Pi)/180)
	if head == "diamond" || head == "diamond_outline" {
		var o [2]float64
		if pos == "start" {
			p := [2]float64{0, 0}
			if len(pts) > 1 {
				p = pts[1]
			}
			o = rotPt([2]float64{x2 + float64(minSize*2), y2}, [2]float64{x2, y2}, fmath.Atan2(p[1]-y2, p[0]-x2))
		} else {
			p := [2]float64{0, 0}
			if len(pts) > 1 {
				p = pts[len(pts)-2]
			}
			o = rotPt([2]float64{x2 - float64(minSize*2), y2}, [2]float64{x2, y2}, fmath.Atan2(y2-p[1], x2-p[0]))
		}
		return []float64{x2, y2, a[0], a[1], o[0], o[1], b[0], b[1]}
	}
	return []float64{x2, y2, a[0], a[1], b[0], b[1]}
}

// arrowheadShapes 与 getArrowheadShapes 相同（会像原版一样改动共用的 o：去掉虚线、限制粗糙度）。
func arrowheadShapes(e *Elem, shape []*rough.Drawable, pos, head string, o *rough.Options, bg string) []*rough.Drawable {
	ap := arrowheadPoints(e, shape, pos, head)
	if ap == nil {
		return nil
	}
	crowOne := func(ap []float64, o rough.Options) []*rough.Drawable {
		if ap == nil {
			return nil
		}
		return []*rough.Drawable{rough.Line(ap[2], ap[3], ap[4], ap[5], o)}
	}
	switch head {
	case "dot", "circle", "circle_outline":
		o.StrokeLineDash = nil
		c := *o
		c.Fill = e.StrokeColor
		if head == "circle_outline" {
			c.Fill = bg
		}
		c.FillStyle = "solid"
		c.Stroke = e.StrokeColor
		c.Roughness = math.Min(0.5, o.Roughness)
		return []*rough.Drawable{rough.Circle(ap[0], ap[1], ap[2], c)}
	case "triangle", "triangle_outline":
		o.StrokeLineDash = nil
		c := *o
		c.Fill = e.StrokeColor
		if head == "triangle_outline" {
			c.Fill = bg
		}
		c.FillStyle = "solid"
		c.Roughness = math.Min(1, o.Roughness)
		return []*rough.Drawable{rough.Polygon([]rough.Point{{ap[0], ap[1]}, {ap[2], ap[3]}, {ap[4], ap[5]}, {ap[0], ap[1]}}, c)}
	case "diamond", "diamond_outline":
		o.StrokeLineDash = nil
		c := *o
		c.Fill = e.StrokeColor
		if head == "diamond_outline" {
			c.Fill = bg
		}
		c.FillStyle = "solid"
		c.Roughness = math.Min(1, o.Roughness)
		return []*rough.Drawable{rough.Polygon([]rough.Point{{ap[0], ap[1]}, {ap[2], ap[3]}, {ap[4], ap[5]}, {ap[6], ap[7]}, {ap[0], ap[1]}}, c)}
	case "crowfoot_one":
		return crowOne(ap, *o)
	}
	if e.StrokeStyle == "dotted" {
		d := dashDotted(e.StrokeWidth - 1)
		o.StrokeLineDash = []float64{d[0], d[1] - 1}
	} else {
		o.StrokeLineDash = nil
	}
	o.Roughness = math.Min(1, o.Roughness)
	out := []*rough.Drawable{rough.Line(ap[2], ap[3], ap[0], ap[1], *o), rough.Line(ap[4], ap[5], ap[0], ap[1], *o)}
	if head == "crowfoot_one_or_many" {
		out = append(out, crowOne(arrowheadPoints(e, shape, pos, "crowfoot_one"), *o)...)
	}
	return out
}

// cubicBounds 与 getMinMaxXYFromCurvePathOps 相同：只有三次贝塞尔段参与（移到、直线忽略）。
func cubicBounds(ops []rough.Op) (x0, y0, x1, y1 float64, ok bool) {
	x0, y0 = math.Inf(1), math.Inf(1)
	x1, y1 = math.Inf(-1), math.Inf(-1)
	var cur [2]float64
	for _, op := range ops {
		switch op.Op {
		case 'M':
			cur = [2]float64{op.Data[0], op.Data[1]}
		case 'C':
			p0 := cur
			p1 := [2]float64{op.Data[0], op.Data[1]}
			p2 := [2]float64{op.Data[2], op.Data[3]}
			p3 := [2]float64{op.Data[4], op.Data[5]}
			cur = p3
			for i := 0; i < 2; i++ {
				lo, hi := bezierRange(p0[i], p1[i], p2[i], p3[i])
				if i == 0 {
					x0, x1 = math.Min(x0, lo), math.Max(x1, hi)
				} else {
					y0, y1 = math.Min(y0, lo), math.Max(y1, hi)
				}
			}
			ok = true
		}
	}
	return
}

func bezierAt(t, p0, p1, p2, p3 float64) float64 {
	u := 1 - t
	return float64(float64(float64(u*u)*u)*p0) + float64(float64(float64(float64(3*u)*u)*t)*p1) + float64(float64(float64(float64(3*u)*t)*t)*p2) + float64(float64(

		// bezierRange 是一维三次贝塞尔的取值范围（与 solveQuadratic 的做法相同）。
		float64(t*t)*t)*p3)
}

func bezierRange(p0, p1, p2, p3 float64) (float64, float64) {
	lo, hi := math.Min(p0, p3), math.Max(p0, p3)
	i, j, k := p1-p0, p2-p1, p3-p2
	a := float64(3*i) - float64(6*j) + float64(3*k)
	b := float64(6*j) - float64(6*i)
	c := float64(3 * i)
	disc := float64(b*b) - float64(float64(4*a)*c)
	if disc < 0 {
		return lo, hi
	}
	var ts []float64
	if a == 0 {
		if b != 0 {
			ts = []float64{-c / b}
		}
	} else {
		ts = []float64{(-b + math.Sqrt(disc)) / (float64(2 * a)), (-b - math.Sqrt(disc)) / (float64(2 * a))}
	}
	for _, t := range ts {
		if t >= 0 && t <= 1 {
			v := bezierAt(t, p0, p1, p2, p3)
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
	}
	return lo, hi
}
