package rough

import (
	"math"
	"sort"
)

// 本文件对应 roughjs 的 fillers/*（阴影线、交叉线、锯齿、圆点、虚线、锯齿线）与 hachure-fill 的扫描线算法。

type hLine = [2]Point

// maxFillOps 是一次填充最多生成的命令数：超大图形（例如几万像素的圆点填充）到这个数就停，避免卡死。
// 正常大小的图形远远到不了。
const maxFillOps = 300000

func lineLength(l hLine) float64 {
	return math.Sqrt(sq(l[0][0]-l[1][0]) + sq(l[0][1]-l[1][1]))
}

func fillPolygons(polygons [][]Point, o *Options) OpSet {
	switch o.FillStyle {
	case "zigzag":
		return zigzagFill(polygons, o)
	case "cross-hatch":
		s := hachureFill(polygons, o)
		o2 := *o
		o2.HachureAngle = o.HachureAngle + 90
		s2 := hachureFill(polygons, &o2)
		s.Ops = append(s.Ops, s2.Ops...)
		return s
	case "dots":
		return dotFill(polygons, o)
	case "dashed":
		return dashedFill(polygons, o)
	case "zigzag-line":
		return zigzagLineFill(polygons, o)
	}
	return hachureFill(polygons, o)
}

func hachureFill(polygons [][]Point, o *Options) OpSet {
	lines := polygonHachureLines(polygons, o)
	return OpSet{Type: "fillSketch", Ops: renderLines(lines, o)}
}

func renderLines(lines []hLine, o *Options) []Op {
	var ops []Op
	for _, l := range lines {
		if len(ops) > maxFillOps {
			break
		}
		ops = append(ops, doubleLine(l[0][0], l[0][1], l[1][0], l[1][1], o, true)...)
	}
	return ops
}

func zigzagFill(polygons [][]Point, o *Options) OpSet {
	gap := o.HachureGap
	if gap < 0 {
		gap = float64(o.StrokeWidth * 4)
	}
	gap = math.Max(gap, 0.1)
	o2 := *o
	o2.HachureGap = gap
	lines := polygonHachureLines(polygons, &o2)
	// polygonHachureLines 可能初始化了 o2 的随机数，原版 o2 与 o 共用同一个随机数对象
	if o.rnd == nil {
		o.rnd = o2.rnd
	}
	zz := float64((math.Pi / 180) * o.HachureAngle)
	dgx := float64(float64(gap*0.5) * Cos(zz))
	dgy := float64(float64(gap*0.5) * Sin(zz))
	var zl []hLine
	for _, l := range lines {
		p1, p2 := l[0], l[1]
		if lineLength(l) != 0 {
			zl = append(zl, hLine{{p1[0] - dgx, p1[1] + dgy}, p2}, hLine{{p1[0] + dgx, p1[1] - dgy}, p2})
		}
	}
	return OpSet{Type: "fillSketch", Ops: renderLines(zl, o)}
}

func dotFill(polygons [][]Point, oIn *Options) OpSet {
	o := *oIn
	o.HachureAngle = 0
	lines := polygonHachureLines(polygons, &o)
	if oIn.rnd == nil {
		oIn.rnd = o.rnd
	}
	gap := o.HachureGap
	if gap < 0 {
		gap = float64(o.StrokeWidth * 4)
	}
	gap = math.Max(gap, 0.1)
	fw := o.FillWeight
	if fw < 0 {
		fw = o.StrokeWidth / 2
	}
	ro := gap / 4
	var ops []Op
	for _, l := range lines {
		length := lineLength(l)
		dl := length / gap
		count := int(math.Ceil(dl)) - 1
		off := length - (float64(float64(count) * gap))
		x := ((l[0][0] + l[1][0]) / 2) - (gap / 4)
		minY := math.Min(l[0][1], l[1][1])
		for i := 0; i < count && len(ops) <= maxFillOps; i++ {
			y := minY + off + (float64(float64(i) * gap))
			// 原版这里用 Math.random，为了三端一致改用同一个种子的随机数
			cx := (x - ro) + float64(float64(random(&o)*2)*ro)
			cy := (y - ro) + float64(float64(random(&o)*2)*ro)
			el := ellipseSet(cx, cy, fw, fw, &o)
			ops = append(ops, el.Ops...)
		}
	}
	return OpSet{Type: "fillSketch", Ops: ops}
}

func dashedFill(polygons [][]Point, o *Options) OpSet {
	lines := polygonHachureLines(polygons, o)
	def := float64(o.StrokeWidth * 4)
	if o.HachureGap >= 0 {
		def = o.HachureGap
	}
	off := o.DashOffset
	if off < 0 {
		off = def
	}
	gap := o.DashGap
	if gap < 0 {
		gap = def
	}
	var ops []Op
	for _, l := range lines {
		length := lineLength(l)
		count := int(math.Floor(length / (off + gap)))
		startOffset := (length + gap - (float64(float64(count) * (off + gap)))) / 2
		p1, p2 := l[0], l[1]
		if p1[0] > p2[0] {
			p1, p2 = l[1], l[0]
		}
		alpha := Atan((p2[1] - p1[1]) / (p2[0] - p1[0]))
		for i := 0; i < count && len(ops) <= maxFillOps; i++ {
			lstart := float64(float64(i) * (off + gap))
			lend := lstart + off
			sx := p1[0] + (float64(lstart * Cos(alpha))) + (float64(startOffset * Cos(alpha)))
			sy := p1[1] + float64(lstart*Sin(alpha)) + (float64(startOffset * Sin(alpha)))
			ex := p1[0] + (float64(lend * Cos(alpha))) + (float64(startOffset * Cos(alpha)))
			ey := p1[1] + (float64(lend * Sin(alpha))) + (float64(startOffset * Sin(alpha)))
			ops = append(ops, doubleLine(sx, sy, ex, ey, o, true)...)
		}
	}
	return OpSet{Type: "fillSketch", Ops: ops}
}

func zigzagLineFill(polygons [][]Point, oIn *Options) OpSet {
	gap := oIn.HachureGap
	if gap < 0 {
		gap = float64(oIn.StrokeWidth * 4)
	}
	zo := oIn.ZigzagOffset
	if zo < 0 {
		zo = gap
	}
	o := *oIn
	o.HachureGap = gap + zo
	lines := polygonHachureLines(polygons, &o)
	if oIn.rnd == nil {
		oIn.rnd = o.rnd
	}
	var ops []Op
	for _, l := range lines {
		length := lineLength(l)
		count := int(jsRound(length / (float64(2 * zo))))
		p1, p2 := l[0], l[1]
		if p1[0] > p2[0] {
			p1, p2 = l[1], l[0]
		}
		alpha := Atan((p2[1] - p1[1]) / (p2[0] - p1[0]))
		for i := 0; i < count && len(ops) <= maxFillOps; i++ {
			lstart := float64(float64(float64(i)*2) * zo)
			lend := float64(float64(float64(i+1)*2) * zo)
			dz := math.Sqrt(float64(2 * sq(zo)))
			sx, sy := p1[0]+(float64(lstart*Cos(alpha))), p1[1]+float64(lstart*Sin(alpha))
			ex, ey := p1[0]+(float64(lend*Cos(alpha))), p1[1]+(float64(lend*Sin(alpha)))
			mx, my := sx+float64(dz*Cos(alpha+math.Pi/4)), sy+float64(dz*Sin(alpha+math.Pi/4))
			ops = append(ops, doubleLine(sx, sy, mx, my, &o, true)...)
			ops = append(ops, doubleLine(mx, my, ex, ey, &o, true)...)
		}
	}
	return OpSet{Type: "fillSketch", Ops: ops}
}

// polygonHachureLines 对应 scan-line-hachure.ts。注意与原版一样会就地旋转多边形的点再转回来。
func polygonHachureLines(polygons [][]Point, o *Options) []hLine {
	angle := o.HachureAngle + 90
	gap := o.HachureGap
	if gap < 0 {
		gap = float64(o.StrokeWidth * 4)
	}
	gap = jsRound(math.Max(gap, 0.1))
	skip := 1.0
	if o.Roughness >= 1 {
		if random(o) > 0.7 {
			skip = gap
		}
	}
	if skip == 0 {
		skip = 1
	}
	return hachureLines(polygons, gap, angle, skip)
}

func rotatePoints(points []Point, cx, cy, degrees float64) {
	a := float64((math.Pi / 180) * degrees)
	c, s := Cos(a), Sin(a)
	for i := range points {
		x, y := points[i][0], points[i][1]
		points[i][0] = float64((x-cx)*c) - float64((y-cy)*s) + cx
		points[i][1] = float64((x-cx)*s) + float64((y-cy)*c) + cy
	}
}

func hachureLines(polygons [][]Point, hachureGap, angle, step float64) []hLine {
	gap := math.Max(hachureGap, 0.1)
	if angle != 0 {
		for _, p := range polygons {
			rotatePoints(p, 0, 0, angle)
		}
	}
	lines := straightHachureLines(polygons, gap, step)
	if angle != 0 {
		for _, p := range polygons {
			rotatePoints(p, 0, 0, -angle)
		}
		for i := range lines {
			rotatePoints(lines[i][:], 0, 0, -angle)
		}
	}
	return lines
}

type hEdge struct {
	ymin, ymax, x, islope float64
}

type activeEdge struct {
	s    float64
	edge *hEdge
}

func sign(v float64) int {
	switch {
	case v > 0:
		return 1
	case v < 0:
		return -1
	}
	return 0
}

func straightHachureLines(polygons [][]Point, gap, step float64) []hLine {
	var vertexArray [][]Point
	for _, polygon := range polygons {
		if len(polygon) == 0 {
			continue
		}
		vertices := append([]Point(nil), polygon...)
		if vertices[0] != vertices[len(vertices)-1] {
			vertices = append(vertices, vertices[0])
		}
		if len(vertices) > 2 {
			vertexArray = append(vertexArray, vertices)
		}
	}
	var lines []hLine
	gap = math.Max(gap, 0.1)
	var edges []*hEdge
	for _, vs := range vertexArray {
		for i := 0; i < len(vs)-1; i++ {
			p1, p2 := vs[i], vs[i+1]
			if p1[1] != p2[1] {
				ymin := math.Min(p1[1], p2[1])
				x := p2[0]
				if ymin == p1[1] {
					x = p1[0]
				}
				edges = append(edges, &hEdge{ymin: ymin, ymax: math.Max(p1[1], p2[1]), x: x, islope: (p2[0] - p1[0]) / (p2[1] - p1[1])})
			}
		}
	}
	cmpEdge := func(e1, e2 *hEdge) int {
		if e1.ymin < e2.ymin {
			return -1
		}
		if e1.ymin > e2.ymin {
			return 1
		}
		if e1.x < e2.x {
			return -1
		}
		if e1.x > e2.x {
			return 1
		}
		if e1.ymax == e2.ymax {
			return 0
		}
		return sign(e1.ymax - e2.ymax)
	}
	sort.SliceStable(edges, func(i, j int) bool { return cmpEdge(edges[i], edges[j]) < 0 })
	if len(edges) == 0 {
		return lines
	}
	var active []activeEdge
	y := edges[0].ymin
	iteration := 0
	// 防御：坐标异常（NaN、极大值）时扫描线可能停不下来
	guard := 0
	for len(active) > 0 || len(edges) > 0 {
		guard++
		if guard > 2_000_000 || len(lines) > maxFillOps/8 {
			break
		}
		if len(edges) > 0 {
			ix := -1
			for i := 0; i < len(edges); i++ {
				if edges[i].ymin > y {
					break
				}
				ix = i
			}
			for _, e := range edges[:ix+1] {
				active = append(active, activeEdge{s: y, edge: e})
			}
			edges = edges[ix+1:]
		}
		kept := active[:0]
		for _, ae := range active {
			if ae.edge.ymax > y {
				kept = append(kept, ae)
			}
		}
		active = kept
		sort.SliceStable(active, func(i, j int) bool {
			a, b := active[i].edge.x, active[j].edge.x
			if a == b {
				return false
			}
			return sign(a-b) < 0
		})
		if step != 1 || math.Mod(float64(iteration), gap) == 0 {
			if len(active) > 1 {
				for i := 0; i < len(active); i = i + 2 {
					ni := i + 1
					if ni >= len(active) {
						break
					}
					ce := active[i].edge
					ne := active[ni].edge
					lines = append(lines, hLine{{jsRound(ce.x), y}, {jsRound(ne.x), y}})
				}
			}
		}
		y += step
		for _, ae := range active {
			ae.edge.x = ae.edge.x + float64(step*ae.edge.islope)
		}
		iteration++
	}
	return lines
}
