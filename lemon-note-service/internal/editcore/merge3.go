package editcore

import "strings"

// Merge3 三方合并一个块（界面撤销 / 重做用，§11.6）：base 是这一步编辑之后的块，ours 是想要的结果（撤销时
// 是这一步之前的块），theirs 是现在的块（可能已经合并进别人的改动）。
//
//   - theirs 与 base 相同（没人动过）：直接用 ours；
//   - 三者结构相同（节点类型与层次一致）：逐个叶子做文字三方合并（各自改动区间不重叠就都保留），节点属性
//     逐键合并（ours 改了的键用 ours，否则用 theirs）；
//   - 其余情形（结构被别人改了、改动区间重叠）：返回 theirs 与 clean=false，界面放弃这一块的撤销并提示，
//     保证不会撤掉别人的字。
func Merge3(base, ours, theirs Node) (Node, bool) {
	b, o, t := canonJSON(base), canonJSON(ours), canonJSON(theirs)
	switch {
	case t == b, o == t:
		return clone(ours), true
	case o == b:
		return clone(theirs), true
	}
	if skeleton(&base) != skeleton(&ours) || skeleton(&base) != skeleton(&theirs) {
		return clone(theirs), false
	}
	out := clone(theirs)
	if !merge3Walk(&base, &ours, &out) {
		return clone(theirs), false
	}
	return out, true
}

func skeleton(n *Node) string {
	var b strings.Builder
	var walk func(n *Node)
	walk = func(n *Node) {
		b.WriteString(n.Type)
		if isTextblock(n.Type) || inlineTypes[n.Type] {
			return
		}
		b.WriteByte('(')
		for i := range n.Content {
			if i > 0 {
				b.WriteByte(',')
			}
			walk(&n.Content[i])
		}
		b.WriteByte(')')
	}
	walk(n)
	return b.String()
}

func merge3Walk(b, o, t *Node) bool {
	// 属性逐键合并
	keys := map[string]bool{}
	for k := range b.Attrs {
		keys[k] = true
	}
	for k := range o.Attrs {
		keys[k] = true
	}
	for k := range keys {
		var bv, ov any
		if b.Attrs != nil {
			bv = b.Attrs[k]
		}
		if o.Attrs != nil {
			ov = o.Attrs[k]
		}
		if canonJSON(bv) != canonJSON(ov) {
			setAttr(t, k, cloneValue(ov))
		}
	}
	if isTextblock(b.Type) {
		cs, ok := merge3Cells(toCells(b.Content), toCells(o.Content), toCells(t.Content))
		if !ok {
			return false
		}
		setLeafCells(t, cs)
		return true
	}
	for i := range b.Content {
		if !merge3Walk(&b.Content[i], &o.Content[i], &t.Content[i]) {
			return false
		}
	}
	return true
}

func cellSig(c cell) string {
	if c.node != nil {
		return canonJSON(*c.node)
	}
	return string(c.r) + canonJSON(sortMarks(c.marks))
}

func commonPrefix(a, b []cell) int {
	n := 0
	for n < len(a) && n < len(b) && cellSig(a[n]) == cellSig(b[n]) {
		n++
	}
	return n
}

func commonSuffix(a, b []cell) int {
	n := 0
	for n < len(a) && n < len(b) && cellSig(a[len(a)-1-n]) == cellSig(b[len(b)-1-n]) {
		n++
	}
	return n
}

// merge3Cells 文字三方合并：各自取一个改动区间（公共前后缀之外），不重叠时都保留。
func merge3Cells(b, o, t []cell) ([]cell, bool) {
	op := commonPrefix(b, o)
	os := commonSuffix(b[op:], o[op:])
	if op == len(b) && op == len(o) {
		return t, true
	}
	tp := commonPrefix(b, t)
	ts := commonSuffix(b[tp:], t[tp:])
	if tp == len(b) && tp == len(t) {
		return o, true
	}
	oStart, oEnd := op, len(b)-os
	tStart, tEnd := tp, len(b)-ts
	mid := o[op : len(o)-os]
	if oEnd > tStart && tEnd > oStart {
		return nil, false
	}
	var out []cell
	if oEnd <= tStart {
		out = append(out, t[:oStart]...)
		out = append(out, mid...)
		out = append(out, t[oEnd:]...)
		return out, true
	}
	delta := len(t) - len(b)
	out = append(out, t[:oStart+delta]...)
	out = append(out, mid...)
	out = append(out, t[oEnd+delta:]...)
	return out, true
}
