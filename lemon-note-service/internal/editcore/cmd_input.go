package editcore

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// InputTriggers 是会触发快捷输入的字符：界面输入这些字符时走 edit.apply 的 input 命令，其余字符本地直接输入。
var InputTriggers = []string{" ", "*", "_", "~", "`", "$", "-", " "}

type inputArgs struct {
	Text  string `json:"text"`
	Rules *bool  `json:"rules"`
}

// cmdInput 在选区处输入文字（替换选中部分），然后按网页版（TipTap）与 Notion 的规则做快捷输入：
//
// 行首（光标前的文字恰好是）：
//
//	# / ## / ###  + 空格  → 一 / 二 / 三级标题（段落或标题里都可以）
//	- / * / +     + 空格  → 无序列表
//	1. （任意数字）+ 空格  → 有序列表（数字不是 1 时作为起始编号）
//	[] / [ ] / [x] + 空格 → 待办（[x] 为已完成）
//	> 或 "        + 空格  → 引用
//	>>            + 空格  → 折叠块
//	```语言       + 空格  → 代码块（行内剩余文字成为代码）
//	$$            + 空格  → 公式块（行内剩余文字成为公式）
//	--- / ___ + 空格 / *** + 空格 → 分隔线（插在当前块上面）
//
// 行内（输入闭合符时）：**粗体** __粗体__ *斜体* _斜体_ ~~删除线~~ ~删除线~ `代码` $公式$；
// 输入空格时把前面的网址自动加上链接。
//
// 列表项的第一行、表格单元格里只认标题以外的行内规则（与网页版相同：列表项第一个子节点必须是段落）。
// 光标挨着行内代码时不触发任何规则。触发的规则名放在结果的 rule 里。
func cmdInput(e *ed, raw json.RawMessage) error {
	var args inputArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	n := e.at(p)
	cs, k := deleteRange(cs, a, h)
	ms := e.typingMarks(cs, k)
	var ins []cell
	if n.Type == tCodeBlock {
		ins = textCells(strings.ReplaceAll(args.Text, "\r", ""), nil)
	} else {
		ins = textCellsInline(args.Text, ms)
	}
	cs = spliceCells(cs, k, k, ins...)
	k += len(ins)
	rules := args.Rules == nil || *args.Rules
	if rules && n.Type != tCodeBlock && args.Text != "" && !nearCode(cs, k-len(ins), k) {
		if e.blockRule(p, cs, k) {
			return nil
		}
		if ncs, nk, rule, mark := inlineRule(cs, k); rule != "" {
			e.writeSel(p, ncs, nk, nk)
			e.selSet = true
			e.res.Rule = rule
			left := withoutMark(marksBefore(ncs, nk), mark)
			if left == nil {
				left = []Mark{}
			}
			e.res.Marks = &left
			return nil
		}
		if strings.ContainsAny(args.Text, "  \t") {
			var linked bool
			cs, linked = autolinkWord(cs, k-1)
			if linked {
				e.res.Rule = "autolink"
			}
		}
	}
	e.writeSel(p, cs, k, k)
	e.selSet = true
	return nil
}

// nearCode 判断插入位置两侧是否是行内代码。
func nearCode(cs []cell, from, to int) bool {
	if from > 0 && hasMark(cs[from-1].cellMarks(), mCode) {
		return true
	}
	if to < len(cs) && hasMark(cs[to].cellMarks(), mCode) {
		return true
	}
	return false
}

// blockRulesAllowed 判断叶子 p 能不能变成别的块：段落，且不在表格单元格里、不是列表项的第一行。
func blockRulesAllowed(e *ed, p path) bool {
	n := e.at(p)
	if n.Type != tParagraph {
		return false
	}
	if nearestCell(&e.doc, p) != nil {
		return false
	}
	if len(p) >= 2 && isItem(e.at(p.parent()).Type) && p.last() == 0 {
		return false
	}
	return true
}

var (
	reHeadingRule = regexp.MustCompile(`^(#{1,3})\s$`)
	reBulletRule  = regexp.MustCompile(`^\s*([-+*])\s$`)
	reOrderedRule = regexp.MustCompile(`^(\d{1,9})\.\s$`)
	reTaskRule    = regexp.MustCompile(`^\s*\[([ xX])?\]\s$`)
	reQuoteRule   = regexp.MustCompile(`^\s*>\s$`)
	reQuote2Rule  = regexp.MustCompile(`^["“”]\s$`)
	reToggleRule  = regexp.MustCompile(`^>>\s$`)
	reCodeRule    = regexp.MustCompile("^```([A-Za-z0-9_+#.-]*)\\s$")
	reMathRule    = regexp.MustCompile(`^\$\$\s$`)
	reHRRule      = regexp.MustCompile(`^(?:---|—-|___\s|\*\*\*\s)$`)
)

// blockRule 尝试行首规则，触发时完成修改与选区并返回真。
func (e *ed) blockRule(p path, cs []cell, k int) bool {
	for i := 0; i < k; i++ {
		if cs[i].node != nil {
			return false
		}
	}
	before := plainOf(cs[:k])
	rest := append([]cell(nil), cs[k:]...)
	n := e.at(p)
	headingOK := (n.Type == tParagraph || n.Type == tHeading) && nearestCell(&e.doc, p) == nil &&
		!(len(p) >= 2 && isItem(e.at(p.parent()).Type) && p.last() == 0)
	if m := reHeadingRule.FindStringSubmatch(before); m != nil && headingOK {
		n.Type = tHeading
		setAttr(n, "level", float64(len(m[1])))
		e.writeSel(p, rest, 0, 0)
		e.selSet = true
		e.res.Rule = "heading"
		return true
	}
	if !blockRulesAllowed(e, p) {
		return false
	}
	switch {
	case reCodeRule.MatchString(before):
		m := reCodeRule.FindStringSubmatch(before)
		n.Type = tCodeBlock
		n.Attrs = keepID(n.Attrs)
		if m[1] != "" {
			setAttr(n, "language", strings.ToLower(m[1]))
		}
		e.writeSel(p, codeCells(rest), 0, 0)
		e.selSet = true
		e.res.Rule = "code_block"
		return true
	case reMathRule.MatchString(before):
		mb := Node{Type: tMathBlock, Attrs: keepID(n.Attrs)}
		setAttr(&mb, "latex", strings.TrimSpace(textOf(rest)))
		replaceAt(&e.doc, p, mb)
		e.selectNode(p)
		e.sideEffect(SideEffect{Kind: "edit_node"}, p)
		e.res.Rule = "math_block"
		return true
	case reHRRule.MatchString(before):
		e.writeSel(p, rest, 0, 0)
		e.selSet = true
		e.insertBeforeUnit(p, e.withIDs(Node{Type: tHorizontalRule}))
		e.res.Rule = "divider"
		return true
	case reToggleRule.MatchString(before):
		title := Node{Type: tToggleTitle}
		setLeafCells(&title, rest)
		t := Node{Type: tToggle, Attrs: map[string]any{"open": true}, Content: []Node{title, {Type: tToggleBody, Content: []Node{e.withIDs(para())}}}}
		e.wrapReplace(p, t, path{0})
		e.res.Rule = "toggle"
		return true
	case reQuoteRule.MatchString(before) || reQuote2Rule.MatchString(before):
		inner := Node{Type: tParagraph, Attrs: copyAttrsNoID(n.Attrs)}
		setLeafCells(&inner, rest)
		e.wrapReplace(p, Node{Type: tBlockquote, Content: []Node{inner}}, path{0})
		e.res.Rule = "blockquote"
		return true
	case reBulletRule.MatchString(before):
		e.wrapList(p, tBulletList, rest, nil)
		e.res.Rule = "bullet_list"
		return true
	case reOrderedRule.MatchString(before):
		m := reOrderedRule.FindStringSubmatch(before)
		start, _ := strconv.Atoi(m[1])
		var attrs map[string]any
		if start != 1 {
			attrs = map[string]any{"start": float64(start)}
		}
		e.wrapList(p, tOrderedList, rest, attrs)
		e.res.Rule = "ordered_list"
		return true
	case reTaskRule.MatchString(before):
		m := reTaskRule.FindStringSubmatch(before)
		e.wrapListChecked(p, rest, m[1] == "x" || m[1] == "X")
		e.res.Rule = "task_list"
		return true
	}
	return false
}

// wrapReplace 用新结构替换叶子 p（p 是普通段落），光标放在新结构里 caret（相对路径）处叶子的开头。
// p 是顶层块时新结构沿用它的 id（块链接与评论不断）。
func (e *ed) wrapReplace(p path, nn Node, caret path) {
	old := e.at(p)
	if len(p) == 1 {
		if id := nodeID(old); id != "" {
			setAttr(&nn, "id", id)
		}
	}
	nn = e.withIDs(nn)
	replaceAt(&e.doc, p, nn)
	cp := append(append(path(nil), p...), caret...)
	e.caretAt(cp, 0)
}

func (e *ed) wrapList(p path, lt string, rest []cell, attrs map[string]any) {
	old := e.at(p)
	inner := Node{Type: tParagraph, Attrs: copyAttrsNoID(old.Attrs)}
	setLeafCells(&inner, rest)
	l := Node{Type: lt, Attrs: attrs, Content: []Node{{Type: tListItem, Content: []Node{inner}}}}
	e.wrapReplace(p, l, path{0, 0})
	e.joinAdjacentLists(p.parent(), p.last())
}

func (e *ed) wrapListChecked(p path, rest []cell, checked bool) {
	old := e.at(p)
	inner := Node{Type: tParagraph, Attrs: copyAttrsNoID(old.Attrs)}
	setLeafCells(&inner, rest)
	l := Node{Type: tTaskList, Content: []Node{{Type: tTaskItem, Attrs: map[string]any{"checked": checked}, Content: []Node{inner}}}}
	e.wrapReplace(p, l, path{0, 0})
	e.joinAdjacentLists(p.parent(), p.last())
}

// ---------- 行内闭合规则 ----------

type delimRule struct {
	name  string
	delim string
	mark  string
}

var inlineRules = []delimRule{
	{"bold", "**", mBold},
	{"bold", "__", mBold},
	{"strike", "~~", mStrike},
	{"italic", "*", mItalic},
	{"italic", "_", mItalic},
	{"strike", "~", mStrike},
	{"code", "`", mCode},
	{"inline_math", "$", mathMarker},
}

const mathMarker = "\x00math"

// inlineRule 检查光标前是否刚好闭合了一个行内标记，触发时返回新序列、新光标、规则名与标记类型。
func inlineRule(cs []cell, k int) ([]cell, int, string, string) {
	t := []rune(plainOf(cs[:k]))
	for _, r := range inlineRules {
		os, is, ie, ok := matchDelim(t, r)
		if !ok {
			continue
		}
		dl := len([]rune(r.delim))
		inner := append([]cell(nil), cs[is:ie]...)
		if r.mark == mathMarker {
			latex := plainOf(inner)
			atom := cell{node: &Node{Type: tMathInline, Attrs: map[string]any{"latex": latex}}}
			out := spliceCells(cs, os, k, atom)
			return out, os + 1, r.name, ""
		}
		for i := range inner {
			ms := inner[i].cellMarks()
			if r.mark == mCode {
				var keep []Mark
				for _, m := range ms {
					if m.Type == mComment {
						keep = append(keep, m)
					}
				}
				ms = keep
			}
			ms = append(cloneMarks(ms), Mark{Type: r.mark})
			if inner[i].node != nil {
				nn := clone(*inner[i].node)
				nn.Marks = sortMarks(ms)
				inner[i] = cell{node: &nn}
			} else {
				inner[i].marks = sortMarks(ms)
			}
		}
		out := spliceCells(cs, os, k, inner...)
		_ = dl
		return out, os + len(inner), r.name, r.mark
	}
	return cs, k, "", ""
}

// matchDelim 在 t（光标前文字）里找以 d 结尾、成对的定界符。返回开头定界符位置、内容起止。
func matchDelim(t []rune, r delimRule) (int, int, int, bool) {
	d := []rune(r.delim)
	dl := len(d)
	n := len(t)
	if n < 2*dl+1 {
		return 0, 0, 0, false
	}
	for i := 0; i < dl; i++ {
		if t[n-dl+i] != d[i] {
			return 0, 0, 0, false
		}
	}
	c := d[0]
	m := n - dl // 闭合定界符起点
	j := -1
	for x := m - 1; x >= 0; x-- {
		if t[x] == c {
			j = x
			break
		}
	}
	if j < 0 {
		return 0, 0, 0, false
	}
	is, ie := j+1, m
	if ie <= is {
		return 0, 0, 0, false
	}
	os := j
	if dl == 2 {
		if j < 1 || t[j-1] != c {
			return 0, 0, 0, false
		}
		os = j - 1
	}
	inner := t[is:ie]
	allSpace := true
	for _, x := range inner {
		if !unicode.IsSpace(x) {
			allSpace = false
		}
	}
	switch r.mark {
	case mCode:
		// (^|[^`])`([^`]+)`(?!`)$
		if os > 0 && t[os-1] == '`' {
			return 0, 0, 0, false
		}
		return os, is, ie, true
	case mathMarker:
		if unicode.IsSpace(inner[0]) || unicode.IsSpace(inner[len(inner)-1]) {
			return 0, 0, 0, false
		}
	default:
		if allSpace {
			return 0, 0, 0, false
		}
	}
	if os > 0 && !unicode.IsSpace(t[os-1]) {
		return 0, 0, 0, false
	}
	return os, is, ie, true
}

// ---------- 自动链接 ----------

var reURLWord = regexp.MustCompile(`(?i)^(?:https?://[^\s/$.?#][^\s]*|www\.[^\s.]+\.[^\s]+)$`)

// autolinkWord 给 cs[:end] 末尾那个词（到空白为止）加链接（是网址且还没有链接时）。
func autolinkWord(cs []cell, end int) ([]cell, bool) {
	if end <= 0 || end > len(cs) {
		return cs, false
	}
	start := end
	for start > 0 {
		c := cs[start-1]
		if c.node != nil || unicode.IsSpace(c.r) {
			break
		}
		start--
	}
	if start == end {
		return cs, false
	}
	word := []rune(plainOf(cs[start:end]))
	// 去掉结尾标点
	for len(word) > 0 && strings.ContainsRune(".,;:!?)\"'。，；：！？）」", word[len(word)-1]) {
		word = word[:len(word)-1]
	}
	w := string(word)
	if !reURLWord.MatchString(w) {
		return cs, false
	}
	stop := start + len(word)
	for i := start; i < stop; i++ {
		if hasMark(cs[i].marks, mLink) || hasMark(cs[i].marks, mCode) {
			return cs, false
		}
	}
	href := w
	if strings.HasPrefix(strings.ToLower(href), "www.") {
		href = "https://" + href
	}
	out := append([]cell(nil), cs...)
	for i := start; i < stop; i++ {
		out[i].marks = sortMarks(append(cloneMarks(out[i].marks), Mark{Type: mLink, Attrs: map[string]any{"href": href}}))
	}
	return out, true
}

// autolinkBefore 回车前给光标前的网址加链接。
func autolinkBefore(cs []cell, k int) ([]cell, int) {
	out, _ := autolinkWord(cs, k)
	return out, k
}

// ---------- 副作用 ----------

// sideEffect 记录一个指向 p 处节点的副作用；块 id 与叶子序号在命令结束、规范化之后再算。
func (e *ed) sideEffect(se SideEffect, p path) {
	idx := len(e.res.SideEffects)
	e.res.SideEffects = append(e.res.SideEffects, se)
	if p != nil {
		if n := e.at(p); n != nil {
			setAttr(n, seKey(idx), true)
		}
	}
}

// tagEffect 给还没插入文档的节点记一个副作用（插入后由 resolveSideEffects 换成块 id 与叶子序号）。
func (e *ed) tagEffect(n *Node, se SideEffect) {
	idx := len(e.res.SideEffects)
	e.res.SideEffects = append(e.res.SideEffects, se)
	setAttr(n, seKey(idx), true)
}

func seKey(i int) string { return "\x00fx" + strconv.Itoa(i) }

// resolveSideEffects 把副作用里的节点标记换成块 id 与叶子序号。
func (e *ed) resolveSideEffects() {
	for ti := range e.doc.Content {
		top := &e.doc.Content[ti]
		leaves := textLeafPaths(top, path{ti})
		walkNodes(top, path{ti}, func(n *Node, p path) bool {
			for k := range n.Attrs {
				if !strings.HasPrefix(k, "\x00fx") {
					continue
				}
				i, _ := strconv.Atoi(strings.TrimPrefix(k, "\x00fx"))
				delAttr(n, k)
				if i < len(e.res.SideEffects) {
					se := &e.res.SideEffects[i]
					se.Block = nodeID(top)
					se.Path = append([]int{}, p[1:]...)
					if li := indexOfPath(leaves, p); li >= 0 {
						v := li
						se.Leaf = &v
					}
				}
			}
			return !isTextblock(n.Type)
		})
	}
}
