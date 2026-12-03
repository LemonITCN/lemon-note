package editcore

import (
	"encoding/json"
)

type moveToArgs struct {
	// Target 是放下位置所在的顶层块 id；Leaf（文本叶子编号）或 Path（块内子节点路径）给出时落在该节点所属单元旁边（嵌套位置，例如列表项之间、
	// 折叠内容里、分栏的某一列里）。
	Target string `json:"target"`
	Leaf   *int   `json:"leaf"`
	Path   []int  `json:"path"`
	// Side：before / after 放在目标前后；left / right 与目标并排成分栏（目标已在分栏里时新增一列）。
	Side string `json:"side"`
	// PageID 不为空时表示拖到了页面树的节点上：块从本页删除，side_effects 里 move_to_page 带上块 JSON，
	// 由界面追加到那个页面末尾。
	PageID string `json:"page_id"`
}

const tagMove = "\x00mv"
const tagTarget = "\x00tg"

// cmdMoveTo 拖动块（块把手拖放）。源是块选择（顶层块）或节点 / 文本选区所在单元（嵌套块）。
//   - 放在目标前后：目标是列表项而源不是列表项时，列表在该处拆开；源是列表项而目标不在列表里时，包进同类型列表。
//   - 放在目标左右：与目标并排成两列（目标已在分栏的某一列里时，在那一列旁边新增一列；各列宽度重置为等分）。
//   - 拖进自己里面、拖到自己旁边都不动。
func cmdMoveTo(e *ed, raw json.RawMessage) error {
	var args moveToArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	// 源
	var srcs []path
	switch {
	case e.selBlocks != nil:
		for _, i := range e.selectedTops() {
			srcs = append(srcs, path{i})
		}
	case e.nodeSel() != nil:
		srcs = []path{unitOf(&e.doc, e.nodeSel())}
	default:
		p, cs, a, h := e.textSel()
		if p == nil {
			return e.noop()
		}
		e.writeSel(p, cs, a, h)
		srcs = []path{unitOf(&e.doc, p)}
	}
	if len(srcs) == 0 {
		return e.noop()
	}
	if args.PageID != "" {
		var moved []Node
		for _, s := range srcs {
			c := clone(*e.at(s))
			stripSelMarkers(&c)
			moved = append(moved, c)
		}
		first := srcs[0]
		for k := len(srcs) - 1; k >= 0; k-- {
			e.removeCleanup(srcs[k])
		}
		e.clearSel()
		e.res.SideEffects = append(e.res.SideEffects, SideEffect{Kind: "move_to_page", PageID: args.PageID, Blocks: moved})
		cp := first.parent()
		for len(cp) > 0 && e.at(cp) == nil {
			cp = cp.parent()
		}
		e.caretNear(cp, first.last())
		return nil
	}
	ti := topIndexOf(&e.doc, args.Target)
	if ti < 0 {
		return badRequest("拖放目标不在请求里：%s", args.Target)
	}
	target := path{ti}
	switch {
	case args.Path != nil:
		lp := subPath(&e.doc, ti, args.Path)
		if lp == nil {
			return badRequest("拖放目标的路径不存在")
		}
		target = unitOf(&e.doc, lp)
	case args.Leaf != nil:
		lp := textLeafPathOf(&e.doc, ti, *args.Leaf)
		if lp == nil {
			return badRequest("拖放目标的叶子序号超出范围")
		}
		target = unitOf(&e.doc, lp)
	}
	for _, s := range srcs {
		if target.hasPrefix(s) {
			return e.noop() // 拖进自己里面或拖到自己身上
		}
	}
	switch args.Side {
	case "before", "after", "left", "right":
	default:
		return badRequest("未知的放置方向：%s", args.Side)
	}
	// 取出源（记下原列表类型），标记目标
	setAttr(e.at(target), tagTarget, true)
	var moved []movedSrc
	for _, s := range srcs {
		n := clone(*e.at(s))
		lt := ""
		if isItem(n.Type) {
			lt = e.at(s.parent()).Type
		}
		setAttr(&n, tagMove, true)
		moved = append(moved, movedSrc{n, lt})
	}
	for k := len(srcs) - 1; k >= 0; k-- {
		e.removeCleanup(srcs[k])
	}
	target = findTagged(&e.doc, tagTarget)
	if target == nil {
		return e.noop()
	}
	delAttr(e.at(target), tagTarget)
	tn := e.at(target)
	cp := target.parent()
	cn := e.at(cp)
	var ns []Node
	for _, m := range moved {
		ns = append(ns, m.node)
	}
	switch args.Side {
	case "before", "after":
		if isList(cn.Type) {
			// 目标是列表项：源是列表项就作为同级项插入，否则在此拆开列表
			allItems := true
			for _, m := range moved {
				if !isItem(m.node.Type) && !isList(m.node.Type) {
					allItems = false
				}
			}
			if allItems {
				var items []Node
				for _, m := range moved {
					if isList(m.node.Type) {
						for _, it := range m.node.Content {
							items = append(items, convertItem(it, cn.Type))
						}
						continue
					}
					items = append(items, convertItem(m.node, cn.Type))
				}
				at := target.last()
				if args.Side == "after" {
					at++
				}
				insertAt(&e.doc, cp, at, items...)
				break
			}
			ns = e.wrapItems(moved[0].listType, ns)
			if args.Side == "after" {
				e.insertAfterUnit(target, ns...)
			} else {
				e.insertBeforeUnit(target, ns...)
			}
			break
		}
		ns = e.wrapLooseItems(moved)
		at := target.last()
		if args.Side == "after" {
			at++
		}
		insertAt(&e.doc, cp, at, ns...)
		e.joinAdjacentLists(cp, at+len(ns)-1)
		e.joinAdjacentLists(cp, at)
	case "left", "right":
		if isList(cn.Type) || isItem(tn.Type) || isCell(cn.Type) {
			return badRequest("列表项、表格单元格旁边不能分栏")
		}
		ns = e.wrapLooseItems(moved)
		if cn.Type == tColumn {
			// 目标在分栏的一列里：在这一列旁边新增一列
			colsP := cp.parent()
			at := cp.last()
			if args.Side == "right" {
				at++
			}
			insertAt(&e.doc, colsP, at, Node{Type: tColumn, Content: ns})
			cols := e.at(colsP)
			for i := range cols.Content {
				delAttr(&cols.Content[i], "width")
			}
			break
		}
		tcopy := clone(*tn)
		newCol := Node{Type: tColumn, Content: ns}
		oldCol := Node{Type: tColumn, Content: []Node{tcopy}}
		cols := Node{Type: tColumns, Content: []Node{oldCol, newCol}}
		if args.Side == "left" {
			cols.Content = []Node{newCol, oldCol}
		}
		if len(target) == 1 {
			// 目标是顶层块：分栏沿用目标的 id，目标换新 id（块链接仍指向这一处）
			if id := nodeID(tn); id != "" {
				setAttr(&cols, "id", id)
				c := &cols.Content[0]
				if args.Side == "left" {
					c = &cols.Content[1]
				}
				setAttr(&c.Content[0], "id", e.newID())
			}
		}
		replaceAt(&e.doc, target, e.withIDs(cols))
	}
	// 选中移动过的块（顶层时是块选择，嵌套时选中所在顶层块）
	var sel []string
	for i := range e.doc.Content {
		top := &e.doc.Content[i]
		found := false
		walkNodes(top, path{i}, func(n *Node, _ path) bool {
			if n.Attrs != nil {
				if _, ok := n.Attrs[tagMove]; ok {
					delAttr(n, tagMove)
					found = true
				}
			}
			return !isTextblock(n.Type)
		})
		if found {
			sel = append(sel, nodeID(top))
		}
	}
	if e.findTextSentinel() == nil {
		e.selectBlocks(sel)
	} else {
		e.selSet = true
	}
	return nil
}

// wrapItems 把列表项包回列表（listType 为空时用无序列表）。
func (e *ed) wrapItems(listType string, ns []Node) []Node {
	var out []Node
	var items []Node
	if listType == "" {
		listType = tBulletList
	}
	flush := func() {
		if len(items) > 0 {
			out = append(out, e.withIDs(Node{Type: listType, Content: items}))
			items = nil
		}
	}
	for _, n := range ns {
		if isItem(n.Type) {
			items = append(items, convertItem(n, listType))
			continue
		}
		flush()
		out = append(out, n)
	}
	flush()
	return out
}

type movedSrc struct {
	node     Node
	listType string
}

// wrapLooseItems 把拖出来的列表项包进各自原来类型的列表（相邻同类型的合成一个列表）。
func (e *ed) wrapLooseItems(moved []movedSrc) []Node {
	var out, items []Node
	cur := ""
	flush := func() {
		if len(items) > 0 {
			out = append(out, e.withIDs(Node{Type: cur, Content: items}))
			items = nil
		}
	}
	for _, m := range moved {
		if isItem(m.node.Type) {
			if cur != m.listType {
				flush()
			}
			cur = m.listType
			items = append(items, convertItem(m.node, cur))
			continue
		}
		flush()
		out = append(out, m.node)
	}
	flush()
	return out
}

func findTagged(root *Node, tag string) path {
	var found path
	walkNodes(root, nil, func(n *Node, p path) bool {
		if found != nil {
			return false
		}
		if n.Attrs != nil {
			if _, ok := n.Attrs[tag]; ok {
				found = append(path(nil), p...)
				return false
			}
		}
		return !isTextblock(n.Type)
	})
	return found
}

func (e *ed) findTextSentinel() path {
	var found path
	walkNodes(&e.doc, nil, func(n *Node, p path) bool {
		if found != nil {
			return false
		}
		if isTextblock(n.Type) {
			for _, c := range n.Content {
				if c.Type == tSel {
					found = append(path(nil), p...)
				}
			}
			return false
		}
		return true
	})
	return found
}

// ---------- 表格 ----------

type tableArgs struct {
	Op string `json:"op"`
}

// TableOps 是表格操作。
var TableOps = []string{"add_row_before", "add_row_after", "add_col_before", "add_col_after", "delete_row", "delete_col", "toggle_header_row", "toggle_header_col", "delete_table"}

// cmdTable 表格操作（光标在单元格里）：加行 / 加列 / 删行 / 删列 / 切换标题行 / 标题列 / 删除表格。
// 列按单元格在行里的序号计算（合并单元格按一格算）。删到没有行或列时删除整个表格。
func cmdTable(e *ed, raw json.RawMessage) error {
	var args tableArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	if !contains(TableOps, args.Op) {
		return badRequest("未知的表格操作：%s", args.Op)
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	cellP := nearestCell(&e.doc, p)
	if cellP == nil {
		e.writeSel(p, cs, a, h)
		return e.noop()
	}
	e.writeSel(p, cs, a, h)
	e.selSet = true
	rowP := cellP.parent()
	tblP := rowP.parent()
	r, c := rowP.last(), cellP.last()
	tbl := e.at(tblP)
	emptyCell := func(t string) Node { return Node{Type: t, Content: []Node{e.withIDs(para())}} }
	rowLike := func(src *Node, header bool) Node {
		row := Node{Type: tTableRow}
		for i := range src.Content {
			t := tTableCell
			if header || (src.Content[i].Type == tTableHeader && i == 0 && r > 0) {
				t = src.Content[i].Type
			}
			row.Content = append(row.Content, emptyCell(t))
		}
		return row
	}
	switch args.Op {
	case "add_row_before":
		insertAt(&e.doc, tblP, r, rowLike(&tbl.Content[r], false))
	case "add_row_after":
		insertAt(&e.doc, tblP, r+1, rowLike(&tbl.Content[r], false))
	case "add_col_before", "add_col_after":
		at := c
		if args.Op == "add_col_after" {
			at = c + 1
		}
		for ri := range tbl.Content {
			row := &tbl.Content[ri]
			t := tTableCell
			if ri == 0 && len(row.Content) > 0 && row.Content[min(c, len(row.Content)-1)].Type == tTableHeader {
				t = tTableHeader
			}
			k := min(at, len(row.Content))
			row.Content = append(row.Content[:k:k], append([]Node{emptyCell(t)}, row.Content[k:]...)...)
		}
	case "delete_row":
		if len(tbl.Content) <= 1 {
			return e.deleteTable(tblP)
		}
		removeAt(&e.doc, rowP)
		nr := min(r, len(e.at(tblP).Content)-1)
		cc := min(c, len(e.at(tblP).Content[nr].Content)-1)
		e.caretAt(firstLeaf(&e.doc, tblP.child(nr).child(cc)), 0)
	case "delete_col":
		maxw := 0
		for _, row := range tbl.Content {
			maxw = max(maxw, len(row.Content))
		}
		if maxw <= 1 {
			return e.deleteTable(tblP)
		}
		for ri := range tbl.Content {
			row := &tbl.Content[ri]
			if c < len(row.Content) {
				row.Content = append(row.Content[:c:c], row.Content[c+1:]...)
			}
		}
		nc := min(c, len(e.at(tblP).Content[r].Content)-1)
		e.caretAt(firstLeaf(&e.doc, tblP.child(r).child(nc)), 0)
	case "toggle_header_row":
		row := &tbl.Content[0]
		to := tTableHeader
		if allType(row.Content, tTableHeader) {
			to = tTableCell
		}
		for i := range row.Content {
			row.Content[i].Type = to
		}
	case "toggle_header_col":
		all := true
		for _, row := range tbl.Content {
			if len(row.Content) > 0 && row.Content[0].Type != tTableHeader {
				all = false
			}
		}
		for ri := range tbl.Content {
			if len(tbl.Content[ri].Content) == 0 {
				continue
			}
			if all {
				if ri > 0 || !allType(tbl.Content[0].Content, tTableHeader) {
					tbl.Content[ri].Content[0].Type = tTableCell
				}
			} else {
				tbl.Content[ri].Content[0].Type = tTableHeader
			}
		}
	case "delete_table":
		return e.deleteTable(tblP)
	}
	return nil
}

func allType(ns []Node, t string) bool {
	for _, n := range ns {
		if n.Type != t {
			return false
		}
	}
	return len(ns) > 0
}

func (e *ed) deleteTable(tblP path) error {
	cp := tblP.parent()
	idx := tblP.last()
	e.clearSel()
	e.removeCleanup(tblP)
	for len(cp) > 0 && e.at(cp) == nil {
		idx = cp.last()
		cp = cp.parent()
	}
	e.caretNear(cp, idx)
	return nil
}
