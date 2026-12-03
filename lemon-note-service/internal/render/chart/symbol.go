package chart

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// symbolSizeOf 解析 symbolSize：数字或 [宽, 高]。
func symbolSizeOf(v any, def float64) [2]float64 {
	if f, ok := toNum(v); ok && f >= 0 {
		return [2]float64{f, f}
	}
	if arr := asArr(v); len(arr) >= 2 {
		w, ok1 := toNum(arr[0])
		h, ok2 := toNum(arr[1])
		if ok1 && ok2 {
			return [2]float64{w, h}
		}
	}
	return [2]float64{def, def}
}

// symbolItem 画标记符号：circle、rect、roundRect、triangle、diamond、pin、arrow 以及 empty* 空心版本。
// 不认识的符号（path://、image:// 等）按圆画。
func symbolItem(sym string, cx, cy, w, h float64, color, bg string, borderW float64) scene.Item {
	empty := strings.HasPrefix(sym, "empty")
	if empty {
		sym = strings.ToLower(sym[5:6]) + sym[6:]
	}
	fill, stroke := color, ""
	sw := 0.0
	if empty {
		fill, stroke = bg, color
		sw = borderW
		if sw <= 0 {
			sw = 1
		}
	}
	w, h = math.Max(w, 0), math.Max(h, 0)
	switch sym {
	case "rect":
		return &scene.Rect{X: cx - w/2, Y: cy - h/2, W: w, H: h, Fill: fill, Stroke: stroke, SW: sw}
	case "roundRect":
		return &scene.Rect{X: cx - w/2, Y: cy - h/2, W: w, H: h, R: math.Min(w, h) / 4, Fill: fill, Stroke: stroke, SW: sw}
	case "triangle":
		p := scene.P().M(cx, cy-h/2).L(cx+w/2, cy+h/2).L(cx-w/2, cy+h/2).Z()
		return &scene.Path{D: p.D, Fill: fill, Stroke: stroke, SW: sw, Join: "round"}
	case "diamond":
		p := scene.P().M(cx, cy-h/2).L(cx+w/2, cy).L(cx, cy+h/2).L(cx-w/2, cy).Z()
		return &scene.Path{D: p.D, Fill: fill, Stroke: stroke, SW: sw, Join: "round"}
	case "arrow":
		p := scene.P().M(cx, cy-h/2).L(cx+w/2, cy+h/2).L(cx, cy+h/4).L(cx-w/2, cy+h/2).Z()
		return &scene.Path{D: p.D, Fill: fill, Stroke: stroke, SW: sw, Join: "round"}
	case "pin":
		return &scene.Path{D: pinPath(cx, cy+h/2, math.Max(w, h)).D, Fill: fill, Stroke: stroke, SW: sw}
	}
	r := math.Min(w, h) / 2
	if w != h {
		// 椭圆：用路径
		p := scene.P()
		k := 0.5522847498
		rx, ry := w/2, h/2
		p.M(cx+rx, cy).C(cx+rx, cy+float64(ry*k), cx+float64(rx*k), cy+ry, cx, cy+ry).C(cx-float64(rx*k), cy+ry, cx-rx, cy+float64(ry*k), cx-rx, cy).
			C(cx-rx, cy-float64(ry*k), cx-float64(rx*k), cy-ry, cx, cy-ry).C(cx+float64(rx*k), cy-ry, cx+rx, cy-float64(ry*k), cx+rx, cy).Z()
		return &scene.Path{D: p.D, Fill: fill, Stroke: stroke, SW: sw}
	}
	return &scene.Circle{CX: cx, CY: cy, R: r, Fill: fill, Stroke: stroke, SW: sw}
}

// pinPath 气球形标记：尖端在 (tx, ty)，整体高 size。
func pinPath(tx, ty, size float64) *scene.PathBuilder {
	r := float64(size * 0.32)
	d := float64(size * 0.62)
	cx, cy := tx, ty-d
	a := fmath.Acos(math.Min(r/d, 1))
	t1 := math.Pi/2 - a
	t2 := math.Pi/2 + a
	p := scene.P()
	p.M(tx, ty)
	p.L(cx+float64(r*fmath.Cos(t2)), cy+float64(r*fmath.Sin(t2)))
	p.Arc(cx, cy, r, t2, t1+2*math.Pi, false)
	p.Z()
	return p
}

// pinCenter 返回气球标记里圆心的位置（放文字用）。
func pinCenter(tx, ty, size float64) (float64, float64, float64) {
	return tx, ty - float64(size*0.62), float64(size * 0.32)
}

// arrowHead 在 (x, y) 处画朝 angle 方向的箭头（标记线末端）。
func arrowHead(x, y, angle, size float64, color string) scene.Item {
	l := size
	w := float64(size * 0.6)
	bx, by := x-float64(l*fmath.Cos(angle)), y-float64(l*fmath.Sin(angle))
	nx, ny := -fmath.Sin(angle), fmath.Cos(angle)
	p := scene.P().M(x, y).L(bx+float64(nx*w)/2, by+float64(ny*w)/2).L(bx-float64(nx*w)/2, by-float64(ny*w)/2).Z()
	return &scene.Path{D: p.D, Fill: color}
}
