package tex

import (
	"math"
	"strings"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 本文件移植自 KaTeX 的 buildHTML.ts 与各 functions/*.ts 的 htmlBuilder：语法树 → 排版树。

var atomTypes = map[string]bool{"mord": true, "mop": true, "mbin": true, "mrel": true, "mopen": true, "mclose": true, "mpunct": true, "minner": true}

const (
	thin   = 3.0
	medium = 4.0
	thick  = 5.0
)

var spacings = map[string]map[string]float64{
	"mord":   {"mop": thin, "mbin": medium, "mrel": thick, "minner": thin},
	"mop":    {"mord": thin, "mop": thin, "mrel": thick, "minner": thin},
	"mbin":   {"mord": medium, "mop": medium, "mopen": medium, "minner": medium},
	"mrel":   {"mord": thick, "mop": thick, "mopen": thick, "minner": thick},
	"mopen":  {},
	"mclose": {"mop": thin, "mbin": medium, "mrel": thick, "minner": thin},
	"mpunct": {"mord": thin, "mop": thin, "mrel": thick, "mopen": thin, "mclose": thin, "mpunct": thin, "minner": thin},
	"minner": {"mord": thin, "mop": thin, "mbin": medium, "mrel": thick, "mopen": thin, "mpunct": thin, "minner": thin},
}

var tightSpacings = map[string]map[string]float64{
	"mord": {"mop": thin}, "mop": {"mord": thin, "mop": thin}, "mclose": {"mop": thin}, "minner": {"mop": thin},
}

const (
	groupFalse = 0
	groupTrue  = 1
	groupRoot  = 2
)

func isPartialGroup(n *dnode) bool {
	return n.kind == kFragment || (n.kind == kSpan && n.hasClass("enclosing"))
}

func getOutermostNode(n *dnode, right bool) *dnode {
	if isPartialGroup(n) && len(n.children) > 0 {
		if right {
			return getOutermostNode(n.children[len(n.children)-1], true)
		}
		return getOutermostNode(n.children[0], false)
	}
	return n
}

// getTypeOfDomTree 返回节点的原子类别（mord 等），side 为 "left" / "right" 时看最外侧的子节点。
func getTypeOfDomTree(n *dnode, side string) string {
	if n == nil {
		return ""
	}
	if side != "" {
		n = getOutermostNode(n, side == "right")
	}
	c := n.firstClass()
	if atomTypes[c] {
		return c
	}
	return ""
}

type prevRef struct {
	node        *dnode
	insertAfter func(*dnode)
}

func insertAt(s []*dnode, i int, n *dnode) []*dnode {
	s = append(s, nil)
	copy(s[i+1:], s[i:])
	s[i] = n
	return s
}

func traverseNonSpaceNodes(nodes *[]*dnode, cb func(node, prev *dnode) *dnode, prev *prevRef, next *dnode, isRoot bool) {
	if next != nil {
		*nodes = append(*nodes, next)
	}
	i := 0
	for ; i < len(*nodes); i++ {
		node := (*nodes)[i]
		if isPartialGroup(node) {
			traverseNonSpaceNodes(&node.children, cb, prev, nil, isRoot)
			continue
		}
		nonspace := !node.hasClass("mspace")
		if nonspace {
			if r := cb(node, prev.node); r != nil {
				if prev.insertAfter != nil {
					prev.insertAfter(r)
				} else {
					*nodes = insertAt(*nodes, 0, r)
					i++
				}
			}
		}
		if nonspace {
			prev.node = node
		} else if isRoot && node.hasClass("newline") {
			prev.node = makeSpan([]string{"leftmost"}, nil, nil)
		}
		idx := i
		arr := nodes
		ip := &i
		prev.insertAfter = func(n *dnode) {
			*arr = insertAt(*arr, idx+1, n)
			*ip++
		}
	}
	if next != nil {
		*nodes = (*nodes)[:len(*nodes)-1]
	}
}

// builder 带着递归深度计数，防止病态输入把栈压爆。
type builder struct {
	depth    int
	deadline time.Time // 超时保护（零值表示不限）
	ticks    int
}

func (b *builder) buildExpression(expr []*pnode, o *options, realGroup int, surround [2]string) []*dnode {
	var groups []*dnode
	for _, e := range expr {
		out := b.buildGroup(e, o, nil)
		if out.kind == kFragment {
			groups = append(groups, out.children...)
		} else {
			groups = append(groups, out)
		}
	}
	groups = tryCombineChars(groups)
	if realGroup == groupFalse {
		return groups
	}
	glue := o
	if len(expr) == 1 {
		switch expr[0].typ {
		case "sizing":
			glue = o.havingSize(expr[0].size)
		case "styling":
			if s := styleByName[expr[0].style]; s != nil {
				glue = o.havingStyle(s)
			}
		}
	}
	p0, p1 := surround[0], surround[1]
	if p0 == "" {
		p0 = "leftmost"
	}
	if p1 == "" {
		p1 = "rightmost"
	}
	dummyPrev := makeSpan([]string{p0}, nil, o)
	dummyNext := makeSpan([]string{p1}, nil, o)
	isRoot := realGroup == groupRoot
	traverseNonSpaceNodes(&groups, func(node, prev *dnode) *dnode {
		pt := prev.firstClass()
		t := node.firstClass()
		if pt == "mbin" && (t == "rightmost" || t == "mrel" || t == "mclose" || t == "mpunct") {
			prev.classes[0] = "mord"
		} else if t == "mbin" && (pt == "leftmost" || pt == "mbin" || pt == "mopen" || pt == "mrel" || pt == "mop" || pt == "mpunct") {
			node.classes[0] = "mord"
		}
		return nil
	}, &prevRef{node: dummyPrev}, dummyNext, isRoot)
	traverseNonSpaceNodes(&groups, func(node, prev *dnode) *dnode {
		pt := getTypeOfDomTree(prev, "")
		t := getTypeOfDomTree(node, "")
		if pt == "" || t == "" {
			return nil
		}
		table := spacings
		if node.hasClass("mtight") {
			table = tightSpacings
		}
		if mu, ok := table[pt][t]; ok {
			return makeGlue(measurement{mu, "mu"}, glue)
		}
		return nil
	}, &prevRef{node: dummyPrev}, dummyNext, isRoot)
	return groups
}

func makeNullDelimiter(o *options, classes []string) *dnode {
	return makeSpan(append(append([]string{}, classes...), append([]string{"nulldelimiter"}, o.baseSizingClasses()...)...), nil, nil)
}

func (b *builder) buildGroup(g *pnode, o, base *options) *dnode {
	if g == nil {
		return makeSpan(nil, nil, nil)
	}
	b.depth++
	if b.depth > 4*maxDepth {
		fail(g.pos, "公式嵌套太深")
	}
	b.ticks++
	if b.ticks&255 == 0 && !b.deadline.IsZero() && time.Now().After(b.deadline) {
		fail(g.pos, "公式太复杂，排版超时")
	}
	defer func() { b.depth-- }()
	n := b.build(g, o)
	if base != nil && o.size != base.size {
		n = makeSpan(o.sizingClasses(base), []*dnode{n}, o)
		k := o.sizeMultiplier / base.sizeMultiplier
		n.height *= k
		n.depth *= k
	}
	return n
}

// buildHTML 排版整条公式，返回 katex-html 节点。
func (b *builder) buildHTML(tree []*pnode, o *options) *dnode {
	expr := b.buildExpression(tree, o, groupRoot, [2]string{})
	var children, parts []*dnode
	unbreakable := func(parts []*dnode) *dnode {
		body := makeSpan([]string{"base"}, parts, o)
		strut := makeSpan([]string{"strut"}, nil, nil)
		strut.st.height = makeEm(body.height + body.depth)
		if body.depth != 0 {
			strut.st.verticalAlign = makeEm(-body.depth)
		}
		body.children = append([]*dnode{strut}, body.children...)
		return body
	}
	for i := 0; i < len(expr); i++ {
		parts = append(parts, expr[i])
		if expr[i].hasClass("mbin") || expr[i].hasClass("mrel") || expr[i].hasClass("allowbreak") {
			nobreak := false
			for i < len(expr)-1 && expr[i+1].hasClass("mspace") && !expr[i+1].hasClass("newline") {
				i++
				parts = append(parts, expr[i])
				if expr[i].hasClass("nobreak") {
					nobreak = true
				}
			}
			if !nobreak {
				children = append(children, unbreakable(parts))
				parts = nil
			}
		} else if expr[i].hasClass("newline") {
			parts = parts[:len(parts)-1]
			if len(parts) > 0 {
				children = append(children, unbreakable(parts))
				parts = nil
			}
			children = append(children, expr[i])
		}
	}
	if len(parts) > 0 {
		children = append(children, unbreakable(parts))
	}
	return makeSpan([]string{"katex-html"}, children, nil)
}

func (b *builder) build(g *pnode, o *options) *dnode {
	switch g.typ {
	case "mathord":
		return makeOrd(g.text, g.mode, o, "mathord")
	case "textord", "op-token", "accent-token":
		return makeOrd(g.text, g.mode, o, "textord")
	case "atom":
		return mathsym(g.text, g.mode, o, []string{"m" + g.family})
	case "spacing":
		return b.buildSpacing(g, o)
	case "ordgroup":
		if g.semisimple {
			return makeFragment(b.buildExpression(g.body, o, groupFalse, [2]string{}))
		}
		return makeSpan([]string{"mord"}, b.buildExpression(g.body, o, groupTrue, [2]string{}), o)
	case "supsub":
		return b.buildSupSub(g, o)
	case "genfrac":
		return b.buildGenfrac(g, o)
	case "sqrt":
		return b.buildSqrt(g, o)
	case "op":
		return b.buildOp(g, o)
	case "operatorname":
		return b.buildOperatorname(g, o)
	case "accent":
		return b.buildAccent(g, o)
	case "accentUnder":
		inner := b.buildGroup(g.base, o, nil)
		body := stretchySvg(g.label, g.base, o)
		kern := 0.0
		if g.label == "\\utilde" {
			kern = 0.12
		}
		vl := makeVList(posTop, inner.height, []vlistChild{
			{elem: body, wrapClasses: []string{"svg-align"}, marginLeft: unset, marginRight: unset}, vKern(kern), vElem(inner)}, o)
		return makeSpan([]string{"mord", "accentunder"}, []*dnode{vl}, o)
	case "horizBrace":
		return b.buildHorizBrace(g, o)
	case "xArrow":
		return b.buildXArrow(g, o)
	case "delimsizing":
		if g.delim == "." {
			return makeSpan([]string{g.mclass}, nil, nil)
		}
		return makeSizedDelim(g.delim, g.size, o, g.mode, []string{g.mclass})
	case "leftright":
		return b.buildLeftRight(g, o)
	case "middle":
		if g.delim == "." {
			return makeNullDelimiter(o, nil)
		}
		d := makeSizedDelim(g.delim, 1, o, g.mode, nil)
		d.middle = &middleInfo{delim: g.delim, opts: o}
		return d
	case "color":
		return makeFragment(b.buildExpression(g.body, o.withColor(g.color), groupFalse, [2]string{}))
	case "styling":
		s := styleByName[g.style]
		if s == nil {
			s = o.style
		}
		n := o.havingStyle(s)
		if g.resetFont {
			n = n.withFont("")
		}
		return b.sizingGroup(g.body, n, o)
	case "sizing":
		return b.sizingGroup(g.body, o.havingSize(g.size), o)
	case "font":
		return b.buildGroup(g.base, o.withFont(g.font), nil)
	case "text":
		n := optionsWithFont(g.font, o)
		return makeSpan([]string{"mord", "text"}, b.buildExpression(g.body, n, groupTrue, [2]string{}), n)
	case "mclass":
		return makeSpan([]string{g.mclass}, b.buildExpression(g.body, o, groupTrue, [2]string{}), o)
	case "pmb":
		return makeSpan([]string{g.mclass}, b.buildExpression(g.body, o, groupTrue, [2]string{}), o)
	case "enclose":
		return b.buildEnclose(g, o)
	case "phantom":
		return makeFragment(b.buildExpression(g.body, o.withPhantom(), groupFalse, [2]string{}))
	case "vphantom":
		inner := makeSpan([]string{"inner"}, []*dnode{b.buildGroup(g.base, o.withPhantom(), nil)}, nil)
		fix := makeSpan([]string{"fix"}, nil, nil)
		return makeSpan([]string{"mord", "rlap"}, []*dnode{inner, fix}, o)
	case "smash":
		return b.buildSmash(g, o)
	case "lap":
		return b.buildLap(g, o)
	case "raisebox":
		body := b.buildGroup(g.base, o, nil)
		dy := calculateSize(g.dim, o)
		return makeVList(posShift, -dy, []vlistChild{vElem(body)}, o)
	case "vcenter":
		body := b.buildGroup(g.base, o, nil)
		axis := o.fontMetrics().axisHeight
		dy := float64(0.5 * ((body.height - axis) - (body.depth + axis)))
		return makeVList(posShift, dy, []vlistChild{vElem(body)}, o)
	case "overline":
		inner := b.buildGroup(g.base, o.havingCrampedStyle(), nil)
		line := makeLineSpan("overline-line", o, 0)
		t := o.fontMetrics().defaultRuleThickness
		vl := makeVList(posFirstBaseline, 0, []vlistChild{vElem(inner), vKern(float64(3 * t)), vElem(line), vKern(t)}, o)
		return makeSpan([]string{"mord", "overline"}, []*dnode{vl}, o)
	case "underline":
		inner := b.buildGroup(g.base, o, nil)
		line := makeLineSpan("underline-line", o, 0)
		t := o.fontMetrics().defaultRuleThickness
		vl := makeVList(posTop, inner.height, []vlistChild{vKern(t), vElem(line), vKern(float64(3 * t)), vElem(inner)}, o)
		return makeSpan([]string{"mord", "underline"}, []*dnode{vl}, o)
	case "rule":
		r := makeSpan([]string{"mord", "rule"}, nil, o)
		w := calculateSize(g.ruleW, o)
		h := calculateSize(g.ruleH, o)
		shift := 0.0
		if g.shift != nil {
			shift = calculateSize(*g.shift, o)
		}
		r.st.borderRightWidth = makeEm(w)
		r.st.borderTopWidth = makeEm(h)
		r.st.bottom = makeEm(shift)
		r.width = w
		r.height = h + shift
		r.depth = -shift
		r.maxFontSize = float64(float64(h*1.125) * o.sizeMultiplier)
		return r
	case "kern":
		return makeGlue(g.dim, o)
	case "htmlmathml":
		return makeFragment(b.buildExpression(g.body, o, groupFalse, [2]string{}))
	case "hbox":
		return makeFragment(b.buildExpression(g.body, o.withFont(""), groupFalse, [2]string{}))
	case "href":
		return makeFragment(b.buildExpression(g.body, o, groupFalse, [2]string{}))
	case "mathchoice":
		body := g.choices[1]
		switch o.style.size {
		case 0:
			body = g.choices[0]
		case 2:
			body = g.choices[2]
		case 3:
			body = g.choices[3]
		}
		return makeFragment(b.buildExpression(body, o, groupFalse, [2]string{}))
	case "cr":
		s := makeSpan([]string{"mspace"}, nil, o)
		if g.newLine {
			s.classes = append(s.classes, "newline")
			if g.crSize != nil {
				s.st.marginTop = makeEm(calculateSize(*g.crSize, o))
			}
		}
		return s
	case "array":
		return b.buildArray(g, o)
	case "verb":
		return b.buildVerb(g, o)
	case "internal":
		return makeSpan(nil, nil, nil)
	}
	fail(g.pos, "无法排版的节点："+g.typ)
	return nil
}

var regularSpace = map[string]string{" ": "", "\\ ": "", "~": "nobreak", "\\space": "", "\\nobreakspace": "nobreak"}

func (b *builder) buildSpacing(g *pnode, o *options) *dnode {
	if cls, ok := regularSpace[g.text]; ok {
		if g.mode == modeText {
			ord := makeOrd(g.text, g.mode, o, "textord")
			if cls != "" {
				ord.classes = append(ord.classes, cls)
			}
			return ord
		}
		return makeSpan([]string{"mspace", cls}, []*dnode{mathsym(g.text, g.mode, o, nil)}, o)
	}
	if g.text == "\\nobreak" || g.text == "\\allowbreak" {
		return makeSpan([]string{"mspace", g.text[1:]}, nil, o)
	}
	fail(g.pos, "不认识的空白："+g.text)
	return nil
}

func (b *builder) sizingGroup(body []*pnode, o, base *options) *dnode {
	inner := b.buildExpression(body, o, groupFalse, [2]string{})
	k := o.sizeMultiplier / base.sizeMultiplier
	for _, n := range inner {
		pos := -1
		for i, c := range n.classes {
			if c == "sizing" {
				pos = i
				break
			}
		}
		if pos < 0 {
			n.classes = append(n.classes, o.sizingClasses(base)...)
		} else if pos+1 < len(n.classes) && n.classes[pos+1] == "reset-size"+itoa(o.size) {
			n.classes[pos+1] = "reset-size" + itoa(base.size)
		}
		n.height *= k
		n.depth *= k
	}
	return makeFragment(inner)
}

func optionsWithFont(font string, o *options) *options {
	switch font {
	case "", "\\text":
		return o
	case "\\textrm", "\\textnormal":
		return o.withTextFontFamily("textrm")
	case "\\textsf":
		return o.withTextFontFamily("textsf")
	case "\\texttt":
		return o.withTextFontFamily("texttt")
	case "\\textbf":
		return o.withTextFontWeight("textbf")
	case "\\textmd":
		return o.withTextFontWeight("textmd")
	case "\\emph":
		if o.fontShape == "textit" {
			return o.withTextFontShape("textup")
		}
		return o.withTextFontShape("textit")
	case "\\textit":
		return o.withTextFontShape("textit")
	case "\\textup":
		return o.withTextFontShape("textup")
	}
	return o
}

func (b *builder) buildSupSub(g *pnode, o *options) *dnode {
	base := g.base
	if base != nil {
		switch base.typ {
		case "op":
			if base.limits && (o.style.size == styleDisplay.size || base.alwaysHandle) {
				return b.buildOp(g, o)
			}
		case "operatorname":
			if base.alwaysHandle && (o.style.size == styleDisplay.size || base.limits) {
				return b.buildOperatorname(g, o)
			}
		case "accent":
			if isCharacterBox(base.base) {
				return b.buildAccent(g, o)
			}
		case "horizBrace":
			if (g.sub == nil) == base.isOver {
				return b.buildHorizBrace(g, o)
			}
		}
	}
	bm := b.buildGroup(base, o, nil)
	var supm, subm *dnode
	m := o.fontMetrics()
	supShift, subShift := 0.0, 0.0
	isCharBox := base != nil && isCharacterBox(base)
	if g.sup != nil {
		n := o.havingStyle(o.style.sup())
		supm = b.buildGroup(g.sup, n, o)
		if !isCharBox {
			supShift = bm.height - float64(n.fontMetrics().supDrop*n.sizeMultiplier)/o.sizeMultiplier
		}
	}
	if g.sub != nil {
		n := o.havingStyle(o.style.sub())
		subm = b.buildGroup(g.sub, n, o)
		if !isCharBox {
			subShift = bm.depth + float64(n.fontMetrics().subDrop*n.sizeMultiplier)/o.sizeMultiplier
		}
	}
	var minSupShift float64
	switch {
	case o.style == styleDisplay:
		minSupShift = m.sup1
	case o.style.cramped:
		minSupShift = m.sup3
	default:
		minSupShift = m.sup2
	}
	marginRight := makeEm((0.5 / m.ptPerEm) / o.sizeMultiplier)
	marginLeft := unset
	if subm != nil {
		isOiint := base != nil && base.typ == "op" && (base.name == "\\oiint" || base.name == "\\oiiint")
		if bm.kind == kSymbol || isOiint {
			marginLeft = makeEm(-bm.italic)
		}
	}
	var supsub *dnode
	switch {
	case supm != nil && subm != nil:
		supShift = math.Max(math.Max(supShift, minSupShift), supm.depth+float64(0.25*m.xHeight))
		subShift = math.Max(subShift, m.sub2)
		rule := m.defaultRuleThickness
		maxWidth := float64(4 * rule)
		if (supShift-supm.depth)-(subm.height-subShift) < maxWidth {
			subShift = maxWidth - (supShift - supm.depth) + subm.height
			psi := float64(0.8*m.xHeight) - (supShift - supm.depth)
			if psi > 0 {
				supShift += psi
				subShift -= psi
			}
		}
		supsub = makeVList(posIndividual, 0, []vlistChild{
			{elem: subm, shift: subShift, marginRight: marginRight, marginLeft: marginLeft},
			{elem: supm, shift: -supShift, marginRight: marginRight, marginLeft: unset}}, o)
	case subm != nil:
		subShift = math.Max(math.Max(subShift, m.sub1), subm.height-float64(0.8*m.xHeight))
		supsub = makeVList(posShift, subShift, []vlistChild{{elem: subm, marginLeft: marginLeft, marginRight: marginRight}}, o)
	case supm != nil:
		supShift = math.Max(math.Max(supShift, minSupShift), supm.depth+float64(0.25*m.xHeight))
		supsub = makeVList(posShift, -supShift, []vlistChild{{elem: supm, marginRight: marginRight, marginLeft: unset}}, o)
	default:
		return bm
	}
	mclass := getTypeOfDomTree(bm, "right")
	if mclass == "" {
		mclass = "mord"
	}
	return makeSpan([]string{mclass}, []*dnode{bm, makeSpan([]string{"msupsub"}, []*dnode{supsub}, nil)}, o)
}

func (b *builder) buildGenfrac(g *pnode, o *options) *dnode {
	style := o.style
	n := o.havingStyle(style.fracNum())
	numerm := b.buildGroup(g.numer, n, o)
	if g.continued {
		hStrut := 8.5 / o.fontMetrics().ptPerEm
		dStrut := 3.5 / o.fontMetrics().ptPerEm
		numerm.height = math.Max(numerm.height, hStrut)
		numerm.depth = math.Max(numerm.depth, dStrut)
	}
	n = o.havingStyle(style.fracDen())
	denomm := b.buildGroup(g.denom, n, o)
	var rule *dnode
	var ruleWidth, ruleSpacing float64
	if g.hasBarLine {
		th := 0.0
		if g.barSize != nil {
			th = calculateSize(*g.barSize, o)
		}
		rule = makeLineSpan("frac-line", o, th)
		ruleWidth = rule.height
		ruleSpacing = rule.height
	} else {
		ruleSpacing = o.fontMetrics().defaultRuleThickness
	}
	m := o.fontMetrics()
	var numShift, clearance, denomShift float64
	if style.size == styleDisplay.size {
		numShift = m.num1
		if ruleWidth > 0 {
			clearance = float64(3 * ruleSpacing)
		} else {
			clearance = float64(7 * ruleSpacing)
		}
		denomShift = m.denom1
	} else {
		if ruleWidth > 0 {
			numShift = m.num2
			clearance = ruleSpacing
		} else {
			numShift = m.num3
			clearance = float64(3 * ruleSpacing)
		}
		denomShift = m.denom2
	}
	var frac *dnode
	if rule == nil {
		cand := (numShift - numerm.depth) - (denomm.height - denomShift)
		if cand < clearance {
			numShift += float64(0.5 * (clearance - cand))
			denomShift += float64(0.5 * (clearance - cand))
		}
		frac = makeVList(posIndividual, 0, []vlistChild{vShift(denomm, denomShift), vShift(numerm, -numShift)}, o)
	} else {
		axis := m.axisHeight
		if (numShift-numerm.depth)-(axis+float64(0.5*ruleWidth)) < clearance {
			numShift += clearance - ((numShift - numerm.depth) - (axis + float64(0.5*ruleWidth)))
		}
		if (axis-float64(0.5*ruleWidth))-(denomm.height-denomShift) < clearance {
			denomShift += clearance - ((axis - float64(0.5*ruleWidth)) - (denomm.height - denomShift))
		}
		mid := -(axis - float64(0.5*ruleWidth))
		frac = makeVList(posIndividual, 0, []vlistChild{vShift(denomm, denomShift), vShift(rule, mid), vShift(numerm, -numShift)}, o)
	}
	n = o.havingStyle(style)
	frac.height *= n.sizeMultiplier / o.sizeMultiplier
	frac.depth *= n.sizeMultiplier / o.sizeMultiplier
	var delimSize float64
	switch style.size {
	case styleDisplay.size:
		delimSize = m.delim1
	case styleScriptScript.size:
		delimSize = o.havingStyle(styleScript).fontMetrics().delim2
	default:
		delimSize = m.delim2
	}
	var left, right *dnode
	if g.leftDelim == "" {
		left = makeNullDelimiter(o, []string{"mopen"})
	} else {
		left = makeCustomSizedDelim(g.leftDelim, delimSize, true, o.havingStyle(style), g.mode, []string{"mopen"})
	}
	if g.continued {
		right = makeSpan(nil, nil, nil)
	} else if g.rightDelim == "" {
		right = makeNullDelimiter(o, []string{"mclose"})
	} else {
		right = makeCustomSizedDelim(g.rightDelim, delimSize, true, o.havingStyle(style), g.mode, []string{"mclose"})
	}
	return makeSpan(append([]string{"mord"}, n.sizingClasses(o)...), []*dnode{left, makeSpan([]string{"mfrac"}, []*dnode{frac}, nil), right}, o)
}

func (b *builder) buildSqrt(g *pnode, o *options) *dnode {
	inner := b.buildGroup(g.base, o.havingCrampedStyle(), nil)
	if inner.height == 0 {
		inner.height = o.fontMetrics().xHeight
	}
	inner = wrapFragment(inner, o)
	m := o.fontMetrics()
	theta := m.defaultRuleThickness
	phi := theta
	if o.style.id < styleText.id {
		phi = m.xHeight
	}
	lineClearance := theta + phi/4
	minDelim := inner.height + inner.depth + lineClearance + theta
	img, ruleWidth, advance := makeSqrtImage(minDelim, o)
	delimDepth := img.height - ruleWidth
	if delimDepth > inner.height+inner.depth+lineClearance {
		lineClearance = (lineClearance + delimDepth - inner.height - inner.depth) / 2
	}
	imgShift := img.height - inner.height - lineClearance - ruleWidth
	inner.st.paddingLeft = makeEm(advance)
	body := makeVList(posFirstBaseline, 0, []vlistChild{
		{elem: inner, wrapClasses: []string{"svg-align"}, marginLeft: unset, marginRight: unset},
		vKern(-(inner.height + imgShift)), vElem(img), vKern(ruleWidth)}, o)
	if g.index == nil {
		return makeSpan([]string{"mord", "sqrt"}, []*dnode{body}, o)
	}
	n := o.havingStyle(styleScriptScript)
	rootm := b.buildGroup(g.index, n, o)
	toShift := float64(0.6 * (body.height - body.depth))
	rv := makeVList(posShift, -toShift, []vlistChild{vElem(rootm)}, o)
	wrap := makeSpan([]string{"root"}, []*dnode{rv}, nil)
	return makeSpan([]string{"mord", "sqrt"}, []*dnode{wrap, body}, o)
}

func (b *builder) assembleSupSub(base *dnode, supG, subG *pnode, o *options, style *mathStyle, slant, baseShift float64) *dnode {
	base = makeSpan(nil, []*dnode{base}, nil)
	subIsSingle := subG != nil && isCharacterBox(subG)
	m := o.fontMetrics()
	var sup, sub *dnode
	var supKern, subKern float64
	if supG != nil {
		sup = b.buildGroup(supG, o.havingStyle(style.sup()), o)
		supKern = math.Max(m.bigOpSpacing1, m.bigOpSpacing3-sup.depth)
	}
	if subG != nil {
		sub = b.buildGroup(subG, o.havingStyle(style.sub()), o)
		subKern = math.Max(m.bigOpSpacing2, m.bigOpSpacing4-sub.height)
	}
	var final *dnode
	switch {
	case sup != nil && sub != nil:
		bottom := m.bigOpSpacing5 + sub.height + sub.depth + subKern + base.depth + baseShift
		final = makeVList(posBottom, bottom, []vlistChild{vKern(m.bigOpSpacing5),
			{elem: sub, marginLeft: makeEm(-slant), marginRight: unset}, vKern(subKern), vElem(base), vKern(supKern),
			{elem: sup, marginLeft: makeEm(slant), marginRight: unset}, vKern(m.bigOpSpacing5)}, o)
	case sub != nil:
		top := base.height - baseShift
		final = makeVList(posTop, top, []vlistChild{vKern(m.bigOpSpacing5),
			{elem: sub, marginLeft: makeEm(-slant), marginRight: unset}, vKern(subKern), vElem(base)}, o)
	case sup != nil:
		bottom := base.depth + baseShift
		final = makeVList(posBottom, bottom, []vlistChild{vElem(base), vKern(supKern),
			{elem: sup, marginLeft: makeEm(slant), marginRight: unset}, vKern(m.bigOpSpacing5)}, o)
	default:
		return base
	}
	parts := []*dnode{final}
	if sub != nil && slant != 0 && !subIsSingle {
		sp := makeSpan([]string{"mspace"}, nil, o)
		sp.st.marginRight = makeEm(slant)
		parts = append([]*dnode{sp}, parts...)
	}
	return makeSpan([]string{"mop", "op-limits"}, parts, o)
}

func (b *builder) buildOp(grp *pnode, o *options) *dnode {
	var supG, subG *pnode
	hasLimits := false
	g := grp
	if grp.typ == "supsub" {
		supG, subG = grp.sup, grp.sub
		g = grp.base
		hasLimits = true
	}
	style := o.style
	large := style.size == styleDisplay.size && g.symbol && g.name != "\\smallint"
	var base *dnode
	name := g.name
	if g.symbol {
		font := "Size1-Regular"
		cls := "small-op"
		if large {
			font, cls = "Size2-Regular", "large-op"
		}
		stash := ""
		if name == "\\oiint" || name == "\\oiiint" {
			stash = name[1:]
			if stash == "oiint" {
				name = "\\iint"
			} else {
				name = "\\iiint"
			}
		}
		base = makeSymbol(name, font, modeMath, o, []string{"mop", "op-symbol", cls})
		if stash != "" {
			it := base.italic
			sz := "1"
			shift := 0.0
			if large {
				sz, shift = "2", 0.08
			}
			oval := staticSvg(stash+"Size"+sz, o)
			base = makeVList(posIndividual, 0, []vlistChild{vShift(base, 0), vShift(oval, shift)}, o)
			name = "\\" + stash
			base.classes = append([]string{"mop"}, base.classes...)
			base.italic = it
		}
	} else if g.body != nil {
		inner := b.buildExpression(g.body, o, groupTrue, [2]string{})
		if len(inner) == 1 && inner[0].kind == kSymbol {
			base = inner[0]
			if len(base.classes) > 0 {
				base.classes[0] = "mop"
			} else {
				base.classes = []string{"mop"}
			}
		} else {
			base = makeSpan([]string{"mop"}, inner, o)
		}
	} else {
		var out []*dnode
		for _, r := range name[1:] {
			out = append(out, mathsym(string(r), g.mode, o, nil))
		}
		base = makeSpan([]string{"mop"}, out, o)
	}
	baseShift, slant := 0.0, 0.0
	if (base.kind == kSymbol || name == "\\oiint" || name == "\\oiiint") && !g.suppressShift {
		baseShift = (base.height-base.depth)/2 - o.fontMetrics().axisHeight
		slant = base.italic
	}
	if hasLimits {
		return b.assembleSupSub(base, supG, subG, o, style, slant, baseShift)
	}
	if baseShift != 0 {
		base.st.top = makeEm(baseShift)
	}
	return base
}

func (b *builder) buildOperatorname(grp *pnode, o *options) *dnode {
	var supG, subG *pnode
	hasLimits := false
	g := grp
	if grp.typ == "supsub" {
		supG, subG = grp.sup, grp.sub
		g = grp.base
		hasLimits = true
	}
	var base *dnode
	if len(g.body) > 0 {
		body := make([]*pnode, len(g.body))
		for i, c := range g.body {
			if isSymbolNode(c) {
				body[i] = &pnode{typ: "textord", mode: c.mode, text: c.text, pos: c.pos}
			} else {
				body[i] = c
			}
		}
		expr := b.buildExpression(body, o.withFont("mathrm"), groupTrue, [2]string{})
		for _, c := range expr {
			if c.kind == kSymbol {
				c.text = strings.Replace(strings.Replace(c.text, "−", "-", 1), "∗", "*", 1)
			}
		}
		base = makeSpan([]string{"mop"}, expr, o)
	} else {
		base = makeSpan([]string{"mop"}, nil, o)
	}
	if hasLimits {
		return b.assembleSupSub(base, supG, subG, o, o.style, 0, 0)
	}
	return base
}

func getBaseSymbol(n *dnode) *dnode {
	if n.kind == kSymbol {
		return n
	}
	if (n.kind == kSpan || n.kind == kFragment) && len(n.children) == 1 {
		return getBaseSymbol(n.children[0])
	}
	return nil
}

func (b *builder) buildAccent(grp *pnode, o *options) *dnode {
	var g, base *pnode
	var supSub *dnode
	if grp.typ == "supsub" {
		g = grp.base
		base = g.base
		grp.base = base
		supSub = b.buildGroup(grp, o, nil)
		grp.base = g
	} else {
		g = grp
		base = g.base
	}
	body := b.buildGroup(base, o.havingCrampedStyle(), nil)
	mustShift := g.isShifty && isCharacterBox(base)
	skew := 0.0
	if mustShift {
		if s := getBaseSymbol(body); s != nil {
			skew = s.skew
		}
	}
	below := g.label == "\\c"
	clearance := math.Min(body.height, o.fontMetrics().xHeight)
	if below {
		clearance = body.height + body.depth
	}
	var accentBody *dnode
	if !g.isStretchy {
		var accent *dnode
		var width float64
		if g.label == "\\vec" {
			accent = staticSvg("vec", o)
			width = staticSvgData["vec"][0]
		} else {
			accent = makeOrd(g.label, g.mode, o, "textord")
			if accent.kind != kSymbol {
				fail(g.pos, "重音符号无效")
			}
			accent.italic = 0
			width = accent.width
			if below {
				clearance += accent.depth
			}
		}
		ab := makeSpan([]string{"accent-body"}, []*dnode{accent}, nil)
		full := g.label == "\\textcircled"
		if full {
			ab.classes = append(ab.classes, "accent-full")
			clearance = body.height
		}
		left := skew
		if !full {
			left -= width / 2
		}
		ab.st.left = makeEm(left)
		if full {
			ab.st.top = 0.2
		}
		accentBody = makeVList(posFirstBaseline, 0, []vlistChild{vElem(body), vKern(-clearance), vElem(ab)}, o)
	} else {
		ab := stretchySvg(g.label, g.base, o)
		c := vlistChild{elem: ab, wrapClasses: []string{"svg-align"}, marginLeft: unset, marginRight: unset}
		if skew > 0 {
			st := newStyle()
			st.widthMinus = makeEm(float64(2 * skew))
			st.marginLeft = makeEm(float64(2 * skew))
			c.wrapStyle = &st
		}
		accentBody = makeVList(posFirstBaseline, 0, []vlistChild{vElem(body), c}, o)
	}
	wrap := makeSpan([]string{"mord", "accent"}, []*dnode{accentBody}, o)
	if supSub != nil {
		supSub.children[0] = wrap
		supSub.height = math.Max(wrap.height, supSub.height)
		supSub.classes[0] = "mord"
		return supSub
	}
	return wrap
}

func (b *builder) buildHorizBrace(grp *pnode, o *options) *dnode {
	style := o.style
	var supSub *dnode
	g := grp
	if grp.typ == "supsub" {
		if grp.sup != nil {
			supSub = b.buildGroup(grp.sup, o.havingStyle(style.sup()), o)
		} else {
			supSub = b.buildGroup(grp.sub, o.havingStyle(style.sub()), o)
		}
		g = grp.base
	}
	body := b.buildGroup(g.base, o.havingBaseStyle(styleDisplay), nil)
	brace := stretchySvg(g.label, nil, o)
	svgAlign := func(e *dnode) vlistChild {
		return vlistChild{elem: e, wrapClasses: []string{"svg-align"}, marginLeft: unset, marginRight: unset}
	}
	var vl *dnode
	if g.isOver {
		vl = makeVList(posFirstBaseline, 0, []vlistChild{vElem(body), vKern(0.1), svgAlign(brace)}, o)
	} else {
		vl = makeVList(posBottom, body.depth+0.1+brace.height, []vlistChild{svgAlign(brace), vKern(0.1), vElem(body)}, o)
	}
	cls := "munder"
	if g.isOver {
		cls = "mover"
	}
	if supSub != nil {
		vSpan := makeSpan([]string{"minner", cls}, []*dnode{vl}, o)
		if g.isOver {
			vl = makeVList(posFirstBaseline, 0, []vlistChild{vElem(vSpan), vKern(0.2), vElem(supSub)}, o)
		} else {
			vl = makeVList(posBottom, vSpan.depth+0.2+supSub.height+supSub.depth, []vlistChild{vElem(supSub), vKern(0.2), vElem(vSpan)}, o)
		}
	}
	return makeSpan([]string{"minner", cls}, []*dnode{vl}, o)
}

func (b *builder) buildXArrow(g *pnode, o *options) *dnode {
	style := o.style
	n := o.havingStyle(style.sup())
	upper := wrapFragment(b.buildGroup(g.base, n, o), o)
	upper.classes = append(upper.classes, "x-arrow-pad")
	var lower *dnode
	if g.below != nil {
		n = o.havingStyle(style.sub())
		lower = wrapFragment(b.buildGroup(g.below, n, o), o)
		lower.classes = append(lower.classes, "x-arrow-pad")
	}
	arrow := stretchySvg(g.label, nil, o)
	axis := o.fontMetrics().axisHeight
	arrowShift := -axis + float64(0.5*arrow.height)
	upperShift := -axis - float64(0.5*arrow.height) - 0.111
	if upper.depth > 0.25 || g.label == "\\xleftequilibrium" {
		upperShift -= upper.depth
	}
	arrowC := vlistChild{elem: arrow, shift: arrowShift, wrapClasses: []string{"svg-align"}, marginLeft: unset, marginRight: unset}
	var vl *dnode
	if lower != nil {
		lowerShift := -axis + lower.height + float64(0.5*arrow.height) + 0.111
		vl = makeVList(posIndividual, 0, []vlistChild{vShift(upper, upperShift), arrowC, vShift(lower, lowerShift)}, o)
	} else {
		vl = makeVList(posIndividual, 0, []vlistChild{vShift(upper, upperShift), arrowC}, o)
	}
	return makeSpan([]string{"mrel", "x-arrow"}, []*dnode{vl}, o)
}

func (b *builder) buildLeftRight(g *pnode, o *options) *dnode {
	inner := b.buildExpression(g.body, o, groupTrue, [2]string{"mopen", "mclose"})
	innerH, innerD := 0.0, 0.0
	hadMiddle := false
	for _, n := range inner {
		if n.middle != nil {
			hadMiddle = true
		} else {
			innerH = math.Max(n.height, innerH)
			innerD = math.Max(n.depth, innerD)
		}
	}
	innerH *= o.sizeMultiplier
	innerD *= o.sizeMultiplier
	var left *dnode
	if g.left == "." {
		left = makeNullDelimiter(o, []string{"mopen"})
	} else {
		left = makeLeftRightDelim(g.left, innerH, innerD, o, g.mode, []string{"mopen"})
	}
	inner = append([]*dnode{left}, inner...)
	if hadMiddle {
		for i := 1; i < len(inner); i++ {
			if mi := inner[i].middle; mi != nil {
				inner[i] = makeLeftRightDelim(mi.delim, innerH, innerD, mi.opts, g.mode, nil)
			}
		}
	}
	var right *dnode
	if g.right == "." {
		right = makeNullDelimiter(o, []string{"mclose"})
	} else {
		co := o
		if g.rightColor != "" {
			co = o.withColor(g.rightColor)
		}
		right = makeLeftRightDelim(g.right, innerH, innerD, co, g.mode, []string{"mclose"})
	}
	inner = append(inner, right)
	return makeSpan([]string{"minner"}, inner, o)
}

func (b *builder) buildEnclose(g *pnode, o *options) *dnode {
	inner := wrapFragment(b.buildGroup(g.base, o, nil), o)
	label := g.label[1:]
	scale := o.sizeMultiplier
	var img *dnode
	var imgShift float64
	single := isCharacterBox(g.base)
	cancel := strings.Contains(label, "cancel")
	switch label {
	case "sout":
		img = makeSpan([]string{"stretchy", "sout"}, nil, nil)
		img.height = o.fontMetrics().defaultRuleThickness / scale
		imgShift = float64(-0.5 * o.fontMetrics().xHeight)
	case "phase":
		lineWeight := calculateSize(measurement{0.6, "pt"}, o)
		clr := calculateSize(measurement{0.35, "ex"}, o)
		n := o.havingBaseSizing()
		scale = scale / n.sizeMultiplier
		angleH := inner.height + inner.depth + lineWeight + clr
		inner.st.paddingLeft = makeEm(angleH/2 + lineWeight)
		vbH := math.Floor(float64(float64(1000*angleH) * scale))
		svg := &svgData{paths: [][]scene.Seg{phasePathSegs(vbH)}, vb: [4]float64{0, 0, 400000, vbH}, par: "xMinYMin", slice: true, widthEm: unset}
		img = makeSvgSpan([]string{"hide-tail"}, svg, o)
		img.st.height = makeEm(angleH)
		imgShift = inner.depth + lineWeight + clr
	default:
		if cancel {
			if !single {
				inner.classes = append(inner.classes, "cancel-pad")
			}
		} else if label == "angl" {
			inner.classes = append(inner.classes, "anglpad")
		} else {
			inner.classes = append(inner.classes, "boxpad")
		}
		var topPad, bottomPad, ruleThickness float64
		switch {
		case strings.Contains(label, "box"):
			ruleThickness = math.Max(o.fontMetrics().fboxrule, o.minRuleThick)
			topPad = o.fontMetrics().fboxsep
			if label != "colorbox" {
				topPad += ruleThickness
			}
			bottomPad = topPad
		case label == "angl":
			ruleThickness = math.Max(o.fontMetrics().defaultRuleThickness, o.minRuleThick)
			topPad = float64(4 * ruleThickness)
			bottomPad = math.Max(0, 0.25-inner.depth)
		default:
			if single {
				topPad = 0.2
			}
			bottomPad = topPad
		}
		img = stretchyEnclose(inner, label, topPad, bottomPad, o)
		if label == "fbox" || label == "boxed" || label == "fcolorbox" {
			img.st.borderWidth = makeEm(ruleThickness)
		} else if label == "angl" && ruleThickness != 0.049 {
			img.st.borderTopWidth = makeEm(ruleThickness)
			img.st.borderRightWidth = makeEm(ruleThickness)
		}
		imgShift = inner.depth + bottomPad
		if g.bg != "" {
			img.st.backgroundColor = g.bg
			if g.border != "" {
				img.st.borderColor = g.border
			}
		}
	}
	var vl *dnode
	if g.bg != "" {
		vl = makeVList(posIndividual, 0, []vlistChild{vShift(img, imgShift), vShift(inner, 0)}, o)
	} else {
		var cls []string
		if cancel || label == "phase" {
			cls = []string{"svg-align"}
		}
		vl = makeVList(posIndividual, 0, []vlistChild{vShift(inner, 0),
			{elem: img, shift: imgShift, wrapClasses: cls, marginLeft: unset, marginRight: unset}}, o)
	}
	if cancel {
		vl.height = inner.height
		vl.depth = inner.depth
	}
	if cancel && !single {
		return makeSpan([]string{"mord", "cancel-lap"}, []*dnode{vl}, o)
	}
	return makeSpan([]string{"mord"}, []*dnode{vl}, o)
}

func (b *builder) buildSmash(g *pnode, o *options) *dnode {
	node := makeSpan(nil, []*dnode{b.buildGroup(g.base, o, nil)}, nil)
	if !g.smashHeight && !g.smashDepth {
		return node
	}
	if g.smashHeight {
		node.height = 0
	}
	if g.smashDepth {
		node.depth = 0
	}
	if g.smashHeight && g.smashDepth {
		return makeSpan([]string{"mord", "smash"}, []*dnode{node}, o)
	}
	for _, c := range node.children {
		if g.smashHeight {
			c.height = 0
		}
		if g.smashDepth {
			c.depth = 0
		}
	}
	vl := makeVList(posFirstBaseline, 0, []vlistChild{vElem(node)}, o)
	return makeSpan([]string{"mord"}, []*dnode{vl}, o)
}

func (b *builder) buildLap(g *pnode, o *options) *dnode {
	var inner *dnode
	if g.alignment == "clap" {
		inner = makeSpan(nil, []*dnode{b.buildGroup(g.base, o, nil)}, nil)
		inner = makeSpan([]string{"inner"}, []*dnode{inner}, o)
	} else {
		inner = makeSpan([]string{"inner"}, []*dnode{b.buildGroup(g.base, o, nil)}, nil)
	}
	fix := makeSpan([]string{"fix"}, nil, nil)
	node := makeSpan([]string{g.alignment}, []*dnode{inner, fix}, o)
	strut := makeSpan([]string{"strut"}, nil, nil)
	strut.st.height = makeEm(node.height + node.depth)
	if node.depth != 0 {
		strut.st.verticalAlign = makeEm(-node.depth)
	}
	node.children = append([]*dnode{strut}, node.children...)
	node = makeSpan([]string{"thinbox"}, []*dnode{node}, o)
	return makeSpan([]string{"mord", "vbox"}, []*dnode{node}, o)
}

func (b *builder) buildVerb(g *pnode, o *options) *dnode {
	n := o.havingStyle(o.style.text())
	var body []*dnode
	for _, r := range g.str {
		c := string(r)
		if c == " " {
			if g.star {
				c = "␣"
			} else {
				c = " "
			}
		}
		body = append(body, makeSymbol(c, "Typewriter-Regular", modeText, n, []string{"mord", "texttt"}))
	}
	return makeSpan(append([]string{"mord", "text"}, n.sizingClasses(o)...), tryCombineChars(body), n)
}

func (b *builder) buildArray(g *pnode, o *options) *dnode {
	a := g.arr
	nr := len(a.body)
	m := o.fontMetrics()
	ruleThickness := math.Max(m.arrayRuleWidth, o.minRuleThick)
	pt := 1 / m.ptPerEm
	arraycolsep := float64(5 * pt)
	if a.colSepType == "small" {
		local := o.havingStyle(styleScript).sizeMultiplier
		arraycolsep = float64(0.2778 * (local / o.sizeMultiplier))
	}
	baselineskip := float64(12 * pt)
	jot := float64(3 * pt)
	arrayskip := float64(a.arraystretch * baselineskip)
	arstrutH := float64(0.7 * arrayskip)
	arstrutD := float64(0.3 * arrayskip)
	totalHeight := 0.0
	type hline struct {
		pos    float64
		dashed bool
	}
	var hlines []hline
	setHLinePos := func(in []bool) {
		for i, d := range in {
			if i > 0 {
				totalHeight += 0.25
			}
			hlines = append(hlines, hline{totalHeight, d})
		}
	}
	if len(a.hLinesBeforeRow) > 0 {
		setHLinePos(a.hLinesBeforeRow[0])
	}
	type outrow struct {
		cells         []*dnode
		height, depth float64
		pos           float64
	}
	body := make([]outrow, nr)
	nc := 0
	for r := 0; r < nr; r++ {
		inrow := a.body[r]
		height, depth := arstrutH, arstrutD
		nc = max(nc, len(inrow))
		row := outrow{cells: make([]*dnode, len(inrow))}
		for c := range inrow {
			e := b.buildGroup(inrow[c], o, nil)
			depth = math.Max(depth, e.depth)
			height = math.Max(height, e.height)
			row.cells[c] = e
		}
		gap := 0.0
		if r < len(a.rowGaps) && a.rowGaps[r] != nil {
			gap = calculateSize(*a.rowGaps[r], o)
			if gap > 0 {
				gap += arstrutD
				depth = math.Max(depth, gap)
				gap = 0
			}
		}
		if a.addJot && r < nr-1 {
			depth += jot
		}
		row.height, row.depth = height, depth
		totalHeight += height
		row.pos = totalHeight
		totalHeight += depth + gap
		body[r] = row
		if r+1 < len(a.hLinesBeforeRow) {
			setHLinePos(a.hLinesBeforeRow[r+1])
		}
	}
	offset := totalHeight/2 + m.axisHeight
	descs := a.cols
	var cols []*dnode
	colSep := func(w float64) {
		s := makeSpan([]string{"arraycolsep"}, nil, nil)
		s.st.width = makeEm(w)
		cols = append(cols, s)
	}
	for c, di := 0, 0; c < nc || di < len(descs); c, di = c+1, di+1 {
		var d *alignSpec
		if di < len(descs) {
			d = &descs[di]
		}
		first := true
		for d != nil && d.separator != "" {
			if !first {
				colSep(m.doubleRuleSep)
			}
			sep := makeSpan([]string{"vertical-separator"}, nil, o)
			sep.st.height = makeEm(totalHeight)
			sep.st.borderRightWidth = makeEm(ruleThickness)
			sep.st.borderRightDashed = d.separator == ":"
			sep.st.marginLeft = makeEm(-ruleThickness / 2)
			sep.st.marginRight = makeEm(-ruleThickness / 2)
			if shift := totalHeight - offset; shift != 0 {
				sep.st.verticalAlign = makeEm(-shift)
			}
			cols = append(cols, sep)
			di++
			d = nil
			if di < len(descs) {
				d = &descs[di]
			}
			first = false
		}
		if c >= nc {
			continue
		}
		if c > 0 || a.hskipBeforeAfter {
			w := arraycolsep
			if d != nil && d.hasPre {
				w = d.pregap
			}
			if w != 0 {
				colSep(w)
			}
		}
		var elems []vlistChild
		for r := 0; r < nr; r++ {
			row := body[r]
			if c >= len(row.cells) || row.cells[c] == nil {
				continue
			}
			e := row.cells[c]
			e.depth = row.depth
			e.height = row.height
			elems = append(elems, vShift(e, row.pos-offset))
		}
		align := "c"
		if d != nil && d.align != "" {
			align = d.align
		}
		if len(elems) > 0 {
			cv := makeVList(posIndividual, 0, elems, o)
			cols = append(cols, makeSpan([]string{"col-align-" + align}, []*dnode{cv}, nil))
		} else {
			cols = append(cols, makeSpan([]string{"col-align-" + align}, nil, nil))
		}
		if c < nc-1 || a.hskipBeforeAfter {
			w := arraycolsep
			if d != nil && d.hasPost {
				w = d.postgap
			}
			if w != 0 {
				colSep(w)
			}
		}
	}
	table := makeSpan([]string{"mtable"}, cols, nil)
	if len(hlines) > 0 {
		line := makeLineSpan("hline", o, ruleThickness)
		dashes := makeLineSpan("hdashline", o, ruleThickness)
		elems := []vlistChild{vShift(table, 0)}
		for i := len(hlines) - 1; i >= 0; i-- {
			h := hlines[i]
			if h.dashed {
				elems = append(elems, vShift(dashes, h.pos-offset))
			} else {
				elems = append(elems, vShift(line, h.pos-offset))
			}
		}
		table = makeVList(posIndividual, 0, elems, o)
	}
	return makeSpan([]string{"mord"}, []*dnode{table}, o)
}
