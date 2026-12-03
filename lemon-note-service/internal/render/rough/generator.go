package rough

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 本文件对应 roughjs 的 generator.ts：每个方法先复制一份参数（随机数从种子重新开始），
// 再按「填充在前、描边在后」生成命令组。

func prep(o Options) *Options {
	c := o
	c.rnd = nil
	return &c
}

func hasStroke(o *Options) bool { return o.Stroke != "none" }

func hasFill(o *Options) bool { return o.Fill != "" && o.Fill != "none" }

// Line 线段。
func Line(x1, y1, x2, y2 float64, opt Options) *Drawable {
	o := prep(opt)
	return &Drawable{Shape: "line", Sets: []OpSet{lineSet(x1, y1, x2, y2, o)}, Options: o}
}

// Rectangle 矩形。
func Rectangle(x, y, w, h float64, opt Options) *Drawable {
	o := prep(opt)
	var sets []OpSet
	outline := rectangleSet(x, y, w, h, o)
	if hasFill(o) {
		pts := []Point{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}
		if o.FillStyle == "solid" {
			sets = append(sets, solidFillPolygon([][]Point{pts}, o))
		} else {
			sets = append(sets, patternFillPolygons([][]Point{pts}, o))
		}
	}
	if hasStroke(o) {
		sets = append(sets, outline)
	}
	return &Drawable{Shape: "rectangle", Sets: sets, Options: o}
}

// Ellipse 椭圆：(x, y) 是圆心。
func Ellipse(x, y, w, h float64, opt Options) *Drawable {
	o := prep(opt)
	var sets []OpSet
	params := generateEllipseParams(w, h, o)
	outline, est := ellipseWithParams(x, y, o, params)
	if hasFill(o) {
		if o.FillStyle == "solid" {
			shape, _ := ellipseWithParams(x, y, o, params)
			shape.Type = "fillPath"
			sets = append(sets, shape)
		} else {
			sets = append(sets, patternFillPolygons([][]Point{est}, o))
		}
	}
	if hasStroke(o) {
		sets = append(sets, outline)
	}
	return &Drawable{Shape: "ellipse", Sets: sets, Options: o}
}

// Circle 圆：(x, y) 是圆心。
func Circle(x, y, diameter float64, opt Options) *Drawable {
	d := Ellipse(x, y, diameter, diameter, opt)
	d.Shape = "circle"
	return d
}

// LinearPath 折线。
func LinearPath(points []Point, opt Options) *Drawable {
	o := prep(opt)
	return &Drawable{Shape: "linearPath", Sets: []OpSet{linearPathSet(points, false, o)}, Options: o}
}

// Arc 椭圆弧：(x, y) 是圆心，start、stop 为弧度；closed 为真时画成扇形。
func Arc(x, y, w, h, start, stop float64, closed bool, opt Options) *Drawable {
	o := prep(opt)
	var sets []OpSet
	outline := arcSet(x, y, w, h, start, stop, closed, true, o)
	if closed && hasFill(o) {
		if o.FillStyle == "solid" {
			fo := *o
			fo.DisableMultiStroke = true
			shape := arcSet(x, y, w, h, start, stop, true, false, &fo)
			shape.Type = "fillPath"
			sets = append(sets, shape)
		} else {
			sets = append(sets, patternFillArc(x, y, w, h, start, stop, o))
		}
	}
	if hasStroke(o) {
		sets = append(sets, outline)
	}
	return &Drawable{Shape: "arc", Sets: sets, Options: o}
}

// Curve 经过各点的平滑曲线。
func Curve(points []Point, opt Options) *Drawable {
	o := prep(opt)
	var sets []OpSet
	outline := curveSet(points, o)
	if hasFill(o) {
		if o.FillStyle == "solid" {
			fo := *o
			fo.DisableMultiStroke = true
			if o.Roughness != 0 {
				fo.Roughness = o.Roughness + o.FillShapeRoughnessGain
			} else {
				fo.Roughness = 0
			}
			fs := curveSet(points, &fo)
			sets = append(sets, OpSet{Type: "fillPath", Ops: mergedShape(fs.Ops)})
		} else {
			var poly []Point
			if n := len(points); n > 0 {
				if n < 3 {
					poly = append(poly, points...)
				} else if n == 3 {
					poly = append(poly, PointsOnBezierCurves(CurveToBezier([]Point{points[0], points[0], points[1], points[2]}, 0), 10, (1+o.Roughness)/2)...)
				} else {
					poly = append(poly, PointsOnBezierCurves(CurveToBezier(points, 0), 10, (1+o.Roughness)/2)...)
				}
			}
			if len(poly) > 0 {
				sets = append(sets, patternFillPolygons([][]Point{poly}, o))
			}
		}
	}
	if hasStroke(o) {
		sets = append(sets, outline)
	}
	return &Drawable{Shape: "curve", Sets: sets, Options: o}
}

// Polygon 多边形（自动闭合）。
func Polygon(points []Point, opt Options) *Drawable {
	o := prep(opt)
	var sets []OpSet
	outline := linearPathSet(points, true, o)
	if hasFill(o) {
		pts := append([]Point(nil), points...)
		if o.FillStyle == "solid" {
			sets = append(sets, solidFillPolygon([][]Point{pts}, o))
		} else {
			sets = append(sets, patternFillPolygons([][]Point{pts}, o))
		}
	}
	if hasStroke(o) {
		sets = append(sets, outline)
	}
	return &Drawable{Shape: "polygon", Sets: sets, Options: o}
}

// Path SVG 路径（支持全部命令，弧转贝塞尔）。解析失败时返回空图形。
func Path(d string, opt Options) *Drawable {
	o := prep(opt)
	out := &Drawable{Shape: "path", Options: o}
	if d == "" {
		return out
	}
	d = strings.ReplaceAll(d, "\n", " ")
	d = strings.ReplaceAll(d, "- ", "-")
	segs, err := ParsePath(d)
	if err != nil {
		return out
	}
	norm := Normalize(Absolutize(segs))
	fillable := o.Fill != "" && o.Fill != "transparent" && o.Fill != "none"
	simplified := o.Simplification != 0 && o.Simplification < 1
	var distance float64
	if simplified {
		s := o.Simplification
		if s == 0 {
			s = 1
		}
		distance = 4 - float64(4*s)
	} else {
		distance = (1 + o.Roughness) / 2
	}
	sets := PointsOnPath(norm, 1, distance)
	shape := svgPathSet(norm, o)
	if fillable {
		if o.FillStyle == "solid" {
			if len(sets) == 1 {
				fo := *o
				fo.DisableMultiStroke = true
				if o.Roughness != 0 {
					fo.Roughness = o.Roughness + o.FillShapeRoughnessGain
				} else {
					fo.Roughness = 0
				}
				fs := svgPathSet(norm, &fo)
				out.Sets = append(out.Sets, OpSet{Type: "fillPath", Ops: mergedShape(fs.Ops)})
			} else {
				out.Sets = append(out.Sets, solidFillPolygon(sets, o))
			}
		} else {
			out.Sets = append(out.Sets, patternFillPolygons(sets, o))
		}
	}
	if hasStroke(o) {
		if simplified {
			for _, set := range sets {
				out.Sets = append(out.Sets, linearPathSet(set, false, o))
			}
		} else {
			out.Sets = append(out.Sets, shape)
		}
	}
	return out
}

func mergedShape(ops []Op) []Op {
	var out []Op
	for i, op := range ops {
		if i == 0 || op.Op != 'M' {
			out = append(out, op)
		}
	}
	return out
}

// Matrix 是二维仿射变换 [a b c d e f]：x' = a·x + c·y + e，y' = b·x + d·y + f。
type Matrix [6]float64

// Identity 单位变换。
var Identity = Matrix{1, 0, 0, 1, 0, 0}

// Apply 变换一个点。
func (m Matrix) Apply(x, y float64) (float64, float64) {
	return float64(m[0]*x) + float64(m[2]*y) + m[4], float64(m[1]*x) + float64(m[3]*y) + m[5]
}

// Mul 返回 m·n（先做 n 再做 m）。
func (m Matrix) Mul(n Matrix) Matrix {
	return Matrix{float64(m[0]*n[0]) + float64(m[2]*n[1]), float64(m[1]*n[0]) + float64(m[3]*n[1]), float64(m[0]*n[2]) + float64(m[2]*n[3]), float64(m[1]*n[2]) + float64(m[3]*n[3]), float64(m[0]*n[4]) + float64(m[2]*n[5]) + m[4], float64(m[1]*n[4]) + float64(m[3]*n[5]) + m[5]}
}

// Scale 是变换的线性缩放倍数（线宽、虚线按它缩放）。
func (m Matrix) Scale() float64 { return math.Sqrt(math.Abs(float64(m[0]*m[3]) - float64(m[1]*m[2]))) }

// Translate 平移变换。
func Translate(x, y float64) Matrix { return Matrix{1, 0, 0, 1, x, y} }

// Rotate 绕 (cx, cy) 旋转 a 弧度（y 向下时顺时针为正）。
func Rotate(a, cx, cy float64) Matrix {
	c, s := fmath.Cos(a), fmath.Sin(a)
	return Matrix{c, s, -s, c, cx - float64(c*cx) + float64(s*cy), cy - float64(s*cx) - float64(c*cy)}
}

// ScaleM 缩放变换。
func ScaleM(sx, sy float64) Matrix { return Matrix{sx, 0, 0, sy, 0, 0} }

// OpsToSegs 把命令转成绘制指令的路径命令（坐标经 m 变换）。
func OpsToSegs(ops []Op, m Matrix) []scene.Seg {
	out := make([]scene.Seg, 0, len(ops))
	for _, op := range ops {
		switch op.Op {
		case 'M', 'L':
			x, y := m.Apply(op.Data[0], op.Data[1])
			out = append(out, scene.Seg{Op: op.Op, V: [6]float64{x, y}})
		case 'C':
			x1, y1 := m.Apply(op.Data[0], op.Data[1])
			x2, y2 := m.Apply(op.Data[2], op.Data[3])
			x3, y3 := m.Apply(op.Data[4], op.Data[5])
			out = append(out, scene.Seg{Op: 'C', V: [6]float64{x1, y1, x2, y2, x3, y3}})
		}
	}
	return out
}

// Style 是转绘制指令时的线端与拐角样式（Excalidraw 都用 round）。
type Style struct {
	Cap, Join string
}

// ToScene 把生成结果转成绘制指令路径（与 roughjs 的 canvas 画法一致）：path 用描边色描边，
// fillPath 用填充色填充（curve / polygon / path 用 evenodd），fillSketch 用填充色、fillWeight 线宽描出阴影线。
// 坐标经 m 变换，线宽与虚线乘以 m 的缩放倍数；每条路径带 Rough 标记。
func (d *Drawable) ToScene(m Matrix, st Style) []*scene.Path {
	if d == nil || d.Options == nil {
		return nil
	}
	o := d.Options
	k := m.Scale()
	mark := &scene.Rough{Seed: o.Seed, Roughness: o.Roughness}
	scaleDash := func(ds []float64) []float64 {
		if len(ds) == 0 {
			return nil
		}
		out := make([]float64, len(ds))
		for i, v := range ds {
			out[i] = float64(v * k)
		}
		return out
	}
	var out []*scene.Path
	for _, set := range d.Sets {
		if len(set.Ops) == 0 {
			continue
		}
		segs := OpsToSegs(set.Ops, m)
		switch set.Type {
		case "path":
			if o.Stroke == "" || o.Stroke == "none" || o.StrokeWidth <= 0 {
				continue
			}
			out = append(out, &scene.Path{D: segs, Stroke: o.Stroke, SW: float64(o.StrokeWidth * k), Dash: scaleDash(o.StrokeLineDash),
				Cap: st.Cap, Join: st.Join, Rough: mark})
		case "fillPath":
			if !hasFill(o) {
				continue
			}
			rule := ""
			if d.Shape == "curve" || d.Shape == "polygon" || d.Shape == "path" {
				rule = "evenodd"
			}
			out = append(out, &scene.Path{D: segs, Fill: o.Fill, Rule: rule, Rough: mark})
		case "fillSketch":
			if !hasFill(o) {
				continue
			}
			fw := o.FillWeight
			if fw < 0 {
				fw = o.StrokeWidth / 2
			}
			out = append(out, &scene.Path{D: segs, Stroke: o.Fill, SW: float64(fw * k), Dash: scaleDash(o.FillLineDash),
				Cap: st.Cap, Join: st.Join, Rough: mark})
		}
	}
	return out
}
