package whiteboard

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/rough"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 本文件是命中测试（画布坐标）：先查选中元素的控制点，再按绘制顺序从上往下查元素。
// 填充的图形按面积命中，空心的按描边距离（≤ tolerance + 线宽一半），文字按外框，旋转的先反变换；
// 框架只按标题与边框命中；容器里的文字、连线标签命中时返回容器 / 连线；编组内元素返回元素自身。

// Hit 命中测试。
func Hit(req HitRequest) (HitResult, error) {
	d, err := ParseDoc(req.Data)
	if err != nil {
		return HitResult{}, err
	}
	if !finite(req.X) || !finite(req.Y) {
		return HitResult{}, nil
	}
	zoom := req.Zoom
	if !(zoom > 0) || !finite(zoom) {
		zoom = 1
	}
	tol := req.Tolerance
	if !(tol >= 0) || !finite(tol) {
		tol = 0
	}
	if tol == 0 {
		tol = 10 / zoom
	}
	s := newScn(d)
	g := newGeom(s, gstr(d.AppState, "viewBackgroundColor", "#ffffff"))
	x, y := req.X, req.Y
	if hr, ok := g.hitHandles(s.selectedElems(req.Selected), x, y, zoom, tol); ok {
		return hr, nil
	}
	for pass := 1; pass >= 0; pass-- {
		for i := len(d.Elements) - 1; i >= 0; i-- {
			e := d.Elements[i]
			if e == nil || e.IsDeleted || (e.Locked && !req.IncludeLocked) {
				continue
			}
			if isIframeLike(e) != (pass == 1) || s.container(e) != nil {
				continue
			}
			if g.hitElement(e, x, y, zoom, tol) {
				return HitResult{ID: e.ID}, nil
			}
			if t := s.textOf[e.ID]; t != nil && g.insideBox(t, x, y, 0) {
				return HitResult{ID: e.ID}, nil
			}
		}
	}
	return HitResult{}, nil
}

func (g *geom) hitHandles(sel []*Elem, x, y, zoom, tol float64) (HitResult, bool) {
	if len(sel) == 0 {
		return HitResult{}, false
	}
	in := func(h handle) bool {
		// 控制点很小，按方框外扩到至少 tolerance 的一半来判断
		pad := math.Max(0, tol/2-h.W/2)
		return x >= h.X-pad && x <= h.X+h.W+pad && y >= h.Y-pad && y <= h.Y+h.H+pad
	}
	if len(sel) == 1 {
		e := sel[0]
		if isLinear(e) && !e.Locked {
			r := math.Max(tol, pointHandle/2/zoom)
			best, bestD := "", math.Inf(1)
			for _, p := range g.pointHandles(e) {
				if dd := fmath.Hypot(x-p.X, y-p.Y); dd <= r && dd < bestD {
					best, bestD = p.Name, dd
				}
			}
			if best != "" {
				return HitResult{ID: e.ID, Handle: best}, true
			}
		}
		for _, h := range g.elementHandles(e, zoom) {
			if in(h) {
				return HitResult{ID: e.ID, Handle: h.Name}, true
			}
		}
		return HitResult{}, false
	}
	for _, h := range g.multiHandles(sel, zoom) {
		if in(h) {
			return HitResult{ID: sel[0].ID, Handle: h.Name}, true
		}
	}
	return HitResult{}, false
}

// toLocal 把画布坐标换到元素坐标系（反旋转）。
func (g *geom) toLocal(e *Elem, x, y float64) (float64, float64) {
	m := g.local(e)
	det := float64(m[0]*m[3]) - float64(m[1]*m[2])
	if det == 0 {
		return x - e.X, y - e.Y
	}
	dx, dy := x-m[4], y-m[5]
	return (float64(m[3]*dx) - float64(m[2]*dy)) / det, (float64(-m[1]*dx) + float64(m[0]*dy)) / det
}

func (g *geom) insideBox(e *Elem, x, y, pad float64) bool {
	lx, ly := g.toLocal(e, x, y)
	x0, x1 := math.Min(0, e.W), math.Max(0, e.W)
	y0, y1 := math.Min(0, e.H), math.Max(0, e.H)
	return lx >= x0-pad && lx <= x1+pad && ly >= y0-pad && ly <= y1+pad
}

func distToPoly(px, py float64, pts [][2]float64, closed bool) float64 {
	best := math.Inf(1)
	n := len(pts)
	if n == 1 {
		return fmath.Hypot(px-pts[0][0], py-pts[0][1])
	}
	for i := 0; i+1 < n; i++ {
		best = math.Min(best, segDist(px, py, pts[i], pts[i+1]))
	}
	if closed && n > 2 {
		best = math.Min(best, segDist(px, py, pts[n-1], pts[0]))
	}
	return best
}

func segDist(px, py float64, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	l2 := float64(dx*dx) + float64(dy*dy)
	if l2 == 0 {
		return fmath.Hypot(px-a[0], py-a[1])
	}
	t := math.Max(0, math.Min(1, (float64((px-a[0])*dx)+float64((py-a[1])*dy))/l2))
	return fmath.Hypot(px-(a[0]+float64(t*dx)), py-(a[1]+float64(t*dy)))
}

func insidePoly(px, py float64, pts [][2]float64) bool {
	in := false
	n := len(pts)
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		a, b := pts[i], pts[j]
		if (a[1] > py) != (b[1] > py) && px < float64((b[0]-a[0])*(py-a[1]))/(b[1]-a[1])+a[0] {
			in = !in
		}
	}
	return in
}

// outline 返回元素的理想轮廓（元素坐标系折线，闭合图形首尾不重复）。
func (g *geom) outline(e *Elem) (pts [][2]float64, closed bool) {
	switch e.Type {
	case "rectangle", "embeddable", "iframe", "image", "text":
		r := 0.0
		if e.Roundness != nil && e.Type != "text" {
			r = cornerRadius(math.Min(math.Abs(e.W), math.Abs(e.H)), e)
		}
		for _, poly := range scene.Flatten(scene.P().RoundRect(0, 0, e.W, e.H, r).D) {
			return poly[:len(poly)-1], true
		}
		return [][2]float64{{0, 0}, {e.W, 0}, {e.W, e.H}, {0, e.H}}, true
	case "diamond":
		tx, ty, rx, ry, bx, by, lx, ly := diamondPoints(e)
		return [][2]float64{{tx, ty}, {rx, ry}, {bx, by}, {lx, ly}}, true
	case "ellipse":
		const n = 72
		for i := 0; i < n; i++ {
			a := float64(2*math.Pi*float64(i)) / n
			pts = append(pts, [2]float64{e.W/2 + float64(e.W/2*fmath.Cos(a)), e.H/2 + float64(e.H/2*fmath.Sin(a))})
		}
		return pts, true
	case "line", "arrow":
		return linePoints(e), false
	case "freedraw":
		return e.Points, false
	}
	return nil, false
}

// linePoints 是连线的折线（曲线按 Catmull-Rom 采样）。
func linePoints(e *Elem) [][2]float64 {
	if e.Roundness == nil || e.Elbowed || len(e.Points) < 3 {
		return e.Points
	}
	bz := rough.CurveToBezier(e.Points, 0)
	out := [][2]float64{bz[0]}
	for i := 0; i+3 < len(bz); i += 3 {
		for k := 1; k <= 16; k++ {
			t := float64(k) / 16
			out = append(out, [2]float64{bezierAt(t, bz[i][0], bz[i+1][0], bz[i+2][0], bz[i+3][0]), bezierAt(t, bz[i][1], bz[i+1][1], bz[i+2][1], bz[i+3][1])})
		}
	}
	return out
}

func (g *geom) hitElement(e *Elem, x, y, zoom, tol float64) bool {
	if isFrame(e) {
		return g.hitFrame(e, x, y, zoom, tol)
	}
	lx, ly := g.toLocal(e, x, y)
	if e.Type == "text" {
		return g.insideBox(e, x, y, 0)
	}
	pts, closed := g.outline(e)
	if len(pts) == 0 {
		return false
	}
	reach := tol + e.StrokeWidth/2
	filled := false
	switch e.Type {
	case "image", "embeddable", "iframe":
		filled = true
	case "rectangle", "diamond", "ellipse":
		filled = !isTransparent(e.BackgroundColor)
	case "line":
		filled = isPathALoop(e.Points) && !isTransparent(e.BackgroundColor)
		closed = filled
	case "freedraw":
		filled = isPathALoop(e.Points) && !isTransparent(e.BackgroundColor)
		reach = tol + float64(e.StrokeWidth*2)
	}
	if filled && len(pts) > 2 && insidePoly(lx, ly, pts) {
		return true
	}
	return distToPoly(lx, ly, pts, closed) <= reach
}

// hitFrame 只按标题与边框命中。
func (g *geom) hitFrame(e *Elem, x, y, zoom, tol float64) bool {
	pts := [][2]float64{{e.X, e.Y}, {e.X + e.W, e.Y}, {e.X + e.W, e.Y + e.H}, {e.X, e.Y + e.H}}
	if distToPoly(x, y, pts, true) <= tol {
		return true
	}
	name := frameTitle(e)
	if name == "" {
		return false
	}
	tw := math.Min(scene.DefaultMetrics().Width(name, scene.Font{Size: 14}), float64(math.Abs(e.W)*zoom)) / zoom
	th := 14 * 1.25 / zoom
	y1 := e.Y - 3/zoom
	return x >= e.X && x <= e.X+tw && y >= y1-th && y <= y1
}
