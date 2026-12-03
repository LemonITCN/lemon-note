package graphviz

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"strings"
)

type pt = [2]float64

// shapeDesc 是 Graphviz 形状的参数（shapes.c 里的 polygon_t）：边数、旋转、变形、斜切、外框数、特殊画法。
type shapeDesc struct {
	sides       int
	orient      float64
	distortion  float64
	skew        float64
	peripheries int
	regular     bool
	special     string // note tab folder box3d component cylinder star underline diagonals record point plain
	box         bool
}

var shapeTable = map[string]shapeDesc{
	"box":             {sides: 4, peripheries: 1, box: true},
	"rect":            {sides: 4, peripheries: 1, box: true},
	"rectangle":       {sides: 4, peripheries: 1, box: true},
	"square":          {sides: 4, peripheries: 1, box: true, regular: true},
	"polygon":         {sides: 4, peripheries: 1},
	"ellipse":         {sides: 1, peripheries: 1},
	"oval":            {sides: 1, peripheries: 1},
	"circle":          {sides: 1, peripheries: 1, regular: true},
	"doublecircle":    {sides: 1, peripheries: 2, regular: true},
	"egg":             {sides: 1, peripheries: 1, distortion: -0.3},
	"point":           {sides: 1, peripheries: 1, regular: true, special: "point"},
	"triangle":        {sides: 3, peripheries: 1},
	"invtriangle":     {sides: 3, peripheries: 1, orient: 180},
	"plaintext":       {sides: 4, peripheries: 0, box: true},
	"plain":           {sides: 4, peripheries: 0, box: true, special: "plain"},
	"none":            {sides: 4, peripheries: 0, box: true},
	"diamond":         {sides: 4, peripheries: 1, orient: 45},
	"trapezium":       {sides: 4, peripheries: 1, distortion: -0.4},
	"invtrapezium":    {sides: 4, peripheries: 1, orient: 180, distortion: -0.4},
	"parallelogram":   {sides: 4, peripheries: 1, skew: 0.6},
	"house":           {sides: 5, peripheries: 1, distortion: -0.64},
	"invhouse":        {sides: 5, peripheries: 1, orient: 180, distortion: -0.64},
	"pentagon":        {sides: 5, peripheries: 1},
	"hexagon":         {sides: 6, peripheries: 1},
	"septagon":        {sides: 7, peripheries: 1},
	"octagon":         {sides: 8, peripheries: 1},
	"doubleoctagon":   {sides: 8, peripheries: 2},
	"tripleoctagon":   {sides: 8, peripheries: 3},
	"note":            {sides: 4, peripheries: 1, box: true, special: "note"},
	"tab":             {sides: 4, peripheries: 1, box: true, special: "tab"},
	"folder":          {sides: 4, peripheries: 1, box: true, special: "folder"},
	"box3d":           {sides: 4, peripheries: 1, box: true, special: "box3d"},
	"component":       {sides: 4, peripheries: 1, box: true, special: "component"},
	"cylinder":        {sides: 19, peripheries: 1, special: "cylinder"},
	"underline":       {sides: 4, peripheries: 1, box: true, special: "underline"},
	"star":            {sides: 10, peripheries: 1, special: "star"},
	"msquare":         {sides: 4, peripheries: 1, box: true, regular: true, special: "diagonals"},
	"mdiamond":        {sides: 4, peripheries: 1, orient: 45, special: "diagonals"},
	"mcircle":         {sides: 1, peripheries: 1, regular: true, special: "diagonals"},
	"record":          {sides: 4, peripheries: 1, box: true, special: "record"},
	"mrecord":         {sides: 4, peripheries: 1, box: true, special: "record"},
	"cds":             {sides: 4, peripheries: 1, box: true},
	"promoter":        {sides: 4, peripheries: 1, box: true},
	"terminator":      {sides: 4, peripheries: 1, box: true},
	"signature":       {sides: 4, peripheries: 1, box: true},
	"lpromoter":       {sides: 4, peripheries: 1, box: true},
	"rpromoter":       {sides: 4, peripheries: 1, box: true},
	"insulator":       {sides: 4, peripheries: 1, box: true},
	"ribosite":        {sides: 4, peripheries: 1, box: true},
	"rnastab":         {sides: 4, peripheries: 1, box: true},
	"proteasesite":    {sides: 4, peripheries: 1, box: true},
	"proteinstab":     {sides: 4, peripheries: 1, box: true},
	"utr":             {sides: 4, peripheries: 1, box: true},
	"primersite":      {sides: 4, peripheries: 1, box: true},
	"restrictionsite": {sides: 4, peripheries: 1, box: true},
	"fivepoverhang":   {sides: 4, peripheries: 1, box: true},
	"threepoverhang":  {sides: 4, peripheries: 1, box: true},
	"noverhang":       {sides: 4, peripheries: 1, box: true},
	"assembly":        {sides: 4, peripheries: 1, box: true},
	"larrow":          {sides: 4, peripheries: 1, box: true},
	"rarrow":          {sides: 4, peripheries: 1, box: true},
	"lpromoter2":      {sides: 4, peripheries: 1, box: true},
}

// lookupShape 查形状（大小写不敏感），不认识的按 ellipse（Graphviz 同样回退并警告）。
func lookupShape(name string) (string, shapeDesc) {
	n := strings.ToLower(strings.TrimSpace(plainValue(name)))
	if n == "" {
		n = "ellipse"
	}
	if d, ok := shapeTable[n]; ok {
		return n, d
	}
	return "ellipse", shapeTable["ellipse"]
}

const (
	gvGap  = 4.0 // 多重外框之间的间距
	sqrt2  = math.Sqrt2
	starA  = math.Pi / 10
	starA2 = 2 * starA
	starA3 = 3 * starA
	starA4 = 2 * starA2
)

// geom 是节点外形排版的结果：尺寸（含全部外框）与外框多边形（相对中心，y 向下）。
type geom struct {
	w, h    float64
	ellipse bool         // 椭圆类：外框是 (w/2, h/2) 的椭圆
	rings   [][]pt       // 多边形外框（从内到外）；椭圆类为空
	radii   [][2]float64 // 椭圆类每层外框的半轴（从内到外）
	inner   [2]float64   // 最内层外框的宽高（画装饰用）
}

// polyGeom 按 Graphviz poly_init 的算法求外形：label 是文字（含留白）的宽高，minW/minH 是最小尺寸，
// fixed 时尺寸严格等于 minW/minH。
func polyGeom(d shapeDesc, sides int, label [2]float64, minW, minH float64, fixed bool, periph int) geom {
	bbx, bby := label[0], label[1]
	isBox := sides == 4 && math.Mod(math.Round(d.orient), 90) == 0 && d.distortion == 0 && d.skew == 0
	switch {
	case d.special == "cylinder":
		bby *= 1.375
	case d.special == "star":
		rx := bbx / (float64(2 * fmath.Cos(starA)))
		ry := bby / (fmath.Sin(starA) + fmath.Sin(starA3))
		r0 := math.Max(rx, ry)
		r := float64(float64(r0*fmath.Sin(starA4))*fmath.Cos(starA2)) / (float64(fmath.Cos(starA) * fmath.Cos(starA4)))
		bbx = float64(float64(2*r) * fmath.Cos(starA))
		bby = float64(r * (1 + fmath.Sin(starA3)))
	case isBox:
	default:
		temp := float64(bby * sqrt2)
		if minH > temp && bby < minH {
			// 高度有富余：只按比例放宽 x
			bbx *= math.Sqrt(1 / (1 - float64((bby/minH)*(bby/minH))))
		} else {
			bbx *= sqrt2
			bby = temp
		}
		if sides > 2 {
			t := fmath.Cos(math.Pi / float64(sides))
			bbx /= t
			bby /= t
		}
	}
	if fixed {
		bbx, bby = minW, minH
	} else {
		bbx = math.Max(bbx, minW)
		bby = math.Max(bby, minH)
	}
	if d.regular {
		s := math.Max(bbx, bby)
		if fixed {
			s = math.Min(minW, minH)
		}
		bbx, bby = s, s
	}
	g := geom{inner: [2]float64{bbx, bby}}
	if periph < 1 {
		periph = 1 // 没有外框（plaintext）时仍按矩形求连线落点
	}
	if sides < 3 && d.special != "star" && d.special != "cylinder" {
		g.ellipse = true
		rx, ry := bbx/2, bby/2
		g.radii = append(g.radii, [2]float64{rx, ry})
		for i := 1; i < periph; i++ {
			rx += gvGap
			ry += gvGap
			g.radii = append(g.radii, [2]float64{rx, ry})
		}
		g.w, g.h = float64(2*rx), float64(2*ry)
		return g
	}
	var verts []pt
	switch d.special {
	case "star":
		verts = starVertices(&bbx, &bby)
	case "cylinder":
		verts = []pt{{-bbx / 2, -bby / 2}, {bbx / 2, -bby / 2}, {bbx / 2, bby / 2}, {-bbx / 2, bby / 2}}
	default:
		verts = genericVertices(sides, d.orient, d.distortion, d.skew, bbx, bby, isBox)
	}
	g.rings = append(g.rings, verts)
	g.inner = [2]float64{bbx, bby}
	for i := 1; i < periph; i++ {
		verts = offsetPolygon(verts, gvGap)
		g.rings = append(g.rings, verts)
	}
	var w, h float64
	for _, p := range g.rings[len(g.rings)-1] {
		w = math.Max(w, float64(2*math.Abs(p[0])))
		h = math.Max(h, float64(2*math.Abs(p[1])))
	}
	g.w, g.h = w, h
	return g
}

// genericVertices 是 Graphviz 的正多边形变形算法，先在单位尺寸里求顶点，再拉伸到能装下 (bbx, bby) 并满足最小尺寸。
// 返回的坐标 y 向下。
func genericVertices(sides int, orient, distortion, skew, bbx, bby float64, isBox bool) []pt {
	if isBox {
		return []pt{{-bbx / 2, -bby / 2}, {bbx / 2, -bby / 2}, {bbx / 2, bby / 2}, {-bbx / 2, bby / 2}}
	}
	sector := 2 * math.Pi / float64(sides)
	sidelen := fmath.Sin(sector / 2)
	skewdist := fmath.Hypot(math.Abs(distortion)+math.Abs(skew), 1)
	gdist := float64(distortion*sqrt2) / fmath.Cos(sector/2)
	gskew := skew / 2
	angle := (sector - math.Pi) / 2
	rx, ry := float64(0.5*fmath.Cos(angle)), float64(0.5*fmath.Sin(angle))
	angle += (math.Pi - sector) / 2
	verts := make([]pt, sides)
	var xmax, ymax float64
	for i := 0; i < sides; i++ {
		angle += sector
		rx += float64(sidelen * fmath.Cos(angle))
		ry += float64(sidelen * fmath.Sin(angle))
		px := float64(rx*(skewdist+float64(ry*gdist))) + float64(ry*gskew)
		py := ry
		alpha := float64(orient*math.Pi)/180 + fmath.Atan2(py, px)
		r := fmath.Hypot(px, py)
		px, py = float64(float64(r*fmath.Cos(alpha))*bbx), float64(float64(r*fmath.Sin(alpha))*bby)
		xmax = math.Max(xmax, math.Abs(px))
		ymax = math.Max(ymax, math.Abs(py))
		verts[i] = pt{px, py}
	}
	xmax *= 2
	ymax *= 2
	sx, sy := bbx/xmax, bby/ymax
	for i := range verts {
		// Graphviz 的 y 向上，这里翻成 y 向下
		verts[i] = pt{float64(verts[i][0] * sx), float64(-verts[i][1] * sy)}
	}
	return verts
}

func starVertices(bbx, bby *float64) []pt {
	sx, sy := *bbx, *bby
	aspect := (1 + fmath.Sin(starA3)) / (float64(2 * fmath.Cos(starA)))
	if a := sy / sx; a > aspect {
		sx = sy / aspect
	} else if a < aspect {
		sy = float64(sx * aspect)
	}
	r := sx / (float64(2 * fmath.Cos(starA)))
	r0 := float64(float64(r*fmath.Cos(starA))*fmath.Cos(starA4)) / (float64(fmath.Sin(starA4) * fmath.Cos(starA2)))
	off := float64(r*(1-fmath.Sin(starA3))) / 2
	theta := starA
	var out []pt
	for i := 0; i < 10; i += 2 {
		out = append(out, pt{float64(r * fmath.Cos(theta)), -(float64(r*fmath.Sin(theta)) - off)})
		theta += starA2
		out = append(out, pt{float64(r0 * fmath.Cos(theta)), -(float64(r0*fmath.Sin(theta)) - off)})
		theta += starA2
	}
	*bbx, *bby = sx, sy
	return out
}

// offsetPolygon 把凸多边形每条边向外平移 d（多重外框）。
func offsetPolygon(p []pt, d float64) []pt {
	n := len(p)
	if n < 3 {
		return p
	}
	// 判断方向（y 向下时顺时针面积为正）
	area := 0.0
	for i := range p {
		a, b := p[i], p[(i+1)%n]
		area += float64(a[0]*b[1]) - float64(b[0]*a[1])
	}
	sign := 1.0
	if area < 0 {
		sign = -1
	}
	out := make([]pt, n)
	for i := range p {
		a, b, c := p[(i+n-1)%n], p[i], p[(i+1)%n]
		n1 := outNormal(a, b, sign)
		n2 := outNormal(b, c, sign)
		// 两条平移后的边的交点
		bx := n1[0] + n2[0]
		by := n1[1] + n2[1]
		dot := 1 + float64(n1[0]*n2[0]) + float64(n1[1]*n2[1])
		if dot < 1e-6 {
			out[i] = pt{b[0] + float64(n1[0]*d), b[1] + float64(n1[1]*d)}
			continue
		}
		k := d / dot
		out[i] = pt{b[0] + float64(bx*k), b[1] + float64(by*k)}
	}
	return out
}

func outNormal(a, b pt, sign float64) pt {
	dx, dy := b[0]-a[0], b[1]-a[1]
	l := fmath.Hypot(dx, dy)
	if l < 1e-12 {
		return pt{0, 0}
	}
	// y 向下、顺时针时外法线为 (dy, -dx)
	return pt{float64(sign*dy) / l, float64(-sign*dx) / l}
}

// ---------- 连线落点 ----------

// boundaryPoint 求从中心 c 射向方向 (dx, dy) 的射线与外形最外层的交点。
func (g *geom) boundaryPoint(cx, cy, dx, dy float64) pt {
	if dx == 0 && dy == 0 {
		return pt{cx, cy}
	}
	if g.ellipse {
		r := g.radii[len(g.radii)-1]
		t := 1 / math.Sqrt(float64((dx/r[0])*(dx/r[0]))+float64((dy/r[1])*(dy/r[1])))
		return pt{cx + float64(dx*t), cy + float64(dy*t)}
	}
	if len(g.rings) > 0 {
		poly := g.rings[len(g.rings)-1]
		best := math.Inf(1)
		for i := range poly {
			a, b := poly[i], poly[(i+1)%len(poly)]
			if t, ok := raySeg(0, 0, dx, dy, a, b); ok && t < best {
				best = t
			}
		}
		if !math.IsInf(best, 0) {
			return pt{cx + float64(dx*best), cy + float64(dy*best)}
		}
	}
	return rectBoundary(cx, cy, g.w, g.h, dx, dy)
}

// contains 点是否在外形里（相对中心）。
func (g *geom) contains(x, y float64) bool {
	if g.ellipse {
		r := g.radii[len(g.radii)-1]
		return float64((x/r[0])*(x/r[0]))+float64((y/r[1])*(y/r[1])) <= 1.0001
	}
	if len(g.rings) > 0 {
		return pointInPoly(x, y, g.rings[len(g.rings)-1])
	}
	return math.Abs(x) <= g.w/2+0.01 && math.Abs(y) <= g.h/2+0.01
}

func rectBoundary(cx, cy, w, h, dx, dy float64) pt {
	t := math.Inf(1)
	if dx != 0 {
		t = math.Min(t, (w/2)/math.Abs(dx))
	}
	if dy != 0 {
		t = math.Min(t, (h/2)/math.Abs(dy))
	}
	return pt{cx + float64(dx*t), cy + float64(dy*t)}
}

// raySeg 求射线 (ox,oy)+t·(dx,dy) 与线段 ab 的交点参数 t（t > 0）。
func raySeg(ox, oy, dx, dy float64, a, b pt) (float64, bool) {
	ex, ey := b[0]-a[0], b[1]-a[1]
	den := float64(dx*ey) - float64(dy*ex)
	if math.Abs(den) < 1e-12 {
		return 0, false
	}
	t := (float64((a[0]-ox)*ey) - float64((a[1]-oy)*ex)) / den
	u := (float64((a[0]-ox)*dy) - float64((a[1]-oy)*dx)) / den
	if t <= 1e-9 || u < -1e-9 || u > 1+1e-9 {
		return 0, false
	}
	return t, true
}

func pointInPoly(x, y float64, poly []pt) bool {
	in := false
	n := len(poly)
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		a, b := poly[i], poly[j]
		if (a[1] > y) != (b[1] > y) && x < float64((b[0]-a[0])*(y-a[1]))/(b[1]-a[1])+a[0] {
			in = !in
		}
	}
	return in
}
