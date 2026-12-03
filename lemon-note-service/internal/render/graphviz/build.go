package graphviz

import (
	"math"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// 单位：Graphviz 的 1 磅当 1 逻辑像素，1 英寸 = 72。
const inch = 72.0

// styleSet 是 style 属性拆开后的开关。
type styleSet struct {
	filled, rounded, dashed, dotted, bold, invis, diagonals, striped, wedged, radial, tapered bool
	penwidth                                                                                  float64 // setlinewidth(n)
}

func parseStyleAttr(v string) styleSet {
	var s styleSet
	v = plainValue(v)
	depth := 0
	start := 0
	add := func(part string) {
		part = strings.ToLower(strings.TrimSpace(part))
		switch {
		case part == "filled":
			s.filled = true
		case part == "rounded":
			s.rounded = true
		case part == "dashed":
			s.dashed = true
		case part == "dotted":
			s.dotted = true
		case part == "bold":
			s.bold = true
		case part == "invis" || part == "invisible":
			s.invis = true
		case part == "diagonals":
			s.diagonals = true
		case part == "striped":
			// 条纹 / 扇形填充简化为用颜色列表的第一个颜色填满
			s.striped, s.filled = true, true
		case part == "wedged":
			s.wedged, s.filled = true, true
		case part == "radial":
			s.radial, s.filled = true, true
		case part == "tapered":
			s.tapered = true
		case strings.HasPrefix(part, "setlinewidth(") && strings.HasSuffix(part, ")"):
			s.penwidth = num(part[13:len(part)-1], 0)
		}
	}
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				add(v[start:i])
				start = i + 1
			}
		}
	}
	add(v[start:])
	return s
}

// gnode 是排版用的节点。
type gnode struct {
	n          *node
	shape      string
	desc       shapeDesc
	st         styleSet
	g          geom
	w, h       float64
	text       *textBlock            // 普通文字标签
	textSpace  float64               // 文字可用的宽度（\l \r 对齐用）
	rec        *rfield               // record 标签
	html       *hlabel               // HTML 标签
	labelLoc   byte                  // 't' 'c' 'b'
	ports      map[string][4]float64 // 端口矩形（相对节点左上角）
	pen, fill  string
	fontColor  string
	fontSet    bool // 写了 fontcolor
	penW       float64
	xlabel     *textBlock
	tip        string
	cluster    *gcluster
	x, y       float64 // 中心
	pinned     bool
	pinX, pinY float64
	hasPos     bool
	idx        int
}

// gedge 是排版用的连线。
type gedge struct {
	e                   *edge
	t, h                *gnode
	label, xlabel       *textBlock
	headLabel, tailLab  *textBlock
	pen                 string
	fontColor           string
	portColor           string // headlabel / taillabel 的颜色（labelfontcolor）
	penW                float64
	st                  styleSet
	head, tail          []arrowPart // 箭头（已按 dir 决定画不画）
	arrowSize           float64
	minlen              int
	weight              float64
	constraint          bool
	length              float64 // neato/fdp 的理想长度（像素）
	pts                 []pt    // 排版给出的折线（端点在节点中心或端口处，按 tail → head 方向）
	curved              bool    // 把 pts 画成平滑曲线
	labelPos            pt
	hasLabelPos         bool
	tip                 string
	id                  string
	labelDist, labelAng float64
	loop                bool // 排版已给出自环路线
	ortho               bool
}

// gcluster 是子图框。
type gcluster struct {
	sg        *subgraph
	id        string
	parent    *gcluster
	depth     int
	label     *textBlock
	labelLoc  byte
	labelJust byte
	pen, fill string
	fontColor string
	penW      float64
	st        styleSet
	x, y      float64 // 左上角
	w, h      float64
	tip       string
}

// renderer 是一次渲染的上下文。
type renderer struct {
	th       *theme.Theme
	m        *scene.Metrics
	g        *graph
	maxW     float64
	engine   string
	rankdir  string
	ink      string // 默认线条与文字色（浅色主题黑色，深色主题正文色）
	defFill  string // style=filled 而没写颜色时的填充色
	nodes    []*gnode
	byName   map[string]*gnode
	edges    []*gedge
	clusters []*gcluster
	clOf     map[*subgraph]*gcluster
	splines  string
	root     attrs
	fastMode bool // dot 的大图走了 fastLayered
}

func newRenderer(g *graph, th *theme.Theme, engine string, maxW float64) *renderer {
	r := &renderer{th: th, m: th.M, g: g, maxW: maxW, engine: engine, root: g.root.attr,
		byName: map[string]*gnode{}, clOf: map[*subgraph]*gcluster{}}
	if th.Dark {
		r.ink = th.Text
		r.defFill = scene.Mix(th.Bg, th.Text, 0.2)
	} else {
		r.ink = "#000000"
		r.defFill = "#d3d3d3"
	}
	r.rankdir = strings.ToUpper(strings.TrimSpace(plainValue(r.root["rankdir"])))
	switch r.rankdir {
	case "LR", "RL", "BT":
	default:
		r.rankdir = "TB"
	}
	if isTrue(r.root["landscape"]) || strings.EqualFold(plainValue(r.root["orientation"]), "landscape") || num(r.root["rotate"], 0) == 90 {
		// 横向输出：简化为左右方向排版
		if r.rankdir == "TB" {
			r.rankdir = "LR"
		}
	}
	sp := strings.ToLower(strings.TrimSpace(plainValue(r.root["splines"])))
	switch sp {
	case "", "true", "spline", "yes":
		sp = "spline"
	case "false", "line", "no":
		sp = "line"
	case "none", "polyline", "ortho", "curved", "compound":
	default:
		if isTrue(sp) {
			sp = "spline"
		} else if isFalse(sp) {
			sp = "line"
		} else {
			sp = "spline"
		}
	}
	if _, set := r.root["splines"]; set && plainValue(r.root["splines"]) == "" {
		sp = "none"
	}
	r.splines = sp
	return r
}

// color 解析对象写的颜色；没写或认不出时返回 def。
func (r *renderer) color(v string, def string) string {
	if c, ok := parseColor(v); ok {
		if c == colorNone {
			return ""
		}
		return c
	}
	return def
}

func hasColor(a attrs, k string) bool {
	_, ok := parseColor(a[k])
	return ok
}

// font 读字号、字体与颜色（颜色没写时为空）。
func (r *renderer) font(a attrs, sizeKey, nameKey string, def fontSpec) fontSpec {
	f := def
	if f.size <= 0 {
		f.size = 14
	}
	if v, ok := a[sizeKey]; ok {
		if s := num(v, 0); s >= 1 && s <= 400 {
			f.size = s
		}
	}
	if v, ok := a[nameKey]; ok {
		f.mono, f.bold, f.italic = false, false, false
		applyFace(&f, plainValue(v))
	}
	return f
}

// parseMargin 读 margin（英寸，"x" 或 "x,y"），返回左右、上下各自的总留白。
func parseMargin(v string, defX, defY float64) (float64, float64) {
	v = strings.TrimSpace(plainValue(v))
	if v == "" {
		return defX, defY
	}
	parts := strings.Split(v, ",")
	x := num(parts[0], -1)
	if x < 0 {
		return defX, defY
	}
	y := x
	if len(parts) > 1 {
		if yy := num(parts[1], -1); yy >= 0 {
			y = yy
		}
	}
	return float64(float64(2*x) * inch), float64(float64(2*y) * inch)
}

func (r *renderer) htmlBuilder(f fontSpec) *htmlBuilder {
	return &htmlBuilder{m: r.m, base: f, colorFor: func(v string) string { return r.color(v, "") }}
}

// labelOf 把标签属性值变成文字块（HTML 标签另返回 hlabel）。
func (r *renderer) labelOf(v string, ctx escContext, f fontSpec) (*textBlock, *hlabel) {
	if strings.HasPrefix(v, htmlMark) {
		hl := r.htmlBuilder(f).build(parseHTML(strings.TrimPrefix(v, htmlMark)))
		return nil, hl
	}
	tb := escText(v, ctx, f)
	r.wrap(tb)
	tb.measure(r.m)
	return tb, nil
}

// wrap 给了 maxWidth 时把特别长的单段行按它的 45% 折行（与 Mermaid 的口径一致，至少 80）。
func (r *renderer) wrap(tb *textBlock) {
	if r.maxW <= 0 || tb == nil {
		return
	}
	limit := math.Max(80, float64(r.maxW*0.45))
	var out []tline
	for _, l := range tb.lines {
		if len(l.spans) != 1 {
			out = append(out, l)
			continue
		}
		sp := l.spans[0]
		f := scene.Font{Size: sp.f.size, Bold: sp.f.bold, Mono: sp.f.mono}
		if r.m.Width(sp.s, f) <= limit {
			out = append(out, l)
			continue
		}
		for _, s := range r.m.Wrap(sp.s, f, limit) {
			out = append(out, tline{spans: []span{{s: s, f: sp.f}}, just: l.just})
		}
	}
	tb.lines = out
}

func (r *renderer) build() {
	g := r.g
	base := r.ink
	// 深色主题下写了浅色 bgcolor 时，没写颜色的线与字按底色选深色
	if r.th.Dark && hasColor(r.root, "bgcolor") {
		if bg := r.color(r.root["bgcolor"], ""); bg != "" {
			base = scene.Contrast(bg, "#000000", r.ink)
		}
	}
	r.ink = base
	// 子图框
	var walk func(s *subgraph, parent *gcluster, depth int)
	walk = func(s *subgraph, parent *gcluster, depth int) {
		for _, c := range s.children {
			p, d := parent, depth
			if c.isCluster() {
				r.ink = r.inkIn(parent, base)
				gc := r.buildCluster(c, parent, depth)
				r.clusters = append(r.clusters, gc)
				r.clOf[c] = gc
				p, d = gc, depth+1
			}
			walk(c, p, d)
		}
	}
	walk(g.root, nil, 0)
	for _, n := range g.nodes {
		var cl *gcluster
		if n.cluster != nil {
			cl = r.clOf[n.cluster]
		}
		r.ink = r.inkIn(cl, base)
		gn := r.buildNode(n)
		gn.idx = len(r.nodes)
		r.nodes = append(r.nodes, gn)
		r.byName[n.name] = gn
	}
	for _, e := range g.edges {
		t, h := r.byName[e.tail.name], r.byName[e.head.name]
		r.ink = r.inkIn(commonCluster(t.cluster, h.cluster), base)
		r.edges = append(r.edges, r.buildEdge(e))
	}
	r.ink = base
}

// inkIn 是子图 c 里没写颜色的线与字的颜色：深色主题下，所在（或外层）子图写了填充色时按填充色的明暗选黑色或正文色。
func (r *renderer) inkIn(c *gcluster, base string) string {
	if !r.th.Dark {
		return base
	}
	for ; c != nil; c = c.parent {
		if c.fill != "" {
			return scene.Contrast(c.fill, "#000000", base)
		}
	}
	return base
}

// commonCluster 两个子图最近的共同祖先（含自身），没有返回 nil。
func commonCluster(a, b *gcluster) *gcluster {
	for x := a; x != nil; x = x.parent {
		for y := b; y != nil; y = y.parent {
			if x == y {
				return x
			}
		}
	}
	return nil
}

func (r *renderer) buildCluster(s *subgraph, parent *gcluster, depth int) *gcluster {
	a := s.attr
	gc := &gcluster{sg: s, id: s.name, parent: parent, depth: depth}
	gc.st = parseStyleAttr(a["style"])
	f := r.font(a, "fontsize", "fontname", fontSpec{size: 14})
	if v, ok := a["label"]; ok && plainValue(v) != "" {
		tb, hl := r.labelOf(v, escContext{graph: s.name}, f)
		if hl != nil {
			tb = hl.flatText(r.m)
		}
		gc.label = tb
	}
	gc.labelLoc = 't'
	if strings.HasPrefix(strings.ToLower(plainValue(a["labelloc"])), "b") {
		gc.labelLoc = 'b'
	}
	gc.labelJust = 'c'
	switch strings.ToLower(plainValue(a["labeljust"])) {
	case "l":
		gc.labelJust = 'l'
	case "r":
		gc.labelJust = 'r'
	}
	gc.pen = r.ink
	if hasColor(a, "pencolor") {
		gc.pen = r.color(a["pencolor"], r.ink)
	} else if hasColor(a, "color") {
		gc.pen = r.color(a["color"], r.ink)
	}
	// 填充：filled 时依次取 fillcolor、color、默认浅灰；没有 filled 时取 bgcolor
	switch {
	case gc.st.filled && hasColor(a, "fillcolor"):
		gc.fill = r.color(a["fillcolor"], "")
	case gc.st.filled && hasColor(a, "color"):
		gc.fill = r.color(a["color"], "")
	case gc.st.filled:
		gc.fill = r.defFill
	case hasColor(a, "bgcolor"):
		gc.fill = r.color(a["bgcolor"], "")
	}
	gc.fontColor = r.textColor(a, gc.fill)
	gc.penW = r.penWidth(a, gc.st)
	if v, ok := a["tooltip"]; ok {
		gc.tip = plainValue(v)
	} else if gc.label != nil {
		gc.tip = gc.label.plain()
	}
	return gc
}

// textColor 文字色：写了 fontcolor 用它；没写时浅色主题为黑色，深色主题在写了颜色的填充上按对比度选黑或正文色。
func (r *renderer) textColor(a attrs, fill string) string {
	if hasColor(a, "fontcolor") {
		return r.color(a["fontcolor"], r.ink)
	}
	if r.th.Dark && fill != "" && fill != r.defFill {
		return scene.Contrast(fill, "#000000", r.ink)
	}
	return r.ink
}

func (r *renderer) penWidth(a attrs, st styleSet) float64 {
	w := 1.0
	if st.penwidth > 0 {
		w = st.penwidth
	}
	if v, ok := a["penwidth"]; ok {
		if p := num(v, -1); p >= 0 && p <= 50 {
			w = p
		}
	}
	if st.bold && w < 2 {
		w = 2
	}
	return w
}

func (r *renderer) buildNode(n *node) *gnode {
	a := n.attr
	gn := &gnode{n: n}
	if n.cluster != nil {
		gn.cluster = r.clOf[n.cluster]
	}
	gn.shape, gn.desc = lookupShape(a["shape"])
	d := gn.desc
	gn.st = parseStyleAttr(a["style"])
	if gn.st.diagonals {
		d.special = "diagonals"
	}
	if gn.shape == "polygon" {
		if s := int(num(a["sides"], 4)); s >= 3 && s <= 100 {
			d.sides = s
		}
		d.skew = math.Max(-100, math.Min(100, num(a["skew"], 0)))
		d.distortion = math.Max(-100, math.Min(100, num(a["distortion"], 0)))
		d.regular = isTrue(a["regular"])
		d.box = d.sides == 4 && d.skew == 0 && d.distortion == 0
	}
	if v, ok := a["orientation"]; ok && d.sides >= 3 {
		d.orient += num(v, 0)
		if math.Mod(d.orient, 90) != 0 {
			d.box = false
		}
	}
	if isTrue(a["regular"]) {
		d.regular = true
	}
	gn.desc = d
	f := r.font(a, "fontsize", "fontname", fontSpec{size: 14})
	ctx := escContext{node: n.name, graph: r.g.name}
	lab, ok := a["label"]
	if !ok {
		lab = `\N`
	}
	padX, padY := 16.0, 8.0
	if d.special == "plain" {
		padX, padY = 0, 0
	}
	padX, padY = parseMargin(a["margin"], padX, padY)
	minW := float64(num(a["width"], 0.75) * inch)
	minH := float64(num(a["height"], 0.5) * inch)
	if _, ok := a["width"]; !ok && d.special == "plain" {
		minW = 0
	}
	if _, ok := a["height"]; !ok && d.special == "plain" {
		minH = 0
	}
	if minW < 0.01*inch {
		minW = 0.01 * inch
	}
	if minH < 0.02*inch {
		minH = 0.02 * inch
	}
	fixedV := strings.ToLower(plainValue(a["fixedsize"]))
	fixed := isTrue(fixedV) || fixedV == "shape"
	periph := d.peripheries
	if v, ok := a["peripheries"]; ok {
		periph = int(math.Max(0, math.Min(10, num(v, float64(periph)))))
	}
	// 颜色
	gn.pen = r.ink
	if hasColor(a, "color") {
		gn.pen = r.color(a["color"], r.ink)
	}
	if gn.st.filled || d.special == "point" {
		switch {
		case hasColor(a, "fillcolor"):
			gn.fill = r.color(a["fillcolor"], "")
		case hasColor(a, "color"):
			gn.fill = r.color(a["color"], "")
		case d.special == "point":
			gn.fill = r.ink
		default:
			gn.fill = r.defFill
		}
	}
	gn.fontColor = r.textColor(a, gn.fill)
	gn.fontSet = hasColor(a, "fontcolor")
	gn.penW = r.penWidth(a, gn.st)
	gn.labelLoc = 'c'
	switch strings.ToLower(plainValue(a["labelloc"])) {
	case "t":
		gn.labelLoc = 't'
	case "b":
		gn.labelLoc = 'b'
	}
	// 标签
	var lw, lh float64
	switch {
	case d.special == "point":
		w := float64(num(a["width"], 0.05) * inch)
		if v, ok := a["height"]; ok {
			w = math.Max(w, float64(num(v, 0)*inch))
		}
		if w <= 0 {
			w = 0.05 * inch
		}
		w = math.Max(w, 2)
		gn.g = geom{w: w, h: w, ellipse: true, radii: [][2]float64{{w / 2, w / 2}}, inner: [2]float64{w, w}}
		for i := 1; i < max(1, periph); i++ {
			rr := w/2 + float64(float64(i)*gvGap)
			gn.g.radii = append(gn.g.radii, [2]float64{rr, rr})
			gn.g.w, gn.g.h = float64(2*rr), float64(2*rr)
		}
		gn.w, gn.h = gn.g.w, gn.g.h
		gn.tip = n.name
		r.finishNode(gn, a, ctx, f)
		return gn
	case d.special == "record" && !strings.HasPrefix(lab, htmlMark):
		horiz := r.rankdir == "TB" || r.rankdir == "BT"
		if rec := parseRecord(lab, horiz, ctx, f); rec != nil {
			gn.rec = rec
			sizeRecord(rec, r.m)
			w := math.Max(rec.w, minW)
			h := math.Max(rec.h, minH)
			if fixed {
				w, h = minW, minH
			}
			placeRecord(rec, 0, 0, w, h)
			gn.ports = map[string][4]float64{}
			recordPorts(rec, gn.ports)
			gn.g = geom{w: w, h: h, rings: [][]pt{{{-w / 2, -h / 2}, {w / 2, -h / 2}, {w / 2, h / 2}, {-w / 2, h / 2}}}, inner: [2]float64{w, h}}
			gn.w, gn.h = w, h
			gn.tip = strings.Join(recordText(rec), " | ")
			r.finishNode(gn, a, ctx, f)
			return gn
		}
		gn.shape, gn.desc = "box", shapeTable["box"]
		d = gn.desc
	}
	tb, hl := r.labelOf(lab, ctx, f)
	if hl != nil {
		gn.html = hl
		lw, lh = hl.w, hl.h
		gn.tip = htmlPlain(hl)
	} else {
		gn.text = tb
		lw, lh = tb.w, tb.h
		gn.tip = tb.plain()
	}
	if d.special == "record" {
		d = shapeTable["box"]
		d.special = "record"
	}
	gn.g = polyGeom(d, d.sides, [2]float64{lw + padX, lh + padY}, minW, minH, fixed, periph)
	gn.w, gn.h = gn.g.w, gn.g.h
	gn.textSpace = lw
	if d.box {
		gn.textSpace = math.Max(lw, gn.g.inner[0]-padX)
	}
	if hl != nil {
		gn.ports = map[string][4]float64{}
		htmlPorts(hl, (gn.w-hl.w)/2, (gn.h-hl.h)/2, gn.ports)
	}
	r.finishNode(gn, a, ctx, f)
	return gn
}

func (r *renderer) finishNode(gn *gnode, a attrs, ctx escContext, f fontSpec) {
	if v, ok := a["xlabel"]; ok && plainValue(v) != "" {
		tb, hl := r.labelOf(v, ctx, f)
		if hl != nil {
			tb = hl.flatText(r.m)
		}
		gn.xlabel = tb
	}
	if v, ok := a["tooltip"]; ok && plainValue(v) != "" {
		gn.tip = plainValue(escText(plainValue(v), ctx, f).plain())
	}
	if strings.TrimSpace(gn.tip) == "" {
		gn.tip = gn.n.name
	}
	if v, ok := a["pos"]; ok {
		s := strings.TrimSpace(plainValue(v))
		pin := strings.HasSuffix(s, "!")
		s = strings.TrimSuffix(s, "!")
		parts := strings.Split(s, ",")
		if len(parts) >= 2 {
			x, y := num(parts[0], math.NaN()), num(parts[1], math.NaN())
			if !math.IsNaN(x) && !math.IsNaN(y) && math.Abs(x) < 1e6 && math.Abs(y) < 1e6 {
				// pos 的单位是磅（y 向上）
				gn.hasPos, gn.pinX, gn.pinY = true, x, -y
				gn.pinned = pin || isTrue(a["pin"])
			}
		}
	}
}

// flatText 把 HTML 标签压成一段文字（子图标题、xlabel 等只画文字的地方用）。
func (l *hlabel) flatText(m *scene.Metrics) *textBlock {
	if l.text != nil {
		return l.text
	}
	tb := &textBlock{}
	for _, s := range strings.Split(htmlPlain(l), "\n") {
		tb.lines = append(tb.lines, tline{spans: []span{{s: s, f: fontSpec{size: 14}}}, just: 'n'})
	}
	tb.measure(m)
	return tb
}

func (r *renderer) buildEdge(e *edge) *gedge {
	a := e.attr
	ge := &gedge{e: e, t: r.byName[e.tail.name], h: r.byName[e.head.name]}
	ge.st = parseStyleAttr(a["style"])
	op := "--"
	if r.g.directed {
		op = "->"
	}
	ctx := escContext{node: "", graph: r.g.name, tail: e.tail.name, head: e.head.name, edge: e.tail.name + op + e.head.name}
	f := r.font(a, "fontsize", "fontname", fontSpec{size: 14})
	if v, ok := a["label"]; ok && plainValue(v) != "" {
		tb, hl := r.labelOf(v, ctx, f)
		if hl != nil {
			tb = hl.flatText(r.m)
		}
		ge.label = tb
	}
	if v, ok := a["xlabel"]; ok && plainValue(v) != "" {
		tb, hl := r.labelOf(v, ctx, f)
		if hl != nil {
			tb = hl.flatText(r.m)
		}
		ge.xlabel = tb
	}
	lf := r.font(a, "labelfontsize", "labelfontname", f)
	if v, ok := a["headlabel"]; ok && plainValue(v) != "" {
		tb, hl := r.labelOf(v, ctx, lf)
		if hl != nil {
			tb = hl.flatText(r.m)
		}
		ge.headLabel = tb
	}
	if v, ok := a["taillabel"]; ok && plainValue(v) != "" {
		tb, hl := r.labelOf(v, ctx, lf)
		if hl != nil {
			tb = hl.flatText(r.m)
		}
		ge.tailLab = tb
	}
	ge.pen = r.ink
	if hasColor(a, "color") {
		ge.pen = r.color(a["color"], r.ink)
	}
	ge.fontColor = r.textColor(a, "")
	ge.portColor = ge.fontColor
	if hasColor(a, "labelfontcolor") {
		ge.portColor = r.color(a["labelfontcolor"], ge.fontColor)
	}
	ge.penW = r.penWidth(a, ge.st)
	ge.arrowSize = math.Max(0, math.Min(10, num(a["arrowsize"], 1)))
	dir := strings.ToLower(plainValue(a["dir"]))
	if dir == "" {
		if r.g.directed {
			dir = "forward"
		} else {
			dir = "none"
		}
	}
	headName, tailName := "normal", "normal"
	if v, ok := a["arrowhead"]; ok {
		headName = plainValue(v)
	}
	if v, ok := a["arrowtail"]; ok {
		tailName = plainValue(v)
	}
	if dir == "forward" || dir == "both" {
		ge.head = parseArrow(headName)
	}
	if dir == "back" || dir == "both" {
		ge.tail = parseArrow(tailName)
	}
	ge.minlen = int(math.Max(0, math.Min(100, num(a["minlen"], 1))))
	ge.weight = math.Max(0, math.Min(1000, num(a["weight"], 1)))
	ge.constraint = !isFalse(a["constraint"])
	ge.labelDist = math.Max(0, num(a["labeldistance"], 1))
	ge.labelAng = num(a["labelangle"], -25)
	defLen := 1.0
	if r.engine == "fdp" {
		defLen = 0.3
	}
	ge.length = float64(math.Max(0.01, num(a["len"], defLen)) * inch)
	if v, ok := a["tooltip"]; ok && plainValue(v) != "" {
		ge.tip = plainValue(v)
	} else if ge.label != nil {
		ge.tip = ge.label.plain()
	} else {
		ge.tip = e.tail.name + " " + op + " " + e.head.name
	}
	if v, ok := a["id"]; ok && plainValue(v) != "" {
		ge.id = plainValue(v)
	} else {
		ge.id = e.tail.name + op + e.head.name
	}
	return ge
}
