package editcore

// 结构操作：「单元」是叶子所属的可移动块——列表项的第一个段落属于列表项，折叠标题属于折叠块，其余叶子就是
// 它自己。命令以单元为粒度做缩进、上移下移、转换、复制、删除。

// unitOf 返回叶子 p 所属的单元。
func unitOf(doc *Node, p path) path {
	if len(p) >= 2 {
		n := nodeAt(doc, p)
		par := nodeAt(doc, p.parent())
		if isItem(par.Type) && p.last() == 0 && n.Type == tParagraph {
			return p.parent()
		}
		if n.Type == tToggleTitle {
			return p.parent()
		}
	}
	return p
}

// containerType 返回 p 的父节点类型。
func (e *ed) containerType(p path) string {
	if len(p) <= 1 {
		return tDoc
	}
	return e.at(p.parent()).Type
}

// convertItem 把列表项转换成 listType 需要的项类型。
func convertItem(it Node, listType string) Node {
	if listType == tTaskList {
		if it.Type != tTaskItem {
			it.Type = tTaskItem
			if it.Attrs == nil || it.Attrs["checked"] == nil {
				setAttr(&it, "checked", false)
			}
		}
	} else if it.Type != tListItem {
		it.Type = tListItem
		delAttr(&it, "checked")
	}
	return it
}

// newListLike 创建与 l 同类型的新列表（不带 id 与 start）。
func (e *ed) newListLike(l *Node, items []Node) Node {
	a := copyAttrsNoID(l.Attrs)
	if a != nil {
		delete(a, "start")
		if len(a) == 0 {
			a = nil
		}
	}
	return e.withIDs(Node{Type: l.Type, Attrs: a, Content: items})
}

// liftItem 把列表项变成普通块（列表项退格、空项回车、转换为正文）：项的段落与子块放到列表所在的容器里，
// 列表在这一项处拆成前后两段。返回段落的新路径。
func (e *ed) liftItem(item path) path {
	lp := item.parent()
	l := e.at(lp)
	idx := item.last()
	it := clone(l.Content[idx])
	pre := cloneAll(l.Content[:idx])
	post := cloneAll(l.Content[idx+1:])
	var repl []Node
	if len(pre) > 0 {
		l1 := Node{Type: l.Type, Attrs: cloneAttrs(l.Attrs), Content: pre}
		repl = append(repl, l1)
	}
	lifted := it.Content
	if len(lifted) == 0 {
		lifted = []Node{e.withIDs(para())}
	}
	if len(pre) == 0 && len(post) == 0 && len(lp) == 1 {
		// 整个列表只剩这一项：段落沿用列表的顶层 id（块链接不断）
		if id := nodeID(l); id != "" && blockTypes[lifted[0].Type] {
			setAttr(&lifted[0], "id", id)
		}
	}
	repl = append(repl, lifted...)
	if len(post) > 0 {
		if len(pre) == 0 {
			repl = append(repl, Node{Type: l.Type, Attrs: cloneAttrs(l.Attrs), Content: post})
		} else {
			repl = append(repl, e.newListLike(l, post))
		}
	}
	replaceAt(&e.doc, lp, repl...)
	at := lp.last()
	if len(pre) > 0 {
		at++
	}
	return lp.sibling(at)
}

// outdentItem 取消缩进（Shift+Tab）：嵌套列表里的项移到外层列表、排在原父项后面，它后面的兄弟项变成它的
// 子项；顶层列表的项变成普通段落（与网页版 liftListItem 一致）。返回项（或段落）的新路径。
func (e *ed) outdentItem(item path) path {
	lp := item.parent()
	if len(lp) < 2 {
		return e.liftItem(item)
	}
	parentItem := lp.parent()
	if !isItem(e.at(parentItem).Type) {
		return e.liftItem(item)
	}
	outer := parentItem.parent()
	l := e.at(lp)
	idx := item.last()
	it := clone(l.Content[idx])
	post := cloneAll(l.Content[idx+1:])
	ltype := l.Type
	l.Content = l.Content[:idx]
	if len(post) > 0 {
		n := len(it.Content)
		if n > 0 && it.Content[n-1].Type == ltype {
			it.Content[n-1].Content = append(it.Content[n-1].Content, post...)
		} else {
			it.Content = append(it.Content, e.withIDs(Node{Type: ltype, Content: post}))
		}
	}
	if len(e.at(lp).Content) == 0 {
		removeAt(&e.doc, lp)
	}
	ol := e.at(outer)
	it = convertItem(it, ol.Type)
	if len(it.Content) > 1 {
		// 子列表类型跟随（嵌套列表里的项可能是别的列表类型的子项）
		for i := 1; i < len(it.Content); i++ {
			if isList(it.Content[i].Type) {
				for j := range it.Content[i].Content {
					it.Content[i].Content[j] = convertItem(it.Content[i].Content[j], it.Content[i].Type)
				}
			}
		}
	}
	insertAt(&e.doc, outer, parentItem.last()+1, it)
	return outer.child(parentItem.last() + 1)
}

// indentItem 缩进（Tab）：项移进上一项的子列表（没有就新建一个同类型的子列表）。第一项不能缩进。
func (e *ed) indentItem(item path) (path, bool) {
	idx := item.last()
	if idx == 0 {
		return nil, false
	}
	lp := item.parent()
	l := e.at(lp)
	ltype := l.Type
	it := clone(l.Content[idx])
	removeAt(&e.doc, item)
	prevP := lp.child(idx - 1)
	prev := e.at(prevP)
	n := len(prev.Content)
	if n > 0 && prev.Content[n-1].Type == ltype {
		sub := &prev.Content[n-1]
		sub.Content = append(sub.Content, convertItem(it, ltype))
		return prevP.child(n - 1).child(len(sub.Content) - 1), true
	}
	nl := e.newListLike(l, []Node{convertItem(it, ltype)})
	prev.Content = append(prev.Content, nl)
	return prevP.child(n).child(0), true
}

// nestUnder 非列表块缩进（Notion 式）：成为上一块的子块。上一块是列表时放进最后一项，是折叠块时放进内容
// （并展开），是引用、标注框、同步块原件时放到末尾；上一块不能装子块时不动。
func (e *ed) nestUnder(u path) (path, bool) {
	idx := u.last()
	if idx == 0 {
		return nil, false
	}
	cp := u.parent()
	if isList(e.at(cp).Type) {
		return nil, false
	}
	prevP := cp.child(idx - 1)
	prev := e.at(prevP)
	var target path
	switch {
	case isList(prev.Type) && len(prev.Content) > 0:
		target = prevP.child(len(prev.Content) - 1)
	case prev.Type == tToggle && len(prev.Content) >= 2:
		setAttr(prev, "open", true)
		target = prevP.child(1)
	case prev.Type == tBlockquote || prev.Type == tCallout || (prev.Type == tSyncedBlock && attrStr(prev, "sourceId") == ""):
		target = prevP
	default:
		return nil, false
	}
	node := clone(*e.at(u))
	removeAt(&e.doc, u)
	t := e.at(target)
	t.Content = append(t.Content, node)
	return target.child(len(t.Content) - 1), true
}

// unnest 非列表块取消缩进：移出所在容器，放在容器后面。引用、标注框在这一块处拆成两段（保持视觉顺序）；
// 列表项里的子块移到列表后面（列表在该项后拆开）；折叠块、同步块里的子块移到它后面。页面顶层、分栏、
// 单元格里的块不动。
func (e *ed) unnest(u path) (path, bool) {
	if len(u) < 2 {
		return nil, false
	}
	cp := u.parent()
	c := e.at(cp)
	i := u.last()
	node := clone(*e.at(u))
	switch {
	case c.Type == tToggleBody:
		tp := cp.parent()
		removeAt(&e.doc, u)
		insertAt(&e.doc, tp.parent(), tp.last()+1, node)
		return tp.sibling(tp.last() + 1), true
	case c.Type == tSyncedBlock:
		removeAt(&e.doc, u)
		insertAt(&e.doc, cp.parent(), cp.last()+1, node)
		return cp.sibling(cp.last() + 1), true
	case c.Type == tBlockquote || c.Type == tCallout:
		pre := cloneAll(c.Content[:i])
		post := cloneAll(c.Content[i+1:])
		var repl []Node
		if len(pre) > 0 {
			repl = append(repl, Node{Type: c.Type, Attrs: cloneAttrs(c.Attrs), Content: pre})
		}
		if len(pre) == 0 && len(post) == 0 && len(cp) == 1 {
			if id := nodeID(c); id != "" {
				setAttr(&node, "id", id)
			}
		}
		repl = append(repl, node)
		if len(post) > 0 {
			if len(pre) == 0 {
				repl = append(repl, Node{Type: c.Type, Attrs: cloneAttrs(c.Attrs), Content: post})
			} else {
				repl = append(repl, e.withIDs(Node{Type: c.Type, Attrs: copyAttrsNoID(c.Attrs), Content: post}))
			}
		}
		replaceAt(&e.doc, cp, repl...)
		at := cp.last()
		if len(pre) > 0 {
			at++
		}
		return cp.sibling(at), true
	case isItem(c.Type) && i > 0:
		lp := cp.parent()
		l := e.at(lp)
		ii := cp.last()
		removeAt(&e.doc, u)
		l = e.at(lp)
		pre := cloneAll(l.Content[:ii+1])
		post := cloneAll(l.Content[ii+1:])
		repl := []Node{{Type: l.Type, Attrs: cloneAttrs(l.Attrs), Content: pre}, node}
		if len(post) > 0 {
			repl = append(repl, e.newListLike(l, post))
		}
		replaceAt(&e.doc, lp, repl...)
		return lp.sibling(lp.last() + 1), true
	}
	return nil, false
}

// removeCleanup 删除 p 处的节点，并清理因此变空的容器：空的引用 / 标注框 / 列 / 同步块原件 / 列表删除；
// 列表项的第一个段落被删掉时，项为空就删项，否则把子列表的项提到外层（见 dissolveItemHead）。
func (e *ed) removeCleanup(p path) {
	removeAt(&e.doc, p)
	e.cleanupUp(p.parent(), p.last())
}

func (e *ed) cleanupUp(cp path, removedIdx int) {
	if len(cp) == 0 {
		return
	}
	c := e.at(cp)
	switch {
	case c.Type == tBlockquote || c.Type == tCallout || c.Type == tColumn || isList(c.Type):
		if len(c.Content) == 0 {
			e.removeCleanup(cp)
		}
	case isItem(c.Type):
		if removedIdx == 0 {
			if len(c.Content) == 0 {
				e.removeCleanup(cp)
			} else {
				e.dissolveItemHead(cp)
			}
		}
	}
}

// dissolveItemHead 处理第一个段落被拿走的列表项：剩下的全是列表时，把它们的项按顺序提到外层列表里替换这一项；
// 否则补一个空段落（与 CRDT 物化规则一致）。
func (e *ed) dissolveItemHead(ip path) {
	it := e.at(ip)
	allLists := len(it.Content) > 0
	for _, c := range it.Content {
		if !isList(c.Type) {
			allLists = false
		}
	}
	if !allLists {
		if len(it.Content) == 0 || it.Content[0].Type != tParagraph {
			it.Content = append([]Node{e.withIDs(para())}, it.Content...)
		}
		return
	}
	lt := e.at(ip.parent()).Type
	var items []Node
	for _, l := range it.Content {
		for _, x := range l.Content {
			items = append(items, convertItem(clone(x), lt))
		}
	}
	replaceAt(&e.doc, ip, items...)
}

// insertAfterUnit 在单元 u 后面插入块。u 是列表项时在该项后把列表拆开再插入；u 在表格单元格里时插到表格后面。
// 返回第一个插入节点的路径。
func (e *ed) insertAfterUnit(u path, ns ...Node) path {
	if cellP := nearestCell(&e.doc, u); cellP != nil {
		tbl := cellP.parent().parent()
		insertAt(&e.doc, tbl.parent(), tbl.last()+1, ns...)
		return tbl.sibling(tbl.last() + 1)
	}
	cp := u.parent()
	c := e.at(cp)
	if isList(c.Type) {
		i := u.last()
		pre := cloneAll(c.Content[:i+1])
		post := cloneAll(c.Content[i+1:])
		repl := []Node{{Type: c.Type, Attrs: cloneAttrs(c.Attrs), Content: pre}}
		repl = append(repl, ns...)
		if len(post) > 0 {
			repl = append(repl, e.newListLike(c, post))
		}
		replaceAt(&e.doc, cp, repl...)
		return cp.sibling(cp.last() + 1)
	}
	if c.Type == tToggle {
		// u 是折叠标题（不会发生：折叠标题的单元是折叠块本身）
		insertAt(&e.doc, cp.child(1), 0, ns...)
		return cp.child(1).child(0)
	}
	insertAt(&e.doc, cp, u.last()+1, ns...)
	return u.sibling(u.last() + 1)
}

// insertBeforeUnit 在单元 u 前面插入块（规则同 insertAfterUnit）。
func (e *ed) insertBeforeUnit(u path, ns ...Node) path {
	if cellP := nearestCell(&e.doc, u); cellP != nil {
		tbl := cellP.parent().parent()
		insertAt(&e.doc, tbl.parent(), tbl.last(), ns...)
		return tbl
	}
	cp := u.parent()
	c := e.at(cp)
	if isList(c.Type) {
		i := u.last()
		pre := cloneAll(c.Content[:i])
		post := cloneAll(c.Content[i:])
		var repl []Node
		if len(pre) > 0 {
			repl = append(repl, Node{Type: c.Type, Attrs: cloneAttrs(c.Attrs), Content: pre})
		}
		repl = append(repl, ns...)
		if len(pre) > 0 {
			repl = append(repl, e.newListLike(c, post))
		} else {
			repl = append(repl, Node{Type: c.Type, Attrs: cloneAttrs(c.Attrs), Content: post})
		}
		replaceAt(&e.doc, cp, repl...)
		if len(pre) > 0 {
			return cp.sibling(cp.last() + 1)
		}
		return cp
	}
	insertAt(&e.doc, cp, u.last(), ns...)
	return u
}

// nearestCell 返回 p 所在的表格单元格路径（不在单元格里时为 nil）。
func nearestCell(doc *Node, p path) path {
	for _, q := range ancestorsOf(p) {
		if isCell(nodeAt(doc, q).Type) {
			return q
		}
	}
	return nil
}

// replaceUnit 用 ns 替换单元 u（u 是列表项且 ns 不是列表项时，列表在此拆开）。返回第一个新节点路径。
func (e *ed) replaceUnit(u path, ns ...Node) path {
	cp := u.parent()
	c := e.at(cp)
	if len(cp) > 0 && isList(c.Type) && (len(ns) == 0 || !isItem(ns[0].Type)) {
		i := u.last()
		pre := cloneAll(c.Content[:i])
		post := cloneAll(c.Content[i+1:])
		var repl []Node
		if len(pre) > 0 {
			repl = append(repl, Node{Type: c.Type, Attrs: cloneAttrs(c.Attrs), Content: pre})
		}
		repl = append(repl, ns...)
		if len(post) > 0 {
			if len(pre) > 0 {
				repl = append(repl, e.newListLike(c, post))
			} else {
				repl = append(repl, Node{Type: c.Type, Attrs: cloneAttrs(c.Attrs), Content: post})
			}
		}
		replaceAt(&e.doc, cp, repl...)
		if len(pre) > 0 {
			return cp.sibling(cp.last() + 1)
		}
		return cp
	}
	if c.Type == tToggle && u.last() == 0 {
		// 不会发生：折叠标题的单元是折叠块
		return u
	}
	replaceAt(&e.doc, u, ns...)
	return u
}

// joinAdjacentLists 把容器 cp 里 idx 附近相邻的同类型列表合并（Notion 里连续的列表项就是一个列表）。
// 有序列表只在编号接得上时合并（与网页版输入规则的 joinPredicate 一致）。
func (e *ed) joinAdjacentLists(cp path, idx int) {
	c := e.at(cp)
	if c == nil {
		return
	}
	for _, i := range []int{idx, idx - 1} {
		c = e.at(cp)
		if i < 0 || i+1 >= len(c.Content) {
			continue
		}
		a, b := &c.Content[i], &c.Content[i+1]
		if !isList(a.Type) || a.Type != b.Type {
			continue
		}
		if a.Type == tOrderedList {
			bs := attrNum(b, "start", 1)
			if bs != 1 && bs != attrNum(a, "start", 1)+float64(len(a.Content)) {
				continue
			}
		}
		a.Content = append(a.Content, b.Content...)
		c.Content = append(c.Content[:i+1:i+1], c.Content[i+2:]...)
	}
}
