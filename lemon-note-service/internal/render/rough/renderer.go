package rough

import "math"

// 本文件对应 roughjs 的 renderer.ts：各种形状的抖动命令。随机数的取用顺序与原版严格一致（同种子同结果）。

func opM(x, y float64) Op             { return Op{Op: 'M', Data: [6]float64{x, y}} }
func opL(x, y float64) Op             { return Op{Op: 'L', Data: [6]float64{x, y}} }
func opC(a, b, c, d, e, f float64) Op { return Op{Op: 'C', Data: [6]float64{a, b, c, d, e, f}} }

func lineSet(x1, y1, x2, y2 float64, o *Options) OpSet {
	return OpSet{Type: "path", Ops: doubleLine(x1, y1, x2, y2, o, false)}
}

func linearPathSet(points []Point, closed bool, o *Options) OpSet {
	n := len(points)
	if n > 2 {
		var ops []Op
		for i := 0; i < n-1; i++ {
			ops = append(ops, doubleLine(points[i][0], points[i][1], points[i+1][0], points[i+1][1], o, false)...)
		}
		if closed {
			ops = append(ops, doubleLine(points[n-1][0], points[n-1][1], points[0][0], points[0][1], o, false)...)
		}
		return OpSet{Type: "path", Ops: ops}
	} else if n == 2 {
		return lineSet(points[0][0], points[0][1], points[1][0], points[1][1], o)
	}
	return OpSet{Type: "path"}
}

func rectangleSet(x, y, w, h float64, o *Options) OpSet {
	return linearPathSet([]Point{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}, true, o)
}

func curveSet(points []Point, o *Options) OpSet {
	if len(points) == 0 {
		return OpSet{Type: "path"}
	}
	o1 := curveWithOffset(points, float64(1*(1+float64(o.Roughness*0.2))), o)
	var o2 []Op
	if !o.DisableMultiStroke {
		c := cloneOptionsAlterSeed(o)
		o2 = curveWithOffset(points, float64(1.5*(1+float64(o.Roughness*0.22))), c)
	}
	return OpSet{Type: "path", Ops: append(o1, o2...)}
}

type ellipseParams struct{ increment, rx, ry float64 }

func generateEllipseParams(width, height float64, o *Options) ellipseParams {
	psq := math.Sqrt(float64(math.Pi * 2 * math.Sqrt((sq(width/2)+sq(height/2))/2)))
	stepCount := math.Ceil(math.Max(o.CurveStepCount, float64((o.CurveStepCount/math.Sqrt(200))*psq)))
	increment := (math.Pi * 2) / stepCount
	rx := math.Abs(width / 2)
	ry := math.Abs(height / 2)
	cfr := 1 - o.CurveFitting
	rx += offsetOpt(float64(rx*cfr), o, 1)
	ry += offsetOpt(float64(ry*cfr), o, 1)
	return ellipseParams{increment, rx, ry}
}

func ellipseWithParams(x, y float64, o *Options, p ellipseParams) (OpSet, []Point) {
	overlap := float64(p.increment * offset(0.1, offset(0.4, 1, o, 1), o, 1))
	ap1, cp1 := computeEllipsePoints(p.increment, x, y, p.rx, p.ry, 1, overlap, o)
	o1 := curveOps(ap1, nil, o)
	if !o.DisableMultiStroke && o.Roughness != 0 {
		ap2, _ := computeEllipsePoints(p.increment, x, y, p.rx, p.ry, 1.5, 0, o)
		o1 = append(o1, curveOps(ap2, nil, o)...)
	}
	return OpSet{Type: "path", Ops: o1}, cp1
}

func ellipseSet(x, y, w, h float64, o *Options) OpSet {
	s, _ := ellipseWithParams(x, y, o, generateEllipseParams(w, h, o))
	return s
}

func arcSet(x, y, width, height, start, stop float64, closed, roughClosure bool, o *Options) OpSet {
	cx, cy := x, y
	rx := math.Abs(width / 2)
	ry := math.Abs(height / 2)
	rx += offsetOpt(float64(rx*0.01), o, 1)
	ry += offsetOpt(float64(ry*0.01), o, 1)
	strt, stp := start, stop
	for strt < 0 {
		strt += math.Pi * 2
		stp += math.Pi * 2
	}
	if (stp - strt) > (math.Pi * 2) {
		strt = 0
		stp = math.Pi * 2
	}
	ellipseInc := (math.Pi * 2) / o.CurveStepCount
	arcInc := math.Min(ellipseInc/2, (stp-strt)/2)
	ops := arcOps(arcInc, cx, cy, rx, ry, strt, stp, 1, o)
	if !o.DisableMultiStroke {
		ops = append(ops, arcOps(arcInc, cx, cy, rx, ry, strt, stp, 1.5, o)...)
	}
	if closed {
		if roughClosure {
			ops = append(ops, doubleLine(cx, cy, cx+float64(rx*Cos(strt)), cy+float64(ry*Sin(strt)), o, false)...)
			ops = append(ops, doubleLine(cx, cy, cx+float64(rx*Cos(stp)), cy+float64(ry*Sin(stp)), o, false)...)
		} else {
			ops = append(ops, opL(cx, cy), opL(cx+float64(rx*Cos(strt)), cy+float64(ry*Sin(strt))))
		}
	}
	return OpSet{Type: "path", Ops: ops}
}

func svgPathSet(segs []Segment, o *Options) OpSet {
	var ops []Op
	var first, current Point
	for _, s := range segs {
		d := s.Data
		switch s.Key {
		case 'M':
			current = Point{d[0], d[1]}
			first = Point{d[0], d[1]}
		case 'L':
			ops = append(ops, doubleLine(current[0], current[1], d[0], d[1], o, false)...)
			current = Point{d[0], d[1]}
		case 'C':
			ops = append(ops, bezierTo(d[0], d[1], d[2], d[3], d[4], d[5], current, o)...)
			current = Point{d[4], d[5]}
		case 'Z':
			ops = append(ops, doubleLine(current[0], current[1], first[0], first[1], o, false)...)
			current = first
		}
	}
	return OpSet{Type: "path", Ops: ops}
}

func solidFillPolygon(polygons [][]Point, o *Options) OpSet {
	var ops []Op
	for _, points := range polygons {
		if len(points) == 0 {
			continue
		}
		off := o.MaxRandomnessOffset
		if len(points) > 2 {
			x := points[0][0] + offsetOpt(off, o, 1)
			y := points[0][1] + offsetOpt(off, o, 1)
			ops = append(ops, opM(x, y))
			for i := 1; i < len(points); i++ {
				x := points[i][0] + offsetOpt(off, o, 1)
				y := points[i][1] + offsetOpt(off, o, 1)
				ops = append(ops, opL(x, y))
			}
		}
	}
	return OpSet{Type: "fillPath", Ops: ops}
}

func patternFillPolygons(polygons [][]Point, o *Options) OpSet {
	return fillPolygons(polygons, o)
}

func patternFillArc(x, y, width, height, start, stop float64, o *Options) OpSet {
	cx, cy := x, y
	rx := math.Abs(width / 2)
	ry := math.Abs(height / 2)
	rx += offsetOpt(float64(rx*0.01), o, 1)
	ry += offsetOpt(float64(ry*0.01), o, 1)
	strt, stp := start, stop
	for strt < 0 {
		strt += math.Pi * 2
		stp += math.Pi * 2
	}
	if (stp - strt) > (math.Pi * 2) {
		strt = 0
		stp = math.Pi * 2
	}
	increment := (stp - strt) / o.CurveStepCount
	var points []Point
	if increment > 0 {
		for angle := strt; angle <= stp; angle = angle + increment {
			points = append(points, Point{cx + float64(rx*Cos(angle)), cy + float64(ry*Sin(angle))})
		}
	}
	points = append(points, Point{cx + float64(rx*Cos(stp)), cy + float64(ry*Sin(stp))}, Point{cx, cy})
	return patternFillPolygons([][]Point{points}, o)
}

func cloneOptionsAlterSeed(o *Options) *Options {
	c := *o
	c.rnd = nil
	if o.Seed != 0 {
		c.Seed = o.Seed + 1
	}
	return &c
}

func doubleLine(x1, y1, x2, y2 float64, o *Options, filling bool) []Op {
	single := o.DisableMultiStroke
	if filling {
		single = o.DisableMultiStrokeFill
	}
	o1 := line(x1, y1, x2, y2, o, true, false)
	if single {
		return o1
	}
	return append(o1, line(x1, y1, x2, y2, o, true, true)...)
}

func line(x1, y1, x2, y2 float64, o *Options, move, overlay bool) []Op {
	lengthSq := sq(x1-x2) + sq(y1-y2)
	length := math.Sqrt(lengthSq)
	gain := 1.0
	if length < 200 {
		gain = 1
	} else if length > 500 {
		gain = 0.4
	} else {
		gain = float64((-0.0016668)*length) + 1.233334
	}
	off := o.MaxRandomnessOffset
	if (float64(float64(off*off) * 100)) > lengthSq {
		off = length / 10
	}
	half := off / 2
	diverge := 0.2 + float64(random(o)*0.2)
	midDispX := float64(float64(o.Bowing*o.MaxRandomnessOffset)*(y2-y1)) / 200
	midDispY := float64(float64(o.Bowing*o.MaxRandomnessOffset)*(x1-x2)) / 200
	midDispX = offsetOpt(midDispX, o, gain)
	midDispY = offsetOpt(midDispY, o, gain)
	randomHalf := func() float64 { return offsetOpt(half, o, gain) }
	randomFull := func() float64 { return offsetOpt(off, o, gain) }
	pv := o.PreserveVertices
	var ops []Op
	if move {
		var mx, my float64
		if overlay {
			mx, my = x1, y1
			if !pv {
				mx = x1 + randomHalf()
				my = y1 + randomHalf()
			}
		} else {
			mx, my = x1, y1
			if !pv {
				mx = x1 + offsetOpt(off, o, gain)
				my = y1 + offsetOpt(off, o, gain)
			}
		}
		ops = append(ops, opM(mx, my))
	}
	rnd := randomFull
	if overlay {
		rnd = randomHalf
	}
	a := midDispX + x1 + float64((x2-x1)*diverge) + rnd()
	b := midDispY + y1 + float64((y2-y1)*diverge) + rnd()
	c := midDispX + x1 + float64(float64(2*(x2-x1))*diverge) + rnd()
	d := midDispY + y1 + float64(float64(2*(y2-y1))*diverge) + rnd()
	e, f := x2, y2
	if !pv {
		e = x2 + rnd()
		f = y2 + rnd()
	}
	return append(ops, opC(a, b, c, d, e, f))
}

func curveWithOffset(points []Point, off float64, o *Options) []Op {
	if len(points) == 0 {
		return nil
	}
	ps := make([]Point, 0, len(points)+2)
	for k := 0; k < 2; k++ {
		x := points[0][0] + offsetOpt(off, o, 1)
		y := points[0][1] + offsetOpt(off, o, 1)
		ps = append(ps, Point{x, y})
	}
	for i := 1; i < len(points); i++ {
		x := points[i][0] + offsetOpt(off, o, 1)
		y := points[i][1] + offsetOpt(off, o, 1)
		ps = append(ps, Point{x, y})
		if i == len(points)-1 {
			x := points[i][0] + offsetOpt(off, o, 1)
			y := points[i][1] + offsetOpt(off, o, 1)
			ps = append(ps, Point{x, y})
		}
	}
	return curveOps(ps, nil, o)
}

func curveOps(points []Point, closePoint *Point, o *Options) []Op {
	n := len(points)
	var ops []Op
	if n > 3 {
		s := 1 - o.CurveTightness
		ops = append(ops, opM(points[1][0], points[1][1]))
		for i := 1; i+2 < n; i++ {
			v := points[i]
			b1x := v[0] + (float64(s*points[i+1][0])-float64(s*points[i-1][0]))/6
			b1y := v[1] + (float64(s*points[i+1][1])-float64(s*points[i-1][1]))/6
			b2x := points[i+1][0] + (float64(s*points[i][0])-float64(s*points[i+2][0]))/6
			b2y := points[i+1][1] + (float64(s*points[i][1])-float64(s*points[i+2][1]))/6
			ops = append(ops, opC(b1x, b1y, b2x, b2y, points[i+1][0], points[i+1][1]))
		}
		if closePoint != nil {
			ro := o.MaxRandomnessOffset
			x := closePoint[0] + offsetOpt(ro, o, 1)
			y := closePoint[1] + offsetOpt(ro, o, 1)
			ops = append(ops, opL(x, y))
		}
	} else if n == 3 {
		ops = append(ops, opM(points[1][0], points[1][1]))
		ops = append(ops, opC(points[1][0], points[1][1], points[2][0], points[2][1], points[2][0], points[2][1]))
	} else if n == 2 {
		ops = append(ops, line(points[0][0], points[0][1], points[1][0], points[1][1], o, true, true)...)
	}
	return ops
}

func computeEllipsePoints(increment, cx, cy, rx, ry, off, overlap float64, o *Options) ([]Point, []Point) {
	var core, all []Point
	if o.Roughness == 0 {
		increment = increment / 4
		all = append(all, Point{cx + float64(rx*Cos(-increment)), cy + float64(ry*Sin(-increment))})
		for angle := 0.0; angle <= math.Pi*2; angle = angle + increment {
			p := Point{cx + float64(rx*Cos(angle)), cy + float64(ry*Sin(angle))}
			core = append(core, p)
			all = append(all, p)
		}
		all = append(all, Point{cx + float64(rx*Cos(0)), cy + float64(ry*Sin(0))})
		all = append(all, Point{cx + float64(rx*Cos(increment)), cy + float64(ry*Sin(increment))})
		return all, core
	}
	radOffset := offsetOpt(0.5, o, 1) - (math.Pi / 2)
	pt := func(k, a float64) Point {
		x := offsetOpt(off, o, 1) + cx + float64(float64(k*rx)*Cos(a))
		y := offsetOpt(off, o, 1) + cy + float64(float64(k*ry)*Sin(a))
		return Point{x, y}
	}
	all = append(all, pt(0.9, radOffset-increment))
	endAngle := math.Pi*2 + radOffset - 0.01
	for angle := radOffset; angle < endAngle; angle = angle + increment {
		p := pt(1, angle)
		core = append(core, p)
		all = append(all, p)
	}
	all = append(all, pt(1, radOffset+math.Pi*2+float64(overlap*0.5)))
	all = append(all, pt(0.98, radOffset+overlap))
	all = append(all, pt(0.9, radOffset+float64(overlap*0.5)))
	return all, core
}

func arcOps(increment, cx, cy, rx, ry, strt, stp, off float64, o *Options) []Op {
	radOffset := strt + offsetOpt(0.1, o, 1)
	var points []Point
	pt := func(k, a float64) Point {
		x := offsetOpt(off, o, 1) + cx + float64(float64(k*rx)*Cos(a))
		y := offsetOpt(off, o, 1) + cy + float64(float64(k*ry)*Sin(a))
		return Point{x, y}
	}
	points = append(points, pt(0.9, radOffset-increment))
	if increment > 0 {
		for angle := radOffset; angle <= stp; angle = angle + increment {
			points = append(points, pt(1, angle))
		}
	}
	end := Point{cx + float64(rx*Cos(stp)), cy + float64(ry*Sin(stp))}
	points = append(points, end, end)
	return curveOps(points, nil, o)
}

func bezierTo(x1, y1, x2, y2, x, y float64, current Point, o *Options) []Op {
	mro := o.MaxRandomnessOffset
	if mro == 0 {
		mro = 1
	}
	ros := [2]float64{mro, mro + 0.3}
	iterations := 2
	if o.DisableMultiStroke {
		iterations = 1
	}
	pv := o.PreserveVertices
	var ops []Op
	for i := 0; i < iterations; i++ {
		if i == 0 {
			ops = append(ops, opM(current[0], current[1]))
		} else {
			mx, my := current[0], current[1]
			if !pv {
				mx = current[0] + offsetOpt(ros[0], o, 1)
				my = current[1] + offsetOpt(ros[0], o, 1)
			}
			ops = append(ops, opM(mx, my))
		}
		fx, fy := x, y
		if !pv {
			fx = x + offsetOpt(ros[i], o, 1)
			fy = y + offsetOpt(ros[i], o, 1)
		}
		a := x1 + offsetOpt(ros[i], o, 1)
		b := y1 + offsetOpt(ros[i], o, 1)
		c := x2 + offsetOpt(ros[i], o, 1)
		d := y2 + offsetOpt(ros[i], o, 1)
		ops = append(ops, opC(a, b, c, d, fx, fy))
	}
	return ops
}
