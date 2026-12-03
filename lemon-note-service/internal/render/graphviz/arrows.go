package graphviz

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// arrowPart 是箭头的一节（Graphviz 允许最多 4 节叠在一起，例如 "invdot"、"lteeoldiamond"）。
type arrowPart struct {
	kind string // normal inv dot tee box diamond crow vee curve icurve none
	open bool   // o 前缀：空心
	side byte   // 'l' / 'r' 只画半边，0 = 两边
}

// 箭头各种类的长度系数（arrows.c 的 lenfact），基准长度 10。
var arrowLen = map[string]float64{
	"normal": 1, "inv": 1, "crow": 1, "vee": 1, "tee": 0.5, "box": 1, "diamond": 1.2, "dot": 0.8, "curve": 1, "icurve": 1, "none": 0.5,
}

var arrowSynonyms = map[string]string{
	"invempty": "oinv", "empty": "onormal", "ediamond": "odiamond", "open": "vee", "halfopen": "lvee",
}

// parseArrow 解析 arrowhead / arrowtail。认不出的按 normal。
func parseArrow(s string) []arrowPart {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		s = "normal"
	}
	if v, ok := arrowSynonyms[s]; ok {
		s = v
	}
	var parts []arrowPart
	names := []string{"normal", "inv", "dot", "odot", "tee", "box", "diamond", "crow", "vee", "curve", "icurve", "none", "empty", "open", "halfopen"}
	for s != "" && len(parts) < 4 {
		var p arrowPart
		if strings.HasPrefix(s, "o") && !strings.HasPrefix(s, "open") {
			p.open = true
			s = s[1:]
		}
		if strings.HasPrefix(s, "l") || strings.HasPrefix(s, "r") {
			p.side = s[0]
			s = s[1:]
		}
		found := false
		for _, n := range names {
			if strings.HasPrefix(s, n) {
				switch n {
				case "odot":
					p.kind, p.open = "dot", true
				case "empty":
					p.kind, p.open = "normal", true
				case "open":
					p.kind = "vee"
				case "halfopen":
					p.kind, p.side = "vee", 'l'
				default:
					p.kind = n
				}
				s = s[len(n):]
				found = true
				break
			}
		}
		if !found {
			return []arrowPart{{kind: "normal"}}
		}
		parts = append(parts, p)
	}
	// 全是 none 时不画
	all := true
	for _, p := range parts {
		if p.kind != "none" {
			all = false
		}
	}
	if all {
		return nil
	}
	return parts
}

// arrowLength 是整个箭头沿线方向占的长度。
func arrowLength(parts []arrowPart, size float64) float64 {
	l := 0.0
	for _, p := range parts {
		l += float64(float64(10*size) * arrowLen[p.kind])
	}
	return l
}

// drawArrow 在 tip（节点边框上的点）画箭头，dir 是从线内指向 tip 的单位向量。
func drawArrow(out *[]scene.Item, parts []arrowPart, tip pt, ux, uy, size, penW float64, color string) {
	// 从 tip 往回逐节画
	p := tip
	sw := math.Max(penW, 0.5)
	for _, a := range parts {
		l := float64(float64(10*size) * arrowLen[a.kind])
		base := pt{p[0] - float64(ux*l), p[1] - float64(uy*l)}
		drawArrowPart(out, a, base, float64(ux*l), float64(uy*l), sw, color)
		p = base
	}
}

// drawArrowPart 画一节：base 是靠线一侧的点，(vx, vy) 指向尖端，长度即这一节的长度。
func drawArrowPart(out *[]scene.Item, a arrowPart, base pt, vx, vy, sw float64, color string) {
	nx, ny := -vy, vx // 法向（与 v 同长）
	at := func(t, s float64) pt {
		return pt{base[0] + float64(vx*t) + float64(nx*s), base[1] + float64(vy*t) + float64(ny*s)}
	}
	fill := color
	if a.open {
		fill = ""
	}
	poly := func(ps []pt, closed bool) {
		b := scene.P().Poly(ps, closed)
		if closed {
			*out = append(*out, &scene.Path{D: b.D, Fill: fill, Stroke: color, SW: sw, Join: "miter"})
		} else {
			*out = append(*out, &scene.Path{D: b.D, Stroke: color, SW: sw})
		}
	}
	side := func(s float64) float64 {
		switch a.side {
		case 'l':
			if s < 0 {
				return 0
			}
		case 'r':
			if s > 0 {
				return 0
			}
		}
		return s
	}
	switch a.kind {
	case "normal":
		poly([]pt{at(1, 0), at(0, side(0.35)), at(0, side(-0.35))}, true)
	case "inv":
		poly([]pt{at(0, 0), at(1, side(0.35)), at(1, side(-0.35))}, true)
	case "crow":
		// 鸟足：从线上一点向节点边框分三叉
		o := at(0, 0)
		for _, s := range []float64{side(0.45), 0, side(-0.45)} {
			q := at(1, s)
			*out = append(*out, &scene.Line{X1: o[0], Y1: o[1], X2: q[0], Y2: q[1], Stroke: color, SW: sw})
		}
	case "vee":
		poly([]pt{at(1, 0), at(0, side(0.35)), at(0.3, 0), at(0, side(-0.35))}, true)
	case "tee":
		poly([]pt{at(0.2, side(1)), at(0.6, side(1)), at(0.6, side(-1)), at(0.2, side(-1))}, true)
		line := []pt{at(0, 0), at(1, 0)}
		*out = append(*out, &scene.Path{D: scene.P().Poly(line, false).D, Stroke: color, SW: sw})
	case "box":
		poly([]pt{at(0, side(0.4)), at(0.8, side(0.4)), at(0.8, side(-0.4)), at(0, side(-0.4))}, true)
		*out = append(*out, &scene.Path{D: scene.P().Poly([]pt{at(0.8, 0), at(1, 0)}, false).D, Stroke: color, SW: sw})
	case "diamond":
		poly([]pt{at(1, 0), at(0.5, side(1.0/3)), at(0, 0), at(0.5, side(-1.0/3))}, true)
	case "dot":
		c := at(0.5, 0)
		r := fmath.Hypot(vx, vy) / 2
		*out = append(*out, &scene.Circle{CX: c[0], CY: c[1], R: r, Fill: fill, Stroke: color, SW: sw})
	case "curve", "icurve":
		// 弧线：靠尖端一侧画半圆弧，再接一段直线
		l := fmath.Hypot(vx, vy)
		t0 := 0.0
		if a.kind == "icurve" {
			t0 = 1
		}
		c := at(t0, 0)
		ang := fmath.Atan2(vy, vx)
		r := float64(l * 0.4)
		arc := scene.P()
		start := ang + math.Pi/2
		end := ang + 3*math.Pi/2
		if a.kind == "icurve" {
			start, end = ang-math.Pi/2, ang+math.Pi/2
		}
		arc.Arc(c[0], c[1], r, start, end, true)
		*out = append(*out, &scene.Path{D: arc.D, Stroke: color, SW: sw})
		*out = append(*out, &scene.Path{D: scene.P().Poly([]pt{at(0, 0), at(1, 0)}, false).D, Stroke: color, SW: sw})
	case "none":
		*out = append(*out, &scene.Path{D: scene.P().Poly([]pt{at(0, 0), at(1, 0)}, false).D, Stroke: color, SW: sw})
	}
}
