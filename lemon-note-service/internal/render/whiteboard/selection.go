package whiteboard

import (
	"math"
	"strconv"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 本文件是选中框与控制点：位置、大小与 Excalidraw 0.18 的 transformHandles.ts / interactiveScene.ts 一致
// （控制点 8 屏幕像素见方、离外框 4 像素、旋转点在上方再高 16 像素；线与箭头画端点圆圈）。

const (
	handleSize    = 8.0
	handleSpacing = 2.0
	rotationGap   = 16.0
	pointHandle   = 10.0
)

// handle 是一个控制点：画布坐标下的方框（已按元素旋转摆好位置，方框本身不旋转）。
type handle struct {
	Name       string
	X, Y, W, H float64
}

var handleOrder = []string{"n", "s", "w", "e", "nw", "ne", "sw", "se", "rotation"}

// transformHandles 与 getTransformHandlesFromCoords 相同。omit 里的不生成。
func transformHandles(x1, y1, x2, y2, cx, cy, angle, zoom, margin, spacing float64, omit map[string]bool) []handle {
	size := handleSize
	hw, hh := size/zoom, size/zoom
	mx, my := size/zoom, size/zoom
	w, h := x2-x1, y2-y1
	dm := margin / zoom
	co := (size - float64(spacing*2)) / (float64(2 * zoom))
	gen := func(name string, x, y float64) handle {
		p := rotPt([2]float64{x + hw/2, y + hh/2}, [2]float64{cx, cy}, angle)
		return handle{Name: name, X: p[0] - hw/2, Y: p[1] - hh/2, W: hw, H: hh}
	}
	all := map[string]handle{
		"nw":       gen("nw", x1-dm-mx+co, y1-dm-my+co),
		"ne":       gen("ne", x2+dm-co, y1-dm-my+co),
		"sw":       gen("sw", x1-dm-mx+co, y2+dm-co),
		"se":       gen("se", x2+dm-co, y2+dm-co),
		"rotation": gen("rotation", x1+w/2-hw/2, y1-dm-my+co-rotationGap/zoom),
	}
	minSize := 5 * handleSize / zoom
	if math.Abs(w) > minSize {
		all["n"] = gen("n", x1+w/2-hw/2, y1-dm-my+co)
		all["s"] = gen("s", x1+w/2-hw/2, y2+dm-co)
	}
	if math.Abs(h) > minSize {
		all["w"] = gen("w", x1-dm-mx+co, y1+h/2-hh/2)
		all["e"] = gen("e", x2+dm-co, y1+h/2-hh/2)
	}
	var out []handle
	for _, n := range handleOrder {
		if hd, ok := all[n]; ok && !omit[n] {
			out = append(out, hd)
		}
	}
	return out
}

// selBox 是一组选中元素的选中框：画布坐标外框、旋转角与中心。
type selBox struct {
	x1, y1, x2, y2, cx, cy, angle float64
	padding                       float64
}

// elementHandles 返回单个选中元素的缩放、旋转控制点（锁定的、肘形箭头、只有两个点的线没有）。
func (g *geom) elementHandles(e *Elem, zoom float64) []handle {
	if e.Locked || e.Elbowed {
		return nil
	}
	if isLinear(e) && len(e.Points) <= 2 {
		return nil
	}
	omit := map[string]bool{}
	if isFrame(e) {
		omit["rotation"] = true
	}
	margin := handleSpacing
	spacing := handleSpacing
	if isLinear(e) {
		margin = handleSpacing + 8
	} else if e.Type == "image" {
		margin, spacing = 0, 0
	}
	x1, y1, x2, y2 := g.abs(e)
	cx, cy := (x1+x2)/2, (y1+y2)/2
	return transformHandles(x1, y1, x2, y2, cx, cy, e.Angle, zoom, margin, spacing, omit)
}

// commonBox 是多个元素的公共外框（不旋转）。
func (g *geom) commonBox(els []*Elem) (x0, y0, x1, y1 float64) {
	x0, y0 = math.Inf(1), math.Inf(1)
	x1, y1 = math.Inf(-1), math.Inf(-1)
	for _, e := range els {
		a, b, c, d := g.rotBounds(e)
		x0, y0, x1, y1 = math.Min(x0, a), math.Min(y0, b), math.Max(x1, c), math.Max(y1, d)
	}
	return
}

// selectedElems 按 selected 的顺序取存在且未删除的元素（去重）。
func (s *scn) selectedElems(ids []string) []*Elem {
	var out []*Elem
	seen := map[string]bool{}
	for _, id := range ids {
		if e := s.ix[id]; e != nil && !seen[id] {
			seen[id] = true
			out = append(out, e)
		}
	}
	return out
}

// multiHandles 是多选时公共外框的控制点。
func (g *geom) multiHandles(els []*Elem, zoom float64) []handle {
	x0, y0, x1, y1 := g.commonBox(els)
	omit := map[string]bool{}
	for _, e := range els {
		if e.Locked {
			return nil
		}
	}
	return transformHandles(x0, y0, x1, y1, (x0+x1)/2, (y0+y1)/2, 0, zoom, handleSpacing, handleSpacing, omit)
}

// selection 画选中框、控制点与线的端点。
func (r *renderer) selection(ids []string) {
	els := r.s.selectedElems(ids)
	if len(els) == 0 {
		return
	}
	base := "#6965db"
	if r.dark {
		base = "#3530c4"
	}
	sel := r.col(base)
	white := r.col("#ffffff")
	z := r.zoom
	border := func(x1, y1, x2, y2, cx, cy, angle, pad float64, dashed bool) {
		lp := pad / z
		pts := [][2]float64{{x1 - lp, y1 - lp}, {x2 + lp, y1 - lp}, {x2 + lp, y2 + lp}, {x1 - lp, y2 + lp}}
		p := scene.P()
		for i, q := range pts {
			q = rotPt(q, [2]float64{cx, cy}, angle)
			sx, sy := r.view.Apply(q[0], q[1])
			if i == 0 {
				p.M(sx, sy)
			} else {
				p.L(sx, sy)
			}
		}
		path := &scene.Path{D: p.Z().D, Stroke: sel, SW: 1}
		if dashed {
			path.Dash = []float64{8, 4}
		}
		r.items = append(r.items, path)
	}
	drawHandles := func(hs []handle) {
		for _, h := range hs {
			x, y := r.view.Apply(h.X, h.Y)
			w, hh := float64(h.W*z), float64(h.H*z)
			if h.Name == "rotation" {
				r.items = append(r.items, &scene.Circle{Base: scene.Base{ID: "handle:" + h.Name}, CX: x + w/2, CY: y + hh/2, R: w / 2, Fill: white, Stroke: sel, SW: 1})
				continue
			}
			r.items = append(r.items, &scene.Rect{Base: scene.Base{ID: "handle:" + h.Name}, X: x, Y: y, W: w, H: hh, R: 2, Fill: white, Stroke: sel, SW: 1})
		}
	}
	multi := len(els) > 1
	for _, e := range els {
		if isLinear(e) && !multi {
			r.linearHandles(e, sel)
			if len(e.Points) <= 2 || e.Elbowed {
				continue
			}
		}
		x1, y1, x2, y2 := r.g.abs(e)
		cx, cy := (x1+x2)/2, (y1+y2)/2
		pad := 2 * handleSpacing
		if e.Type == "image" {
			pad = 0
		}
		border(x1, y1, x2, y2, cx, cy, e.Angle, pad, false)
	}
	if multi {
		x0, y0, x1, y1 := r.g.commonBox(els)
		border(x0, y0, x1, y1, 0, 0, 0, 2*handleSpacing, true)
		drawHandles(r.g.multiHandles(els, z))
		return
	}
	drawHandles(r.g.elementHandles(els[0], z))
}

// pointHandles 是线的端点（与中间点）控制点：画布坐标的圆心；肘形箭头只有首尾。
func (g *geom) pointHandles(e *Elem) []struct {
	Name string
	X, Y float64
} {
	pts := g.globalPoints(e)
	var out []struct {
		Name string
		X, Y float64
	}
	for i, p := range pts {
		name := "point:" + strconv.Itoa(i)
		switch {
		case i == 0:
			name = "start"
		case i == len(pts)-1:
			name = "end"
		case e.Elbowed:
			continue
		}
		out = append(out, struct {
			Name string
			X, Y float64
		}{name, p[0], p[1]})
	}
	return out
}

func (r *renderer) linearHandles(e *Elem, sel string) {
	fill := r.col("#ffffffe6")
	for _, p := range r.g.pointHandles(e) {
		x, y := r.view.Apply(p.X, p.Y)
		r.items = append(r.items, &scene.Circle{Base: scene.Base{ID: "handle:" + p.Name}, CX: x, CY: y, R: pointHandle / 2, Fill: fill, Stroke: sel, SW: 1})
	}
}
