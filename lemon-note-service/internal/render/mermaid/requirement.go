package mermaid

import (
	"math"
	"regexp"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/layout"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 需求图（requirementDiagram）：requirement 及五种细分需求（functionalRequirement 等）带 id、text、risk、verifymethod，
// element 带 type、docref；关系「a - satisfies -> b」或「b <- copies - a」，七种关系类型；direction 改方向；
// classDef / class / style 与 :::类 生效。排版用分层布局，方框同 mermaid：类型（«Requirement»）、名字、字段各一行。

type reqNode struct {
	name, kind string
	fields     [][2]string // 显示名、值
	classes    []string
	style      map[string]string
	order      int
}

type reqRel struct {
	from, to, kind string
}

var (
	reqDeclRe = regexp.MustCompile(`^(requirement|functionalRequirement|interfaceRequirement|performanceRequirement|physicalRequirement|designConstraint|element)\s+("[^"]*"|[^\s{:]+)\s*(?::::\s*(\S+))?\s*\{\s*$`)
	reqRelRe  = regexp.MustCompile(`^("[^"]*"|\S+)\s*-\s*(contains|copies|derives|satisfies|verifies|refines|traces)\s*->\s*("[^"]*"|\S+)$`)
	reqRelRe2 = regexp.MustCompile(`^("[^"]*"|\S+)\s*<-\s*(contains|copies|derives|satisfies|verifies|refines|traces)\s*-\s*("[^"]*"|\S+)$`)
)

var reqKindLabel = map[string]string{
	"requirement": "Requirement", "functionalrequirement": "Functional Requirement", "interfacerequirement": "Interface Requirement",
	"performancerequirement": "Performance Requirement", "physicalrequirement": "Physical Requirement", "designconstraint": "Design Constraint",
	"element": "Element",
}

func renderRequirement(c *ctx, lines []srcLine) (*scene.Scene, *Error) {
	nodes := map[string]*reqNode{}
	var order []string
	var rels []reqRel
	classDef := map[string]map[string]string{}
	dir := "TB"
	get := func(name string) *reqNode {
		name = unquote(name)
		n := nodes[name]
		if n == nil {
			n = &reqNode{name: name, kind: "element", order: len(order)}
			nodes[name] = n
			order = append(order, name)
		}
		return n
	}
	var cur *reqNode
	curNo := 0
	for _, l := range lines[1:] {
		s := l.s
		if cur != nil {
			if s == "}" {
				cur = nil
				continue
			}
			k, v, ok := strings.Cut(s, ":")
			if !ok {
				return nil, &Error{Line: l.no, Message: "字段写法应为 名称: 值"}
			}
			k = strings.ToLower(strings.TrimSpace(k))
			v = cleanLabel(unquote(strings.TrimSpace(v)))
			name := ""
			switch k {
			case "id":
				name = "ID"
			case "text":
				name = "Text"
			case "risk":
				name, v = "Risk", titleCase(v)
			case "verifymethod":
				name, v = "Verification", titleCase(v)
			case "type":
				name = "Type"
			case "docref":
				name = "Doc Ref"
			default:
				return nil, &Error{Line: l.no, Message: "不认识的字段：" + k}
			}
			cur.fields = append(cur.fields, [2]string{name, v})
			continue
		}
		if rest, ok := hasKeyword(s, "direction"); ok {
			switch d := strings.ToUpper(rest); d {
			case "TB", "TD", "BT", "LR", "RL":
				dir = d
			}
			continue
		}
		if rest, ok := hasKeyword(s, "classDef"); ok {
			names, body, _ := strings.Cut(rest, " ")
			for _, nm := range strings.Split(names, ",") {
				classDef[strings.TrimSpace(nm)] = parseStyle(body)
			}
			continue
		}
		if rest, ok := hasKeyword(s, "class"); ok {
			ids, cls, _ := strings.Cut(rest, " ")
			for _, id := range strings.Split(ids, ",") {
				if id = strings.TrimSpace(id); id != "" {
					n := get(id)
					n.classes = append(n.classes, strings.TrimSpace(cls))
				}
			}
			continue
		}
		if rest, ok := hasKeyword(s, "style"); ok {
			id, body, _ := strings.Cut(rest, " ")
			n := get(strings.TrimSpace(id))
			if n.style == nil {
				n.style = map[string]string{}
			}
			for k, v := range parseStyle(body) {
				n.style[k] = v
			}
			continue
		}
		if m := reqDeclRe.FindStringSubmatch(s); m != nil {
			n := get(m[2])
			n.kind = strings.ToLower(m[1])
			if m[3] != "" {
				n.classes = append(n.classes, m[3])
			}
			cur, curNo = n, l.no
			continue
		}
		if m := reqRelRe.FindStringSubmatch(s); m != nil {
			rels = append(rels, reqRel{from: get(m[1]).name, to: get(m[3]).name, kind: m[2]})
			continue
		}
		if m := reqRelRe2.FindStringSubmatch(s); m != nil {
			rels = append(rels, reqRel{from: get(m[3]).name, to: get(m[1]).name, kind: m[2]})
			continue
		}
		if low := strings.ToLower(s); strings.HasPrefix(low, "acctitle") || strings.HasPrefix(low, "accdescr") {
			continue
		}
		return nil, &Error{Line: l.no, Message: "无法识别：" + s}
	}
	if cur != nil {
		return nil, &Error{Line: curNo, Message: cur.name + " 缺少 }"}
	}
	if len(order) == 0 {
		return nil, &Error{Line: lines[0].no, Message: "需求图里没有需求或元素"}
	}
	return reqRender(c, nodes, order, rels, classDef, dir), nil
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + strings.ToLower(s[1:])
}

func reqRender(c *ctx, nodes map[string]*reqNode, order []string, rels []reqRel, classDef map[string]map[string]string, dir string) *scene.Scene {
	th := c.th
	d := th.Diagram
	m := th.M
	fk := scene.Font{Size: 12}
	fn := scene.Font{Size: 14, Bold: true}
	ff := scene.Font{Size: 13}
	type box struct {
		w, h   float64
		kind   string
		fields []string
		st     style
	}
	boxes := map[string]*box{}
	g := &layout.Graph{Dir: dir, NodeSep: 50, RankSep: 60}
	for _, id := range order {
		n := nodes[id]
		bx := &box{kind: "«" + reqKindLabel[n.kind] + "»", st: style{fill: d.NodeFill, stroke: d.NodeStroke, color: d.NodeText, sw: 1}}
		for _, cl := range n.classes {
			if st, ok := classDef[cl]; ok {
				bx.st.apply(st)
			}
		}
		if n.style != nil {
			bx.st.apply(n.style)
		}
		w := math.Max(m.Width(bx.kind, fk), m.Width(n.name, fn))
		for _, f := range n.fields {
			line := c.wrapText(f[0]+": "+f[1], ff, 240)
			bx.fields = append(bx.fields, line)
			w = math.Max(w, m.TextWidth(line, ff))
		}
		bx.w = math.Max(w+24, 120)
		bx.h = 10 + m.LineH(12) + m.LineH(14) + 10
		if len(bx.fields) > 0 {
			bx.h += 8
			for _, f := range bx.fields {
				bx.h += m.TextHeight(f, 13)
			}
			bx.h += 8
		}
		boxes[id] = bx
		g.Nodes = append(g.Nodes, layout.Node{ID: id, W: bx.w, H: bx.h})
	}
	for _, r := range rels {
		lw, lh := c.textBox("«"+r.kind+"»", scene.Font{Size: 12})
		g.Edges = append(g.Edges, layout.Edge{From: r.from, To: r.to, LabelW: lw + 8, LabelH: lh + 4})
	}
	res := layout.Layout(g)
	if compactSpacing(g, res) {
		res = layout.Layout(g)
	}
	b := scene.New(0, 0, "")
	type lbl struct {
		x, y float64
		s    string
	}
	var labels []lbl
	for i, r := range rels {
		rt := res.Edges[i]
		if len(rt.Points) < 2 {
			continue
		}
		pts := rt.Points
		if !rt.Loop {
			ra, rb := res.Nodes[r.from], res.Nodes[r.to]
			pts = clipRoute(pts, &shape{kind: "rect", cx: ra.CX(), cy: ra.CY(), w: ra.W, h: ra.H},
				&shape{kind: "rect", cx: rb.CX(), cy: rb.CY(), w: rb.W, h: rb.H})
		}
		if len(pts) < 2 {
			continue
		}
		n := len(pts)
		line := pts
		if r.kind != "contains" {
			line = shortenEnd(line, headInset(headOpen, 1.3))
		} else {
			line = shortenStart(line, 12)
		}
		var dash []float64
		if r.kind != "contains" {
			dash = []float64{10, 7}
		}
		pd := basis(line)
		b.Add(&scene.Path{D: pd, Stroke: d.Line, SW: 1.3, Dash: dash})
		if r.kind == "contains" {
			// 起点画圆圈加十字（包含）
			ux, uy := unit(pts[0], pts[1])
			cx, cy := pts[0][0]+float64(ux*6), pts[0][1]+float64(uy*6)
			b.Add(&scene.Circle{CX: cx, CY: cy, R: 6, Fill: th.Bg, Stroke: d.Line, SW: 1.3})
			b.Add(&scene.Line{X1: cx - 6, Y1: cy, X2: cx + 6, Y2: cy, Stroke: d.Line, SW: 1.3})
			b.Add(&scene.Line{X1: cx, Y1: cy - 6, X2: cx, Y2: cy + 6, Stroke: d.Line, SW: 1.3})
		} else {
			drawHead(b, headOpen, pts[n-1], pts[n-2], d.Line, th.Bg, 1.3)
		}
		if rt.HasLabel {
			p := nearestOnPath(pd, rt.Label)
			labels = append(labels, lbl{p[0], p[1], "«" + r.kind + "»"})
		}
	}
	for _, l := range labels {
		c.labelBox(b, l.x, l.y, l.s, 12, d.EdgeText, d.EdgeLabelBg)
	}
	for _, id := range order {
		n := nodes[id]
		bx := boxes[id]
		rc, ok := res.Nodes[id]
		if !ok {
			continue
		}
		x0, y0 := rc.X, rc.Y
		b.Add(&scene.Rect{X: x0, Y: y0, W: bx.w, H: bx.h, Fill: bx.st.fill, Stroke: bx.st.stroke, SW: math.Max(bx.st.sw, 1), Dash: bx.st.dash})
		y := y0 + 10
		b.Add(text(x0+bx.w/2, y, bx.kind, 12, bx.st.color, "middle", "top", false))
		y += m.LineH(12)
		b.Add(text(x0+bx.w/2, y, n.name, 14, bx.st.color, "middle", "top", true))
		y += m.LineH(14) + 10
		if len(bx.fields) > 0 {
			b.Add(&scene.Line{X1: x0, Y1: y, X2: x0 + bx.w, Y2: y, Stroke: bx.st.stroke, SW: 1})
			y += 8
			for _, f := range bx.fields {
				b.Add(text(x0+12, y, f, 13, bx.st.color, "start", "top", false))
				y += m.TextHeight(f, 13)
			}
		}
	}
	return c.finish(b.Items, res.W, res.H, b.Tips)
}
