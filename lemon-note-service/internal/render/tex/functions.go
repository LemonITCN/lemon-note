package tex

import (
	"strconv"
	"strings"
)

// 本文件移植自 KaTeX src/functions/*.ts 与 src/environments/array.ts 的解析部分（handler）。

type fctx struct {
	p       *parser
	name    string
	tok     token
	breakOn string
}

type funcSpec struct {
	numArgs, numOptArgs int
	argTypes            []string
	allowedInArgument   bool
	allowedInText       bool
	notInMath           bool
	infix, primitive    bool
	isSqrt              bool
	handler             func(c *fctx, args, opt []*pnode) *pnode
}

var functions = map[string]*funcSpec{}

type envSpec struct {
	numArgs int
	handler func(c *envCtx, args []*pnode) *pnode
}

type envCtx struct {
	p    *parser
	name string
	mode int
	pos  int
}

var environments = map[string]*envSpec{}

func def(names []string, f funcSpec) {
	for _, n := range names {
		g := f
		functions[n] = &g
	}
}

func ordargument(n *pnode) []*pnode {
	if n.typ == "ordgroup" {
		return n.body
	}
	return []*pnode{n}
}

func normalizeArgument(n *pnode) *pnode {
	if n.typ == "ordgroup" && len(n.body) == 1 {
		return n.body[0]
	}
	return n
}

func getBaseElem(n *pnode) *pnode {
	if n == nil {
		return nil
	}
	switch n.typ {
	case "ordgroup":
		if len(n.body) == 1 {
			return getBaseElem(n.body[0])
		}
		return n
	case "color":
		if len(n.body) == 1 {
			return getBaseElem(n.body[0])
		}
		return n
	case "font":
		return getBaseElem(n.base)
	}
	return n
}

func isCharacterBox(n *pnode) bool {
	b := getBaseElem(n)
	if b == nil {
		return false
	}
	return b.typ == "mathord" || b.typ == "textord" || b.typ == "atom"
}

func binrelClass(arg *pnode) string {
	atom := arg
	if arg.typ == "ordgroup" && len(arg.body) > 0 {
		atom = arg.body[0]
	}
	if atom.typ == "atom" && (atom.family == "bin" || atom.family == "rel") {
		return "m" + atom.family
	}
	return "mord"
}

// checkSymbolNodeType 返回符号类节点（atom、mathord、textord 等）。
func isSymbolNode(n *pnode) bool {
	switch n.typ {
	case "atom", "mathord", "textord", "spacing", "op-token", "accent-token":
		return true
	}
	return false
}

var delimiterSet = map[string]bool{}

func init() {
	for _, d := range []string{"(", "\\lparen", ")", "\\rparen", "[", "\\lbrack", "]", "\\rbrack", "\\{", "\\lbrace", "\\}", "\\rbrace",
		"\\lfloor", "\\rfloor", "⌊", "⌋", "\\lceil", "\\rceil", "⌈", "⌉", "<", ">", "\\langle", "⟨",
		"\\rangle", "⟩", "\\lt", "\\gt", "\\lvert", "\\rvert", "\\lVert", "\\rVert", "\\lgroup", "\\rgroup", "⟮", "⟯",
		"\\lmoustache", "\\rmoustache", "⎰", "⎱", "/", "\\backslash", "|", "\\vert", "\\|", "\\Vert",
		"\\uparrow", "\\Uparrow", "\\downarrow", "\\Downarrow", "\\updownarrow", "\\Updownarrow", "."} {
		delimiterSet[d] = true
	}
	registerFunctions()
	registerEnvironments()
}

func checkDelimiter(d *pnode, name string) string {
	if isSymbolNode(d) {
		if delimiterSet[d.text] {
			return d.text
		}
		fail(d.pos, name+" 后面的定界符无效："+d.text)
	}
	fail(d.pos, name+" 后面需要定界符")
	return ""
}

var delimiterSizes = map[string]struct {
	mclass string
	size   int
}{
	"\\bigl": {"mopen", 1}, "\\Bigl": {"mopen", 2}, "\\biggl": {"mopen", 3}, "\\Biggl": {"mopen", 4},
	"\\bigr": {"mclose", 1}, "\\Bigr": {"mclose", 2}, "\\biggr": {"mclose", 3}, "\\Biggr": {"mclose", 4},
	"\\bigm": {"mrel", 1}, "\\Bigm": {"mrel", 2}, "\\biggm": {"mrel", 3}, "\\Biggm": {"mrel", 4},
	"\\big": {"mord", 1}, "\\Big": {"mord", 2}, "\\bigg": {"mord", 3}, "\\Bigg": {"mord", 4},
}

var singleCharBigOps = map[string]string{
	"∏": "\\prod", "∐": "\\coprod", "∑": "\\sum", "⋀": "\\bigwedge", "⋁": "\\bigvee",
	"⋂": "\\bigcap", "⋃": "\\bigcup", "⨀": "\\bigodot", "⨁": "\\bigoplus", "⨂": "\\bigotimes",
	"⨄": "\\biguplus", "⨆": "\\bigsqcup",
}

var singleCharIntegrals = map[string]string{
	"∫": "\\int", "∬": "\\iint", "∭": "\\iiint", "∮": "\\oint", "∯": "\\oiint", "∰": "\\oiiint",
}

var sizeFuncs = []string{"\\tiny", "\\sixptsize", "\\scriptsize", "\\footnotesize", "\\small", "\\normalsize",
	"\\large", "\\Large", "\\LARGE", "\\huge", "\\Huge"}

func registerFunctions() {
	// 分式
	def([]string{"\\cfrac", "\\dfrac", "\\frac", "\\tfrac", "\\dbinom", "\\binom", "\\tbinom", "\\\\atopfrac", "\\\\bracefrac", "\\\\brackfrac"},
		funcSpec{numArgs: 2, allowedInArgument: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
			n := &pnode{typ: "genfrac", mode: c.p.mode, numer: args[0], denom: args[1]}
			switch c.name {
			case "\\cfrac", "\\dfrac", "\\frac", "\\tfrac":
				n.hasBarLine = true
			case "\\dbinom", "\\binom", "\\tbinom":
				n.leftDelim, n.rightDelim = "(", ")"
			case "\\\\bracefrac":
				n.leftDelim, n.rightDelim = "\\{", "\\}"
			case "\\\\brackfrac":
				n.leftDelim, n.rightDelim = "[", "]"
			}
			n.continued = c.name == "\\cfrac"
			style := ""
			if n.continued || strings.HasPrefix(c.name, "\\d") {
				style = "display"
			} else if strings.HasPrefix(c.name, "\\t") {
				style = "text"
			}
			if style == "" {
				return n
			}
			return &pnode{typ: "styling", mode: n.mode, style: style, body: []*pnode{n}}
		}})
	def([]string{"\\over", "\\choose", "\\atop", "\\brace", "\\brack"}, funcSpec{infix: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		r := map[string]string{"\\over": "\\frac", "\\choose": "\\binom", "\\atop": "\\\\atopfrac", "\\brace": "\\\\bracefrac", "\\brack": "\\\\brackfrac"}[c.name]
		return &pnode{typ: "infix", mode: c.p.mode, replaceWith: r}
	}})
	// 根号
	def([]string{"\\sqrt"}, funcSpec{numArgs: 1, numOptArgs: 1, isSqrt: true, handler: func(c *fctx, args, opt []*pnode) *pnode {
		return &pnode{typ: "sqrt", mode: c.p.mode, base: args[0], index: opt[0]}
	}})
	// 大型运算符
	bigOps := []string{"\\coprod", "\\bigvee", "\\bigwedge", "\\biguplus", "\\bigcap", "\\bigcup", "\\intop", "\\prod", "\\sum",
		"\\bigotimes", "\\bigoplus", "\\bigodot", "\\bigsqcup", "\\smallint"}
	for k := range singleCharBigOps {
		bigOps = append(bigOps, k)
	}
	def(bigOps, funcSpec{handler: func(c *fctx, _, _ []*pnode) *pnode {
		name := c.name
		if s, ok := singleCharBigOps[name]; ok {
			name = s
		}
		return &pnode{typ: "op", mode: c.p.mode, limits: true, symbol: true, name: name}
	}})
	def([]string{"\\mathop"}, funcSpec{numArgs: 1, primitive: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "op", mode: c.p.mode, body: ordargument(args[0])}
	}})
	def([]string{"\\arcsin", "\\arccos", "\\arctan", "\\arctg", "\\arcctg", "\\arg", "\\ch", "\\cos", "\\cosec", "\\cosh", "\\cot",
		"\\cotg", "\\coth", "\\csc", "\\ctg", "\\cth", "\\deg", "\\dim", "\\exp", "\\hom", "\\ker", "\\lg", "\\ln", "\\log", "\\sec",
		"\\sin", "\\sinh", "\\sh", "\\tan", "\\tanh", "\\tg", "\\th"}, funcSpec{handler: func(c *fctx, _, _ []*pnode) *pnode {
		return &pnode{typ: "op", mode: c.p.mode, name: c.name}
	}})
	def([]string{"\\det", "\\gcd", "\\inf", "\\lim", "\\max", "\\min", "\\Pr", "\\sup"}, funcSpec{handler: func(c *fctx, _, _ []*pnode) *pnode {
		return &pnode{typ: "op", mode: c.p.mode, limits: true, name: c.name}
	}})
	ints := []string{"\\int", "\\iint", "\\iiint", "\\oint", "\\oiint", "\\oiiint"}
	for k := range singleCharIntegrals {
		ints = append(ints, k)
	}
	def(ints, funcSpec{allowedInArgument: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		name := c.name
		if s, ok := singleCharIntegrals[name]; ok {
			name = s
		}
		return &pnode{typ: "op", mode: c.p.mode, symbol: true, name: name}
	}})
	def([]string{"\\operatorname@", "\\operatornamewithlimits"}, funcSpec{numArgs: 1, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "operatorname", mode: c.p.mode, body: ordargument(args[0]), alwaysHandle: c.name == "\\operatornamewithlimits"}
	}})
	// 重音
	def([]string{"\\acute", "\\grave", "\\ddot", "\\tilde", "\\bar", "\\breve", "\\check", "\\hat", "\\vec", "\\dot", "\\mathring",
		"\\widecheck", "\\widehat", "\\widetilde", "\\overrightarrow", "\\overleftarrow", "\\Overrightarrow", "\\overleftrightarrow",
		"\\overgroup", "\\overlinesegment", "\\overleftharpoon", "\\overrightharpoon"}, funcSpec{numArgs: 1, handler: func(c *fctx, args, _ []*pnode) *pnode {
		base := normalizeArgument(args[0])
		nonStretchy := map[string]bool{"\\acute": true, "\\grave": true, "\\ddot": true, "\\tilde": true, "\\bar": true, "\\breve": true,
			"\\check": true, "\\hat": true, "\\vec": true, "\\dot": true, "\\mathring": true}
		stretchy := !nonStretchy[c.name]
		shifty := !stretchy || c.name == "\\widehat" || c.name == "\\widetilde" || c.name == "\\widecheck"
		return &pnode{typ: "accent", mode: c.p.mode, label: c.name, isStretchy: stretchy, isShifty: shifty, base: base}
	}})
	def([]string{"\\'", "\\`", "\\^", "\\~", "\\=", "\\u", "\\.", "\\\"", "\\c", "\\r", "\\H", "\\v", "\\textcircled"},
		funcSpec{numArgs: 1, allowedInText: true, argTypes: []string{"primitive"}, handler: func(c *fctx, args, _ []*pnode) *pnode {
			return &pnode{typ: "accent", mode: c.p.mode, label: c.name, isShifty: true, base: args[0]}
		}})
	def([]string{"\\underleftarrow", "\\underrightarrow", "\\underleftrightarrow", "\\undergroup", "\\underlinesegment", "\\utilde"},
		funcSpec{numArgs: 1, handler: func(c *fctx, args, _ []*pnode) *pnode {
			return &pnode{typ: "accentUnder", mode: c.p.mode, label: c.name, base: args[0]}
		}})
	def([]string{"\\overbrace", "\\underbrace", "\\overbracket", "\\underbracket"}, funcSpec{numArgs: 1, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "horizBrace", mode: c.p.mode, label: c.name, isOver: strings.Contains(c.name, "\\over"), base: args[0]}
	}})
	def([]string{"\\xleftarrow", "\\xrightarrow", "\\xLeftarrow", "\\xRightarrow", "\\xleftrightarrow", "\\xLeftrightarrow",
		"\\xhookleftarrow", "\\xhookrightarrow", "\\xmapsto", "\\xrightharpoondown", "\\xrightharpoonup", "\\xleftharpoondown",
		"\\xleftharpoonup", "\\xrightleftharpoons", "\\xleftrightharpoons", "\\xlongequal", "\\xtwoheadrightarrow",
		"\\xtwoheadleftarrow", "\\xtofrom", "\\xrightleftarrows", "\\xrightequilibrium", "\\xleftequilibrium"},
		funcSpec{numArgs: 1, numOptArgs: 1, handler: func(c *fctx, args, opt []*pnode) *pnode {
			return &pnode{typ: "xArrow", mode: c.p.mode, label: c.name, base: args[0], below: opt[0]}
		}})
	// 定界符
	var dsNames []string
	for k := range delimiterSizes {
		dsNames = append(dsNames, k)
	}
	def(dsNames, funcSpec{numArgs: 1, argTypes: []string{"primitive"}, handler: func(c *fctx, args, _ []*pnode) *pnode {
		d := checkDelimiter(args[0], c.name)
		ds := delimiterSizes[c.name]
		return &pnode{typ: "delimsizing", mode: c.p.mode, size: ds.size, mclass: ds.mclass, delim: d}
	}})
	def([]string{"\\right"}, funcSpec{numArgs: 1, primitive: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		col := ""
		if m := c.p.gullet.macros.get("\\current@color"); m != nil && !m.isToks && m.fn == nil {
			col = m.str
		}
		return &pnode{typ: "leftright-right", mode: c.p.mode, delim: checkDelimiter(args[0], c.name), color: col}
	}})
	def([]string{"\\left"}, funcSpec{numArgs: 1, primitive: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		d := checkDelimiter(args[0], c.name)
		p := c.p
		p.leftrightDepth++
		body := p.parseExpression(false, "")
		p.leftrightDepth--
		if p.fetch().text != "\\right" {
			fail(c.tok.pos, "\\left 缺少配对的 \\right")
		}
		r := p.parseFunction("", "")
		if r == nil || r.typ != "leftright-right" {
			fail(c.tok.pos, "\\left 缺少配对的 \\right")
		}
		return &pnode{typ: "leftright", mode: p.mode, body: body, left: d, right: r.delim, rightColor: r.color}
	}})
	def([]string{"\\middle"}, funcSpec{numArgs: 1, primitive: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		d := checkDelimiter(args[0], c.name)
		if c.p.leftrightDepth == 0 {
			fail(c.tok.pos, "\\middle 前面没有 \\left")
		}
		return &pnode{typ: "middle", mode: c.p.mode, delim: d}
	}})
	// 颜色
	def([]string{"\\textcolor"}, funcSpec{numArgs: 2, allowedInText: true, argTypes: []string{"color", "original"}, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "color", mode: c.p.mode, color: args[0].color, body: ordargument(args[1])}
	}})
	def([]string{"\\color"}, funcSpec{numArgs: 1, allowedInText: true, argTypes: []string{"color"}, handler: func(c *fctx, args, _ []*pnode) *pnode {
		col := args[0].color
		c.p.gullet.macros.set("\\current@color", &macroDef{str: col}, false)
		body := c.p.parseExpression(true, c.breakOn)
		return &pnode{typ: "color", mode: c.p.mode, color: col, body: body}
	}})
	// 样式与字号
	def([]string{"\\displaystyle", "\\textstyle", "\\scriptstyle", "\\scriptscriptstyle"}, funcSpec{allowedInText: true, primitive: true,
		handler: func(c *fctx, _, _ []*pnode) *pnode {
			body := c.p.parseExpression(true, c.breakOn)
			style := c.name[1 : len(c.name)-5]
			return &pnode{typ: "styling", mode: c.p.mode, style: style, body: body}
		}})
	def(sizeFuncs, funcSpec{allowedInText: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		body := c.p.parseExpression(false, c.breakOn)
		size := 6
		for i, n := range sizeFuncs {
			if n == c.name {
				size = i + 1
			}
		}
		return &pnode{typ: "sizing", mode: c.p.mode, size: size, body: body}
	}})
	// 字体
	fontAliases := map[string]string{"\\Bbb": "\\mathbb", "\\bold": "\\mathbf", "\\frak": "\\mathfrak"}
	def([]string{"\\mathrm", "\\mathit", "\\mathbf", "\\mathnormal", "\\mathsfit", "\\mathbb", "\\mathcal", "\\mathfrak", "\\mathscr",
		"\\mathsf", "\\mathtt", "\\Bbb", "\\bold", "\\frak"}, funcSpec{numArgs: 1, allowedInArgument: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		f := c.name
		if a, ok := fontAliases[f]; ok {
			f = a
		}
		return &pnode{typ: "font", mode: c.p.mode, font: f[1:], base: normalizeArgument(args[0])}
	}})
	def([]string{"\\boldsymbol", "\\bm"}, funcSpec{numArgs: 1, handler: func(c *fctx, args, _ []*pnode) *pnode {
		body := args[0]
		return &pnode{typ: "mclass", mode: c.p.mode, mclass: binrelClass(body),
			body: []*pnode{{typ: "font", mode: c.p.mode, font: "boldsymbol", base: body}}, isCharBox: isCharacterBox(body)}
	}})
	def([]string{"\\rm", "\\sf", "\\tt", "\\bf", "\\it", "\\cal"}, funcSpec{allowedInText: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		mode := c.p.mode
		body := c.p.parseExpression(true, c.breakOn)
		return &pnode{typ: "font", mode: mode, font: "math" + c.name[1:], base: &pnode{typ: "ordgroup", mode: c.p.mode, body: body}}
	}})
	def([]string{"\\text", "\\textrm", "\\textsf", "\\texttt", "\\textnormal", "\\textbf", "\\textmd", "\\textit", "\\textup", "\\emph"},
		funcSpec{numArgs: 1, argTypes: []string{"text"}, allowedInArgument: true, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
			return &pnode{typ: "text", mode: c.p.mode, body: ordargument(args[0]), font: c.name}
		}})
	// 原子类别
	def([]string{"\\mathord", "\\mathbin", "\\mathrel", "\\mathopen", "\\mathclose", "\\mathpunct", "\\mathinner"},
		funcSpec{numArgs: 1, primitive: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
			return &pnode{typ: "mclass", mode: c.p.mode, mclass: "m" + c.name[5:], body: ordargument(args[0]), isCharBox: isCharacterBox(args[0])}
		}})
	def([]string{"\\@binrel"}, funcSpec{numArgs: 2, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "mclass", mode: c.p.mode, mclass: binrelClass(args[0]), body: ordargument(args[1]), isCharBox: isCharacterBox(args[1])}
	}})
	def([]string{"\\stackrel", "\\overset", "\\underset"}, funcSpec{numArgs: 2, handler: func(c *fctx, args, _ []*pnode) *pnode {
		baseArg, shifted := args[1], args[0]
		mclass := "mrel"
		if c.name != "\\stackrel" {
			mclass = binrelClass(baseArg)
		}
		baseOp := &pnode{typ: "op", mode: baseArg.mode, limits: true, alwaysHandle: true, suppressShift: c.name != "\\stackrel",
			body: ordargument(baseArg)}
		ss := &pnode{typ: "supsub", mode: shifted.mode, base: baseOp}
		if c.name == "\\underset" {
			ss.sub = shifted
		} else {
			ss.sup = shifted
		}
		return &pnode{typ: "mclass", mode: c.p.mode, mclass: mclass, body: []*pnode{ss}, isCharBox: isCharacterBox(ss)}
	}})
	def([]string{"\\pmb"}, funcSpec{numArgs: 1, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "pmb", mode: c.p.mode, mclass: binrelClass(args[0]), body: ordargument(args[0])}
	}})
	// 框与删除线
	def([]string{"\\colorbox"}, funcSpec{numArgs: 2, allowedInText: true, argTypes: []string{"color", "hbox"}, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "enclose", mode: c.p.mode, label: c.name, bg: args[0].color, base: args[1]}
	}})
	def([]string{"\\fcolorbox"}, funcSpec{numArgs: 3, allowedInText: true, argTypes: []string{"color", "color", "hbox"}, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "enclose", mode: c.p.mode, label: c.name, border: args[0].color, bg: args[1].color, base: args[2]}
	}})
	def([]string{"\\fbox"}, funcSpec{numArgs: 1, allowedInText: true, argTypes: []string{"hbox"}, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "enclose", mode: c.p.mode, label: "\\fbox", base: args[0]}
	}})
	def([]string{"\\cancel", "\\bcancel", "\\xcancel", "\\phase"}, funcSpec{numArgs: 1, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "enclose", mode: c.p.mode, label: c.name, base: args[0]}
	}})
	def([]string{"\\sout"}, funcSpec{numArgs: 1, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "enclose", mode: c.p.mode, label: c.name, base: args[0]}
	}})
	def([]string{"\\angl"}, funcSpec{numArgs: 1, argTypes: []string{"hbox"}, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "enclose", mode: c.p.mode, label: "\\angl", base: args[0]}
	}})
	// 幻影、压扁、重叠
	def([]string{"\\phantom"}, funcSpec{numArgs: 1, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "phantom", mode: c.p.mode, body: ordargument(args[0])}
	}})
	def([]string{"\\vphantom"}, funcSpec{numArgs: 1, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "vphantom", mode: c.p.mode, base: args[0]}
	}})
	def([]string{"\\smash"}, funcSpec{numArgs: 1, numOptArgs: 1, allowedInText: true, handler: func(c *fctx, args, opt []*pnode) *pnode {
		h, d := true, true
		if opt[0] != nil {
			h, d = false, false
			if opt[0].typ == "ordgroup" {
				for _, n := range opt[0].body {
					switch n.text {
					case "t":
						h = true
					case "b":
						d = true
					default:
						h, d = false, false
					}
					if !h && !d {
						break
					}
				}
			}
		}
		return &pnode{typ: "smash", mode: c.p.mode, base: args[0], smashHeight: h, smashDepth: d}
	}})
	def([]string{"\\mathllap", "\\mathrlap", "\\mathclap"}, funcSpec{numArgs: 1, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "lap", mode: c.p.mode, alignment: c.name[5:], base: args[0]}
	}})
	def([]string{"\\raisebox"}, funcSpec{numArgs: 2, argTypes: []string{"size", "hbox"}, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "raisebox", mode: c.p.mode, dim: args[0].sizeVal, base: args[1]}
	}})
	def([]string{"\\vcenter"}, funcSpec{numArgs: 1, argTypes: []string{"original"}, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "vcenter", mode: c.p.mode, base: args[0]}
	}})
	def([]string{"\\overline"}, funcSpec{numArgs: 1, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "overline", mode: c.p.mode, base: args[0]}
	}})
	def([]string{"\\underline"}, funcSpec{numArgs: 1, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "underline", mode: c.p.mode, base: args[0]}
	}})
	def([]string{"\\rule"}, funcSpec{numArgs: 2, numOptArgs: 1, allowedInText: true, argTypes: []string{"size", "size", "size"},
		handler: func(c *fctx, args, opt []*pnode) *pnode {
			n := &pnode{typ: "rule", mode: c.p.mode, ruleW: args[0].sizeVal, ruleH: args[1].sizeVal}
			if opt[0] != nil {
				m := opt[0].sizeVal
				n.shift = &m
			}
			return n
		}})
	def([]string{"\\kern", "\\mkern", "\\hskip", "\\mskip"}, funcSpec{numArgs: 1, argTypes: []string{"size"}, primitive: true, allowedInText: true,
		handler: func(c *fctx, args, _ []*pnode) *pnode {
			return &pnode{typ: "kern", mode: c.p.mode, dim: args[0].sizeVal}
		}})
	def([]string{"\\html@mathml"}, funcSpec{numArgs: 2, allowedInArgument: true, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "htmlmathml", mode: c.p.mode, body: ordargument(args[0])}
	}})
	def([]string{"\\@char"}, funcSpec{numArgs: 1, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		var b strings.Builder
		for _, n := range ordargument(args[0]) {
			b.WriteString(n.text)
		}
		code, err := strconv.Atoi(b.String())
		if err != nil || code < 0 || code >= 0x10ffff {
			fail(c.tok.pos, "\\char 的码点不对："+b.String())
		}
		return &pnode{typ: "textord", mode: c.p.mode, text: string(rune(code))}
	}})
	def([]string{"\\hbox"}, funcSpec{numArgs: 1, argTypes: []string{"text"}, allowedInText: true, primitive: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "hbox", mode: c.p.mode, body: ordargument(args[0])}
	}})
	def([]string{"\\mathchoice"}, funcSpec{numArgs: 4, primitive: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		n := &pnode{typ: "mathchoice", mode: c.p.mode}
		for i := 0; i < 4; i++ {
			n.choices[i] = ordargument(args[i])
		}
		return n
	}})
	def([]string{"\\\\"}, funcSpec{allowedInText: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		n := &pnode{typ: "cr", mode: c.p.mode, newLine: true}
		if c.p.gullet.future().text == "[" {
			if s := c.p.parseSizeGroup(true); s != nil {
				m := s.sizeVal
				n.crSize = &m
			}
		}
		return n
	}})
	def([]string{"\\relax"}, funcSpec{allowedInText: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		return &pnode{typ: "internal", mode: c.p.mode}
	}})
	def([]string{"\\href"}, funcSpec{numArgs: 2, argTypes: []string{"url", "original"}, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		return &pnode{typ: "href", mode: c.p.mode, str: args[0].str, body: ordargument(args[1])}
	}})
	def([]string{"\\(", "$"}, funcSpec{allowedInText: true, notInMath: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		outer := c.p.mode
		c.p.switchMode(modeMath)
		closeTok := "$"
		if c.name == "\\(" {
			closeTok = "\\)"
		}
		body := c.p.parseExpression(false, closeTok)
		c.p.expect(closeTok, true)
		c.p.switchMode(outer)
		return &pnode{typ: "styling", mode: c.p.mode, style: "text", resetFont: true, body: body}
	}})
	def([]string{"\\)", "\\]"}, funcSpec{allowedInText: true, notInMath: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		fail(c.tok.pos, c.name+" 不配对")
		return nil
	}})
	def([]string{"\\hline", "\\hdashline"}, funcSpec{allowedInText: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		fail(c.tok.pos, c.name+" 只能用在数组环境里")
		return nil
	}})
	def([]string{"\\begin", "\\end"}, funcSpec{numArgs: 1, argTypes: []string{"text"}, handler: func(c *fctx, args, _ []*pnode) *pnode {
		ng := args[0]
		if ng.typ != "ordgroup" {
			fail(c.tok.pos, "环境名无效")
		}
		var b strings.Builder
		for _, n := range ng.body {
			b.WriteString(n.text)
		}
		name := b.String()
		if c.name == "\\begin" {
			env, ok := environments[name]
			if !ok {
				fail(c.tok.pos, "没有这个环境："+name)
			}
			eargs, _ := c.p.parseArguments("\\begin{"+name+"}", env.numArgs, 0, nil, false, false)
			res := env.handler(&envCtx{p: c.p, name: name, mode: c.p.mode, pos: c.tok.pos}, eargs)
			if c.p.fetch().text != "\\end" {
				fail(c.tok.pos, "\\begin{"+name+"} 缺少配对的 \\end")
			}
			end := c.p.parseFunction("", "")
			if end == nil || end.typ != "environment" || end.name != name {
				got := ""
				if end != nil {
					got = end.name
				}
				fail(c.tok.pos, "\\begin{"+name+"} 与 \\end{"+got+"} 不配对")
			}
			return res
		}
		return &pnode{typ: "environment", mode: c.p.mode, name: name}
	}})
	def([]string{"\\verb"}, funcSpec{handler: func(c *fctx, _, _ []*pnode) *pnode {
		fail(c.tok.pos, "\\verb 的定界符不完整")
		return nil
	}})
}

func getHLines(p *parser) []bool {
	var out []bool
	p.consumeSpaces()
	nxt := p.fetch().text
	if nxt == "\\relax" {
		p.consume()
		p.consumeSpaces()
		nxt = p.fetch().text
	}
	for nxt == "\\hline" || nxt == "\\hdashline" {
		p.consume()
		out = append(out, nxt == "\\hdashline")
		p.consumeSpaces()
		nxt = p.fetch().text
	}
	return out
}

type arrayOpts struct {
	hskip, addJot    bool
	cols             []alignSpec
	arraystretch     float64
	colSepType       string
	singleRow        bool
	emptySingleRow   bool
	maxNumCols       int
}

func parseArray(p *parser, o arrayOpts, style string) *pnode {
	g := p.gullet
	g.macros.beginGroup()
	if !o.singleRow {
		g.macros.set("\\cr", &macroDef{str: "\\\\\\relax"}, false)
	}
	if o.arraystretch == 0 {
		o.arraystretch = 1
		if s, ok := g.expandMacroAsText("\\arraystretch"); ok {
			v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
			if err != nil || v <= 0 {
				fail(0, "\\arraystretch 无效："+s)
			}
			o.arraystretch = v
		}
	}
	g.macros.beginGroup()
	var row []*pnode
	body := [][]*pnode{}
	var rowGaps []*measurement
	hlines := [][]bool{getHLines(p)}
	for {
		cellBody := p.parseExpression(false, map[bool]string{true: "\\end", false: "\\\\"}[o.singleRow])
		g.macros.endGroup()
		g.macros.beginGroup()
		cell := &pnode{typ: "ordgroup", mode: p.mode, body: cellBody}
		if style != "" {
			cell = &pnode{typ: "styling", mode: p.mode, style: style, resetFont: true, body: []*pnode{cell}}
		}
		row = append(row, cell)
		next := p.fetch()
		switch next.text {
		case "&":
			if o.maxNumCols > 0 && len(row) == o.maxNumCols && (o.singleRow || o.colSepType != "") {
				fail(next.pos, "列数太多（多了 &）")
			}
			p.consume()
		case "\\end":
			body = append(body, row)
			if len(row) == 1 && cell.typ == "styling" && len(cell.body) == 1 && cell.body[0].typ == "ordgroup" &&
				len(cell.body[0].body) == 0 && (len(body) > 1 || !o.emptySingleRow) {
				body = body[:len(body)-1]
			}
			if len(hlines) < len(body)+1 {
				hlines = append(hlines, nil)
			}
			g.macros.endGroup()
			g.macros.endGroup()
			return &pnode{typ: "array", mode: p.mode, arr: &arrayData{body: body, cols: o.cols, rowGaps: rowGaps, hLinesBeforeRow: hlines,
				addJot: o.addJot, arraystretch: o.arraystretch, hskipBeforeAfter: o.hskip, colSepType: o.colSepType}}
		case "\\\\":
			p.consume()
			var size *measurement
			if p.gullet.future().text != " " {
				if s := p.parseSizeGroup(true); s != nil {
					m := s.sizeVal
					size = &m
				}
			}
			rowGaps = append(rowGaps, size)
			hlines = append(hlines, getHLines(p))
			body = append(body, row)
			row = nil
			if len(body) > 5000 {
				fail(next.pos, "数组行数太多")
			}
		default:
			fail(next.pos, "这里应该是 &、\\\\ 或 \\end")
		}
	}
}

func dCellStyle(name string) string {
	if strings.HasPrefix(name, "d") {
		return "display"
	}
	return "text"
}

func colSpecs(arg *pnode, allowed string) []alignSpec {
	nodes := []*pnode{arg}
	if !isSymbolNode(arg) {
		if arg.typ != "ordgroup" {
			fail(arg.pos, "列格式无效")
		}
		nodes = arg.body
	}
	var cols []alignSpec
	for _, n := range nodes {
		if !isSymbolNode(n) {
			fail(n.pos, "列格式无效")
		}
		ca := n.text
		switch {
		case len(ca) == 1 && strings.Contains(allowed, ca):
			cols = append(cols, alignSpec{align: ca})
		case ca == "|" || ca == ":":
			if allowed == "lc" {
				fail(n.pos, "不认识的列格式："+ca)
			}
			cols = append(cols, alignSpec{separator: ca})
		default:
			fail(n.pos, "不认识的列格式："+ca)
		}
	}
	return cols
}

func registerEnvironments() {
	envDef := func(names []string, numArgs int, h func(c *envCtx, args []*pnode) *pnode) {
		for _, n := range names {
			environments[n] = &envSpec{numArgs: numArgs, handler: h}
		}
	}
	envDef([]string{"array", "darray"}, 1, func(c *envCtx, args []*pnode) *pnode {
		cols := colSpecs(args[0], "lcr")
		return parseArray(c.p, arrayOpts{cols: cols, hskip: true, maxNumCols: len(cols)}, dCellStyle(c.name))
	})
	envDef([]string{"matrix", "pmatrix", "bmatrix", "Bmatrix", "vmatrix", "Vmatrix", "matrix*", "pmatrix*", "bmatrix*", "Bmatrix*",
		"vmatrix*", "Vmatrix*"}, 0, func(c *envCtx, _ []*pnode) *pnode {
		delims := map[string][2]string{"pmatrix": {"(", ")"}, "bmatrix": {"[", "]"}, "Bmatrix": {"\\{", "\\}"},
			"vmatrix": {"|", "|"}, "Vmatrix": {"\\Vert", "\\Vert"}}
		base := strings.TrimSuffix(c.name, "*")
		colAlign := "c"
		p := c.p
		if strings.HasSuffix(c.name, "*") {
			p.consumeSpaces()
			if p.fetch().text == "[" {
				p.consume()
				p.consumeSpaces()
				colAlign = p.fetch().text
				if colAlign != "l" && colAlign != "c" && colAlign != "r" {
					fail(p.fetch().pos, "这里应该是 l、c 或 r")
				}
				p.consume()
				p.consumeSpaces()
				p.expect("]", true)
			}
		}
		res := parseArray(p, arrayOpts{cols: []alignSpec{{align: colAlign}}}, dCellStyle(c.name))
		n := 0
		for _, r := range res.arr.body {
			n = max(n, len(r))
		}
		res.arr.cols = make([]alignSpec, n)
		for i := range res.arr.cols {
			res.arr.cols[i] = alignSpec{align: colAlign}
		}
		if d, ok := delims[base]; ok {
			return &pnode{typ: "leftright", mode: c.mode, body: []*pnode{res}, left: d[0], right: d[1]}
		}
		return res
	})
	envDef([]string{"smallmatrix"}, 0, func(c *envCtx, _ []*pnode) *pnode {
		res := parseArray(c.p, arrayOpts{arraystretch: 0.5}, "script")
		res.arr.colSepType = "small"
		return res
	})
	envDef([]string{"subarray"}, 1, func(c *envCtx, args []*pnode) *pnode {
		cols := colSpecs(args[0], "lc")
		if len(cols) > 1 {
			fail(c.pos, "{subarray} 只能有一列")
		}
		res := parseArray(c.p, arrayOpts{cols: cols, arraystretch: 0.5}, "script")
		if len(res.arr.body) > 0 && len(res.arr.body[0]) > 1 {
			fail(c.pos, "{subarray} 只能有一列")
		}
		return res
	})
	envDef([]string{"cases", "dcases", "rcases", "drcases"}, 0, func(c *envCtx, _ []*pnode) *pnode {
		res := parseArray(c.p, arrayOpts{arraystretch: 1.2, cols: []alignSpec{
			{align: "l", pregap: 0, postgap: 1.0, hasPre: true, hasPost: true},
			{align: "l", pregap: 0, postgap: 0, hasPre: true, hasPost: true}}}, dCellStyle(c.name))
		left, right := "\\{", "."
		if strings.Contains(c.name, "r") {
			left, right = ".", "\\}"
		}
		return &pnode{typ: "leftright", mode: c.mode, body: []*pnode{res}, left: left, right: right}
	})
	aligned := func(c *envCtx, args []*pnode) *pnode {
		if !strings.Contains(c.name, "ed") && !c.p.display {
			fail(c.pos, "{"+c.name+"} 只能用在块级公式里")
		}
		sep := "align"
		if strings.Contains(c.name, "at") {
			sep = "alignat"
		}
		o := arrayOpts{addJot: true, emptySingleRow: true, colSepType: sep}
		if c.name == "split" {
			o.maxNumCols = 2
		}
		res := parseArray(c.p, o, "display")
		numMaths, numCols := 0, 0
		if len(args) > 0 && args[0] != nil && args[0].typ == "ordgroup" {
			var b strings.Builder
			for _, n := range args[0].body {
				b.WriteString(n.text)
			}
			numMaths, _ = strconv.Atoi(b.String())
			numCols = numMaths * 2
		}
		isAligned := numCols == 0
		for _, row := range res.arr.body {
			for i := 1; i < len(row); i += 2 {
				st := row[i]
				if st.typ == "styling" && len(st.body) > 0 && st.body[0].typ == "ordgroup" {
					og := st.body[0]
					og.body = append([]*pnode{{typ: "ordgroup", mode: c.mode}}, og.body...)
				}
			}
			if !isAligned {
				if numMaths*2 < len(row) {
					fail(c.pos, "一行里的对齐列太多")
				}
			} else if numCols < len(row) {
				numCols = len(row)
			}
		}
		cols := make([]alignSpec, numCols)
		for i := 0; i < numCols; i++ {
			a := "r"
			pre := 0.0
			if i%2 == 1 {
				a = "l"
			} else if i > 0 && isAligned {
				pre = 1
			}
			cols[i] = alignSpec{align: a, pregap: pre, postgap: 0, hasPre: true, hasPost: true}
		}
		res.arr.cols = cols
		if isAligned {
			res.arr.colSepType = "align"
		} else {
			res.arr.colSepType = "alignat"
		}
		return res
	}
	envDef([]string{"align", "align*", "aligned", "split"}, 0, aligned)
	envDef([]string{"alignat", "alignat*", "alignedat"}, 1, aligned)
	envDef([]string{"gathered", "gather", "gather*"}, 0, func(c *envCtx, _ []*pnode) *pnode {
		if (c.name == "gather" || c.name == "gather*") && !c.p.display {
			fail(c.pos, "{"+c.name+"} 只能用在块级公式里")
		}
		return parseArray(c.p, arrayOpts{cols: []alignSpec{{align: "c"}}, addJot: true, colSepType: "gather", emptySingleRow: true}, "display")
	})
	envDef([]string{"equation", "equation*"}, 0, func(c *envCtx, _ []*pnode) *pnode {
		if !c.p.display {
			fail(c.pos, "{"+c.name+"} 只能用在块级公式里")
		}
		return parseArray(c.p, arrayOpts{emptySingleRow: true, singleRow: true, maxNumCols: 1}, "display")
	})
}
