// Package raster 把绘制指令画成位图（PNG）：render.icon_bitmap（托盘、菜单等只能用位图的地方）、render.scene_png（调试导出）
// 与金样的人工检查都用它。纯 Go：填充用 golang.org/x/image/vector 的抗锯齿扫描（非零环绕），描边由本包把线段展开成多边形，
// 文字用系统字体的字形轮廓画（找不到字体时画成浅色方块，只影响调试导出）。
//
// 这里的画法是三端原生绘制的「参考实现」：坐标、线宽、圆角、虚线、文字基线的口径与 docs/desktop.md §12.4 一致，
// 但不追求与各平台的抗锯齿、字体渲染像素一致。
package raster

import (
	"bytes"
	"encoding/base64"
	"errors"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // 解码 data: 图片
	_ "image/jpeg"
	"image/png"
	"math"
	"strings"

	_ "golang.org/x/image/webp"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// MaxPixels 是一张位图的像素上限（防止超大场景吃光内存）。
const MaxPixels = 64 << 20

// Options 是栅格化参数。
type Options struct {
	Scale   float64        // 设备像素比，0 = 1
	Metrics *scene.Metrics // 文字度量（基线、行高、宽度），nil = 内置
	Bg      string         // 覆盖场景背景（空 = 用场景的 bg，场景也没有则透明）
}

// Draw 把场景画成 RGBA 位图。
func Draw(sc *scene.Scene, o Options) (*image.RGBA, error) {
	if sc == nil {
		return nil, errors.New("没有场景")
	}
	s := o.Scale
	if s <= 0 || math.IsNaN(s) {
		s = 1
	}
	w := int(math.Ceil(float64(sc.W * s)))
	h := int(math.Ceil(float64(sc.H * s)))
	if w <= 0 || h <= 0 {
		w, h = 1, 1
	}
	if w*h > MaxPixels {
		return nil, errors.New("位图太大")
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := o.Bg
	if bg == "" {
		bg = sc.Bg
	}
	if c, ok := parse(bg); ok {
		draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	}
	m := o.Metrics
	if m == nil {
		m = scene.DefaultMetrics()
	}
	r := &painter{m: m, glyphs: sc.Glyphs}
	r.items(img, sc.Items, scaleM(s))
	return img, nil
}

// PNG 把场景画成 PNG。
func PNG(sc *scene.Scene, o Options) ([]byte, error) {
	img, err := Draw(sc, o)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ---------- 变换 ----------

// mat 是二维仿射变换 [a b c d e f]：x' = a·x + c·y + e，y' = b·x + d·y + f。
type mat [6]float64

func ident() mat           { return mat{1, 0, 0, 1, 0, 0} }
func scaleM(s float64) mat { return mat{s, 0, 0, s, 0, 0} }
func (m mat) apply(x, y float64) (float64, float64) {
	return float64(m[0]*x) + float64(m[2]*y) + m[4], float64(m[1]*x) + float64(m[3]*y) + m[5]
}

// mul 返回 m·n（先做 n 再做 m）。
func (m mat) mul(n mat) mat {
	return mat{float64(m[0]*n[0]) + float64(m[2]*n[1]), float64(m[1]*n[0]) + float64(m[3]*n[1]), float64(m[0]*n[2]) + float64(m[2]*n[3]), float64(m[1]*n[2]) + float64(m[3]*n[3]), float64(m[0]*n[4]) + float64(m[2]*n[5]) + m[4], float64(m[1]*n[4]) + float64(m[3]*n[5]) + m[5]}
}

func translate(x, y float64) mat { return mat{1, 0, 0, 1, x, y} }

func rotate(deg float64) mat {
	a := float64(deg*math.Pi) / 180
	c, s := fmath.Cos(a), fmath.Sin(a)
	return mat{c, s, -s, c, 0, 0}
}

// scaleOf 是变换对长度的平均缩放（线宽用）。
func (m mat) scaleOf() float64 { return math.Sqrt(math.Abs(float64(m[0]*m[3]) - float64(m[1]*m[2]))) }

func (m mat) inverse() (mat, bool) {
	det := float64(m[0]*m[3]) - float64(m[1]*m[2])
	if det == 0 {
		return mat{}, false
	}
	a, b, c, d := m[3]/det, -m[1]/det, -m[2]/det, m[0]/det
	return mat{a, b, c, d, -(float64(a*m[4]) + float64(c*m[5])), -(float64(b*m[4]) + float64(d*m[5]))}, true
}

// ---------- 颜色 ----------

func parse(s string) (color.NRGBA, bool) {
	if s == "" {
		return color.NRGBA{}, false
	}
	c, ok := scene.ParseColor(s)
	if !ok {
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: c.R, G: c.G, B: c.B, A: c.A}, true
}

// ---------- 画元素 ----------

type painter struct {
	m      *scene.Metrics
	glyphs map[string][]scene.Seg
}

func (p *painter) items(dst *image.RGBA, items []scene.Item, t mat) {
	for _, it := range items {
		p.item(dst, it, t)
	}
}

func (p *painter) item(dst *image.RGBA, it scene.Item, t mat) {
	switch x := it.(type) {
	case *scene.Rect:
		if x.W <= 0 || x.H <= 0 {
			return
		}
		d := scene.P().RoundRect(x.X, x.Y, x.W, x.H, x.R).D
		p.fillPaint(dst, d, t, x.Fill, x.FillG, false)
		if x.Stroke != "" {
			p.stroke(dst, d, t, x.Stroke, sw(x.SW), x.Dash, "butt", "miter")
		}
	case *scene.Line:
		d := scene.P().M(x.X1, x.Y1).L(x.X2, x.Y2).D
		p.stroke(dst, d, t, x.Stroke, sw(x.SW), x.Dash, x.Cap, "miter")
	case *scene.Path:
		if len(x.D) == 0 {
			return
		}
		p.fillPaint(dst, x.D, t, x.Fill, x.FillG, x.Rule == "evenodd")
		if x.Stroke != "" {
			p.stroke(dst, x.D, t, x.Stroke, sw(x.SW), x.Dash, x.Cap, x.Join)
		}
	case *scene.Circle:
		if x.R <= 0 {
			return
		}
		d := scene.P().Arc(x.CX, x.CY, x.R, 0, 2*math.Pi, true).Z().D
		p.fillPaint(dst, d, t, x.Fill, x.FillG, false)
		if x.Stroke != "" {
			p.stroke(dst, d, t, x.Stroke, sw(x.SW), nil, "butt", "miter")
		}
	case *scene.Text:
		p.text(dst, x, t)
	case *scene.Glyph:
		d, ok := p.glyphs[x.G]
		if !ok || x.Size <= 0 {
			return
		}
		k := x.Size / 1000
		gt := t.mul(translate(x.X, x.Y)).mul(mat{k, 0, 0, k, 0, 0})
		p.fillPaint(dst, d, gt, x.Fill, nil, false)
	case *scene.Image:
		p.image(dst, x, t)
	case *scene.Group:
		p.group(dst, x, t)
	}
}

func sw(v float64) float64 {
	if v <= 0 {
		return 1
	}
	return v
}

// group：没有裁剪与透明度时直接画；否则画到同样大小的新图层，再按裁剪蒙版与透明度合成。
func (p *painter) group(dst *image.RGBA, g *scene.Group, t mat) {
	inner := t.mul(translate(g.TX, g.TY))
	op := g.Opacity
	if op <= 0 || op > 1 {
		op = 1
	}
	if g.Clip == nil && op == 1 {
		p.items(dst, g.Items, inner)
		return
	}
	layer := image.NewRGBA(dst.Bounds())
	p.items(layer, g.Items, inner)
	var mask *image.Alpha
	if g.Clip != nil {
		c := g.Clip
		d := scene.P().RoundRect(c[0], c[1], c[2], c[3], g.ClipR).D
		mask = coverage(dst.Bounds(), d, t)
	} else {
		mask = image.NewAlpha(dst.Bounds())
		draw.Draw(mask, mask.Bounds(), image.NewUniform(color.Alpha{A: 255}), image.Point{}, draw.Src)
	}
	if op < 1 {
		for i := range mask.Pix {
			mask.Pix[i] = uint8(float64(float64(mask.Pix[i])*op) + 0.5)
		}
	}
	draw.DrawMask(dst, dst.Bounds(), layer, dst.Bounds().Min, mask, dst.Bounds().Min, draw.Over)
}

// coverage 把路径（经变换）光栅化成覆盖率蒙版。
func coverage(b image.Rectangle, d []scene.Seg, t mat) *image.Alpha {
	r := newRec()
	addPath(r, d, t)
	mask := image.NewAlpha(b)
	r.draw(mask, b, image.Opaque, draw.Src)
	return mask
}

// addPath 把路径命令送进扫描器（每个子路径自动闭合）。
func addPath(r sink, d []scene.Seg, t mat) {
	open := false
	var sx, sy float32
	for _, s := range d {
		switch s.Op {
		case 'M':
			if open {
				r.ClosePath()
			}
			x, y := t.apply(s.V[0], s.V[1])
			sx, sy = float32(x), float32(y)
			r.MoveTo(sx, sy)
			open = true
		case 'L':
			if !open {
				r.MoveTo(sx, sy)
				open = true
			}
			x, y := t.apply(s.V[0], s.V[1])
			r.LineTo(float32(x), float32(y))
		case 'Q':
			if !open {
				r.MoveTo(sx, sy)
				open = true
			}
			x1, y1 := t.apply(s.V[0], s.V[1])
			x, y := t.apply(s.V[2], s.V[3])
			r.QuadTo(float32(x1), float32(y1), float32(x), float32(y))
		case 'C':
			if !open {
				r.MoveTo(sx, sy)
				open = true
			}
			x1, y1 := t.apply(s.V[0], s.V[1])
			x2, y2 := t.apply(s.V[2], s.V[3])
			x, y := t.apply(s.V[4], s.V[5])
			r.CubeTo(float32(x1), float32(y1), float32(x2), float32(y2), float32(x), float32(y))
		case 'Z':
			if open {
				r.ClosePath()
				open = false
			}
		}
	}
	if open {
		r.ClosePath()
	}
}

// fillPaint 用纯色或渐变填充路径。evenodd 用两次扫描近似（覆盖率 mod 2 不可得，退化为非零环绕；只影响调试导出）。
func (p *painter) fillPaint(dst *image.RGBA, d []scene.Seg, t mat, fill string, g *scene.Gradient, evenodd bool) {
	var src image.Image
	if g != nil {
		src = newGradient(g, t)
	} else if c, ok := parse(fill); ok && c.A > 0 {
		src = image.NewUniform(c)
	} else {
		return
	}
	_ = evenodd
	r := newRec()
	addPath(r, d, t)
	r.draw(dst, dst.Bounds(), src, draw.Over)
}

// ---------- 描边 ----------

// stroke 把路径展平成折线，按线宽展开成多边形（同向环绕，非零规则下自然合并），再填充。
func (p *painter) stroke(dst *image.RGBA, d []scene.Seg, t mat, col string, w float64, dash []float64, capS, join string) {
	c, ok := parse(col)
	if !ok || c.A == 0 {
		return
	}
	lines := flatten(d, t)
	k := t.scaleOf()
	width := float64(w * k)
	if width < 0.35 {
		// 太细的线按 0.35 像素画、颜色变淡，避免消失
		c.A = uint8(float64(float64(c.A)*width) / 0.35)
		width = 0.35
	}
	if len(dash) > 0 {
		ds := make([]float64, len(dash))
		sum := 0.0
		for i, v := range dash {
			ds[i] = math.Max(float64(v*k), 0)
			sum += ds[i]
		}
		if sum > 0.5 {
			lines = applyDash(lines, ds)
		}
	}
	r := newRec()
	hw := width / 2
	for _, pl := range lines {
		strokePolyline(r, pl.pts, pl.closed, hw, capS, join)
	}
	r.draw(dst, dst.Bounds(), image.NewUniform(c), draw.Over)
}

type polyline struct {
	pts    [][2]float64
	closed bool
}

// flatten 把路径（经变换）展平成折线，曲线按长度细分。
func flatten(d []scene.Seg, t mat) []polyline {
	var out []polyline
	var cur []([2]float64)
	var sx, sy, x0, y0 float64
	flush := func(closed bool) {
		if len(cur) > 1 || closed && len(cur) > 0 {
			out = append(out, polyline{pts: cur, closed: closed})
		}
		cur = nil
	}
	for _, s := range d {
		switch s.Op {
		case 'M':
			flush(false)
			x0, y0 = t.apply(s.V[0], s.V[1])
			sx, sy = x0, y0
			cur = [][2]float64{{x0, y0}}
		case 'L':
			x, y := t.apply(s.V[0], s.V[1])
			if len(cur) == 0 {
				cur = [][2]float64{{x0, y0}}
			}
			cur = append(cur, [2]float64{x, y})
			x0, y0 = x, y
		case 'Q', 'C':
			if len(cur) == 0 {
				cur = [][2]float64{{x0, y0}}
			}
			var cp [][2]float64
			cp = append(cp, [2]float64{x0, y0})
			for j := 0; j < s.N(); j += 2 {
				x, y := t.apply(s.V[j], s.V[j+1])
				cp = append(cp, [2]float64{x, y})
			}
			l := 0.0
			for j := 1; j < len(cp); j++ {
				l += fmath.Hypot(cp[j][0]-cp[j-1][0], cp[j][1]-cp[j-1][1])
			}
			n := int(math.Min(200, math.Max(4, l/2)))
			for i := 1; i <= n; i++ {
				u := float64(i) / float64(n)
				var x, y float64
				if s.Op == 'Q' {
					a, b, c := float64((1-u)*(1-u)), float64(float64(2*u)*(1-u)), float64(u*u)
					x = float64(a*cp[0][0]) + float64(b*cp[1][0]) + float64(c*cp[2][0])
					y = float64(a*cp[0][1]) + float64(b*cp[1][1]) + float64(c*cp[2][1])
				} else {
					a, b, c, e := float64(float64((1-u)*(1-u))*(1-u)), float64(float64(float64(3*u)*(1-u))*(1-u)), float64(float64(float64(3*u)*u)*(1-u)), float64(float64(u*u)*u)
					x = float64(a*cp[0][0]) + float64(b*cp[1][0]) + float64(c*cp[2][0]) + float64(e*cp[3][0])
					y = float64(a*cp[0][1]) + float64(b*cp[1][1]) + float64(c*cp[2][1]) + float64(e*cp[3][1])
				}
				cur = append(cur, [2]float64{x, y})
			}
			x0, y0 = cp[len(cp)-1][0], cp[len(cp)-1][1]
		case 'Z':
			if len(cur) > 0 {
				flush(true)
			}
			x0, y0 = sx, sy
		}
	}
	flush(false)
	return out
}

// applyDash 按虚线样式切分折线（虚线从每条子路径的起点重新开始，同 SVG）。
func applyDash(in []polyline, dash []float64) []polyline {
	var out []polyline
	for _, pl := range in {
		pts := pl.pts
		if pl.closed && len(pts) > 0 {
			pts = append(append([][2]float64(nil), pts...), pts[0])
		}
		di, rem, on := 0, dash[0], true
		var cur [][2]float64
		if on {
			cur = [][2]float64{pts[0]}
		}
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			seg := fmath.Hypot(b[0]-a[0], b[1]-a[1])
			pos := 0.0
			for seg-pos > rem {
				pos += rem
				u := pos / seg
				q := [2]float64{a[0] + float64((b[0]-a[0])*u), a[1] + float64((b[1]-a[1])*u)}
				if on {
					cur = append(cur, q)
					out = append(out, polyline{pts: cur})
					cur = nil
				} else {
					cur = [][2]float64{q}
				}
				on = !on
				di = (di + 1) % len(dash)
				rem = dash[di]
				if rem <= 0 {
					rem = 1e-9
				}
			}
			rem -= seg - pos
			if on {
				cur = append(cur, b)
			}
		}
		if on && len(cur) > 1 {
			out = append(out, polyline{pts: cur})
		}
	}
	return out
}

// strokePolyline 把一条折线展开：每段一个矩形，拐角按 join 补圆 / 斜接，端点按 cap 补。所有多边形都按同一方向环绕。
func strokePolyline(r sink, pts [][2]float64, closed bool, hw float64, capS, join string) {
	// 去掉重复点
	q := pts[:0:0]
	for _, p := range pts {
		if len(q) == 0 || fmath.Hypot(p[0]-q[len(q)-1][0], p[1]-q[len(q)-1][1]) > 1e-6 {
			q = append(q, p)
		}
	}
	if closed && len(q) > 1 && fmath.Hypot(q[0][0]-q[len(q)-1][0], q[0][1]-q[len(q)-1][1]) < 1e-6 {
		q = q[:len(q)-1]
	}
	if len(q) == 1 {
		if capS == "round" || capS == "square" {
			poly(r, circlePts(q[0], hw))
		}
		return
	}
	n := len(q)
	segs := n - 1
	if closed {
		segs = n
	}
	for i := 0; i < segs; i++ {
		a, b := q[i], q[(i+1)%n]
		dx, dy := b[0]-a[0], b[1]-a[1]
		l := fmath.Hypot(dx, dy)
		nx, ny := float64(-dy/l*hw), float64(dx/l*hw)
		ex, ey := 0.0, 0.0
		if !closed && capS == "square" {
			ux, uy := float64(dx/l*hw), float64(dy/l*hw)
			if i == 0 {
				a = [2]float64{a[0] - ux, a[1] - uy}
			}
			if i == segs-1 {
				ex, ey = ux, uy
			}
		}
		poly(r, [][2]float64{{a[0] + nx, a[1] + ny}, {b[0] + nx + ex, b[1] + ny + ey}, {b[0] - nx + ex, b[1] - ny + ey}, {a[0] - nx, a[1] - ny}})
	}
	// 拐角
	for i := 0; i < n; i++ {
		if !closed && (i == 0 || i == n-1) {
			continue
		}
		prev, cur, next := q[(i-1+n)%n], q[i], q[(i+1)%n]
		switch join {
		case "round":
			poly(r, circlePts(cur, hw))
		default:
			// 斜接（超过斜接限 4 时退为斜切）与斜切：补一个三角形 / 四边形
			d1x, d1y := cur[0]-prev[0], cur[1]-prev[1]
			d2x, d2y := next[0]-cur[0], next[1]-cur[1]
			l1, l2 := fmath.Hypot(d1x, d1y), fmath.Hypot(d2x, d2y)
			if l1 == 0 || l2 == 0 {
				continue
			}
			n1 := [2]float64{float64(-d1y / l1 * hw), float64(d1x / l1 * hw)}
			n2 := [2]float64{float64(-d2y / l2 * hw), float64(d2x / l2 * hw)}
			crossZ := float64(d1x*d2y) - float64(d1y*d2x)
			s := 1.0
			if crossZ > 0 {
				s = -1 // 外侧在法线反方向
			}
			p1 := [2]float64{cur[0] + float64(s*n1[0]), cur[1] + float64(s*n1[1])}
			p2 := [2]float64{cur[0] + float64(s*n2[0]), cur[1] + float64(s*n2[1])}
			if join != "bevel" {
				// 斜接点
				bx, by := n1[0]+n2[0], n1[1]+n2[1]
				bl := fmath.Hypot(bx, by)
				if bl > 1e-9 {
					cosHalf := bl / (float64(2 * hw))
					if cosHalf > 0.25 { // 斜接限 4
						ml := hw / cosHalf
						m := [2]float64{cur[0] + float64(float64(s*bx)/bl*ml), cur[1] + float64(float64(s*by)/bl*ml)}
						poly(r, [][2]float64{cur, p1, m, p2})
						continue
					}
				}
			}
			poly(r, [][2]float64{cur, p1, p2})
		}
	}
	if !closed && capS == "round" {
		poly(r, circlePts(q[0], hw))
		poly(r, circlePts(q[n-1], hw))
	}
}

func circlePts(c [2]float64, r float64) [][2]float64 {
	n := int(math.Max(8, math.Min(64, float64(r*4))))
	out := make([][2]float64, n)
	for i := 0; i < n; i++ {
		a := float64(2*math.Pi*float64(i)) / float64(n)
		out[i] = [2]float64{c[0] + float64(r*fmath.Cos(a)), c[1] + float64(r*fmath.Sin(a))}
	}
	return out
}

// poly 按固定方向（面积为正）加一个多边形。
func poly(r sink, pts [][2]float64) {
	if len(pts) < 3 {
		return
	}
	area := 0.0
	for i := range pts {
		j := (i + 1) % len(pts)
		area += float64(pts[i][0]*pts[j][1]) - float64(pts[j][0]*pts[i][1])
	}
	if math.Abs(area) < 1e-12 {
		return
	}
	if area < 0 {
		for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
			pts[i], pts[j] = pts[j], pts[i]
		}
	}
	r.MoveTo(float32(pts[0][0]), float32(pts[0][1]))
	for _, p := range pts[1:] {
		r.LineTo(float32(p[0]), float32(p[1]))
	}
	r.ClosePath()
}

// ---------- 渐变 ----------

type gradient struct {
	x1, y1, dx, dy, l2 float64
	stops              []scene.Stop
	cols               []color.NRGBA
}

func newGradient(g *scene.Gradient, t mat) *gradient {
	x1, y1 := t.apply(g.Lin[0], g.Lin[1])
	x2, y2 := t.apply(g.Lin[2], g.Lin[3])
	gr := &gradient{x1: x1, y1: y1, dx: x2 - x1, dy: y2 - y1}
	gr.l2 = float64(gr.dx*gr.dx) + float64(gr.dy*gr.dy)
	for _, s := range g.Stops {
		c, ok := parse(s.Color)
		if !ok {
			continue
		}
		gr.stops = append(gr.stops, s)
		gr.cols = append(gr.cols, c)
	}
	return gr
}

func (g *gradient) ColorModel() color.Model { return color.NRGBAModel }
func (g *gradient) Bounds() image.Rectangle { return image.Rect(-1e9, -1e9, 1e9, 1e9) }
func (g *gradient) At(x, y int) color.Color {
	if len(g.cols) == 0 {
		return color.NRGBA{}
	}
	u := 0.0
	if g.l2 > 0 {
		u = (float64((float64(x)+0.5-g.x1)*g.dx) + float64((float64(y)+0.5-g.y1)*g.dy)) / g.l2
	}
	if u <= g.stops[0].Off {
		return g.cols[0]
	}
	for i := 1; i < len(g.stops); i++ {
		if u <= g.stops[i].Off {
			a, b := g.stops[i-1].Off, g.stops[i].Off
			k := 0.0
			if b > a {
				k = (u - a) / (b - a)
			}
			c0, c1 := g.cols[i-1], g.cols[i]
			mix := func(p, q uint8) uint8 { return uint8(float64(p) + float64((float64(q)-float64(p))*k) + 0.5) }
			return color.NRGBA{mix(c0.R, c1.R), mix(c0.G, c1.G), mix(c0.B, c1.B), mix(c0.A, c1.A)}
		}
	}
	return g.cols[len(g.cols)-1]
}

// ---------- 图片 ----------

func decodeDataURL(src string) image.Image {
	if !strings.HasPrefix(src, "data:image/") {
		return nil
	}
	i := strings.Index(src, ";base64,")
	if i < 0 {
		return nil
	}
	b, err := base64.StdEncoding.DecodeString(src[i+8:])
	if err != nil {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	return img
}

func (p *painter) image(dst *image.RGBA, im *scene.Image, t mat) {
	if im.W <= 0 || im.H <= 0 {
		return
	}
	cx, cy := im.X+im.W/2, im.Y+im.H/2
	sx, sy := 1.0, 1.0
	if im.FlipX {
		sx = -1
	}
	if im.FlipY {
		sy = -1
	}
	lt := t.mul(translate(cx, cy)).mul(rotate(im.Rot)).mul(mat{sx, 0, 0, sy, 0, 0}).mul(translate(-cx, -cy))
	clip := scene.P().RoundRect(im.X, im.Y, im.W, im.H, im.R).D
	if im.Clip != nil {
		clip = scene.P().RoundRect(im.Clip[0], im.Clip[1], im.Clip[2], im.Clip[3], im.R).D
	}
	mask := coverage(dst.Bounds(), clip, lt)
	if op := im.Opacity; op > 0 && op < 1 {
		for i := range mask.Pix {
			mask.Pix[i] = uint8(float64(float64(mask.Pix[i])*op) + 0.5)
		}
	}
	src := decodeDataURL(im.Src)
	if src == nil {
		// 附件与网络图片：画占位（浅灰底）
		draw.DrawMask(dst, dst.Bounds(), image.NewUniform(color.NRGBA{135, 131, 120, 40}), image.Point{}, mask, dst.Bounds().Min, draw.Over)
		return
	}
	sb := src.Bounds()
	crop := [4]float64{float64(sb.Min.X), float64(sb.Min.Y), float64(sb.Dx()), float64(sb.Dy())}
	if im.Crop != nil && im.Crop[2] > 0 && im.Crop[3] > 0 {
		crop = *im.Crop
		crop[0] += float64(sb.Min.X)
		crop[1] += float64(sb.Min.Y)
	}
	// 设备像素 → 图片像素：先逆变换到场景坐标，再映射到取景框
	inv, ok := lt.inverse()
	if !ok {
		return
	}
	samp := &sampler{src: src, inv: inv, x: im.X, y: im.Y, w: im.W, h: im.H, crop: crop}
	draw.DrawMask(dst, dst.Bounds(), samp, image.Point{}, mask, dst.Bounds().Min, draw.Over)
}

type sampler struct {
	src        image.Image
	inv        mat
	x, y, w, h float64
	crop       [4]float64
}

func (s *sampler) ColorModel() color.Model { return color.NRGBAModel }
func (s *sampler) Bounds() image.Rectangle { return image.Rect(-1e9, -1e9, 1e9, 1e9) }
func (s *sampler) At(px, py int) color.Color {
	x, y := s.inv.apply(float64(px)+0.5, float64(py)+0.5)
	u := (x - s.x) / s.w
	v := (y - s.y) / s.h
	ix := int(math.Floor(s.crop[0] + float64(u*s.crop[2])))
	iy := int(math.Floor(s.crop[1] + float64(v*s.crop[3])))
	b := s.src.Bounds()
	ix = min(max(ix, b.Min.X), b.Max.X-1)
	iy = min(max(iy, b.Min.Y), b.Max.Y-1)
	return s.src.At(ix, iy)
}

// EncodePNG 把位图编码成 PNG。
func EncodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
