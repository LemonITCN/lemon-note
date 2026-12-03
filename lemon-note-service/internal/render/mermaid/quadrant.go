package mermaid

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 象限图（quadrantChart）：title、x-axis 左 --> 右、y-axis 下 --> 上、quadrant-1..4（右上、左上、左下、右下）、
// 点「名称: [x, y]」（x、y 在 0~1），点后可跟 radius、color、stroke-color、stroke-width，也可以 名称:::类 引用 classDef。
// 排版同 mermaid：500×500，有点时 x 轴文字在下方、象限文字在各象限上沿，没有点时 x 轴文字在上方、象限文字居中。

type qPoint struct {
	name                 string
	x, y                 float64
	radius               float64
	color, stroke        string
	strokeW              float64
	class                string
	hasR, hasSW          bool
}

type quadrant struct {
	xLeft, xRight, yBottom, yTop string
	q                            [4]string
	points                       []*qPoint
	classes                      map[string]map[string]string
}

var (
	qPointRe = regexp.MustCompile(`^(.+?)\s*:\s*\[\s*([-+]?[0-9]*\.?[0-9]+)\s*,\s*([-+]?[0-9]*\.?[0-9]+)\s*\]\s*(.*)$`)
)

func renderQuadrant(c *ctx, lines []srcLine) (*scene.Scene, *Error) {
	q := &quadrant{classes: map[string]map[string]string{}}
	for _, l := range lines[1:] {
		s := l.s
		word := strings.ToLower(firstWord(s))
		rest := strings.TrimSpace(s[len(firstWord(s)):])
		switch word {
		case "title":
			if c.title == "" {
				c.title = cleanLabel(rest)
			}
			continue
		case "x-axis", "y-axis":
			a, bb, two := strings.Cut(rest, "-->")
			a, bb = cleanLabel(a), cleanLabel(bb)
			if word == "x-axis" {
				q.xLeft = a
				if two {
					q.xRight = bb
				}
			} else {
				q.yBottom = a
				if two {
					q.yTop = bb
				}
			}
			continue
		case "quadrant-1", "quadrant-2", "quadrant-3", "quadrant-4":
			k := int(word[len(word)-1] - '1')
			q.q[k] = cleanLabel(rest)
			continue
		case "classdef":
			name, body, _ := strings.Cut(rest, " ")
			q.classes[strings.TrimSpace(name)] = parseStyle(body)
			continue
		case "acctitle", "accdescr":
			continue
		}
		m := qPointRe.FindStringSubmatch(s)
		if m == nil {
			return nil, &Error{Line: l.no, Message: "点的写法应为 名称: [x, y]（x、y 在 0 到 1 之间）"}
		}
		x, _ := strconv.ParseFloat(m[2], 64)
		y, _ := strconv.ParseFloat(m[3], 64)
		if x < 0 || x > 1 || y < 0 || y > 1 {
			return nil, &Error{Line: l.no, Message: "点的坐标要在 0 到 1 之间：" + m[2] + ", " + m[3]}
		}
		p := &qPoint{x: x, y: y}
		name := strings.TrimSpace(m[1])
		if i := strings.Index(name, ":::"); i >= 0 {
			p.class = strings.TrimSpace(name[i+3:])
			name = name[:i]
		}
		p.name = cleanLabel(name)
		if st := strings.TrimSpace(m[4]); st != "" {
			applyPointStyle(p, parseStyle(st))
		}
		q.points = append(q.points, p)
	}
	return q.render(c), nil
}

func applyPointStyle(p *qPoint, m map[string]string) {
	if v, ok := m["radius"]; ok {
		if f, err := strconv.ParseFloat(strings.TrimSuffix(v, "px"), 64); err == nil && f > 0 && f < 200 {
			p.radius, p.hasR = f, true
		}
	}
	if v, ok := m["color"]; ok {
		p.color = scene.NormColor(v, p.color)
	}
	if v, ok := m["stroke-color"]; ok {
		p.stroke = scene.NormColor(v, p.stroke)
	}
	if v, ok := m["stroke-width"]; ok {
		if f, err := strconv.ParseFloat(strings.TrimSuffix(v, "px"), 64); err == nil && f >= 0 && f < 50 {
			p.strokeW, p.hasSW = f, true
		}
	}
}

func (q *quadrant) render(c *ctx) *scene.Scene {
	pl := c.p
	m := c.th.M
	const size, pad, axisFS, quadFS, pointFS = 500.0, 5.0, 16.0, 16.0, 12.0
	axisSpace := 2*5 + axisFS
	showX := q.xLeft != "" || q.xRight != ""
	showY := q.yBottom != "" || q.yTop != ""
	xBottom := len(q.points) > 0
	top, bottomSp, leftSp := 0.0, 0.0, 0.0
	if showX {
		if xBottom {
			bottomSp = axisSpace
		} else {
			top = axisSpace
		}
	}
	if showY {
		leftSp = axisSpace
	}
	qx := pad + leftSp
	qy := pad + top
	qw := size - 2*pad - leftSp
	qh := size - 2*pad - top - bottomSp
	hw, hh := qw/2, qh/2
	b := scene.New(0, 0, "")
	rects := [4][2]float64{{qx + hw, qy}, {qx, qy}, {qx, qy + hh}, {qx + hw, qy + hh}}
	for k := 0; k < 4; k++ {
		b.Add(&scene.Rect{X: rects[k][0], Y: rects[k][1], W: hw, H: hh, Fill: pl.Quadrant[k]})
	}
	// 象限文字
	for k := 0; k < 4; k++ {
		if q.q[k] == "" {
			continue
		}
		cx := rects[k][0] + hw/2
		t := &scene.Text{X: cx, S: q.q[k], Size: quadFS, Color: pl.QuadrantText[k], Anchor: "middle", MaxW: hw - 8}
		if len(q.points) == 0 {
			t.Y, t.Baseline = rects[k][1]+hh/2, "middle"
		} else {
			t.Y, t.Baseline = rects[k][1]+5, "top"
		}
		b.Add(t)
	}
	// 边框：外框 2，内十字 1
	bc := pl.QBorder
	b.Add(&scene.Line{X1: qx + hw, Y1: qy, X2: qx + hw, Y2: qy + qh, Stroke: bc, SW: 1})
	b.Add(&scene.Line{X1: qx, Y1: qy + hh, X2: qx + qw, Y2: qy + hh, Stroke: bc, SW: 1})
	b.Add(&scene.Rect{X: qx, Y: qy, W: qw, H: qh, Stroke: bc, SW: 2})
	// 坐标轴文字
	textCol := pl.QuadrantText[0]
	if showX {
		y := 5.0
		if xBottom {
			y = qy + qh + pad + 5
		}
		if q.xRight != "" {
			b.Add(&scene.Text{X: qx + hw/2, Y: y, S: q.xLeft, Size: axisFS, Color: textCol, Anchor: "middle", Baseline: "top", MaxW: hw - 8})
			b.Add(&scene.Text{X: qx + hw + hw/2, Y: y, S: q.xRight, Size: axisFS, Color: textCol, Anchor: "middle", Baseline: "top", MaxW: hw - 8})
		} else {
			b.Add(&scene.Text{X: qx, Y: y, S: q.xLeft, Size: axisFS, Color: textCol, Baseline: "top", MaxW: qw})
		}
	}
	if showY {
		x := 5.0
		if q.yTop != "" {
			b.Add(&scene.Text{X: x, Y: qy + hh + hh/2, S: q.yBottom, Size: axisFS, Color: textCol, Anchor: "middle", Baseline: "top", Rot: -90, MaxW: hh - 8})
			b.Add(&scene.Text{X: x, Y: qy + hh/2, S: q.yTop, Size: axisFS, Color: textCol, Anchor: "middle", Baseline: "top", Rot: -90, MaxW: hh - 8})
		} else {
			b.Add(&scene.Text{X: x, Y: qy + qh, S: q.yBottom, Size: axisFS, Color: textCol, Baseline: "top", Rot: -90, MaxW: qh})
		}
	}
	// 点（后写的先画，与 mermaid 相同：新点插在列表前面）
	for i := len(q.points) - 1; i >= 0; i-- {
		p := q.points[i]
		eff := *p
		if st, ok := q.classes[p.class]; ok && p.class != "" {
			cl := &qPoint{}
			applyPointStyle(cl, st)
			if eff.color == "" {
				eff.color = cl.color
			}
			if eff.stroke == "" {
				eff.stroke = cl.stroke
			}
			if !eff.hasR && cl.hasR {
				eff.radius = cl.radius
			}
			if !eff.hasSW && cl.hasSW {
				eff.strokeW = cl.strokeW
			}
		}
		r := 5.0
		if eff.radius > 0 {
			r = eff.radius
		}
		fill := eff.color
		if fill == "" {
			fill = pl.QPoint
		}
		px, py := qx+p.x*qw, qy+qh-p.y*qh
		tip := b.AddTip(scene.Tip{Title: p.name, Rows: []scene.TipRow{{Color: fill, Label: "x, y", Value: strconv.FormatFloat(p.x, 'f', -1, 64) + ", " + strconv.FormatFloat(p.y, 'f', -1, 64)}}})
		circ := &scene.Circle{Base: scene.Base{Tip: tip}, CX: px, CY: py, R: r, Fill: fill}
		if eff.strokeW > 0 {
			circ.Stroke = eff.stroke
			if circ.Stroke == "" {
				circ.Stroke = fill
			}
			circ.SW = eff.strokeW
		}
		b.Add(circ)
		if p.name != "" {
			tw := m.Width(p.name, scene.Font{Size: pointFS})
			tx := clampF(px, qx+tw/2+2, qx+qw-tw/2-2)
			b.Add(&scene.Text{X: tx, Y: py + 5 + math.Max(0, r-5), S: p.name, Size: pointFS, Color: pl.QuadrantText[0], Anchor: "middle", Baseline: "top"})
		}
	}
	return c.finish(b.Items, size, size, b.Tips)
}
