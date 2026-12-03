package tex

import (
	"strconv"
)

// 本文件补 KaTeX 的 functions/def.ts（\def \gdef \edef \xdef \let \futurelet \global \long）、
// genfrac.ts 的 \genfrac 与 \above、html.ts / href.ts 的 \htmlClass 等与 \url、macros.ts 的 \LaTeX \KaTeX 与 \message 类命令。

func init() {
	registerDefs()
	// KaTeX 用度量算出的抬升量：T 的高度减去 scriptstyle 下 A 的高度（0.68333 - 0.7 × 0.68333）
	const raiseA = "0.205em"
	builtinMacros["\\LaTeX"] = "\\textrm{\\html@mathml{L\\kern-.36em\\raisebox{" + raiseA + "}{\\scriptstyle A}\\kern-.15em\\TeX}{LaTeX}}"
	builtinMacros["\\KaTeX"] = "\\textrm{\\html@mathml{K\\kern-.17em\\raisebox{" + raiseA + "}{\\scriptstyle A}\\kern-.15em\\TeX}{KaTeX}}"
}

// globalMap 与 KaTeX 一致：\global 后面的命令换成全局版本。
var globalMap = map[string]string{
	"\\global": "\\global", "\\long": "\\\\globallong", "\\\\globallong": "\\\\globallong",
	"\\def": "\\gdef", "\\gdef": "\\gdef", "\\edef": "\\xdef", "\\xdef": "\\xdef",
	"\\let": "\\\\globallet", "\\futurelet": "\\\\globalfuture",
}

// isBadControlSequence 判断记号能不能当作被定义的命令名。
func isBadControlSequence(name string) bool {
	switch name {
	case "\\", "{", "}", "$", "&", "#", "^", "_", "EOF":
		return true
	}
	return false
}

func internalNode(c *fctx) *pnode { return &pnode{typ: "internal", mode: c.p.mode} }

// letCommand 把 name 定义成 tok 当前的含义（\let）。
func letCommand(p *parser, name string, tok token, global bool) {
	m := p.gullet.macros.get(tok.text)
	if m == nil {
		tok.noexpand = true
		m = &macroDef{tokens: []token{tok}, isToks: true, unexpandable: !p.gullet.isExpandable(tok.text)}
	}
	p.gullet.macros.set(name, m, global)
}

func registerDefs() {
	def([]string{"\\global", "\\long", "\\\\globallong"}, funcSpec{allowedInText: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		c.p.consumeSpaces()
		tok := c.p.fetch()
		g, ok := globalMap[tok.text]
		if !ok {
			fail(tok.pos, c.name+" 后面只能跟 \\def、\\let 等定义命令")
		}
		if c.name == "\\global" || c.name == "\\\\globallong" {
			c.p.next.text = g
		}
		n := c.p.parseFunction(c.breakOn, "")
		if n == nil || n.typ != "internal" {
			fail(tok.pos, c.name+" 后面只能跟 \\def、\\let 等定义命令")
		}
		return n
	}})
	def([]string{"\\def", "\\gdef", "\\edef", "\\xdef"}, funcSpec{allowedInText: true, primitive: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		g := c.p.gullet
		tok := g.popToken()
		name := tok.text
		if isBadControlSequence(name) {
			fail(tok.pos, c.name+" 后面应该是命令名")
		}
		numArgs := 0
		var insert *token
		delims := [][]string{{}}
		for g.future().text != "{" {
			tok = g.popToken()
			switch tok.text {
			case "#":
				if g.future().text == "{" {
					f := g.future()
					insert = &f
					delims[numArgs] = append(delims[numArgs], "{")
				} else {
					tok = g.popToken()
					if len(tok.text) != 1 || tok.text[0] < '1' || tok.text[0] > '9' {
						fail(tok.pos, "宏参数编号不对："+tok.text)
					}
					if int(tok.text[0]-'0') != numArgs+1 {
						fail(tok.pos, "宏参数编号顺序不对："+tok.text)
					}
					numArgs++
					delims = append(delims, []string{})
				}
			case "EOF":
				fail(tok.pos, c.name+" 缺少宏定义")
			default:
				delims[numArgs] = append(delims[numArgs], tok.text)
			}
			if insert != nil {
				break
			}
		}
		toks, _, _ := g.consumeArg(nil)
		if insert != nil {
			// 记号是逆序的：插在下标 0 = 宏体的最右端
			toks = append([]token{*insert}, toks...)
		}
		if c.name == "\\edef" || c.name == "\\xdef" {
			// expandTokens 收逆序、返回正序；宏体存逆序
			toks = reverseTokens(g.expandTokens(toks))
		}
		g.macros.set(name, &macroDef{tokens: toks, numArgs: numArgs, isToks: true, delims: delims}, c.name == globalMap[c.name])
		return internalNode(c)
	}})
	def([]string{"\\let", "\\\\globallet"}, funcSpec{allowedInText: true, primitive: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		g := c.p.gullet
		t := g.popToken()
		if isBadControlSequence(t.text) {
			fail(t.pos, "\\let 后面应该是命令名")
		}
		g.consumeSpaces()
		tok := g.popToken()
		if tok.text == "=" {
			tok = g.popToken()
			if tok.text == " " {
				tok = g.popToken()
			}
		}
		letCommand(c.p, t.text, tok, c.name == "\\\\globallet")
		return internalNode(c)
	}})
	def([]string{"\\futurelet", "\\\\globalfuture"}, funcSpec{allowedInText: true, primitive: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		g := c.p.gullet
		t := g.popToken()
		if isBadControlSequence(t.text) {
			fail(t.pos, "\\futurelet 后面应该是命令名")
		}
		middle := g.popToken()
		tok := g.popToken()
		letCommand(c.p, t.text, tok, c.name == "\\\\globalfuture")
		g.pushToken(tok)
		g.pushToken(middle)
		return internalNode(c)
	}})

	// \genfrac{左括号}{右括号}{线粗}{样式}{分子}{分母}
	def([]string{"\\genfrac"}, funcSpec{numArgs: 6, allowedInArgument: true, argTypes: []string{"math", "math", "size", "text", "math", "math"},
		handler: func(c *fctx, args, _ []*pnode) *pnode {
			n := &pnode{typ: "genfrac", mode: c.p.mode, numer: args[4], denom: args[5]}
			delim := func(a *pnode, family string) string {
				a = normalizeArgument(a)
				if a.typ == "atom" && a.family == family && a.text != "." {
					return a.text
				}
				return ""
			}
			n.leftDelim, n.rightDelim = delim(args[0], "open"), delim(args[1], "close")
			if args[2].isBlank {
				n.hasBarLine = true
			} else {
				bs := args[2].sizeVal
				n.barSize = &bs
				n.hasBarLine = bs.number > 0
			}
			style := ""
			st := args[3]
			if st.typ == "ordgroup" && len(st.body) > 0 {
				st = st.body[0]
			}
			if st.typ == "textord" {
				if i, err := strconv.Atoi(st.text); err == nil && i >= 0 && i < 4 {
					style = [4]string{"display", "text", "script", "scriptscript"}[i]
				}
			}
			if style == "" {
				return n
			}
			return &pnode{typ: "styling", mode: n.mode, style: style, body: []*pnode{n}}
		}})
	// {a \above 2pt b}：中缀分式，带线粗
	def([]string{"\\above"}, funcSpec{numArgs: 1, argTypes: []string{"size"}, infix: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		bs := args[0].sizeVal
		return &pnode{typ: "infix", mode: c.p.mode, replaceWith: "\\\\abovefrac", barSize: &bs}
	}})

	// \htmlClass 等：网页属性在原生界面里没有意义，只排内容（KaTeX 默认不信任时整条变红，这里更宽松）
	def([]string{"\\htmlClass", "\\htmlId", "\\htmlStyle", "\\htmlData"}, funcSpec{numArgs: 2, argTypes: []string{"raw", "original"},
		allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
			return &pnode{typ: "htmlmathml", mode: c.p.mode, body: ordargument(args[1])}
		}})
	// \url{…}：等宽字体显示网址（不做链接）
	def([]string{"\\url"}, funcSpec{numArgs: 1, argTypes: []string{"url"}, allowedInText: true, handler: func(c *fctx, args, _ []*pnode) *pnode {
		var chars []*pnode
		for _, r := range args[0].str {
			s := string(r)
			if s == "~" {
				s = "\\textasciitilde"
			}
			chars = append(chars, &pnode{typ: "textord", mode: modeText, text: s})
		}
		body := &pnode{typ: "text", mode: c.p.mode, font: "\\texttt", body: chars}
		return &pnode{typ: "href", mode: c.p.mode, str: args[0].str, body: []*pnode{body}}
	}})
	// 调试输出命令：读掉参数，不排任何东西
	def([]string{"\\message", "\\errmessage"}, funcSpec{numArgs: 1, argTypes: []string{"raw"}, allowedInText: true,
		handler: func(c *fctx, _, _ []*pnode) *pnode { return internalNode(c) }})
	def([]string{"\\show"}, funcSpec{allowedInText: true, primitive: true, handler: func(c *fctx, _, _ []*pnode) *pnode {
		c.p.gullet.popToken()
		return internalNode(c)
	}})
}

func reverseTokens(t []token) []token {
	out := make([]token, len(t))
	for i := range t {
		out[len(t)-1-i] = t[i]
	}
	return out
}
