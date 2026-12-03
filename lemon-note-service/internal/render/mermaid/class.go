package mermaid

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/layout"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

type umlClass struct {
	id, label string
	annots    []string
	attrs     []string
	methods   []string
	ns        string // 所在 namespace
	classes   []string
	style     map[string]string
}

type umlNote struct {
	text, for_ string
}

type umlRel struct {
	a, b         string
	headA, headB string // 两端标记
	dashed       bool
	cardA, cardB string
	label        string
}

var (
	classIDPat    = `[A-Za-z0-9_\-.$\x{80}-\x{10FFFF}]+(?:~[^~]*~)?`
	relToken      = `((?:<\||\*|o|<)?(?:--|\.\.)(?:\|>|\*|o|>)?)`
	relTokenLoose = `((?:<\||\*|<)?(?:--|\.\.)(?:\|>|\*|>)?)`
	classRelRe    = regexp.MustCompile(`^(` + classIDPat + `)\s*(?:"([^"]*)"\s*)?\s` + relToken + `\s(?:\s*"([^"]*)")?\s*(` + classIDPat + `)\s*(?::\s*(.*))?$`)
	classRelLoose = regexp.MustCompile(`^(` + classIDPat + `)\s*(?:"([^"]*)"\s*)?` + relTokenLoose + `\s*(?:"([^"]*)"\s*)?(` + classIDPat + `)\s*(?::\s*(.*))?$`)
	classDeclRe   = regexp.MustCompile(`^class\s+(` + classIDPat + `)\s*(?:\[\s*"?([^"\]]*)"?\s*\])?\s*(?::::\s*([^\s{}]+))?\s*(\{)?\s*(\})?$`)
	classMemberRe = regexp.MustCompile(`^(` + classIDPat + `)\s*:\s*(.+)$`)
	classAnnotRe  = regexp.MustCompile(`^<<\s*([^>]+?)\s*>>\s*(` + classIDPat + `)$`)
)

// generic 把 Mermaid 的泛型写法 ~T~ 换成 <T>。
func generic(s string) string {
	if !strings.Contains(s, "~") {
		return s
	}
	var b strings.Builder
	open := true
	for _, r := range s {
		if r == '~' {
			if open {
				b.WriteByte('<')
			} else {
				b.WriteByte('>')
			}
			open = !open
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func classKey(id string) string {
	if i := strings.IndexByte(id, '~'); i > 0 {
		return id[:i]
	}
	return id
}

type classModel struct {
	dir      string
	classes  map[string]*umlClass
	order    []string
	rels     []umlRel
	notes    []umlNote
	ns       []string // namespace 名字（按出现顺序）
	nsParent map[string]string
	nsStack  []string
	classDef map[string]map[string]string
}

var (
	classNoteForRe = regexp.MustCompile(`^(?i:note)\s+for\s+(\S+)\s+"(.*)"$`)
	classNoteRe    = regexp.MustCompile(`^(?i:note)\s+"(.*)"$`)
)

func (m *classModel) class(id string) *umlClass {
	key := classKey(id)
	if c, ok := m.classes[key]; ok {
		if strings.Contains(id, "~") {
			c.label = generic(id)
		}
		return c
	}
	c := &umlClass{id: key, label: generic(id)}
	if len(m.nsStack) > 0 {
		c.ns = m.nsStack[len(m.nsStack)-1]
	}
	m.classes[key] = c
	m.order = append(m.order, key)
	return c
}

func renderClass(c *ctx, lines []srcLine) (*scene.Scene, *Error) {
	m := &classModel{dir: "TB", classes: map[string]*umlClass{}, nsParent: map[string]string{}, classDef: map[string]map[string]string{}}
	var cur *umlClass
	curNo := 0
	depth := 0 // namespace 的嵌套层数
	for _, l := range lines[1:] {
		s := l.s
		if cur != nil {
			if s == "}" {
				cur = nil
				continue
			}
			if strings.HasPrefix(s, "<<") && strings.HasSuffix(s, ">>") {
				cur.annots = append(cur.annots, strings.TrimSpace(s[2:len(s)-2]))
				continue
			}
			addMember(cur, s)
			continue
		}
		if rest, ok := hasKeyword(s, "direction"); ok {
			switch d := strings.ToUpper(rest); d {
			case "TB", "TD", "BT", "LR", "RL":
				m.dir = d
			}
			continue
		}
		if strings.HasPrefix(s, "namespace ") && strings.HasSuffix(s, "{") {
			depth++
			name := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s[len("namespace "):]), "{"))
			if _, ok := m.nsParent[name]; !ok {
				parent := ""
				if len(m.nsStack) > 0 {
					parent = m.nsStack[len(m.nsStack)-1]
				}
				m.nsParent[name] = parent
				m.ns = append(m.ns, name)
			}
			m.nsStack = append(m.nsStack, name)
			continue
		}
		if s == "}" && depth > 0 {
			depth--
			m.nsStack = m.nsStack[:len(m.nsStack)-1]
			continue
		}
		if mm := classNoteForRe.FindStringSubmatch(s); mm != nil {
			m.class(mm[1])
			m.notes = append(m.notes, umlNote{text: cleanLabel(mm[2]), for_: classKey(mm[1])})
			continue
		}
		if mm := classNoteRe.FindStringSubmatch(s); mm != nil {
			m.notes = append(m.notes, umlNote{text: cleanLabel(mm[1])})
			continue
		}
		if rest, ok := hasKeyword(s, "classDef"); ok {
			names, body, _ := strings.Cut(rest, " ")
			for _, nm := range strings.Split(names, ",") {
				m.classDef[strings.TrimSpace(nm)] = parseStyle(body)
			}
			continue
		}
		if rest, ok := hasKeyword(s, "style"); ok {
			id, body, _ := strings.Cut(rest, " ")
			cl := m.class(strings.TrimSpace(id))
			if cl.style == nil {
				cl.style = map[string]string{}
			}
			for k, v := range parseStyle(body) {
				cl.style[k] = v
			}
			continue
		}
		if rest, ok := hasKeyword(s, "cssClass"); ok {
			ids, name, _ := strings.Cut(rest, " ")
			for _, id := range strings.Split(unquote(ids), ",") {
				if id = strings.TrimSpace(id); id != "" {
					cl := m.class(id)
					cl.classes = append(cl.classes, strings.TrimSpace(name))
				}
			}
			continue
		}
		if i := strings.Index(s, ":::"); i > 0 && !strings.ContainsAny(s[:i], " \t") {
			// A:::样式类
			cl := m.class(s[:i])
			cl.classes = append(cl.classes, strings.TrimSpace(s[i+3:]))
			continue
		}
		low := strings.ToLower(s)
		skip := false
		for _, kw := range []string{"click ", "link ", "callback ", "acctitle", "accdescr", "title "} {
			if strings.HasPrefix(low, kw) {
				skip = true
			}
		}
		if skip {
			continue
		}
		if mm := classDeclRe.FindStringSubmatch(s); mm != nil {
			cl := m.class(mm[1])
			if mm[2] != "" {
				cl.label = cleanLabel(mm[2])
			}
			if mm[3] != "" {
				cl.classes = append(cl.classes, mm[3])
			}
			if mm[4] == "{" && mm[5] == "" {
				cur = cl
				curNo = l.no
			}
			continue
		}
		if strings.HasPrefix(s, "class ") {
			// class A, B 这类一次声明多个
			ok := true
			for _, id := range strings.Split(strings.TrimSpace(s[6:]), ",") {
				id = strings.TrimSpace(id)
				if id == "" || strings.ContainsAny(id, " \t{}") {
					ok = false
					break
				}
				m.class(id)
			}
			if ok {
				continue
			}
			return nil, &Error{Line: l.no, Message: "无法识别的类声明：" + s}
		}
		if mm := classAnnotRe.FindStringSubmatch(s); mm != nil {
			cl := m.class(mm[2])
			cl.annots = append(cl.annots, mm[1])
			continue
		}
		if mm := classRelRe.FindStringSubmatch(s); mm != nil {
			m.addRel(mm)
			continue
		}
		if mm := classRelLoose.FindStringSubmatch(s); mm != nil {
			m.addRel(mm)
			continue
		}
		if mm := classMemberRe.FindStringSubmatch(s); mm != nil {
			addMember(m.class(mm[1]), mm[2])
			continue
		}
		if !strings.ContainsAny(s, " \t") {
			m.class(s)
			continue
		}
		if strings.HasPrefix(low, "note ") || strings.HasPrefix(low, "note\t") {
			continue // 其他写法的注释：忽略
		}
		return nil, &Error{Line: l.no, Message: "无法识别：" + s}
	}
	if cur != nil {
		return nil, &Error{Line: curNo, Message: "类 " + cur.id + " 的成员块缺少 }"}
	}
	if len(m.order) == 0 {
		return nil, &Error{Line: lines[0].no, Message: "类图里没有类"}
	}
	return m.render(c), nil
}

func (m *classModel) addRel(mm []string) {
	a, b := m.class(mm[1]), m.class(mm[5])
	tok := mm[3]
	r := umlRel{a: a.id, b: b.id, cardA: mm[2], cardB: mm[4], label: cleanLabel(mm[6]), dashed: strings.Contains(tok, "..")}
	body := strings.Index(tok, "--")
	if body < 0 {
		body = strings.Index(tok, "..")
	}
	left, right := tok[:body], tok[body+2:]
	r.headA = umlHead(left)
	r.headB = umlHead(right)
	m.rels = append(m.rels, r)
}

func umlHead(s string) string {
	switch s {
	case "<|", "|>":
		return headTri
	case "*":
		return headDiaF
	case "o":
		return headDiaH
	case "<", ">":
		return headOpen
	}
	return headNone
}

func addMember(c *umlClass, s string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return
	}
	if strings.HasPrefix(s, "<<") && strings.HasSuffix(s, ">>") {
		c.annots = append(c.annots, strings.TrimSpace(s[2:len(s)-2]))
		return
	}
	isMethod := strings.Contains(s, "(")
	s = generic(s)
	// 静态 $ 与抽象 * 标记：画不出下划线与斜体，去掉
	if i := strings.LastIndexAny(s, "$*"); i >= 0 && (i == len(s)-1 || (isMethod && i == strings.LastIndexByte(s, ')')+1)) {
		s = s[:i] + s[i+1:]
	}
	s = strings.TrimSpace(s)
	if isMethod {
		c.methods = append(c.methods, s)
	} else {
		c.attrs = append(c.attrs, s)
	}
}

const (
	classPad    = 10.0
	classMemFS  = 13.0
	classEmptyH = 8.0
)

type classBox struct {
	w, h, headH, attrH, methH float64
}

func (m *classModel) render(c *ctx) *scene.Scene {
	th := c.th
	d := th.Diagram
	mt := th.M
	fn := scene.Font{Size: 14, Bold: true}
	fmem := scene.Font{Size: classMemFS}
	lh := mt.LineH(classMemFS)
	boxes := map[string]*classBox{}
	g := &layout.Graph{Dir: m.dir, NodeSep: 50, RankSep: 60, ClusterPad: 14}
	// namespace 画成带标题的框
	for _, ns := range m.ns {
		tw, tht := c.textBox(ns, scene.Font{Size: 13, Bold: true})
		g.Clusters = append(g.Clusters, layout.Cluster{ID: nsID(ns), Parent: nsID(m.nsParent[ns]), LabelW: tw + 16, LabelH: tht + 8})
	}
	for _, id := range m.order {
		cl := m.classes[id]
		bx := &classBox{}
		w := mt.Width(cl.label, fn)
		bx.headH = mt.LineH(14) + 2*classPad
		for _, a := range cl.annots {
			w = math.Max(w, mt.Width("«"+a+"»", scene.Font{Size: 12}))
			bx.headH += mt.LineH(12)
		}
		for _, s := range cl.attrs {
			w = math.Max(w, mt.Width(s, fmem))
		}
		for _, s := range cl.methods {
			w = math.Max(w, mt.Width(s, fmem))
		}
		bx.attrH = classEmptyH
		if len(cl.attrs) > 0 {
			bx.attrH = float64(float64(len(cl.attrs))*lh) + 2*6
		}
		bx.methH = classEmptyH
		if len(cl.methods) > 0 {
			bx.methH = float64(float64(len(cl.methods))*lh) + 2*6
		}
		bx.w = math.Max(w+2*classPad+4, 100)
		bx.h = bx.headH + bx.attrH + bx.methH
		boxes[id] = bx
		g.Nodes = append(g.Nodes, layout.Node{ID: id, W: bx.w, H: bx.h, Cluster: nsID(cl.ns)})
	}
	// 注释：单独的节点，note for 的用虚线连到类
	noteText := make([]string, len(m.notes))
	for i, nt := range m.notes {
		noteText[i] = c.wrapText(nt.text, scene.Font{Size: 13}, 220)
		w, h := c.textBox(noteText[i], scene.Font{Size: 13})
		id := "\x00note" + strconv.Itoa(i)
		ns := ""
		if nt.for_ != "" {
			ns = m.classes[nt.for_].ns
		}
		g.Nodes = append(g.Nodes, layout.Node{ID: id, W: w + 20, H: h + 14, Cluster: nsID(ns)})
	}
	for _, r := range m.rels {
		le := layout.Edge{From: r.a, To: r.b}
		if r.label != "" {
			w, h := c.textBox(r.label, scene.Font{Size: 12})
			le.LabelW, le.LabelH = w+8, h+4
		}
		g.Edges = append(g.Edges, le)
	}
	nRel := len(g.Edges)
	for i, nt := range m.notes {
		if nt.for_ != "" {
			g.Edges = append(g.Edges, layout.Edge{From: "\x00note" + strconv.Itoa(i), To: nt.for_})
		}
	}
	res := layout.Layout(g)
	if compactSpacing(g, res) {
		res = layout.Layout(g)
	}
	b := scene.New(0, 0, "")
	// namespace 框（外层先画）
	for _, ns := range m.ns {
		rc, ok := res.Clusters[nsID(ns)]
		if !ok {
			continue
		}
		b.Add(&scene.Rect{X: rc.X, Y: rc.Y, W: rc.W, H: rc.H, R: 4, Fill: d.ClusterFill, Stroke: d.ClusterStroke, SW: 1})
		b.Add(&scene.Text{X: rc.X + 10, Y: rc.Y + 6, S: ns, Size: 13, Weight: 700, Color: d.ClusterText, Baseline: "top", MaxW: rc.W - 16})
	}
	// 注释与连到类的虚线
	for i := range m.notes {
		id := "\x00note" + strconv.Itoa(i)
		rc, ok := res.Nodes[id]
		if !ok {
			continue
		}
		if m.notes[i].for_ != "" {
			for k := nRel; k < len(g.Edges); k++ {
				if g.Edges[k].From != id {
					continue
				}
				rt := res.Edges[k]
				rb := res.Nodes[g.Edges[k].To]
				pts := clipRoute(rt.Points, &shape{kind: "rect", cx: rc.CX(), cy: rc.CY(), w: rc.W, h: rc.H}, &shape{kind: "rect", cx: rb.CX(), cy: rb.CY(), w: rb.W, h: rb.H})
				if len(pts) >= 2 {
					b.Add(&scene.Path{D: basis(pts), Stroke: d.Line, SW: 1, Dash: []float64{4, 3}})
				}
			}
		}
		b.Add(&scene.Path{D: notePath(rc.X, rc.Y, rc.W, rc.H), Fill: d.NoteFill, Stroke: d.NoteStroke, SW: 1})
		b.Add(text(rc.X+10, rc.Y+7, noteText[i], 13, d.NoteText, "start", "top", false))
	}
	type lbl struct {
		x, y float64
		s    string
	}
	var labels []lbl
	for i, r := range m.rels {
		rt := res.Edges[i]
		if len(rt.Points) < 2 {
			continue
		}
		pts := rt.Points
		if !rt.Loop {
			ra, rb := res.Nodes[r.a], res.Nodes[r.b]
			pts = clipRoute(pts, &shape{kind: "rect", cx: ra.CX(), cy: ra.CY(), w: ra.W, h: ra.H},
				&shape{kind: "rect", cx: rb.CX(), cy: rb.CY(), w: rb.W, h: rb.H})
		}
		if len(pts) < 2 {
			continue
		}
		n := len(pts)
		tipA, fromA := pts[0], pts[1]
		tipB, fromB := pts[n-1], pts[n-2]
		line := pts
		if r.headB != "" {
			line = shortenEnd(line, headInset(r.headB, 1.3))
		}
		if r.headA != "" {
			line = shortenStart(line, headInset(r.headA, 1.3))
		}
		var dash []float64
		if r.dashed {
			dash = []float64{5, 4}
		}
		pd := basis(line)
		b.Add(&scene.Path{D: pd, Stroke: d.Line, SW: 1.3, Dash: dash})
		if r.headA != "" {
			drawHead(b, r.headA, tipA, fromA, d.Line, th.Bg, 1.3)
		}
		if r.headB != "" {
			drawHead(b, r.headB, tipB, fromB, d.Line, th.Bg, 1.3)
		}
		// 两端的基数放在连线同一侧（沿 A → B 方向的左手边）
		card := func(s string, tip pt, dx, dy float64, atStart bool) {
			if s == "" {
				return
			}
			nx, ny := dy, -dx
			along := 22.0
			if !atStart {
				along = -22
			}
			p := pt{tip[0] + float64(dx*along) + float64(nx*12), tip[1] + float64(dy*along) + float64(ny*12)}
			b.Add(text(p[0], p[1], s, 12, d.EdgeText, "middle", "middle", false))
		}
		ax, ay := unit(tipA, fromA)
		bx2, by2 := unit(fromB, tipB)
		card(r.cardA, tipA, ax, ay, true)
		card(r.cardB, tipB, bx2, by2, false)
		if rt.HasLabel && r.label != "" {
			lp := nearestOnPath(pd, rt.Label)
			labels = append(labels, lbl{lp[0], lp[1], r.label})
		}
	}
	for _, l := range labels {
		c.labelBox(b, l.x, l.y, l.s, 12, d.EdgeText, d.EdgeLabelBg)
	}
	for _, id := range m.order {
		cl := m.classes[id]
		bx := boxes[id]
		rc, ok := res.Nodes[id]
		if !ok {
			continue
		}
		x0, y0 := rc.X, rc.Y
		st := style{fill: d.NodeFill, stroke: d.NodeStroke, color: d.NodeText, sw: 1.2}
		if def, ok := m.classDef["default"]; ok {
			st.apply(def)
		}
		for _, k := range cl.classes {
			if def, ok := m.classDef[k]; ok {
				st.apply(def)
			}
		}
		if cl.style != nil {
			st.apply(cl.style)
		}
		b.Add(&scene.Rect{X: x0, Y: y0, W: bx.w, H: bx.h, Fill: st.fill, Stroke: st.stroke, SW: math.Max(st.sw, 0.5), Dash: st.dash})
		yy := y0 + classPad
		for _, a := range cl.annots {
			b.Add(text(x0+bx.w/2, yy, "«"+a+"»", 12, d.Muted, "middle", "top", false))
			yy += mt.LineH(12)
		}
		b.Add(text(x0+bx.w/2, yy, cl.label, 14, st.color, "middle", "top", true))
		ys := y0 + bx.headH
		b.Add(&scene.Line{X1: x0, Y1: ys, X2: x0 + bx.w, Y2: ys, Stroke: st.stroke, SW: 1})
		for k, s := range cl.attrs {
			b.Add(text(x0+classPad, ys+6+float64(float64(k)*lh), s, classMemFS, st.color, "start", "top", false))
		}
		ys += bx.attrH
		b.Add(&scene.Line{X1: x0, Y1: ys, X2: x0 + bx.w, Y2: ys, Stroke: st.stroke, SW: 1})
		for k, s := range cl.methods {
			b.Add(text(x0+classPad, ys+6+float64(float64(k)*lh), s, classMemFS, st.color, "start", "top", false))
		}
	}
	return c.finish(b.Items, res.W, res.H, b.Tips)
}

// nsID namespace 在布局里的子图 ID（空 = 不在 namespace 里）。
func nsID(ns string) string {
	if ns == "" {
		return ""
	}
	return "\x00ns:" + ns
}
