package editcore

// 路径：从窗口伪根（doc）出发的子节点下标序列。path{3} 是窗口里第 4 个顶层块，path{3, 0, 1} 是它的第一个
// 子节点的第二个子节点。节点指针在树被修改后可能失效，修改后要重新取。

type path []int

func (p path) parent() path {
	if len(p) == 0 {
		return nil
	}
	return append(path(nil), p[:len(p)-1]...)
}

func (p path) last() int { return p[len(p)-1] }

func (p path) child(i int) path {
	q := make(path, len(p)+1)
	copy(q, p)
	q[len(p)] = i
	return q
}

func (p path) sibling(i int) path {
	q := append(path(nil), p...)
	q[len(q)-1] = i
	return q
}

func (p path) equal(q path) bool {
	if len(p) != len(q) {
		return false
	}
	for i := range p {
		if p[i] != q[i] {
			return false
		}
	}
	return true
}

// hasPrefix 判断 q 是不是 p 的祖先（或相等）。
func (p path) hasPrefix(q path) bool {
	if len(q) > len(p) {
		return false
	}
	for i := range q {
		if p[i] != q[i] {
			return false
		}
	}
	return true
}

// before 判断 p 在文档顺序上是否在 q 之前（祖先算在前）。
func (p path) before(q path) bool {
	for i := 0; i < len(p) && i < len(q); i++ {
		if p[i] != q[i] {
			return p[i] < q[i]
		}
	}
	return len(p) < len(q)
}

func nodeAt(root *Node, p path) *Node {
	n := root
	for _, i := range p {
		if i < 0 || i >= len(n.Content) {
			return nil
		}
		n = &n.Content[i]
	}
	return n
}

// removeAt 删除 p 处的节点并返回它。
func removeAt(root *Node, p path) Node {
	par := nodeAt(root, p.parent())
	i := p.last()
	n := par.Content[i]
	par.Content = append(par.Content[:i:i], par.Content[i+1:]...)
	return n
}

// insertAt 在 parent 的第 idx 个子节点前插入。
func insertAt(root *Node, parent path, idx int, ns ...Node) {
	par := nodeAt(root, parent)
	if idx > len(par.Content) {
		idx = len(par.Content)
	}
	out := make([]Node, 0, len(par.Content)+len(ns))
	out = append(out, par.Content[:idx]...)
	out = append(out, ns...)
	out = append(out, par.Content[idx:]...)
	par.Content = out
}

// replaceAt 用 ns 替换 p 处的节点（ns 可以为空，即删除）。
func replaceAt(root *Node, p path, ns ...Node) {
	par := nodeAt(root, p.parent())
	i := p.last()
	out := make([]Node, 0, len(par.Content)-1+len(ns))
	out = append(out, par.Content[:i]...)
	out = append(out, ns...)
	out = append(out, par.Content[i+1:]...)
	par.Content = out
}

// leafPaths 按文档顺序列出 n 下面的叶子（文本块与原子块），路径相对 base。
func leafPaths(n *Node, base path) []path {
	var out []path
	var walk func(n *Node, p path)
	walk = func(n *Node, p path) {
		if isLeaf(n) {
			out = append(out, append(path(nil), p...))
			return
		}
		for i := range n.Content {
			walk(&n.Content[i], p.child(i))
		}
	}
	walk(n, base)
	return out
}

// walkNodes 先序遍历（含 n 自己），fn 返回 false 时不进入子节点。
func walkNodes(n *Node, p path, fn func(n *Node, p path) bool) {
	if !fn(n, p) {
		return
	}
	for i := range n.Content {
		walkNodes(&n.Content[i], p.child(i), fn)
	}
}

// topIndexOf 返回窗口里 id 对应的顶层下标。
func topIndexOf(doc *Node, id string) int {
	for i := range doc.Content {
		if nodeID(&doc.Content[i]) == id {
			return i
		}
	}
	return -1
}

// ancestorsOf 返回从 doc 到 p（不含 p）路上的所有祖先路径，由近到远。
func ancestorsOf(p path) []path {
	var out []path
	for q := p.parent(); len(q) > 0; q = q.parent() {
		out = append(out, q)
	}
	return out
}

// nearestIsolating 返回 p 所在最近的隔离容器（单元格、分栏的列、同步块原件）：退格 / 删除合并不跨出它。
func nearestIsolating(doc *Node, p path) path {
	for _, q := range ancestorsOf(p) {
		t := nodeAt(doc, q).Type
		if isCell(t) || t == tColumn || t == tSyncedBlock {
			return q
		}
	}
	return nil
}

// textLeafPaths 按文档顺序列出 n 下面的文本叶子（paragraph、heading、codeBlock、toggleTitle），路径相对 base。
// 这就是选区 leaf 的编号，与 CRDT 的叶子编号（§10.6 crdt.TextLeaves）完全一致。
func textLeafPaths(n *Node, base path) []path {
	var out []path
	var walk func(n *Node, p path)
	walk = func(n *Node, p path) {
		if isTextblock(n.Type) {
			out = append(out, append(path(nil), p...))
			return
		}
		if isAtom(n) {
			return
		}
		for i := range n.Content {
			walk(&n.Content[i], p.child(i))
		}
	}
	walk(n, base)
	return out
}

// textLeafPathOf 由顶层下标与文本叶子编号求路径。
func textLeafPathOf(doc *Node, top, leaf int) path {
	if top < 0 || top >= len(doc.Content) {
		return nil
	}
	ls := textLeafPaths(&doc.Content[top], path{top})
	if leaf < 0 || leaf >= len(ls) {
		return nil
	}
	return ls[leaf]
}

// textLeafIndex 返回文本叶子 p 在其顶层块里的编号（不是文本叶子时 -1）。
func textLeafIndex(doc *Node, p path) int {
	if len(p) == 0 {
		return -1
	}
	return indexOfPath(textLeafPaths(&doc.Content[p[0]], path{p[0]}), p)
}

// subPath 由顶层下标与块内子路径求文档路径（不存在时 nil）。
func subPath(doc *Node, top int, rel []int) path {
	if top < 0 || top >= len(doc.Content) {
		return nil
	}
	p := append(path{top}, rel...)
	if nodeAt(doc, p) == nil {
		return nil
	}
	return p
}

// firstLeaf / lastLeaf 返回 n 下面第一个 / 最后一个可见叶子（折叠起来的折叠块只看标题）。
func firstLeaf(doc *Node, p path) path {
	n := nodeAt(doc, p)
	if n == nil {
		return nil
	}
	if isLeaf(n) {
		return append(path{}, p...)
	}
	for i := range n.Content {
		if q := firstLeaf(doc, p.child(i)); q != nil {
			return q
		}
	}
	return nil
}

func lastLeaf(doc *Node, p path) path {
	n := nodeAt(doc, p)
	if n == nil {
		return nil
	}
	if isLeaf(n) {
		return append(path{}, p...)
	}
	if n.Type == tToggle && !attrBool(n, "open") && len(n.Content) > 0 {
		return lastLeaf(doc, p.child(0))
	}
	for i := len(n.Content) - 1; i >= 0; i-- {
		if q := lastLeaf(doc, p.child(i)); q != nil {
			return q
		}
	}
	return nil
}

// visibleLeaves 列出 scope 下按文档顺序可见的叶子（关闭的折叠块内容不算）。
func visibleLeaves(doc *Node, scope path) []path {
	var out []path
	var walk func(p path)
	walk = func(p path) {
		n := nodeAt(doc, p)
		if isLeaf(n) {
			out = append(out, p)
			return
		}
		for i := range n.Content {
			if n.Type == tToggle && i == 1 && !attrBool(n, "open") {
				continue
			}
			walk(p.child(i))
		}
	}
	walk(scope)
	return out
}
