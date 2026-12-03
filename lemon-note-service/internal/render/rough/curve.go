package rough

import "math"

// 本文件对应 points-on-curve（贝塞尔曲线采样、Ramer–Douglas–Peucker 简化、Catmull-Rom 转贝塞尔）与 points-on-path。

func dist(a, b Point) float64 { return math.Sqrt(distSq(a, b)) }

func distSq(a, b Point) float64 { return sq(a[0]-b[0]) + sq(a[1]-b[1]) }

func lerp(a, b Point, t float64) Point {
	return Point{a[0] + float64((b[0]-a[0])*t), a[1] + float64((b[1]-a[1])*t)}
}

func distanceToSegmentSq(p, v, w Point) float64 {
	l2 := distSq(v, w)
	if l2 == 0 {
		return distSq(p, v)
	}
	t := (float64((p[0]-v[0])*(w[0]-v[0])) + float64((p[1]-v[1])*(w[1]-v[1]))) / l2
	t = math.Max(0, math.Min(1, t))
	return distSq(p, lerp(v, w, t))
}

func flatness(points []Point, off int) float64 {
	p1, p2, p3, p4 := points[off], points[off+1], points[off+2], points[off+3]
	ux := float64(3*p2[0]) - float64(2*p1[0]) - p4[0]
	ux *= ux
	uy := float64(3*p2[1]) - float64(2*p1[1]) - p4[1]
	uy *= uy
	vx := float64(3*p3[0]) - float64(2*p4[0]) - p1[0]
	vx *= vx
	vy := float64(3*p3[1]) - float64(2*p4[1]) - p1[1]
	vy *= vy
	if ux < vx {
		ux = vx
	}
	if uy < vy {
		uy = vy
	}
	return ux + uy
}

func pointsOnBezierWithSplitting(points []Point, off int, tolerance float64, out []Point, depth int) []Point {
	if flatness(points, off) < tolerance || depth > 40 {
		p0 := points[off]
		if len(out) > 0 {
			if dist(out[len(out)-1], p0) > 1 {
				out = append(out, p0)
			}
		} else {
			out = append(out, p0)
		}
		return append(out, points[off+3])
	}
	const t = .5
	p1, p2, p3, p4 := points[off], points[off+1], points[off+2], points[off+3]
	q1 := lerp(p1, p2, t)
	q2 := lerp(p2, p3, t)
	q3 := lerp(p3, p4, t)
	r1 := lerp(q1, q2, t)
	r2 := lerp(q2, q3, t)
	red := lerp(r1, r2, t)
	out = pointsOnBezierWithSplitting([]Point{p1, q1, r1, red}, 0, tolerance, out, depth+1)
	return pointsOnBezierWithSplitting([]Point{red, r2, q3, p4}, 0, tolerance, out, depth+1)
}

// Simplify 是 Ramer–Douglas–Peucker 折线简化（points-on-curve 的 simplify）。
func Simplify(points []Point, distance float64) []Point {
	if len(points) == 0 {
		return nil
	}
	return simplifyPoints(points, 0, len(points), distance, nil)
}

func simplifyPoints(points []Point, start, end int, eps float64, out []Point) []Point {
	s := points[start]
	e := points[end-1]
	maxDistSq := 0.0
	maxNdx := 1
	for i := start + 1; i < end-1; i++ {
		d := distanceToSegmentSq(points[i], s, e)
		if d > maxDistSq {
			maxDistSq = d
			maxNdx = i
		}
	}
	if math.Sqrt(maxDistSq) > eps {
		out = simplifyPoints(points, start, maxNdx+1, eps, out)
		out = simplifyPoints(points, maxNdx, end, eps, out)
	} else {
		if len(out) == 0 {
			out = append(out, s)
		}
		out = append(out, e)
	}
	return out
}

// PointsOnBezierCurves 把首尾相接的三次贝塞尔（点数 3n+1）采样成折线；distance > 0 时再简化。
func PointsOnBezierCurves(points []Point, tolerance, distance float64) []Point {
	var out []Point
	n := (len(points) - 1) / 3
	for i := 0; i < n; i++ {
		out = pointsOnBezierWithSplitting(points, i*3, tolerance, out, 0)
	}
	if distance > 0 && len(out) > 0 {
		return simplifyPoints(out, 0, len(out), distance, nil)
	}
	return out
}

// CurveToBezier 把经过各点的 Catmull-Rom 曲线转成三次贝塞尔控制点（至少 3 个点）。
func CurveToBezier(in []Point, tightness float64) []Point {
	n := len(in)
	if n < 3 {
		return nil
	}
	var out []Point
	if n == 3 {
		return []Point{in[0], in[1], in[2], in[2]}
	}
	pts := make([]Point, 0, n+2)
	pts = append(pts, in[0], in[0])
	for i := 1; i < n; i++ {
		pts = append(pts, in[i])
		if i == n-1 {
			pts = append(pts, in[i])
		}
	}
	s := 1 - tightness
	out = append(out, pts[0])
	for i := 1; i+2 < len(pts); i++ {
		v := pts[i]
		b1 := Point{v[0] + (float64(s*pts[i+1][0])-float64(s*pts[i-1][0]))/6, v[1] + (float64(s*pts[i+1][1])-float64(s*pts[i-1][1]))/6}
		b2 := Point{pts[i+1][0] + (float64(s*pts[i][0])-float64(s*pts[i+2][0]))/6, pts[i+1][1] + (float64(s*pts[i][1])-float64(s*pts[i+2][1]))/6}
		b3 := Point{pts[i+1][0], pts[i+1][1]}
		out = append(out, b1, b2, b3)
	}
	return out
}

// PointsOnPath 把路径（已规整的命令）采样成若干折线（每个子路径一条），distance > 0 时简化。
func PointsOnPath(segs []Segment, tolerance, distance float64) [][]Point {
	var sets [][]Point
	var current []Point
	var start Point
	var pending []Point
	appendPendingCurve := func() {
		if len(pending) >= 4 {
			current = append(current, PointsOnBezierCurves(pending, tolerance, 0)...)
		}
		pending = nil
	}
	appendPendingPoints := func() {
		appendPendingCurve()
		if len(current) > 0 {
			sets = append(sets, current)
			current = nil
		}
	}
	for _, s := range segs {
		d := s.Data
		switch s.Key {
		case 'M':
			appendPendingPoints()
			start = Point{d[0], d[1]}
			current = append(current, start)
		case 'L':
			appendPendingCurve()
			current = append(current, Point{d[0], d[1]})
		case 'C':
			if len(pending) == 0 {
				last := start
				if len(current) > 0 {
					last = current[len(current)-1]
				}
				pending = append(pending, last)
			}
			pending = append(pending, Point{d[0], d[1]}, Point{d[2], d[3]}, Point{d[4], d[5]})
		case 'Z':
			appendPendingCurve()
			current = append(current, start)
		}
	}
	appendPendingPoints()
	if distance == 0 {
		return sets
	}
	var out [][]Point
	for _, set := range sets {
		if s := Simplify(set, distance); len(s) > 0 {
			out = append(out, s)
		}
	}
	return out
}
