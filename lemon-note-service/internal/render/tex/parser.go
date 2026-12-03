package tex

import (
	"strconv"
	"strings"
	"time"
)

// 本文件移植自 KaTeX 的 Parser.ts：把公式源码解析成语法树（pnode）。

// pnode 是语法树节点（KaTeX 的 ParseNode），各类型用到的字段见注释。
type pnode struct {
	typ  string
	mode int
	pos  int // 源码位置（字节偏移）

	text   string // mathord / textord / atom / spacing / op-token / accent-token / verb
	family string // atom：bin rel open close punct inner

	body                     []*pnode
	base, sup, sub           *pnode
	numer, denom, index      *pnode
	below                    *pnode
	label                    string // accent / accentUnder / horizBrace / xArrow / enclose
	isStretchy, isShifty     bool
	isOver                   bool
	continued, hasBarLine    bool
	leftDelim, rightDelim    string // genfrac："" 表示无
	name                     string // op / environment
	limits, alwaysHandle     bool
	symbol, suppressShift    bool
	left, right, rightColor  string // leftright
	size                     int    // delimsizing / sizing
	mclass                   string // delimsizing / mclass / pmb
	delim                    string // delimsizing / middle / leftright-right
	color                    string // color / color-token / leftright-right
	style                    string // styling
	resetFont                bool
	font                     string // font / text
	dim                      measurement
	ruleW, ruleH             measurement
	shift                    *measurement
	arr                      *arrayData
	smashHeight, smashDepth  bool
	alignment                string // lap
	bg, border               string // enclose
	replaceWith              string // infix
	choices                  [4][]*pnode
	newLine                  bool // cr
	crSize                   *measurement
	barSize                  *measurement // genfrac：\genfrac / \above 指定的分数线粗
	sizeVal                  measurement // size
	isBlank                  bool
	str                      string // raw / url
	isCharBox                bool   // mclass
	hasCharBoxSet            bool
	semisimple               bool
	star                     bool // verb
}

// arrayData 是数组环境的数据（KaTeX array 节点）。
type arrayData struct {
	body             [][]*pnode
	cols             []alignSpec
	rowGaps          []*measurement
	hLinesBeforeRow  [][]bool
	addJot           bool
	arraystretch     float64
	hskipBeforeAfter bool
	colSepType       string // align / alignat / gather / small / CD
}

type alignSpec struct {
	separator         string // "|" 或 ":"，空表示列
	align             string
	pregap, postgap   float64
	hasPre, hasPost   bool
}

const errColor = "\x00error" // 不认识的命令的颜色，渲染时换成主题的危险色

type parser struct {
	mode           int
	gullet         *expander
	leftrightDepth int
	next           *token
	display        bool
	depth          int
	deadline       time.Time // 超时保护（零值表示不限）
	ticks          int
}

const maxDepth = 120 // 分组嵌套深度上限

func newParser(input string, display bool) *parser {
	p := &parser{mode: modeMath, display: display}
	p.gullet = newExpander(input, modeMath)
	p.gullet.p = p
	return p
}

func (p *parser) enter() {
	p.depth++
	if p.depth > maxDepth {
		fail(p.fetch().pos, "公式嵌套太深")
	}
}

func (p *parser) leave() { p.depth-- }

func (p *parser) expect(text string, consume bool) {
	if p.fetch().text != text {
		got := p.fetch().text
		if got == "EOF" {
			got = "结尾"
		}
		if text == "EOF" {
			fail(p.fetch().pos, "多余的 "+got)
		}
		fail(p.fetch().pos, "这里应该是 "+text+"，实际是 "+got)
	}
	if consume {
		p.consume()
	}
}

func (p *parser) consume() { p.next = nil }

func (p *parser) fetch() token {
	if p.next == nil {
		p.ticks++
		if p.ticks&1023 == 0 && !p.deadline.IsZero() && time.Now().After(p.deadline) {
			fail(0, "公式太复杂，排版超时")
		}
		t := p.gullet.expandNextToken()
		p.next = &t
	}
	return *p.next
}

func (p *parser) switchMode(m int) {
	p.mode = m
	p.gullet.mode = m
}

func (p *parser) parse() []*pnode {
	p.gullet.macros.beginGroup()
	defer p.gullet.macros.endGroups()
	body := p.parseExpression(false, "")
	p.expect("EOF", true)
	return body
}

func (p *parser) subparse(toks []token) []*pnode {
	old := p.next
	p.consume()
	p.gullet.pushToken(token{text: "}"})
	p.gullet.pushTokens(toks)
	body := p.parseExpression(false, "")
	p.expect("}", true)
	p.next = old
	return body
}

var endOfExpression = map[string]bool{"}": true, "\\endgroup": true, "\\end": true, "\\right": true, "&": true}

func (p *parser) parseExpression(breakOnInfix bool, breakOn string) []*pnode {
	p.enter()
	defer p.leave()
	var body []*pnode
	for {
		if p.mode == modeMath {
			p.consumeSpaces()
		}
		lex := p.fetch()
		if endOfExpression[lex.text] {
			break
		}
		if breakOn != "" && lex.text == breakOn {
			break
		}
		if breakOnInfix {
			if f, ok := functions[lex.text]; ok && f.infix {
				break
			}
		}
		atom := p.parseAtom(breakOn)
		if atom == nil {
			break
		}
		if atom.typ == "internal" {
			continue
		}
		body = append(body, atom)
		if len(body) > 20000 {
			fail(lex.pos, "公式太长")
		}
	}
	if p.mode == modeText {
		body = formLigatures(body)
	}
	return p.handleInfixNodes(body)
}

func (p *parser) handleInfixNodes(body []*pnode) []*pnode {
	over := -1
	var fn string
	for i, n := range body {
		if n.typ == "infix" {
			if over != -1 {
				fail(n.pos, "一个分组里只能有一个 \\over 类命令")
			}
			over = i
			fn = n.replaceWith
		}
	}
	if over == -1 {
		return body
	}
	overNode := body[over]
	numerBody := body[:over]
	denomBody := body[over+1:]
	var numer, denom *pnode
	if len(numerBody) == 1 && numerBody[0].typ == "ordgroup" {
		numer = numerBody[0]
	} else {
		numer = &pnode{typ: "ordgroup", mode: p.mode, body: numerBody}
	}
	if len(denomBody) == 1 && denomBody[0].typ == "ordgroup" {
		denom = denomBody[0]
	} else {
		denom = &pnode{typ: "ordgroup", mode: p.mode, body: denomBody}
	}
	if fn == "\\\\abovefrac" {
		bs := overNode.barSize
		return []*pnode{{typ: "genfrac", mode: p.mode, numer: numer, denom: denom, hasBarLine: bs != nil && bs.number > 0, barSize: bs, pos: overNode.pos}}
	}
	return []*pnode{p.callFunction(fn, []*pnode{numer, denom}, nil, token{pos: overNode.pos}, "")}
}

func (p *parser) handleSupSubscript(name string) *pnode {
	sym := p.fetch()
	p.consume()
	p.consumeSpaces()
	var g *pnode
	for {
		g = p.parseGroup(name, "")
		if g == nil || g.typ != "internal" {
			break
		}
	}
	if g == nil {
		fail(sym.pos, sym.text+" 后面缺少内容")
	}
	return g
}

func (p *parser) formatUnsupportedCmd(text string, pos int) *pnode {
	var ords []*pnode
	for _, r := range text {
		ords = append(ords, &pnode{typ: "textord", mode: modeText, text: string(r), pos: pos})
	}
	t := &pnode{typ: "text", mode: p.mode, body: ords, pos: pos}
	return &pnode{typ: "color", mode: p.mode, color: errColor, body: []*pnode{t}, pos: pos}
}

func (p *parser) parseAtom(breakOn string) *pnode {
	base := p.parseGroup("atom", breakOn)
	if base != nil && base.typ == "internal" {
		return base
	}
	if p.mode == modeText {
		return base
	}
	var sup, sub *pnode
	pos := p.fetch().pos
	if base != nil {
		pos = base.pos
	}
	for {
		p.consumeSpaces()
		lex := p.fetch()
		switch {
		case lex.text == "\\limits" || lex.text == "\\nolimits":
			if base != nil && base.typ == "op" {
				base.limits = lex.text == "\\limits"
				base.alwaysHandle = true
			} else if base != nil && base.typ == "operatorname" {
				if base.alwaysHandle {
					base.limits = lex.text == "\\limits"
				}
			} else {
				fail(lex.pos, "\\limits / \\nolimits 只能跟在运算符后面")
			}
			p.consume()
			continue
		case lex.text == "^":
			if sup != nil {
				fail(lex.pos, "上标重复")
			}
			sup = p.handleSupSubscript("superscript")
			continue
		case lex.text == "_":
			if sub != nil {
				fail(lex.pos, "下标重复")
			}
			sub = p.handleSupSubscript("subscript")
			continue
		case lex.text == "'":
			if sup != nil {
				fail(lex.pos, "上标重复")
			}
			prime := &pnode{typ: "textord", mode: p.mode, text: "\\prime", pos: lex.pos}
			primes := []*pnode{prime}
			p.consume()
			for p.fetch().text == "'" {
				primes = append(primes, prime)
				p.consume()
			}
			if p.fetch().text == "^" {
				primes = append(primes, p.handleSupSubscript("superscript"))
			}
			sup = &pnode{typ: "ordgroup", mode: p.mode, body: primes, pos: lex.pos}
			continue
		}
		break
	}
	if sup != nil || sub != nil {
		return &pnode{typ: "supsub", mode: p.mode, base: base, sup: sup, sub: sub, pos: pos}
	}
	return base
}

func (p *parser) parseFunction(breakOn, name string) *pnode {
	tok := p.fetch()
	f, ok := functions[tok.text]
	if !ok {
		return nil
	}
	p.consume()
	if name != "" && name != "atom" && !f.allowedInArgument {
		fail(tok.pos, "命令 "+tok.text+" 不能直接作为参数，请加花括号")
	} else if p.mode == modeText && !f.allowedInText {
		fail(tok.pos, "命令 "+tok.text+" 不能用在文本里")
	} else if p.mode == modeMath && f.notInMath {
		fail(tok.pos, "命令 "+tok.text+" 不能用在公式里")
	}
	args, opt := p.parseArguments(tok.text, f.numArgs, f.numOptArgs, f.argTypes, f.primitive, f.isSqrt)
	return p.callFunction(tok.text, args, opt, tok, breakOn)
}

func (p *parser) callFunction(name string, args, opt []*pnode, tok token, breakOn string) *pnode {
	f, ok := functions[name]
	if !ok || f.handler == nil {
		fail(tok.pos, "没有命令 "+name+" 的实现")
	}
	n := f.handler(&fctx{p: p, name: name, tok: tok, breakOn: breakOn}, args, opt)
	if n != nil && n.pos == 0 {
		n.pos = tok.pos
	}
	return n
}

func (p *parser) parseArguments(fn string, numArgs, numOpt int, argTypes []string, primitive, isSqrt bool) ([]*pnode, []*pnode) {
	total := numArgs + numOpt
	if total == 0 {
		return nil, nil
	}
	var args, opt []*pnode
	for i := 0; i < total; i++ {
		at := ""
		if i < len(argTypes) {
			at = argTypes[i]
		}
		optional := i < numOpt
		if (primitive && at == "") || (isSqrt && i == 1 && len(opt) > 0 && opt[0] == nil) {
			at = "primitive"
		}
		a := p.parseGroupOfType("argument to '"+fn+"'", at, optional)
		if optional {
			opt = append(opt, a)
		} else if a != nil {
			args = append(args, a)
		} else {
			fail(p.fetch().pos, fn+" 缺少参数")
		}
	}
	return args, opt
}

func (p *parser) parseGroupOfType(name, typ string, optional bool) *pnode {
	switch typ {
	case "color":
		return p.parseColorGroup(optional)
	case "size":
		return p.parseSizeGroup(optional)
	case "url":
		return p.parseURLGroup(optional)
	case "math", "text":
		m := modeMath
		if typ == "text" {
			m = modeText
		}
		return p.parseArgumentGroup(optional, m, true)
	case "hbox":
		g := p.parseArgumentGroup(optional, modeText, true)
		if g == nil {
			return nil
		}
		return &pnode{typ: "styling", mode: g.mode, body: []*pnode{g}, style: "text", resetFont: true, pos: g.pos}
	case "raw":
		t := p.parseStringGroup(optional)
		if t == nil {
			return nil
		}
		return &pnode{typ: "raw", mode: modeText, str: t.text, pos: t.pos}
	case "primitive":
		if optional {
			fail(p.fetch().pos, "原语参数不能是可选的")
		}
		g := p.parseGroup(name, "")
		if g == nil {
			fail(p.fetch().pos, "缺少参数")
		}
		return g
	}
	return p.parseArgumentGroup(optional, 0, false)
}

func (p *parser) consumeSpaces() {
	for p.fetch().text == " " {
		p.consume()
	}
}

func (p *parser) parseStringGroup(optional bool) *token {
	at := p.gullet.scanArgument(optional)
	if at == nil {
		return nil
	}
	var b strings.Builder
	for {
		t := p.fetch()
		if t.text == "EOF" {
			break
		}
		b.WriteString(t.text)
		p.consume()
	}
	p.consume()
	at.text = b.String()
	return at
}

func (p *parser) parseRegexGroup(ok func(string) bool, what string) *token {
	first := p.fetch()
	last := first
	str := ""
	for {
		t := p.fetch()
		if t.text == "EOF" || !ok(str+t.text) {
			break
		}
		last = t
		str += t.text
		p.consume()
	}
	if str == "" {
		fail(first.pos, "无效的"+what+"："+first.text)
	}
	return &token{text: str, pos: first.pos, end: last.end}
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func validColor(s string) bool {
	all := func(s string, f func(byte) bool) bool {
		for i := 0; i < len(s); i++ {
			if !f(s[i]) {
				return false
			}
		}
		return true
	}
	if strings.HasPrefix(s, "#") {
		h := s[1:]
		return (len(h) == 3 || len(h) == 4 || len(h) == 6 || len(h) == 8) && all(h, isHex)
	}
	if len(s) == 6 && all(s, isHex) {
		return true
	}
	return s != "" && all(s, func(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' })
}

func (p *parser) parseColorGroup(optional bool) *pnode {
	t := p.parseStringGroup(optional)
	if t == nil {
		return nil
	}
	c := strings.TrimSpace(t.text)
	if !validColor(c) {
		fail(t.pos, "无效的颜色："+t.text)
	}
	if len(c) == 6 && !strings.HasPrefix(c, "#") {
		allHex := true
		for i := 0; i < 6; i++ {
			allHex = allHex && isHex(c[i])
		}
		if allHex {
			c = "#" + c
		}
	}
	return &pnode{typ: "color-token", mode: p.mode, color: c, pos: t.pos}
}

// sizePrefixOK 与 KaTeX 的 /^[-+]? *(?:$|\d+|\d+\.\d*|\.\d*) *[a-z]{0,2} *$/ 一致。
func sizePrefixOK(s string) bool {
	i := 0
	if i < len(s) && (s[i] == '-' || s[i] == '+') {
		i++
	}
	for i < len(s) && s[i] == ' ' {
		i++
	}
	d := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		d++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	}
	for i < len(s) && s[i] == ' ' {
		i++
	}
	l := 0
	for i < len(s) && s[i] >= 'a' && s[i] <= 'z' && l < 2 {
		i++
		l++
	}
	for i < len(s) && s[i] == ' ' {
		i++
	}
	return i == len(s)
}

// parseMeasurement 与 KaTeX 的 /([-+]?) *(\d+(?:\.\d*)?|\.\d+) *([a-z]{2})/ 一致。
func parseMeasurement(s string) (measurement, bool) {
	for start := 0; start < len(s); start++ {
		i := start
		sign := 1.0
		if s[i] == '-' || s[i] == '+' {
			if s[i] == '-' {
				sign = -1
			}
			i++
		}
		for i < len(s) && s[i] == ' ' {
			i++
		}
		j := i
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j < len(s) && s[j] == '.' {
			k := j + 1
			for k < len(s) && s[k] >= '0' && s[k] <= '9' {
				k++
			}
			if j == i && k == j+1 {
				continue
			}
			j = k
		} else if j == i {
			continue
		}
		num, err := strconv.ParseFloat(s[i:j], 64)
		if err != nil {
			continue
		}
		k := j
		for k < len(s) && s[k] == ' ' {
			k++
		}
		if k+2 <= len(s) && s[k] >= 'a' && s[k] <= 'z' && s[k+1] >= 'a' && s[k+1] <= 'z' {
			return measurement{number: sign * num, unit: s[k : k+2]}, true
		}
	}
	return measurement{}, false
}

func (p *parser) parseSizeGroup(optional bool) *pnode {
	var t *token
	blank := false
	p.gullet.consumeSpaces()
	if !optional && p.gullet.future().text != "{" {
		t = p.parseRegexGroup(sizePrefixOK, "长度")
	} else {
		t = p.parseStringGroup(optional)
	}
	if t == nil {
		return nil
	}
	if !optional && t.text == "" {
		t.text = "0pt"
		blank = true
	}
	m, ok := parseMeasurement(t.text)
	if !ok {
		fail(t.pos, "无效的长度："+t.text)
	}
	if !validUnit(m.unit) {
		fail(t.pos, "无效的单位："+m.unit)
	}
	return &pnode{typ: "size", mode: p.mode, sizeVal: m, isBlank: blank, pos: t.pos}
}

func (p *parser) parseURLGroup(optional bool) *pnode {
	p.gullet.lexer.catcodes["%"] = 13
	p.gullet.lexer.catcodes["~"] = 12
	t := p.parseStringGroup(optional)
	p.gullet.lexer.catcodes["%"] = 14
	p.gullet.lexer.catcodes["~"] = 13
	if t == nil {
		return nil
	}
	return &pnode{typ: "url", mode: p.mode, str: t.text, pos: t.pos}
}

func (p *parser) parseArgumentGroup(optional bool, mode int, setMode bool) *pnode {
	at := p.gullet.scanArgument(optional)
	if at == nil {
		return nil
	}
	outer := p.mode
	if setMode {
		p.switchMode(mode)
	}
	p.gullet.macros.beginGroup()
	expr := p.parseExpression(false, "EOF")
	p.expect("EOF", true)
	p.gullet.macros.endGroup()
	res := &pnode{typ: "ordgroup", mode: p.mode, body: expr, pos: at.pos}
	if setMode {
		p.switchMode(outer)
	}
	return res
}

func (p *parser) parseGroup(name, breakOn string) *pnode {
	p.enter()
	defer p.leave()
	first := p.fetch()
	text := first.text
	if text == "{" || text == "\\begingroup" {
		p.consume()
		end := "}"
		if text == "\\begingroup" {
			end = "\\endgroup"
		}
		p.gullet.macros.beginGroup()
		expr := p.parseExpression(false, end)
		if p.fetch().text != end {
			fail(first.pos, "缺少与 "+text+" 配对的 "+end)
		}
		p.consume()
		p.gullet.macros.endGroup()
		return &pnode{typ: "ordgroup", mode: p.mode, body: expr, pos: first.pos, semisimple: text == "\\begingroup"}
	}
	res := p.parseFunction(breakOn, name)
	if res == nil {
		res = p.parseSymbol()
	}
	if res == nil && strings.HasPrefix(text, "\\") && !implicitCommands[text] {
		res = p.formatUnsupportedCmd(text, first.pos)
		p.consume()
	}
	return res
}

func formLigatures(g []*pnode) []*pnode {
	n := len(g) - 1
	for i := 0; i < n; i++ {
		a := g[i]
		if a.typ != "textord" {
			continue
		}
		v := a.text
		next := g[i+1]
		if next == nil || next.typ != "textord" {
			continue
		}
		if v == "-" && next.text == "-" {
			if i+1 < n && g[i+2] != nil && g[i+2].typ == "textord" && g[i+2].text == "-" {
				nn := &pnode{typ: "textord", mode: modeText, text: "---", pos: a.pos}
				g = append(g[:i], append([]*pnode{nn}, g[i+3:]...)...)
				n -= 2
			} else {
				nn := &pnode{typ: "textord", mode: modeText, text: "--", pos: a.pos}
				g = append(g[:i], append([]*pnode{nn}, g[i+2:]...)...)
				n--
			}
		}
		if (v == "'" || v == "`") && next.text == v {
			nn := &pnode{typ: "textord", mode: modeText, text: v + v, pos: a.pos}
			g = append(g[:i], append([]*pnode{nn}, g[i+2:]...)...)
			n--
		}
	}
	return g
}

var unicodeAccents = map[rune][2]string{ // 文本模式命令、数学模式命令
	'́': {"\\'", "\\acute"}, '̀': {"\\`", "\\grave"}, '̈': {"\\\"", "\\ddot"}, '̃': {"\\~", "\\tilde"},
	'̄': {"\\=", "\\bar"}, '̆': {"\\u", "\\breve"}, '̌': {"\\v", "\\check"}, '̂': {"\\^", "\\hat"},
	'̇': {"\\.", "\\dot"}, '̊': {"\\r", "\\mathring"}, '̋': {"\\H", ""}, '̧': {"\\c", ""},
}

func isAtomGroup(g string) bool {
	switch g {
	case "bin", "close", "inner", "open", "punct", "rel":
		return true
	}
	return false
}

func (p *parser) parseSymbol() *pnode {
	nuc := p.fetch()
	text := nuc.text
	if strings.HasPrefix(text, "\\verb") && len(text) > 5 && !isLetterAt(text[5]) {
		p.consume()
		arg := text[5:]
		star := strings.HasPrefix(arg, "*")
		if star {
			arg = arg[1:]
		}
		if len(arg) < 2 {
			fail(nuc.pos, "\\verb 的格式不对")
		}
		r := firstRune(arg)
		arg = arg[len(string(r)) : len(arg)-len(string(r))]
		return &pnode{typ: "verb", mode: modeText, str: arg, star: star, pos: nuc.pos}
	}
	// 结尾的组合附加符号拆成重音
	var accents []rune
	for {
		if len(text) == 0 {
			break
		}
		r, sz := lastRune(text)
		if !isCombining(r) || len(text) == sz {
			break
		}
		accents = append([]rune{r}, accents...)
		text = text[:len(text)-sz]
	}
	if len(accents) > 0 {
		if text == "i" {
			text = "ı"
		} else if text == "j" {
			text = "ȷ"
		}
	}
	var sym *pnode
	if s, ok := symbolsOf(p.mode)[text]; ok {
		if isAtomGroup(s.group) {
			sym = &pnode{typ: "atom", mode: p.mode, family: s.group, text: text, pos: nuc.pos}
		} else {
			sym = &pnode{typ: s.group, mode: p.mode, text: text, pos: nuc.pos}
		}
	} else if text != "" && firstRune(text) >= 0x80 {
		sym = &pnode{typ: "textord", mode: modeText, text: text, pos: nuc.pos}
	} else {
		return nil
	}
	p.consume()
	for _, a := range accents {
		cmd, ok := unicodeAccents[a]
		if !ok {
			fail(nuc.pos, "不认识的重音符号")
		}
		c := cmd[1]
		if p.mode == modeText || c == "" {
			c = cmd[0]
		}
		sym = &pnode{typ: "accent", mode: p.mode, label: c, isShifty: true, base: sym, pos: nuc.pos}
	}
	return sym
}

func lastRune(s string) (rune, int) {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i]&0xC0 != 0x80 {
			r := []rune(s[i:])
			if len(r) == 0 {
				return 0, 1
			}
			return r[0], len(s) - i
		}
	}
	return 0, 1
}
