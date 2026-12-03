package tex

import (
	"strconv"
	"strings"
)

// 本文件移植自 KaTeX 的 MacroExpander.ts、Namespace.ts 与 macros.ts 里用函数定义的宏。
// 字符串宏由 gen.go 从 KaTeX 源码抽取到 zdata.go 的 builtinMacros。

const maxExpand = 20000 // 宏展开次数上限（防止无限递归）

// macroDef 是宏定义：字符串（按需词法分析）、记号序列或函数。
type macroDef struct {
	str     string
	tokens  []token // 逆序
	numArgs int
	isToks  bool
	fn      func(e *expander) macroResult

	delims       [][]string // \def 的参数分隔符：delims[0] 在第一个参数之前，delims[i] 结束第 i 个参数
	unexpandable bool       // \let 成不可展开的命令
}

// macroResult 是函数宏的结果：字符串或记号序列（逆序）。
type macroResult struct {
	str    string
	tokens []token
	isToks bool
}

// namespace 是带作用域的宏表（{…} 内的定义出组即失效）。
type namespace struct {
	current map[string]*macroDef
	undo    []map[string]*macroDef
}

func (n *namespace) get(name string) *macroDef {
	if m, ok := n.current[name]; ok {
		return m
	}
	if fnMacros[name] != nil {
		return &macroDef{fn: fnMacros[name]}
	}
	if s, ok := builtinMacros[name]; ok {
		return &macroDef{str: s}
	}
	return nil
}

func (n *namespace) has(name string) bool { return n.get(name) != nil }

func (n *namespace) beginGroup() { n.undo = append(n.undo, map[string]*macroDef{}) }

func (n *namespace) endGroup() {
	if len(n.undo) == 0 {
		fail(0, "宏作用域不配对")
	}
	top := n.undo[len(n.undo)-1]
	n.undo = n.undo[:len(n.undo)-1]
	for k, v := range top {
		if v == nil {
			delete(n.current, k)
		} else {
			n.current[k] = v
		}
	}
}

func (n *namespace) endGroups() {
	for len(n.undo) > 0 {
		n.endGroup()
	}
}

// set 定义宏；值为 nil 表示取消定义。global 为真时对所有作用域生效。
func (n *namespace) set(name string, v *macroDef, global bool) {
	if global {
		for _, u := range n.undo {
			delete(u, name)
		}
		if len(n.undo) > 0 {
			n.undo[len(n.undo)-1][name] = v
		}
	} else if len(n.undo) > 0 {
		top := n.undo[len(n.undo)-1]
		if _, ok := top[name]; !ok {
			top[name] = n.current[name]
		}
	}
	if v == nil {
		delete(n.current, name)
	} else {
		n.current[name] = v
	}
}

// expander 是宏展开器（TeX 的「食道」）。
type expander struct {
	lexer      *lexer
	macros     *namespace
	stack      []token // 逆序
	mode       int
	expansions int
	p          *parser
}

func newExpander(input string, mode int) *expander {
	return &expander{lexer: newLexer(input), macros: &namespace{current: map[string]*macroDef{}}, mode: mode}
}

func (e *expander) future() token {
	if len(e.stack) == 0 {
		e.stack = append(e.stack, e.lexer.lex())
	}
	return e.stack[len(e.stack)-1]
}

func (e *expander) popToken() token {
	e.future()
	t := e.stack[len(e.stack)-1]
	e.stack = e.stack[:len(e.stack)-1]
	return t
}

func (e *expander) pushToken(t token)    { e.stack = append(e.stack, t) }
func (e *expander) pushTokens(t []token) { e.stack = append(e.stack, t...) }

func (e *expander) consumeSpaces() {
	for e.future().text == " " {
		e.stack = e.stack[:len(e.stack)-1]
	}
}

// scanArgument 读一个参数并把它压回栈上（前面垫一个 EOF 作为结束标记），返回参数开始处的记号。
func (e *expander) scanArgument(optional bool) *token {
	var start, end token
	var toks []token
	if optional {
		e.consumeSpaces()
		if e.future().text != "[" {
			return nil
		}
		start = e.popToken()
		toks, _, end = e.consumeArg([]string{"]"})
	} else {
		toks, start, end = e.consumeArg(nil)
	}
	e.pushToken(token{text: "EOF", pos: end.pos, end: end.end})
	e.pushTokens(toks)
	return &token{text: "", pos: start.pos, end: end.end}
}

// consumeArg 读一个参数（不展开），返回逆序记号、开始与结束记号。
func (e *expander) consumeArg(delims []string) ([]token, token, token) {
	var toks []token
	delimited := len(delims) > 0
	if !delimited {
		e.consumeSpaces()
	}
	start := e.future()
	var tok token
	depth, match := 0, 0
	for {
		tok = e.popToken()
		toks = append(toks, tok)
		switch tok.text {
		case "{":
			depth++
		case "}":
			depth--
			if depth == -1 {
				fail(tok.pos, "多了一个 }")
			}
		case "EOF":
			want := "}"
			if delimited {
				want = delims[match]
			}
			fail(tok.pos, "参数没有结束，缺少 "+want)
		}
		if delimited {
			if (depth == 0 || (depth == 1 && delims[match] == "{")) && tok.text == delims[match] {
				match++
				if match == len(delims) {
					toks = toks[:len(toks)-match]
					break
				}
			} else {
				match = 0
			}
		}
		if depth == 0 && !delimited {
			break
		}
	}
	if start.text == "{" && len(toks) > 0 && toks[len(toks)-1].text == "}" {
		toks = toks[1 : len(toks)-1]
	}
	for i, j := 0, len(toks)-1; i < j; i, j = i+1, j-1 {
		toks[i], toks[j] = toks[j], toks[i]
	}
	return toks, start, tok
}

func (e *expander) consumeArgs(n int) [][]token {
	args := make([][]token, n)
	for i := 0; i < n; i++ {
		args[i], _, _ = e.consumeArg(nil)
	}
	return args
}

// consumeDelimitedArgs 按 \def 的参数格式读参数（与 KaTeX consumeArgs 带 delimiters 时一致）。
func (e *expander) consumeDelimitedArgs(n int, delims [][]string) [][]token {
	if len(delims) != n+1 {
		fail(0, "宏的参数格式不对")
	}
	for _, d := range delims[0] {
		t := e.popToken()
		if t.text != d {
			fail(t.pos, "宏的用法与定义不符")
		}
	}
	args := make([][]token, n)
	for i := 0; i < n; i++ {
		args[i], _, _ = e.consumeArg(delims[i+1])
	}
	return args
}

func (e *expander) countExpansion(n int) {
	e.expansions += n
	if e.expansions > maxExpand {
		fail(0, "宏展开次数过多（可能是无限递归）")
	}
}

// lexString 把字符串拆成记号（逆序），位置记成 pos。
func lexString(s string, pos int) []token {
	l := newLexer(s)
	var toks []token
	for {
		t := l.lex()
		if t.text == "EOF" {
			break
		}
		t.pos, t.end = pos, pos
		toks = append(toks, t)
	}
	for i, j := 0, len(toks)-1; i < j; i, j = i+1, j-1 {
		toks[i], toks[j] = toks[j], toks[i]
	}
	return toks
}

type expansion struct {
	tokens       []token // 逆序
	numArgs      int
	unexpandable bool
	delims       [][]string
}

func (e *expander) getExpansion(name string, pos int) *expansion {
	def := e.macros.get(name)
	if def == nil {
		return nil
	}
	if len(name) == 1 {
		if c, ok := e.lexer.catcodes[name]; ok && c != 13 {
			return nil
		}
	}
	var str string
	switch {
	case def.fn != nil:
		r := def.fn(e)
		if r.isToks {
			return &expansion{tokens: r.tokens}
		}
		str = r.str
	case def.isToks:
		return &expansion{tokens: def.tokens, numArgs: def.numArgs, unexpandable: def.unexpandable, delims: def.delims}
	default:
		str = def.str
	}
	n := 0
	if strings.Contains(str, "#") {
		stripped := strings.ReplaceAll(str, "##", "")
		for strings.Contains(stripped, "#"+strconv.Itoa(n+1)) {
			n++
		}
	}
	return &expansion{tokens: lexString(str, pos), numArgs: n}
}

// expandOnce 展开栈顶记号一次；不能展开时返回 false。
func (e *expander) expandOnce(expandableOnly bool) bool {
	top := e.popToken()
	name := top.text
	var exp *expansion
	if !top.noexpand {
		exp = e.getExpansion(name, top.pos)
	}
	if exp == nil || (expandableOnly && exp.unexpandable) {
		e.pushToken(top)
		return false
	}
	e.countExpansion(1)
	toks := exp.tokens
	if exp.numArgs > 0 {
		var args [][]token
		if exp.delims != nil {
			args = e.consumeDelimitedArgs(exp.numArgs, exp.delims)
		} else {
			args = e.consumeArgs(exp.numArgs)
		}
		toks = append([]token(nil), toks...)
		for i := len(toks) - 1; i >= 0; i-- {
			if toks[i].text != "#" {
				continue
			}
			if i == 0 {
				fail(top.pos, "宏定义末尾的 # 不完整")
			}
			i--
			next := toks[i]
			if next.text == "#" {
				toks = append(toks[:i+1], toks[i+2:]...)
			} else if len(next.text) == 1 && next.text[0] >= '1' && next.text[0] <= '9' {
				a := args[next.text[0]-'1']
				nt := make([]token, 0, len(toks)+len(a))
				nt = append(nt, toks[:i]...)
				nt = append(nt, a...)
				nt = append(nt, toks[i+2:]...)
				toks = nt
			} else {
				fail(top.pos, "宏参数编号不对")
			}
		}
	}
	e.pushTokens(toks)
	return true
}

func (e *expander) expandAfterFuture() token {
	e.expandOnce(false)
	return e.future()
}

func (e *expander) expandNextToken() token {
	for {
		if !e.expandOnce(false) {
			t := e.stack[len(e.stack)-1]
			e.stack = e.stack[:len(e.stack)-1]
			if t.treatAsRelax {
				t.text = "\\relax"
			}
			return t
		}
	}
}

func (e *expander) expandTokens(toks []token) []token {
	var out []token
	old := len(e.stack)
	e.pushTokens(toks)
	for len(e.stack) > old {
		if !e.expandOnce(true) {
			t := e.stack[len(e.stack)-1]
			e.stack = e.stack[:len(e.stack)-1]
			t.noexpand, t.treatAsRelax = false, false
			out = append(out, t)
		}
	}
	e.countExpansion(len(out))
	return out
}

func (e *expander) expandMacroAsText(name string) (string, bool) {
	if !e.macros.has(name) {
		return "", false
	}
	toks := e.expandTokens([]token{{text: name}})
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.text)
	}
	return b.String(), true
}

func (e *expander) isDefined(name string) bool {
	if e.macros.has(name) {
		return true
	}
	if _, ok := functions[name]; ok {
		return true
	}
	if _, ok := symbolsOf(modeMath)[name]; ok {
		return true
	}
	if _, ok := symbolsOf(modeText)[name]; ok {
		return true
	}
	return implicitCommands[name]
}

func (e *expander) isExpandable(name string) bool {
	if m := e.macros.get(name); m != nil {
		return true
	}
	if f, ok := functions[name]; ok {
		return !f.primitive
	}
	return false
}

var implicitCommands = map[string]bool{"^": true, "_": true, "\\limits": true, "\\nolimits": true}

func toksResult(t []token) macroResult { return macroResult{tokens: t, isToks: true} }

var fnMacros map[string]func(e *expander) macroResult

func init() {
	fnMacros = map[string]func(e *expander) macroResult{
		"\\noexpand": func(e *expander) macroResult {
			t := e.popToken()
			if e.isExpandable(t.text) {
				t.noexpand = true
				t.treatAsRelax = true
			}
			return toksResult([]token{t})
		},
		"\\expandafter": func(e *expander) macroResult {
			t := e.popToken()
			e.expandOnce(true)
			return toksResult([]token{t})
		},
		"\\@firstoftwo":  func(e *expander) macroResult { return toksResult(e.consumeArgs(2)[0]) },
		"\\@secondoftwo": func(e *expander) macroResult { return toksResult(e.consumeArgs(2)[1]) },
		"\\@ifnextchar": func(e *expander) macroResult {
			args := e.consumeArgs(3)
			e.consumeSpaces()
			next := e.future()
			if len(args[0]) == 1 && args[0][0].text == next.text {
				return toksResult(args[1])
			}
			return toksResult(args[2])
		},
		"\\TextOrMath": func(e *expander) macroResult {
			args := e.consumeArgs(2)
			if e.mode == modeText {
				return toksResult(args[0])
			}
			return toksResult(args[1])
		},
		"\\char": func(e *expander) macroResult {
			t := e.popToken()
			base := 0
			number := 0
			switch t.text {
			case "'":
				base = 8
				t = e.popToken()
			case "\"":
				base = 16
				t = e.popToken()
			case "`":
				t = e.popToken()
				if strings.HasPrefix(t.text, "\\") && len(t.text) > 1 {
					number = int(firstRune(t.text[1:]))
				} else if t.text == "EOF" {
					fail(t.pos, "\\char` 缺少参数")
				} else {
					number = int(firstRune(t.text))
				}
			default:
				base = 10
			}
			if base > 0 {
				d, ok := digitValue(t.text)
				if !ok || d >= base {
					fail(t.pos, "\\char 的数字不对："+t.text)
				}
				number = d
				for {
					d, ok := digitValue(e.future().text)
					if !ok || d >= base {
						break
					}
					number = number*base + d
					if number > 0x10ffff {
						fail(t.pos, "\\char 的码点太大")
					}
					e.popToken()
				}
			}
			return macroResult{str: "\\@char{" + strconv.Itoa(number) + "}"}
		},
		"\\tag@literal": func(e *expander) macroResult {
			if e.macros.get("\\df@tag") != nil {
				fail(0, "一条公式只能有一个 \\tag")
			}
			return macroResult{str: "\\gdef\\df@tag{\\text{#1}}"}
		},
		"\\newcommand":     func(e *expander) macroResult { return newcommand(e, false, true, false) },
		"\\renewcommand":   func(e *expander) macroResult { return newcommand(e, true, false, false) },
		"\\providecommand": func(e *expander) macroResult { return newcommand(e, true, true, true) },
		"\\dots": func(e *expander) macroResult {
			the := "\\dotso"
			next := e.expandAfterFuture().text
			if d, ok := dotsByToken[next]; ok {
				the = d
			} else if strings.HasPrefix(next, "\\not") {
				the = "\\dotsb"
			} else if s, ok := symbolsOf(modeMath)[next]; ok && (s.group == "bin" || s.group == "rel") {
				the = "\\dotsb"
			}
			return macroResult{str: the}
		},
		"\\dotso": func(e *expander) macroResult {
			if spaceAfterDots[e.future().text] {
				return macroResult{str: "\\ldots\\,"}
			}
			return macroResult{str: "\\ldots"}
		},
		"\\dotsc": func(e *expander) macroResult {
			n := e.future().text
			if spaceAfterDots[n] && n != "," {
				return macroResult{str: "\\ldots\\,"}
			}
			return macroResult{str: "\\ldots"}
		},
		"\\cdots": func(e *expander) macroResult {
			if spaceAfterDots[e.future().text] {
				return macroResult{str: "\\@cdots\\,"}
			}
			return macroResult{str: "\\@cdots"}
		},
	}
}

func digitValue(s string) (int, bool) {
	if len(s) != 1 {
		return 0, false
	}
	c := s[0]
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0'), true
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10, true
	}
	return 0, false
}

func newcommand(e *expander, existsOK, nonexistsOK, skipIfExists bool) macroResult {
	arg, _, _ := e.consumeArg(nil)
	if len(arg) != 1 {
		fail(0, "\\newcommand 的第一个参数必须是命令名")
	}
	name := arg[0].text
	exists := e.isDefined(name)
	if exists && !existsOK {
		fail(arg[0].pos, "\\newcommand{"+name+"} 不能重新定义已有命令，请用 \\renewcommand")
	}
	if !exists && !nonexistsOK {
		fail(arg[0].pos, "\\renewcommand{"+name+"} 的命令还不存在，请用 \\newcommand")
	}
	numArgs := 0
	arg, _, _ = e.consumeArg(nil)
	if len(arg) == 1 && arg[0].text == "[" {
		var b strings.Builder
		t := e.expandNextToken()
		for t.text != "]" && t.text != "EOF" {
			b.WriteString(t.text)
			t = e.expandNextToken()
		}
		n, err := strconv.Atoi(strings.TrimSpace(b.String()))
		if err != nil || n < 0 || n > 9 {
			fail(t.pos, "参数个数不对："+b.String())
		}
		numArgs = n
		arg, _, _ = e.consumeArg(nil)
	}
	if !(exists && skipIfExists) {
		e.macros.set(name, &macroDef{tokens: arg, numArgs: numArgs, isToks: true}, false)
	}
	return macroResult{str: ""}
}

var dotsByToken = map[string]string{
	",": "\\dotsc", "\\not": "\\dotsb", "+": "\\dotsb", "=": "\\dotsb", "<": "\\dotsb", ">": "\\dotsb", "-": "\\dotsb",
	"*": "\\dotsb", ":": "\\dotsb", "\\DOTSB": "\\dotsb", "\\coprod": "\\dotsb", "\\bigvee": "\\dotsb", "\\bigwedge": "\\dotsb",
	"\\biguplus": "\\dotsb", "\\bigcap": "\\dotsb", "\\bigcup": "\\dotsb", "\\prod": "\\dotsb", "\\sum": "\\dotsb",
	"\\bigotimes": "\\dotsb", "\\bigoplus": "\\dotsb", "\\bigodot": "\\dotsb", "\\bigsqcup": "\\dotsb", "\\And": "\\dotsb",
	"\\longrightarrow": "\\dotsb", "\\Longrightarrow": "\\dotsb", "\\longleftarrow": "\\dotsb", "\\Longleftarrow": "\\dotsb",
	"\\longleftrightarrow": "\\dotsb", "\\Longleftrightarrow": "\\dotsb", "\\mapsto": "\\dotsb", "\\longmapsto": "\\dotsb",
	"\\hookrightarrow": "\\dotsb", "\\doteq": "\\dotsb", "\\mathbin": "\\dotsb", "\\mathrel": "\\dotsb", "\\relbar": "\\dotsb",
	"\\Relbar": "\\dotsb", "\\xrightarrow": "\\dotsb", "\\xleftarrow": "\\dotsb", "\\DOTSI": "\\dotsi", "\\int": "\\dotsi",
	"\\oint": "\\dotsi", "\\iint": "\\dotsi", "\\iiint": "\\dotsi", "\\iiiint": "\\dotsi", "\\idotsint": "\\dotsi",
	"\\DOTSX": "\\dotsx",
}

var spaceAfterDots = map[string]bool{
	")": true, "]": true, "\\rbrack": true, "\\}": true, "\\rbrace": true, "\\rangle": true, "\\rceil": true,
	"\\rfloor": true, "\\rgroup": true, "\\rmoustache": true, "\\right": true, "\\bigr": true, "\\biggr": true,
	"\\Bigr": true, "\\Biggr": true, "$": true, ";": true, ".": true, ",": true,
}
