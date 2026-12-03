package editcore

import "sort"

// 规范化：命令做完后对改动过的顶层块做确定性修正，保证结果是合法块（spec §5.2 的内容规则，与 CRDT §10.2
// 的物化规范化一致）：
//
//   - 文本块：相邻同标记文字合并、空文字去掉；代码块只留纯文本；标题级别限定 1–3。
//   - 列表项 / 待办项第一个子节点必须是段落（缺则补空段落），空项补一个空段落。
//   - 列表的子节点必须是对应的项（待办项与列表项互转，别的块包进一个项），空列表删除。
//   - 引用、标注框为空时补一个空段落；分栏里空的列删除，只剩一列时拆掉分栏，内容放回原处。
//   - 表格：行补齐单元格，空单元格补空段落，单元格里只有段落，空表格删除。
//   - 折叠块固定为「标题 + 内容」两个子节点；同步块引用没有内容。
//   - 容器里散落的行内节点收进段落。
//   - 顶层块都有唯一 id；窗口里重复的 id 重新分配。
//
// 没被命令改动的块原样保留（不因规范化产生无关变化）。

func (e *ed) normalize() {
	var out []Node
	for i := range e.doc.Content {
		n := e.doc.Content[i]
		id := nodeID(&n)
		if old, ok := e.inJSON[id]; ok && id != "" && old == canonNoSel(n) {
			out = append(out, n)
			continue
		}
		out = append(out, e.normBlock(n)...)
	}
	e.doc.Content = e.normContainerChildren(out)
	// 顶层 id
	seen := map[string]bool{}
	for i := range e.doc.Content {
		n := &e.doc.Content[i]
		id := nodeID(n)
		if id == "" || seen[id] {
			setAttr(n, "id", e.newID())
			id = nodeID(n)
		}
		seen[id] = true
	}
	// 嵌套块的 id 不能与别的块重复（嵌套 id 是可选的，重复时换新）
	for i := range e.doc.Content {
		top := &e.doc.Content[i]
		for j := range top.Content {
			walkNodes(&top.Content[j], nil, func(n *Node, _ path) bool {
				if id := nodeID(n); id != "" {
					if seen[id] {
						setAttr(n, "id", e.newID())
					}
					seen[nodeID(n)] = true
				}
				return !isTextblock(n.Type)
			})
		}
	}
}

// canonNoSel 是去掉选区哨兵后的稳定 JSON。
func canonNoSel(n Node) string {
	c := clone(n)
	stripSelMarkers(&c)
	return canonJSON(c)
}

func stripSelMarkers(n *Node) {
	if n.Attrs != nil {
		if _, ok := n.Attrs[aSel]; ok {
			delAttr(n, aSel)
		}
	}
	if isTextblock(n.Type) {
		has := false
		for _, c := range n.Content {
			if c.Type == tSel {
				has = true
			}
		}
		if has {
			var out []Node
			for _, c := range n.Content {
				if c.Type != tSel {
					out = append(out, c)
				}
			}
			n.Content = fromCells(toCells(out))
		}
		return
	}
	for i := range n.Content {
		stripSelMarkers(&n.Content[i])
	}
}

// normContainerChildren 规范化块容器的子节点序列：散落的行内节点收进段落，散落的列表项包进列表，
// 散落的表格行 / 单元格、折叠块部件等丢回合适的结构。
func (e *ed) normContainerChildren(ns []Node) []Node {
	var out []Node
	var inl []Node
	flushInline := func() {
		if len(inl) > 0 {
			out = append(out, e.withIDs(Node{Type: tParagraph, Content: fromCells(toCells(inl))}))
			inl = nil
		}
	}
	for _, n := range ns {
		switch {
		case inlineTypes[n.Type] || n.Type == tSel:
			inl = append(inl, n)
			continue
		case isItem(n.Type):
			flushInline()
			lt := tBulletList
			if n.Type == tTaskItem {
				lt = tTaskList
			}
			if len(out) > 0 && out[len(out)-1].Type == lt {
				out[len(out)-1].Content = append(out[len(out)-1].Content, e.normItem(n, lt))
			} else {
				out = append(out, e.withIDs(Node{Type: lt, Content: []Node{e.normItem(n, lt)}}))
			}
			continue
		case n.Type == tToggleTitle:
			flushInline()
			n.Type = tParagraph
			out = append(out, e.normBlock(e.withIDs(n))...)
			continue
		case n.Type == tToggleBody, n.Type == tColumn:
			flushInline()
			out = append(out, e.normContainerChildren(n.Content)...)
			continue
		case n.Type == tTableRow || isCell(n.Type):
			flushInline()
			out = append(out, e.normBlock(e.withIDs(Node{Type: tTable, Content: []Node{n}}))...)
			continue
		}
		flushInline()
		out = append(out, n)
	}
	flushInline()
	return out
}

// normBlock 规范化一个块，返回替换它的节点（可能为空或多个）。
func (e *ed) normBlock(n Node) []Node {
	switch {
	case isTextblock(n.Type):
		e.normTextblock(&n)
		return []Node{n}
	case isAtom(&n):
		n.Content = nil
		return []Node{n}
	}
	switch n.Type {
	case tBulletList, tOrderedList, tTaskList:
		var items []Node
		for _, c := range n.Content {
			if isItem(c.Type) {
				items = append(items, e.normItem(c, n.Type))
				continue
			}
			if isList(c.Type) {
				// 列表直接套列表：把里面的项提上来
				for _, cc := range c.Content {
					items = append(items, e.normItem(cc, n.Type))
				}
				continue
			}
			for _, b := range e.normContainerChildren([]Node{c}) {
				items = append(items, e.normItem(Node{Type: tListItem, Content: []Node{b}}, n.Type))
			}
		}
		if len(items) == 0 {
			return nil
		}
		n.Content = items
		if n.Type == tOrderedList {
			if s := attrNum(&n, "start", 1); s == 1 {
				delAttr(&n, "start")
			}
		}
		return []Node{n}
	case tBlockquote, tCallout:
		n.Content = e.normChildren(n.Content)
		if len(n.Content) == 0 {
			n.Content = []Node{e.withIDs(para())}
		}
		return []Node{n}
	case tSyncedBlock:
		n.Content = e.normChildren(n.Content)
		return []Node{n}
	case tToggle:
		var title *Node
		var body []Node
		for i := range n.Content {
			c := n.Content[i]
			switch {
			case c.Type == tToggleTitle && title == nil:
				cc := c
				title = &cc
			case c.Type == tToggleBody:
				body = append(body, c.Content...)
			default:
				body = append(body, c)
			}
		}
		if title == nil {
			title = &Node{Type: tToggleTitle}
		}
		e.normTextblock(title)
		bodyNode := Node{Type: tToggleBody, Content: e.normChildren(body)}
		n.Content = []Node{*title, bodyNode}
		if lv := attrNum(&n, "level", 0); lv < 0 || lv > 3 {
			delAttr(&n, "level")
		}
		return []Node{n}
	case tColumns:
		var cols []Node
		for _, c := range n.Content {
			if c.Type != tColumn {
				c = Node{Type: tColumn, Content: []Node{c}}
			}
			c.Content = e.normChildren(c.Content)
			if len(c.Content) == 0 {
				continue
			}
			cols = append(cols, c)
		}
		switch len(cols) {
		case 0:
			return nil
		case 1:
			return cols[0].Content
		}
		n.Content = cols
		return []Node{n}
	case tTable:
		return e.normTable(n)
	case tListItem, tTaskItem:
		return e.normContainerChildren([]Node{n})
	case tToggleTitle, tToggleBody, tColumn, tTableRow, tTableCell, tTableHeader:
		return e.normContainerChildren([]Node{n})
	}
	// 未知类型：原样保留（向前兼容）
	return []Node{n}
}

func (e *ed) normChildren(ns []Node) []Node {
	var out []Node
	for _, c := range e.normContainerChildren(ns) {
		out = append(out, e.normBlock(c)...)
	}
	return out
}

// normItem 规范化列表项：类型跟随列表，第一个子节点是段落。
func (e *ed) normItem(n Node, listType string) Node {
	if listType == tTaskList {
		if n.Type != tTaskItem {
			n.Type = tTaskItem
		}
		if n.Attrs == nil || n.Attrs["checked"] == nil {
			setAttr(&n, "checked", false)
		}
	} else if n.Type != tListItem {
		n.Type = tListItem
		delAttr(&n, "checked")
	}
	kids := e.normChildren(n.Content)
	if len(kids) == 0 || kids[0].Type != tParagraph {
		kids = append([]Node{e.withIDs(para())}, kids...)
	}
	n.Content = kids
	return n
}

func (e *ed) normTextblock(n *Node) {
	if n.Type == tHeading {
		lv := attrNum(n, "level", 1)
		if lv < 1 {
			lv = 1
		}
		if lv > 3 {
			lv = 3
		}
		setAttr(n, "level", lv)
	}
	var inl []Node
	for _, c := range n.Content {
		if inlineTypes[c.Type] || c.Type == tSel {
			inl = append(inl, c)
			continue
		}
		// 文本块里混进了块：取其文字
		inl = append(inl, Node{Type: tText, Text: plainTextOf(&c)})
	}
	cs := toCells(inl)
	if n.Type == tCodeBlock {
		cs = codeCells(cs)
	}
	setLeafCells(n, cs)
	if len(n.Content) == 0 {
		n.Content = nil
	}
}

func (e *ed) normTable(n Node) []Node {
	var rows []Node
	maxw := 0
	for _, r := range n.Content {
		if r.Type != tTableRow {
			if isCell(r.Type) {
				r = Node{Type: tTableRow, Content: []Node{r}}
			} else {
				r = Node{Type: tTableRow, Content: []Node{{Type: tTableCell, Content: []Node{r}}}}
			}
		}
		var cells []Node
		w := 0
		for _, c := range r.Content {
			if !isCell(c.Type) {
				c = Node{Type: tTableCell, Content: []Node{c}}
			}
			var ps []Node
			for _, b := range e.normChildren(c.Content) {
				if b.Type == tParagraph {
					ps = append(ps, b)
					continue
				}
				// 单元格里只放段落：别的块取文字
				ps = append(ps, e.withIDs(Node{Type: tParagraph, Content: fromCells(textCellsInline(plainTextOf(&b), nil))}))
			}
			if len(ps) == 0 {
				ps = []Node{e.withIDs(para())}
			}
			c.Content = ps
			cells = append(cells, c)
			cs := int(attrNum(&c, "colspan", 1))
			if cs < 1 {
				cs = 1
			}
			w += cs
		}
		if len(cells) == 0 {
			continue
		}
		r.Content = cells
		rows = append(rows, r)
		if w > maxw {
			maxw = w
		}
	}
	if len(rows) == 0 {
		return nil
	}
	// 行补齐（不考虑跨行合并的占位，与网页版 fixTables 的常见情形一致）
	hasRowspan := false
	for _, r := range rows {
		for _, c := range r.Content {
			if attrNum(&c, "rowspan", 1) > 1 {
				hasRowspan = true
			}
		}
	}
	if !hasRowspan {
		for i := range rows {
			w := 0
			for _, c := range rows[i].Content {
				cs := int(attrNum(&c, "colspan", 1))
				if cs < 1 {
					cs = 1
				}
				w += cs
			}
			for ; w < maxw; w++ {
				ct := tTableCell
				if i == 0 && len(rows[i].Content) > 0 && rows[i].Content[0].Type == tTableHeader {
					ct = tTableHeader
				}
				rows[i].Content = append(rows[i].Content, Node{Type: ct, Content: []Node{e.withIDs(para())}})
			}
		}
	}
	n.Content = rows
	return []Node{n}
}

// plainTextOf 取节点的纯文字（块之间换行）。
func plainTextOf(n *Node) string {
	if n.Type == tText {
		return n.Text
	}
	if inlineTypes[n.Type] {
		return inlineAtomText(n)
	}
	if isTextblock(n.Type) {
		return textOf(stripSentinels(toCells(n.Content)))
	}
	switch n.Type {
	case tMathBlock:
		return attrStr(n, "latex")
	case tMermaid, tGraphviz:
		return attrStr(n, "code")
	}
	var parts []string
	for i := range n.Content {
		if s := plainTextOf(&n.Content[i]); s != "" {
			parts = append(parts, s)
		}
	}
	return joinLines(parts)
}

func joinLines(ps []string) string {
	s := ""
	for i, p := range ps {
		if i > 0 {
			s += "\n"
		}
		s += p
	}
	return s
}

func sortStrings(s []string) { sort.Strings(s) }
