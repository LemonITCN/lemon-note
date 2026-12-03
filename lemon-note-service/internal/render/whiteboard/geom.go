package whiteboard

import (
	"math"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/rough"
)

// 本文件是元素几何：外框（与 Excalidraw 的 getElementAbsoluteCoords 一致）、元素坐标系到画布坐标系的变换、
// 旋转后的外框、连线标签的位置。

type geom struct {
	s     *scn
	bg    string
	cache map[*Elem][]*rough.Drawable
}

func newGeom(s *scn, bg string) *geom {
	return &geom{s: s, bg: bg, cache: map[*Elem][]*rough.Drawable{}}
}

func (g *geom) shapes(e *Elem) []*rough.Drawable {
	if d, ok := g.cache[e]; ok {
		return d
	}
	d := shapes(e, g.bg)
	g.cache[e] = d
	return d
}

func pointsBounds(pts [][2]float64) (x0, y0, x1, y1 float64) {
	if len(pts) == 0 {
		return 0, 0, 0, 0
	}
	x0, y0 = math.Inf(1), math.Inf(1)
	x1, y1 = math.Inf(-1), math.Inf(-1)
	for _, p := range pts {
		x0, y0 = math.Min(x0, p[0]), math.Min(y0, p[1])
		x1, y1 = math.Max(x1, p[0]), math.Max(y1, p[1])
	}
	return
}

// abs 返回未旋转的外框 x1, y1, x2, y2（画布坐标）。
func (g *geom) abs(e *Elem) (x1, y1, x2, y2 float64) {
	switch {
	case e.Type == "freedraw":
		a, b, c, d := pointsBounds(e.Points)
		return a + e.X, b + e.Y, c + e.X, d + e.Y
	case isLinear(e):
		if len(e.Points) >= 2 {
			if sh := g.shapes(e); len(sh) > 0 {
				if a, b, c, d, ok := cubicBounds(curvePathOps(sh[0])); ok {
					return a + e.X, b + e.Y, c + e.X, d + e.Y
				}
			}
		}
		a, b, c, d := pointsBounds(e.Points)
		return a + e.X, b + e.Y, c + e.X, d + e.Y
	case e.Type == "text":
		if c := g.s.container(e); c != nil && c.Type == "arrow" {
			x, y := g.arrowLabelPos(c, e)
			return x, y, x + e.W, y + e.H
		}
	}
	return e.X, e.Y, e.X + e.W, e.Y + e.H
}

// center 返回旋转中心（画布坐标）。
func (g *geom) center(e *Elem) (float64, float64) {
	x1, y1, x2, y2 := g.abs(e)
	return (x1 + x2) / 2, (y1 + y2) / 2
}

// local 返回元素坐标系（原点在元素 x、y，未旋转）到画布坐标系的变换。
func (g *geom) local(e *Elem) rough.Matrix {
	ox, oy := e.X, e.Y
	cx, cy := g.center(e)
	if e.Type == "text" {
		if c := g.s.container(e); c != nil && c.Type == "arrow" {
			// 连线标签：画在算出的位置，绕连线的中心旋转（与 Excalidraw 导出一致）
			ox, oy = g.arrowLabelPos(c, e)
			cx, cy = g.center(c)
		}
	}
	m := rough.Translate(ox, oy)
	if e.Angle != 0 {
		m = rough.Rotate(e.Angle, cx, cy).Mul(m)
	}
	return m
}

// rotBounds 返回旋转后的外框（画布坐标）。
func (g *geom) rotBounds(e *Elem) (x0, y0, x1, y1 float64) {
	if isLinear(e) && len(e.Points) >= 2 && e.Angle != 0 {
		if sh := g.shapes(e); len(sh) > 0 {
			m := g.local(e)
			ops := curvePathOps(sh[0])
			t := make([]rough.Op, len(ops))
			for i, op := range ops {
				t[i] = op
				for k := 0; k+1 < 6; k += 2 {
					t[i].Data[k], t[i].Data[k+1] = m.Apply(op.Data[k], op.Data[k+1])
				}
			}
			if a, b, c, d, ok := cubicBounds(t); ok {
				return a, b, c, d
			}
		}
	}
	ax, ay, bx, by := g.abs(e)
	if e.Angle == 0 {
		return ax, ay, bx, by
	}
	cx, cy := (ax+bx)/2, (ay+by)/2
	if e.Type == "text" {
		if c := g.s.container(e); c != nil && c.Type == "arrow" {
			cx, cy = g.center(c)
		}
	}
	x0, y0 = math.Inf(1), math.Inf(1)
	x1, y1 = math.Inf(-1), math.Inf(-1)
	for _, p := range [][2]float64{{ax, ay}, {bx, ay}, {bx, by}, {ax, by}} {
		q := rotPt(p, [2]float64{cx, cy}, e.Angle)
		x0, y0 = math.Min(x0, q[0]), math.Min(y0, q[1])
		x1, y1 = math.Max(x1, q[0]), math.Max(y1, q[1])
	}
	return
}

// globalPoints 返回连线各点的画布坐标（含旋转）。
func (g *geom) globalPoints(e *Elem) [][2]float64 {
	cx, cy := g.center(e)
	out := make([][2]float64, len(e.Points))
	for i, p := range e.Points {
		out[i] = rotPt([2]float64{e.X + p[0], e.Y + p[1]}, [2]float64{cx, cy}, e.Angle)
	}
	return out
}

// arrowLabelPos 与 LinearElementEditor.getBoundTextElementPosition 相同：标签左上角（画布坐标）。
// 偶数个点的曲线取中间一段的手绘曲线 t = 0.5 处（Excalidraw 按弧长取中点，差别很小）。
func (g *geom) arrowLabelPos(c, t *Elem) (float64, float64) {
	n := len(c.Points)
	if n == 0 {
		return c.X - t.W/2, c.Y - t.H/2
	}
	pts := g.globalPoints(c)
	var mx, my float64
	if n%2 == 1 {
		p := pts[n/2]
		mx, my = p[0], p[1]
	} else {
		i := n/2 - 1
		mx, my = (pts[i][0]+pts[i+1][0])/2, (pts[i][1]+pts[i+1][1])/2
		if n > 2 && c.Roundness != nil && !c.Elbowed {
			if sh := g.shapes(c); len(sh) > 0 {
				ops := curvePathOps(sh[0])
				// 第一笔：move 之后每段一个三次贝塞尔
				if i+1 < len(ops) && ops[i+1].Op == 'C' {
					prev := ops[i]
					var p0 [2]float64
					if prev.Op == 'M' {
						p0 = [2]float64{prev.Data[0], prev.Data[1]}
					} else {
						p0 = [2]float64{prev.Data[4], prev.Data[5]}
					}
					d := ops[i+1].Data
					lx := bezierAt(0.5, p0[0], d[0], d[2], d[4])
					ly := bezierAt(0.5, p0[1], d[1], d[3], d[5])
					cx, cy := g.centerRaw(c)
					q := rotPt([2]float64{c.X + lx, c.Y + ly}, [2]float64{cx, cy}, c.Angle)
					mx, my = q[0], q[1]
				}
			}
		}
	}
	return mx - t.W/2, my - t.H/2
}

// centerRaw 是连线自身的旋转中心（不走文字分支，避免递归）。
func (g *geom) centerRaw(e *Elem) (float64, float64) {
	x1, y1, x2, y2 := g.abs(e)
	return (x1 + x2) / 2, (y1 + y2) / 2
}

// boxOf 是元素（含绑定文字）的旋转外框，视口裁剪用；pad 是描边、手绘抖动与箭头的余量。
func (g *geom) boxOf(e *Elem) (x0, y0, x1, y1 float64) {
	x0, y0, x1, y1 = g.rotBounds(e)
	pad := float64(e.StrokeWidth*2) + 6
	if isLinear(e) {
		pad += 30 // 箭头头部
	}
	if e.Type == "freedraw" {
		pad += float64(e.StrokeWidth * 4.25)
	}
	x0, y0, x1, y1 = x0-pad, y0-pad, x1+pad, y1+pad
	if t := g.s.textOf[e.ID]; t != nil {
		a, b, c, d := g.rotBounds(t)
		x0, y0, x1, y1 = math.Min(x0, a), math.Min(y0, b), math.Max(x1, c), math.Max(y1, d)
	}
	if isFrame(e) {
		y0 -= 24 // 标题
	}
	return
}
