package whiteboard

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/rough"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 本文件是 perfect-freehand 1.2.0（MIT，Copyright (c) 2021 Stephen Ruiz Ltd）的 Go 移植，
// 以及 Excalidraw 的 getFreeDrawSvgPath（自由绘制笔迹 → 填充轮廓路径）。

type vec = [2]float64

func vadd(a, b vec) vec            { return vec{a[0] + b[0], a[1] + b[1]} }
func vsub(a, b vec) vec            { return vec{a[0] - b[0], a[1] - b[1]} }
func vmul(a vec, n float64) vec    { return vec{float64(a[0] * n), float64(a[1] * n)} }
func vneg(a vec) vec               { return vec{-a[0], -a[1]} }
func vper(a vec) vec               { return vec{a[1], -a[0]} }
func vdot(a, b vec) float64        { return float64(a[0]*b[0]) + float64(a[1]*b[1]) }
func vlen(a vec) float64           { return fmath.Hypot(a[0], a[1]) }
func vdist2(a, b vec) float64      { d := vsub(a, b); return float64(d[0]*d[0]) + float64(d[1]*d[1]) }
func vdist(a, b vec) float64       { return fmath.Hypot(a[1]-b[1], a[0]-b[0]) }
func vlrp(a, b vec, t float64) vec { return vadd(a, vmul(vsub(b, a), t)) }
func vprj(a, b vec, c float64) vec { return vadd(a, vmul(b, c)) }

func vuni(a vec) vec {
	l := vlen(a)
	return vec{a[0] / l, a[1] / l}
}

func vrot(a, c vec, r float64) vec {
	s, co := rough.Sin(r), rough.Cos(r)
	x, y := a[0]-c[0], a[1]-c[1]
	return vec{float64(x*co) - float64(y*s) + c[0], float64(x*s) + float64(y*co) + c[1]}
}

const (
	pressureRate = .275
	fixedPi      = math.Pi + 1e-4
)

type strokePoint struct {
	point         vec
	pressure      float64
	vector        vec
	distance      float64
	runningLength float64
}

type strokeOptions struct {
	size, thinning, smoothing, streamline float64
	simulatePressure, last                bool
	easing                                func(float64) float64
}

// fhPoint 是输入点：x、y 与压力（hasP 为假时压力缺省）。
type fhPoint struct {
	x, y, p float64
	hasP    bool
}

func strokePoints(in []fhPoint, o strokeOptions) []strokePoint {
	if len(in) == 0 {
		return nil
	}
	t := .15 + float64((1-o.streamline)*.85)
	pts := append([]fhPoint(nil), in...)
	if len(pts) == 2 {
		last := pts[1]
		pts = pts[:1]
		for i := 1; i < 5; i++ {
			p := vlrp(vec{pts[0].x, pts[0].y}, vec{last.x, last.y}, float64(i)/4)
			pts = append(pts, fhPoint{x: p[0], y: p[1]})
		}
	}
	if len(pts) == 1 {
		pts = append(pts, fhPoint{x: pts[0].x + 1, y: pts[0].y + 1, p: pts[0].p, hasP: pts[0].hasP})
	}
	pr := func(p fhPoint, def float64) float64 {
		if p.hasP && p.p >= 0 {
			return p.p
		}
		return def
	}
	out := []strokePoint{{point: vec{pts[0].x, pts[0].y}, pressure: pr(pts[0], .25), vector: vec{1, 1}}}
	reached := false
	running := 0.0
	prev := out[0]
	max := len(pts) - 1
	for i := 1; i < len(pts); i++ {
		var p vec
		if o.last && i == max {
			p = vec{pts[i].x, pts[i].y}
		} else {
			p = vlrp(prev.point, vec{pts[i].x, pts[i].y}, t)
		}
		if prev.point == p {
			continue
		}
		d := vdist(p, prev.point)
		running += d
		if i < max && !reached {
			if running < o.size {
				continue
			}
			reached = true
		}
		prev = strokePoint{point: p, pressure: pr(pts[i], .5), vector: vuni(vsub(prev.point, p)), distance: d, runningLength: running}
		out = append(out, prev)
	}
	if len(out) > 1 {
		out[0].vector = out[1].vector
	} else {
		out[0].vector = vec{0, 0}
	}
	return out
}

func strokeRadius(size, thinning, pressure float64, easing func(float64) float64) float64 {
	return float64(size * easing(.5-float64(thinning*(.5-pressure))))
}

func strokeOutline(pts []strokePoint, o strokeOptions) []vec {
	size := o.size
	if len(pts) == 0 || size <= 0 {
		return nil
	}
	total := pts[len(pts)-1].runningLength
	minDist := fmath.Pow(float64(size*o.smoothing), 2)
	var left, right []vec
	prevPressure := pts[0].pressure
	for i := 0; i < len(pts) && i < 10; i++ {
		pt := pts[i]
		p := pt.pressure
		if o.simulatePressure {
			sp := math.Min(1, pt.distance/size)
			rp := math.Min(1, 1-sp)
			p = math.Min(1, prevPressure+float64((rp-prevPressure)*(float64(sp*pressureRate))))
		}
		prevPressure = (prevPressure + p) / 2
	}
	radius := strokeRadius(size, o.thinning, pts[len(pts)-1].pressure, o.easing)
	firstRadius := math.NaN()
	prevVector := pts[0].vector
	pl, pr := pts[0].point, pts[0].point
	tl, tr := pl, pr
	sharp := false
	for i := 0; i < len(pts); i++ {
		pressure := pts[i].pressure
		point, vector, distance, running := pts[i].point, pts[i].vector, pts[i].distance, pts[i].runningLength
		if i < len(pts)-1 && total-running < 3 {
			continue
		}
		if o.thinning != 0 {
			if o.simulatePressure {
				sp := math.Min(1, distance/size)
				rp := math.Min(1, 1-sp)
				pressure = math.Min(1, prevPressure+float64((rp-prevPressure)*(float64(sp*pressureRate))))
			}
			radius = strokeRadius(size, o.thinning, pressure, o.easing)
		} else {
			radius = size / 2
		}
		if math.IsNaN(firstRadius) {
			firstRadius = radius
		}
		radius = math.Max(.01, radius)
		var next vec
		if i < len(pts)-1 {
			next = pts[i+1].vector
		} else {
			next = pts[i].vector
		}
		nextDpr := 1.0
		if i < len(pts)-1 {
			nextDpr = vdot(vector, next)
		}
		prevSharp := vdot(vector, prevVector) < 0 && !sharp
		nextSharp := nextDpr < 0
		if prevSharp || nextSharp {
			off := vmul(vper(prevVector), radius)
			for step, t := 1.0/13, 0.0; t <= 1; t += step {
				tl = vrot(vsub(point, off), point, float64(fixedPi*t))
				left = append(left, tl)
				tr = vrot(vadd(point, off), point, float64(fixedPi*-t))
				right = append(right, tr)
			}
			pl, pr = tl, tr
			if nextSharp {
				sharp = true
			}
			continue
		}
		sharp = false
		if i == len(pts)-1 {
			off := vmul(vper(vector), radius)
			left = append(left, vsub(point, off))
			right = append(right, vadd(point, off))
			continue
		}
		off := vmul(vper(vlrp(next, vector, nextDpr)), radius)
		tl = vsub(point, off)
		if i <= 1 || vdist2(pl, tl) > minDist {
			left = append(left, tl)
			pl = tl
		}
		tr = vadd(point, off)
		if i <= 1 || vdist2(pr, tr) > minDist {
			right = append(right, tr)
			pr = tr
		}
		prevPressure = pressure
		prevVector = vector
	}
	first := pts[0].point
	var last vec
	if len(pts) > 1 {
		last = pts[len(pts)-1].point
	} else {
		last = vadd(pts[0].point, vec{1, 1})
	}
	if len(pts) == 1 {
		r := firstRadius
		if math.IsNaN(r) || r == 0 {
			r = radius
		}
		start := vprj(first, vuni(vper(vsub(first, last))), -r)
		var dot []vec
		for step, t := 1.0/13, 1.0/13; t <= 1; t += step {
			dot = append(dot, vrot(start, first, float64(fixedPi*2*t)))
		}
		return dot
	}
	var startCap, endCap []vec
	if len(right) > 0 {
		for step, t := 1.0/13, 1.0/13; t <= 1; t += step {
			startCap = append(startCap, vrot(right[0], first, float64(fixedPi*t)))
		}
	}
	dir := vper(vneg(pts[len(pts)-1].vector))
	st := vprj(last, dir, radius)
	for step, t := 1.0/29, 1.0/29; t < 1; t += step {
		endCap = append(endCap, vrot(st, last, float64(fixedPi*3*t)))
	}
	out := make([]vec, 0, len(left)+len(endCap)+len(right)+len(startCap))
	out = append(out, left...)
	out = append(out, endCap...)
	for i := len(right) - 1; i >= 0; i-- {
		out = append(out, right[i])
	}
	return append(out, startCap...)
}

// freehandOutline 是 Excalidraw getFreeDrawSvgPath 里调用 getStroke 的部分：返回笔迹轮廓点。
func freehandOutline(e *Elem) []vec {
	var in []fhPoint
	if e.SimulatePressure {
		for _, p := range e.Points {
			in = append(in, fhPoint{x: p[0], y: p[1]})
		}
	} else if len(e.Points) > 0 {
		for i, p := range e.Points {
			fp := fhPoint{x: p[0], y: p[1], hasP: true, p: 0.5}
			if i < len(e.Pressures) {
				fp.p = e.Pressures[i]
			} else {
				fp.hasP = false
			}
			in = append(in, fp)
		}
	} else {
		in = []fhPoint{{x: 0, y: 0, p: 0.5, hasP: true}}
	}
	o := strokeOptions{
		size: float64(e.StrokeWidth * 4.25), thinning: 0.6, smoothing: 0.5, streamline: 0.5,
		simulatePressure: e.SimulatePressure, last: e.LastCommitted,
		easing: func(t float64) float64 { return rough.Sin((float64(t * math.Pi)) / 2) },
	}
	return strokeOutline(strokePoints(in, o), o)
}

// jsNum 与 JavaScript 的数字转字符串相同。
func jsNum(v float64) string {
	if v == 0 {
		return "0"
	}
	a := math.Abs(v)
	if a >= 1e-6 && a < 1e21 {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	s := strconv.FormatFloat(v, 'e', -1, 64)
	// Go 输出 1e-07，JavaScript 输出 1e-7
	if i := strings.IndexByte(s, 'e'); i >= 0 {
		mant, exp := s[:i], s[i+1:]
		sign := exp[0]
		exp = strings.TrimLeft(exp[1:], "0")
		if exp == "" {
			exp = "0"
		}
		if sign == '+' {
			s = mant + "e+" + exp
		} else {
			s = mant + "e-" + exp
		}
	}
	return s
}

var toFixedPrecision = regexp.MustCompile(`(\s?[A-Z]?,?-?[0-9]*\.[0-9]{0,2})(([0-9]|e|-)*)`)

// freehandPathString 与 Excalidraw 的 getSvgPathFromStroke 相同（含把数截到两位小数）。
func freehandPathString(pts []vec) string {
	if len(pts) == 0 {
		return ""
	}
	p := func(v vec) string { return jsNum(v[0]) + "," + jsNum(v[1]) }
	med := func(a, b vec) vec { return vec{(a[0] + b[0]) / 2, (a[1] + b[1]) / 2} }
	parts := []string{"M", p(pts[0]), "Q"}
	max := len(pts) - 1
	for i, pt := range pts {
		if i == max {
			parts = append(parts, p(pt), p(med(pt, pts[0])), "L", p(pts[0]), "Z")
		} else {
			parts = append(parts, p(pt), p(med(pt, pts[i+1])))
		}
	}
	return toFixedPrecision.ReplaceAllString(strings.Join(parts, " "), "$1")
}

// pathToSegs 把只含 M、L、Q、C、Z 的绝对路径转成绘制指令（坐标经 m 变换）。
func pathToSegs(d string, m rough.Matrix) []scene.Seg {
	segs, err := rough.ParsePath(d)
	if err != nil {
		return nil
	}
	var out []scene.Seg
	for _, s := range rough.Absolutize(segs) {
		switch s.Key {
		case 'M', 'L':
			x, y := m.Apply(s.Data[0], s.Data[1])
			out = append(out, scene.Seg{Op: s.Key, V: [6]float64{x, y}})
		case 'Q':
			x1, y1 := m.Apply(s.Data[0], s.Data[1])
			x, y := m.Apply(s.Data[2], s.Data[3])
			out = append(out, scene.Seg{Op: 'Q', V: [6]float64{x1, y1, x, y}})
		case 'C':
			x1, y1 := m.Apply(s.Data[0], s.Data[1])
			x2, y2 := m.Apply(s.Data[2], s.Data[3])
			x, y := m.Apply(s.Data[4], s.Data[5])
			out = append(out, scene.Seg{Op: 'C', V: [6]float64{x1, y1, x2, y2, x, y}})
		case 'Z':
			out = append(out, scene.Seg{Op: 'Z'})
		}
	}
	return out
}
