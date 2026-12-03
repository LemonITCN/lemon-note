package editcore

import (
	"encoding/json"
	"regexp"
	"strings"
)

// ---------- 回车 ----------

var reFenceLine = regexp.MustCompile("^```([A-Za-z0-9_+#.-]*)$")

// cmdSplit 回车。
//
//   - 代码块：插入换行；光标在末尾且已有两个空行时退出代码块（去掉这两个换行，下面新建段落）。
//   - 段落整行是 ```语言 / $$ 时转成代码块 / 公式块（与输入空格触发的快捷输入相同）。
//   - 折叠标题：标题和内容都空时变回段落；展开时光标后的文字成为内容的第一块；收起时在后面新建折叠块。
//   - 列表项：空项回车退出（嵌套的先取消缩进）；否则拆成两项，光标后的文字和原项的子块归新项。
//   - 标题末尾回车产生段落；行首回车在上方插入空块（光标留在原块）；其余在光标处拆开，新块继承颜色与对齐。
//   - 表格单元格里插入软换行（单元格内容在 Markdown 里写作 <br>）。
//   - 引用、标注框、折叠内容、列表项子块里最后一个空段落回车：移出容器（连按两次回车退出）。
//   - 选中原子块时回车：在它下面新建段落。
func cmdSplit(e *ed, raw json.RawMessage) error {
	p, cs, a, h := e.textSel()
	if p == nil {
		if np := e.nodeSel(); np != nil {
			u := unitOf(&e.doc, np)
			np2 := e.insertAfterUnit(u, e.withIDs(para()))
			e.caretAt(np2, 0)
			return nil
		}
		return e.noop()
	}
	cs, k := deleteRange(cs, a, h)
	n := e.at(p)
	inherit := e.typingMarks(cs, k)

	if n.Type == tCodeBlock {
		if k == len(cs) && strings.HasSuffix(plainOf(cs), "\n\n") {
			cs = cs[:len(cs)-2]
			setLeafCells(n, cs)
			np := e.insertAfterUnit(unitOf(&e.doc, p), e.withIDs(para()))
			e.caretAt(np, 0)
			return nil
		}
		cs = spliceCells(cs, k, k, cell{r: '\n'})
		e.writeSel(p, cs, k+1, k+1)
		e.selSet = true
		return nil
	}
	if nearestCell(&e.doc, p) != nil {
		cs = spliceCells(cs, k, k, cell{node: &Node{Type: tHardBreak}})
		e.writeSel(p, cs, k+1, k+1)
		e.selSet = true
		e.setTypingMarks(inherit)
		return nil
	}
	// 自动链接：回车前的网址
	cs, k = autolinkBefore(cs, k)

	if n.Type == tParagraph && blockRulesAllowed(e, p) {
		txt := plainOf(cs)
		if m := reFenceLine.FindStringSubmatch(txt); m != nil && k == len(cs) {
			n.Type = tCodeBlock
			n.Attrs = keepID(n.Attrs)
			if m[1] != "" {
				setAttr(n, "language", strings.ToLower(m[1]))
			}
			n.Content = nil
			e.caretAt(p, 0)
			e.res.Rule = "code_block"
			return nil
		}
		if txt == "$$" && k == len(cs) {
			mb := Node{Type: tMathBlock, Attrs: keepID(n.Attrs)}
			setAttr(&mb, "latex", "")
			replaceAt(&e.doc, p, mb)
			e.selectNode(p)
			e.res.Rule = "math_block"
			e.sideEffect(SideEffect{Kind: "edit_node"}, p)
			return nil
		}
	}

	switch n.Type {
	case tToggleTitle:
		return e.splitToggleTitle(p, cs, k, inherit)
	}
	u := unitOf(&e.doc, p)
	if !u.equal(p) && isItem(e.at(u).Type) {
		return e.splitListItem(p, u, cs, k, inherit)
	}

	// 容器里最后一个空段落：移出容器
	if n.Type == tParagraph && len(cs) == 0 && len(p) >= 2 {
		cp := p.parent()
		c := e.at(cp)
		last := p.last() == len(c.Content)-1
		if last && len(c.Content) >= 2 {
			switch {
			case c.Type == tBlockquote || c.Type == tCallout || c.Type == tToggleBody || c.Type == tSyncedBlock:
				if np, ok := e.unnest(p); ok {
					e.caretAt(np, 0)
					return nil
				}
			case isItem(c.Type):
				// 列表项里的空子段落：变成同级新项
				node := removeAt(&e.doc, p)
				lp := cp.parent()
				it := e.withIDs(Node{Type: tListItem, Content: []Node{node}})
				it = convertItem(it, e.at(lp).Type)
				insertAt(&e.doc, lp, cp.last()+1, it)
				e.caretAt(lp.child(cp.last()+1).child(0), 0)
				return nil
			}
		}
	}

	if k == 0 && len(cs) > 0 {
		// 行首回车：上方插入空段落，光标留在原块（哨兵跟着原块走）
		e.writeSel(p, cs, 0, 0)
		e.selSet = true
		e.insertBeforeUnit(u, e.withIDs(para()))
		return nil
	}

	left, right := cs[:k], cs[k:]
	attrs := textAttrsForSplit(n)
	var nn Node
	if n.Type == tHeading && len(right) > 0 {
		nn = Node{Type: tHeading, Attrs: copyAttrsNoID(n.Attrs)}
	} else {
		nn = Node{Type: tParagraph, Attrs: attrs}
	}
	nn = e.withIDs(nn)
	setLeafCells(&nn, right)
	setLeafCells(n, left)
	np := e.insertAfterUnit(u, nn)
	e.caretAt(np, 0)
	e.setTypingMarks(inherit)
	return nil
}

func keepID(a map[string]any) map[string]any {
	if a == nil || a["id"] == nil {
		return nil
	}
	return map[string]any{"id": a["id"]}
}

// typingMarks 是光标处继续输入的标记：界面传了就用界面的，否则按前一个字符继承。
func (e *ed) typingMarks(cs []cell, k int) []Mark {
	if e.req.Marks != nil {
		return cloneMarks(*e.req.Marks)
	}
	return marksBefore(cs, k)
}

func (e *ed) setTypingMarks(ms []Mark) {
	if len(ms) == 0 {
		return
	}
	ms = sortMarks(cloneMarks(ms))
	e.res.Marks = &ms
}

func (e *ed) splitToggleTitle(p path, cs []cell, k int, inherit []Mark) error {
	tp := p.parent()
	t := e.at(tp)
	body := &t.Content[1]
	bodyEmpty := len(body.Content) == 0 || (len(body.Content) == 1 && isEmptyLeaf(&body.Content[0]))
	if len(cs) == 0 && bodyEmpty {
		// 空折叠块回车：变回段落
		np := Node{Type: tParagraph, Attrs: textAttrsForSplit(t)}
		if id := nodeID(t); id != "" {
			setAttr(&np, "id", id)
		}
		replaceAt(&e.doc, tp, np)
		e.caretAt(tp, 0)
		return nil
	}
	left, right := cs[:k], cs[k:]
	if k == 0 && len(cs) > 0 {
		// 行首：上方插入一个空折叠块
		setLeafCells(e.at(p), cs)
		nt := e.withIDs(Node{Type: tToggle, Attrs: copyAttrsNoID(t.Attrs), Content: []Node{{Type: tToggleTitle}, {Type: tToggleBody, Content: []Node{e.withIDs(para())}}}})
		insertAt(&e.doc, tp.parent(), tp.last(), nt)
		e.caretAt(tp.sibling(tp.last()+1).child(0), 0)
		return nil
	}
	setLeafCells(e.at(p), left)
	t = e.at(tp)
	if attrBool(t, "open") {
		np := e.withIDs(para())
		setLeafCells(&np, right)
		insertAt(&e.doc, tp.child(1), 0, np)
		e.caretAt(tp.child(1).child(0), 0)
		e.setTypingMarks(inherit)
		return nil
	}
	title := Node{Type: tToggleTitle}
	setLeafCells(&title, right)
	nt := e.withIDs(Node{Type: tToggle, Attrs: copyAttrsNoID(t.Attrs), Content: []Node{title, {Type: tToggleBody, Content: []Node{e.withIDs(para())}}}})
	insertAt(&e.doc, tp.parent(), tp.last()+1, nt)
	e.caretAt(tp.sibling(tp.last()+1).child(0), 0)
	e.setTypingMarks(inherit)
	return nil
}

func (e *ed) splitListItem(p, u path, cs []cell, k int, inherit []Mark) error {
	it := e.at(u)
	n := e.at(p)
	if len(cs) == 0 && len(it.Content) == 1 {
		// 空项回车：嵌套的先取消缩进，顶层的退出列表变段落
		setLeafCells(n, cs)
		np := e.outdentItem(u)
		if isItem(e.at(np).Type) {
			np = np.child(0)
		}
		e.caretAt(np, 0)
		return nil
	}
	if k == 0 && len(cs) > 0 || (len(cs) == 0 && len(it.Content) > 1) {
		// 行首回车（或空项带子块）：上方插入空项
		setLeafCells(n, cs)
		ni := e.withIDs(Node{Type: tListItem, Content: []Node{e.withIDs(para())}})
		ni = convertItem(ni, e.at(u.parent()).Type)
		insertAt(&e.doc, u.parent(), u.last(), ni)
		e.caretAt(u.sibling(u.last()+1).child(0), 0)
		return nil
	}
	left, right := cs[:k], cs[k:]
	setLeafCells(n, left)
	np := e.withIDs(Node{Type: tParagraph, Attrs: textAttrsForSplit(n)})
	setLeafCells(&np, right)
	it = e.at(u)
	ni := Node{Type: tListItem, Content: append([]Node{np}, cloneAll(it.Content[1:])...)}
	if it.Type == tTaskItem {
		ni.Type = tTaskItem
		setAttr(&ni, "checked", false)
	}
	it.Content = it.Content[:1]
	insertAt(&e.doc, u.parent(), u.last()+1, ni)
	e.caretAt(u.sibling(u.last()+1).child(0), 0)
	e.setTypingMarks(inherit)
	return nil
}

// deleteRange 删除 [min(a,h), max(a,h)) 并返回新序列与光标下标。
func deleteRange(cs []cell, a, h int) ([]cell, int) {
	from, to := a, h
	if from > to {
		from, to = to, from
	}
	if from == to {
		return cs, from
	}
	return spliceCells(cs, from, to), from
}

// ---------- Shift+回车 ----------

// cmdSoftBreak 软换行：代码块里插入换行，其余插入 hardBreak。
func cmdSoftBreak(e *ed, raw json.RawMessage) error {
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	cs, k := deleteRange(cs, a, h)
	n := e.at(p)
	inherit := e.typingMarks(cs, k)
	if n.Type == tCodeBlock {
		cs = spliceCells(cs, k, k, cell{r: '\n'})
	} else {
		cs = spliceCells(cs, k, k, cell{node: &Node{Type: tHardBreak}})
	}
	e.writeSel(p, cs, k+1, k+1)
	e.selSet = true
	e.setTypingMarks(inherit)
	return nil
}

// ---------- 退格 ----------

// cmdBackspace 退格。
//
//   - 有选中文字：删除选中部分。光标不在行首：删除前一个字形簇。
//   - 行首：空代码块变段落（非空代码块不动）；标题变段落；折叠标题处拆掉折叠块（标题变段落、内容提到后面）；
//     列表项变段落（列表在此拆开）；引用 / 标注框的第一块移出容器；分栏的列、表格单元格的开头不动；
//     其余与前一个可见叶子合并（前面是原子块、表格、分栏时选中它，当前块为空则先删掉）。
//   - 选中原子块（节点选区）或块选择：删除。
func cmdBackspace(e *ed, raw json.RawMessage) error {
	if e.selBlocks != nil || e.nodeSel() != nil {
		return cmdDeleteBlocks(e, raw)
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	if a != h {
		cs, k := deleteRange(cs, a, h)
		e.writeSel(p, cs, k, k)
		e.selSet = true
		return nil
	}
	n := e.at(p)
	if h > 0 {
		from := clusterBefore(cs, h)
		cs = spliceCells(cs, from, h)
		e.writeSel(p, cs, from, from)
		e.selSet = true
		return nil
	}
	return e.backspaceAtStart(p, n)
}

func (e *ed) backspaceAtStart(p path, n *Node) error {
	switch n.Type {
	case tCodeBlock:
		if isEmptyLeaf(n) {
			n.Type = tParagraph
			n.Attrs = keepID(n.Attrs)
			e.caretAt(p, 0)
			return nil
		}
		e.caretAt(p, 0)
		e.res.Noop = true
		return nil
	case tHeading:
		n.Type = tParagraph
		delAttr(n, "level")
		e.caretAt(p, 0)
		return nil
	case tToggleTitle:
		tp := p.parent()
		t := e.at(tp)
		np := Node{Type: tParagraph, Attrs: textAttrsForSplit(t), Content: n.Content}
		if id := nodeID(t); id != "" {
			setAttr(&np, "id", id)
		}
		repl := append([]Node{np}, cloneAll(t.Content[1].Content)...)
		replaceAt(&e.doc, tp, repl...)
		e.caretAt(tp, 0)
		return nil
	}
	u := unitOf(&e.doc, p)
	if !u.equal(p) && isItem(e.at(u).Type) {
		np := e.liftItem(u)
		e.caretAt(np, 0)
		e.joinAdjacentLists(np.parent(), np.last())
		return nil
	}
	if len(p) >= 2 && p.last() == 0 {
		ct := e.at(p.parent()).Type
		switch {
		case ct == tBlockquote || ct == tCallout:
			if np, ok := e.unnest(p); ok {
				e.caretAt(np, 0)
				return nil
			}
		case ct == tColumn || isCell(ct) || ct == tSyncedBlock:
			e.caretAt(p, 0)
			e.res.Noop = true
			return nil
		}
	}
	return e.joinBackward(p)
}

// opaqueAncestor 返回 q 所在、但不包含 p 的表格或分栏（合并时不进入它们，而是整体选中）。
func (e *ed) opaqueAncestor(q, p, scope path) path {
	var best path
	for _, a := range ancestorsOf(q) {
		if len(a) <= len(scope) {
			break
		}
		t := e.at(a).Type
		if (t == tTable || t == tColumns || t == tSyncedBlock) && !p.hasPrefix(a) {
			best = a
		}
	}
	return best
}

// joinBackward 把叶子 p 并进前一个可见叶子。
func (e *ed) joinBackward(p path) error {
	scope := nearestIsolating(&e.doc, p)
	leaves := visibleLeaves(&e.doc, scope)
	i := indexOfPath(leaves, p)
	if i <= 0 {
		e.caretAt(p, 0)
		e.res.Noop = true
		return nil
	}
	q := leaves[i-1]
	n := e.at(p)
	if op := e.opaqueAncestor(q, p, scope); op != nil {
		q = op
	}
	qn := e.at(q)
	if !isTextblock(qn.Type) {
		empty := isEmptyLeaf(n) && n.Type == tParagraph
		e.selectNode(q)
		if empty {
			e.removeCleanup(p)
		}
		return nil
	}
	qc := stripSentinels(leafCells(qn))
	pc := stripSentinels(leafCells(n))
	if qn.Type == tCodeBlock {
		pc = codeCells(pc)
	} else if n.Type == tCodeBlock {
		pc = inlineFromCode(pc)
	}
	join := len(qc)
	all := append(append([]cell(nil), qc...), pc...)
	setLeafCells(qn, all)
	e.caretAt(q, join)
	e.removeCleanup(p)
	return nil
}

func indexOfPath(ps []path, p path) int {
	for i, q := range ps {
		if q.equal(p) {
			return i
		}
	}
	return -1
}

// ---------- 向后删除 ----------

// cmdDelete 向后删除（Delete / Fn+退格）。有选中文字时删除；光标不在行尾时删除后一个字形簇；行尾时把下一个
// 可见叶子并进来（下一个是折叠标题时先拆掉折叠块；是原子块、表格、分栏时选中它，当前块为空则先删掉）。
func cmdDelete(e *ed, raw json.RawMessage) error {
	if e.selBlocks != nil || e.nodeSel() != nil {
		return cmdDeleteBlocks(e, raw)
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	if a != h {
		cs, k := deleteRange(cs, a, h)
		e.writeSel(p, cs, k, k)
		e.selSet = true
		return nil
	}
	if h < len(cs) {
		to := clusterAfter(cs, h)
		cs = spliceCells(cs, h, to)
		e.writeSel(p, cs, h, h)
		e.selSet = true
		return nil
	}
	return e.joinForward(p)
}

func (e *ed) joinForward(p path) error {
	scope := nearestIsolating(&e.doc, p)
	leaves := visibleLeaves(&e.doc, scope)
	i := indexOfPath(leaves, p)
	n := e.at(p)
	if i < 0 || i+1 >= len(leaves) {
		e.caretAtEnd(p)
		e.res.Noop = true
		return nil
	}
	r := leaves[i+1]
	if op := e.opaqueAncestor(r, p, scope); op != nil {
		r = op
	}
	rn := e.at(r)
	if !isTextblock(rn.Type) {
		empty := isEmptyLeaf(n) && n.Type == tParagraph && !isItem(e.containerType(p))
		e.selectNode(r)
		if empty {
			e.removeCleanup(p)
		}
		return nil
	}
	if rn.Type == tToggleTitle {
		// 先拆掉折叠块：标题变段落，内容提到后面
		tp := r.parent()
		t := e.at(tp)
		np := Node{Type: tParagraph, Content: rn.Content}
		repl := append([]Node{np}, cloneAll(t.Content[1].Content)...)
		replaceAt(&e.doc, tp, repl...)
		r = tp
		rn = e.at(r)
		n = e.at(p)
	}
	pc := stripSentinels(leafCells(n))
	rc := stripSentinels(leafCells(rn))
	if n.Type == tCodeBlock {
		rc = codeCells(rc)
	} else if rn.Type == tCodeBlock {
		rc = inlineFromCode(rc)
	}
	join := len(pc)
	setLeafCells(n, append(append([]cell(nil), pc...), rc...))
	e.caretAt(p, join)
	e.removeCleanup(r)
	return nil
}

// ---------- 替换文字（不触发快捷输入） ----------

type replaceArgs struct {
	From  *int    `json:"from"`
	To    *int    `json:"to"`
	Text  string  `json:"text"`
	Marks *[]Mark `json:"marks"`
}

// cmdReplaceText 把叶子里 [from, to)（缺省为当前选区）替换成 text，不触发快捷输入。text 里的换行在代码块里是
// 换行，其余变成软换行。用于界面把本地输入同步进块 JSON（不经过 CRDT 时）。
func cmdReplaceText(e *ed, raw json.RawMessage) error {
	var args replaceArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return badRequest("replace_text 需要文本选区")
	}
	if args.From != nil && args.To != nil {
		a, h = indexAt(cs, *args.From), indexAt(cs, *args.To)
	}
	cs, k := deleteRange(cs, a, h)
	var ms []Mark
	if args.Marks != nil {
		ms = cloneMarks(*args.Marks)
	} else {
		ms = e.typingMarks(cs, k)
	}
	n := e.at(p)
	var ins []cell
	if n.Type == tCodeBlock {
		ins = textCells(strings.ReplaceAll(args.Text, "\r", ""), nil)
	} else {
		ins = textCellsInline(args.Text, ms)
	}
	cs = spliceCells(cs, k, k, ins...)
	e.writeSel(p, cs, k+len(ins), k+len(ins))
	e.selSet = true
	return nil
}

// ---------- 全选 ----------

// cmdSelectAll 全选（Cmd/Ctrl+A，与 Notion 一致）：叶子里还没全选时选中整个叶子，已经全选时变成块选择
// （窗口里全部顶层块）。
func cmdSelectAll(e *ed, raw json.RawMessage) error {
	p, cs, a, h := e.textSel()
	if p != nil {
		lo, hi := a, h
		if lo > hi {
			lo, hi = hi, lo
		}
		if !(lo == 0 && hi == len(cs)) {
			e.rangeAt(p, 0, len(cs))
			return nil
		}
	}
	var all []string
	for i := range e.doc.Content {
		if (i == 0 && e.hasBefore) || (i == len(e.doc.Content)-1 && e.hasAfter) {
			continue
		}
		all = append(all, nodeID(&e.doc.Content[i]))
	}
	e.selectBlocks(all)
	return nil
}
