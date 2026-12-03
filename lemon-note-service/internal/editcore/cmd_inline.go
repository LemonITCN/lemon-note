package editcore

import (
	"encoding/json"
	"regexp"
	"strings"
)

// 行内格式。规则与网页版（TipTap）一致：
//   - 切换：选中范围全部带该标记时去掉，否则全部加上；光标折叠时只改「继续输入的标记」（结果的 marks）。
//   - 行内代码排斥其他标记（加代码时去掉其他标记，代码文字上加不了别的标记）；评论标记例外，永远保留。
//   - 上标与下标互斥。

// ToggleMarks 是可以切换的行内标记。
var ToggleMarks = []string{mBold, mItalic, mUnderline, mStrike, mCode, mSubscript, mSuperscript}

type markArgs struct {
	Mark  string         `json:"mark"`
	Attrs map[string]any `json:"attrs"`
}

// cmdToggleMark 切换加粗 / 斜体 / 下划线 / 删除线 / 行内代码 / 下标 / 上标。
func cmdToggleMark(e *ed, raw json.RawMessage) error {
	var args markArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	if !contains(ToggleMarks, args.Mark) {
		return badRequest("不支持切换的标记：%s", args.Mark)
	}
	if e.selBlocks != nil {
		return e.marksOnBlocks(func(cs []cell) []cell {
			if rangeAllHave(cs, 0, len(cs), args.Mark) {
				return removeMarkRange(cs, 0, len(cs), args.Mark)
			}
			return addMarkRange(cs, 0, len(cs), Mark{Type: args.Mark})
		})
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	if e.at(p).Type == tCodeBlock {
		e.writeSel(p, cs, a, h)
		e.selSet = true
		e.res.Noop = true
		return nil
	}
	lo, hi := a, h
	if lo > hi {
		lo, hi = hi, lo
	}
	if lo == hi {
		ms := e.typingMarks(cs, lo)
		if hasMark(ms, args.Mark) {
			ms = withoutMark(ms, args.Mark)
		} else {
			ms = addToSet(ms, Mark{Type: args.Mark})
		}
		if ms == nil {
			ms = []Mark{}
		}
		ms = sortMarks(ms)
		e.res.Marks = &ms
		e.writeSel(p, cs, a, h)
		e.selSet = true
		return nil
	}
	if rangeAllHave(cs, lo, hi, args.Mark) {
		cs = removeMarkRange(cs, lo, hi, args.Mark)
	} else {
		cs = addMarkRange(cs, lo, hi, Mark{Type: args.Mark})
	}
	e.writeSel(p, cs, a, h)
	e.selSet = true
	return nil
}

// marksOnBlocks 对块选择里每个顶层块的全部文本叶子（代码块除外）做行内修改。
func (e *ed) marksOnBlocks(fn func([]cell) []cell) error {
	tops := e.selectedTops()
	// 先看整体：是否全部都有（切换语义按全部文字算）
	var all []cell
	var leaves []path
	for _, i := range tops {
		for _, lp := range leafPaths(e.at(path{i}), path{i}) {
			n := e.at(lp)
			if isTextblock(n.Type) && n.Type != tCodeBlock {
				leaves = append(leaves, lp)
				all = append(all, leafCells(n)...)
			}
		}
	}
	if len(leaves) == 0 {
		return e.noop()
	}
	probe := fn(all)
	off := 0
	for _, lp := range leaves {
		n := e.at(lp)
		k := len(leafCells(n))
		setLeafCells(n, probe[off:off+k])
		off += k
	}
	e.selSet = true
	return nil
}

// addToSet 按排斥规则把标记加进集合。
func addToSet(ms []Mark, m Mark) []Mark {
	if hasMark(ms, mCode) && m.Type != mCode && m.Type != mComment {
		return ms
	}
	var out []Mark
	for _, x := range ms {
		if x.Type == m.Type && m.Type != mComment {
			continue
		}
		if m.Type == mCode && x.Type != mComment {
			continue
		}
		if (m.Type == mSubscript && x.Type == mSuperscript) || (m.Type == mSuperscript && x.Type == mSubscript) {
			continue
		}
		out = append(out, x)
	}
	return sortMarks(append(out, m))
}

func rangeAllHave(cs []cell, lo, hi int, t string) bool {
	any := false
	for i := lo; i < hi; i++ {
		if cs[i].isSentinel() || (cs[i].node != nil && cs[i].node.Type == tHardBreak) {
			continue
		}
		any = true
		if !hasMark(cs[i].cellMarks(), t) {
			return false
		}
	}
	return any
}

func setCellMarks(c *cell, ms []Mark) {
	if c.node != nil {
		if c.isSentinel() || c.node.Type == tHardBreak {
			return
		}
		nn := clone(*c.node)
		nn.Marks = ms
		c.node = &nn
		return
	}
	c.marks = ms
}

func addMarkRange(cs []cell, lo, hi int, m Mark) []cell {
	out := append([]cell(nil), cs...)
	for i := lo; i < hi; i++ {
		setCellMarks(&out[i], addToSet(cloneMarks(out[i].cellMarks()), Mark{Type: m.Type, Attrs: cloneAttrs(m.Attrs)}))
	}
	return out
}

func removeMarkRange(cs []cell, lo, hi int, t string) []cell {
	out := append([]cell(nil), cs...)
	for i := lo; i < hi; i++ {
		setCellMarks(&out[i], withoutMark(cloneMarks(out[i].cellMarks()), t))
	}
	return out
}

// cmdSetMark 设置或去掉带属性的标记：textColor（color = COLORS 之一）、highlight（color）、以及可切换标记。
// attrs 为 null 时去掉。光标折叠时只改继续输入的标记。
func cmdSetMark(e *ed, raw json.RawMessage) error {
	var args markArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	switch args.Mark {
	case mTextColor, mHighlight:
		if args.Attrs != nil {
			c, _ := args.Attrs["color"].(string)
			if !validColor(c, false) {
				return badRequest("不支持的颜色：%v", args.Attrs["color"])
			}
			args.Attrs = map[string]any{"color": c}
		}
	default:
		if !contains(ToggleMarks, args.Mark) {
			return badRequest("不支持的标记：%s", args.Mark)
		}
		if args.Attrs != nil {
			args.Attrs = map[string]any{}
		}
	}
	remove := args.Attrs == nil
	m := Mark{Type: args.Mark}
	if len(args.Attrs) > 0 {
		m.Attrs = args.Attrs
	}
	if e.selBlocks != nil {
		return e.marksOnBlocks(func(cs []cell) []cell {
			if remove {
				return removeMarkRange(cs, 0, len(cs), args.Mark)
			}
			return addMarkRange(cs, 0, len(cs), m)
		})
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	lo, hi := a, h
	if lo > hi {
		lo, hi = hi, lo
	}
	e.selSet = true
	if e.at(p).Type == tCodeBlock {
		e.writeSel(p, cs, a, h)
		e.res.Noop = true
		return nil
	}
	if lo == hi {
		ms := e.typingMarks(cs, lo)
		if remove {
			ms = withoutMark(ms, args.Mark)
		} else {
			ms = addToSet(ms, m)
		}
		if ms == nil {
			ms = []Mark{}
		}
		e.res.Marks = &ms
		e.writeSel(p, cs, a, h)
		return nil
	}
	if remove {
		cs = removeMarkRange(cs, lo, hi, args.Mark)
	} else {
		cs = addMarkRange(cs, lo, hi, m)
	}
	e.writeSel(p, cs, a, h)
	return nil
}

// ---------- 链接 ----------

type linkArgs struct {
	Href string `json:"href"`
	Text string `json:"text"`
}

var reScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// NormalizeHref 规整链接地址（与网页版 FormatBar 相同）：没有协议且不是站内路径时补 https://；
// 拒绝 javascript: / data: / vbscript:。返回空串表示不合法。
func NormalizeHref(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	low := strings.ToLower(v)
	for _, bad := range []string{"javascript:", "data:", "vbscript:", "file:"} {
		if strings.HasPrefix(low, bad) {
			return ""
		}
	}
	if reScheme.MatchString(v) || strings.HasPrefix(v, "/") || strings.HasPrefix(v, "#") {
		return v
	}
	return "https://" + v
}

// cmdSetLink 加链接 / 改链接 / 去链接（href 为空）：有选中文字时作用于选中部分；光标在链接里时作用于整个链接；
// 光标不在链接里且给了 text 时插入带链接的文字。
func cmdSetLink(e *ed, raw json.RawMessage) error {
	var args linkArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	href := ""
	if strings.TrimSpace(args.Href) != "" {
		href = NormalizeHref(args.Href)
		if href == "" {
			return badRequest("不支持的链接地址")
		}
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	e.selSet = true
	if e.at(p).Type == tCodeBlock {
		e.writeSel(p, cs, a, h)
		e.res.Noop = true
		return nil
	}
	lo, hi := a, h
	if lo > hi {
		lo, hi = hi, lo
	}
	if lo == hi {
		// 光标在链接里：扩展到整个链接
		l, r := linkRangeAt(cs, lo)
		if l < r {
			lo, hi = l, r
		} else if args.Text != "" && href != "" {
			ms := addToSet(e.typingMarks(cs, lo), Mark{Type: mLink, Attrs: map[string]any{"href": href}})
			ins := textCellsInline(args.Text, ms)
			cs = spliceCells(cs, lo, lo, ins...)
			k := lo + len(ins)
			e.writeSel(p, cs, k, k)
			empty := withoutMark(ms, mLink)
			if empty == nil {
				empty = []Mark{}
			}
			e.res.Marks = &empty
			return nil
		} else {
			e.writeSel(p, cs, a, h)
			e.res.Noop = true
			return nil
		}
	}
	if href == "" {
		cs = removeMarkRange(cs, lo, hi, mLink)
	} else {
		cs = removeMarkRange(cs, lo, hi, mLink)
		cs = addMarkRange(cs, lo, hi, Mark{Type: mLink, Attrs: map[string]any{"href": href}})
	}
	e.writeSel(p, cs, a, h)
	return nil
}

// linkRangeAt 返回光标 k 所在链接（同一 href 的连续文字）的范围。
func linkRangeAt(cs []cell, k int) (int, int) {
	var href string
	pick := -1
	if k < len(cs) {
		if m, ok := findMark(cs[k].cellMarks(), mLink); ok {
			href, pick = attrStrMark(m, "href"), k
		}
	}
	if pick < 0 && k > 0 {
		if m, ok := findMark(cs[k-1].cellMarks(), mLink); ok {
			href, pick = attrStrMark(m, "href"), k-1
		}
	}
	if pick < 0 {
		return 0, 0
	}
	same := func(i int) bool {
		m, ok := findMark(cs[i].cellMarks(), mLink)
		return ok && attrStrMark(m, "href") == href
	}
	l, r := pick, pick+1
	for l > 0 && same(l-1) {
		l--
	}
	for r < len(cs) && same(r) {
		r++
	}
	return l, r
}

// cmdClearFormat 清除格式：去掉选中文字的全部标记（链接与评论保留）；光标折叠时清空继续输入的标记；
// 块选择时作用于选中块的全部文字。
func cmdClearFormat(e *ed, raw json.RawMessage) error {
	clear := func(cs []cell, lo, hi int) []cell {
		out := append([]cell(nil), cs...)
		for i := lo; i < hi; i++ {
			var keep []Mark
			for _, m := range out[i].cellMarks() {
				if m.Type == mLink || m.Type == mComment {
					keep = append(keep, m)
				}
			}
			setCellMarks(&out[i], keep)
		}
		return out
	}
	if e.selBlocks != nil {
		return e.marksOnBlocks(func(cs []cell) []cell { return clear(cs, 0, len(cs)) })
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	e.selSet = true
	lo, hi := a, h
	if lo > hi {
		lo, hi = hi, lo
	}
	if lo == hi {
		empty := []Mark{}
		e.res.Marks = &empty
		e.writeSel(p, cs, a, h)
		return nil
	}
	e.writeSel(p, clear(cs, lo, hi), a, h)
	return nil
}

// cmdInlineMath 行内公式：选中文字变成公式（latex = 选中的文字，与网页版格式栏相同）；光标折叠时插入空公式。
// 结果选中这个公式（1 个单位宽），并让界面打开公式编辑（edit_node，带 range）。
func cmdInlineMath(e *ed, raw json.RawMessage) error {
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	e.selSet = true
	if e.at(p).Type == tCodeBlock {
		e.writeSel(p, cs, a, h)
		e.res.Noop = true
		return nil
	}
	lo, hi := a, h
	if lo > hi {
		lo, hi = hi, lo
	}
	latex := strings.TrimSpace(textOf(cs[lo:hi]))
	atom := cell{node: &Node{Type: tMathInline, Attrs: map[string]any{"latex": latex}}}
	cs = spliceCells(cs, lo, hi, atom)
	e.writeSel(p, cs, lo, lo+1)
	off := offsetAt(cs, lo)
	e.sideEffect(SideEffect{Kind: "edit_node", Range: &Range{From: off, To: off + 1}}, p)
	return nil
}
