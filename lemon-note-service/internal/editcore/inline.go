package editcore

import "strings"

// cell 是文本块内容展开后的一个单位：一个码点（带标记），或一个行内原子节点（hardBreak、mention、
// mathInline，自带标记），或一个零宽的选区哨兵。行内编辑都在 cell 序列上做，做完再合并回文字节点。
type cell struct {
	r     rune
	node  *Node
	marks []Mark
}

const objChar = '￼' // 行内原子在纯文本里的占位（与原生文本附件一致）

func (c cell) isSentinel() bool { return c.node != nil && c.node.Type == tSel }
func (c cell) isAtom() bool     { return c.node != nil && c.node.Type != tSel }

func (c cell) width() int {
	if c.node != nil {
		if c.node.Type == tSel {
			return 0
		}
		return 1
	}
	return utf16Len(c.r)
}

func (c cell) cellMarks() []Mark {
	if c.node != nil {
		return c.node.Marks
	}
	return c.marks
}

func sentinelCell(kind string) cell {
	return cell{node: &Node{Type: tSel, Attrs: map[string]any{"k": kind}}}
}

func sentinelKind(c cell) string {
	if !c.isSentinel() {
		return ""
	}
	s, _ := c.node.Attrs["k"].(string)
	return s
}

// toCells 展开行内内容。
func toCells(content []Node) []cell {
	var out []cell
	for i := range content {
		n := content[i]
		switch n.Type {
		case tText:
			ms := n.Marks
			for _, r := range n.Text {
				out = append(out, cell{r: r, marks: ms})
			}
		default:
			nn := clone(n)
			out = append(out, cell{node: &nn})
		}
	}
	return out
}

// fromCells 把 cell 序列合并回行内节点：相邻同标记文字合并为一个文字节点。
func fromCells(cs []cell) []Node {
	var out []Node
	var b strings.Builder
	var cur []Mark
	flush := func() {
		if b.Len() > 0 {
			out = append(out, Node{Type: tText, Text: b.String(), Marks: sortMarks(cloneMarks(cur))})
			b.Reset()
		}
	}
	for _, c := range cs {
		if c.node != nil {
			flush()
			n := clone(*c.node)
			n.Marks = sortMarks(n.Marks)
			out = append(out, n)
			continue
		}
		if b.Len() > 0 && !marksEqual(sortMarks(cur), sortMarks(c.marks)) {
			flush()
		}
		if b.Len() == 0 {
			cur = c.marks
		}
		b.WriteRune(c.r)
	}
	flush()
	return out
}

// plainOf 返回 cell 序列的纯文本：原子是 U+FFFC，哨兵不计。
func plainOf(cs []cell) string {
	var b strings.Builder
	for _, c := range cs {
		switch {
		case c.isSentinel():
		case c.node != nil:
			b.WriteRune(objChar)
		default:
			b.WriteRune(c.r)
		}
	}
	return b.String()
}

// textOf 返回 cell 序列的可读文字：hardBreak 为换行，提及与公式取其文字。
func textOf(cs []cell) string {
	var b strings.Builder
	for _, c := range cs {
		switch {
		case c.isSentinel():
		case c.node != nil:
			b.WriteString(inlineAtomText(c.node))
		default:
			b.WriteRune(c.r)
		}
	}
	return b.String()
}

func inlineAtomText(n *Node) string {
	switch n.Type {
	case tHardBreak:
		return "\n"
	case tMathInline:
		return attrStr(n, "latex")
	case tMention:
		switch attrStr(n, "kind") {
		case "date":
			s := attrStr(n, "date")
			if e := attrStr(n, "endDate"); e != "" {
				s += " ~ " + e
			}
			return s
		}
		if l := attrStr(n, "label"); l != "" {
			return l
		}
		return attrStr(n, "title")
	}
	return ""
}

// widthOf 返回 cell 序列的 UTF-16 长度。
func widthOf(cs []cell) int {
	n := 0
	for _, c := range cs {
		n += c.width()
	}
	return n
}

// indexAt 把 UTF-16 偏移换成 cell 下标（插入点）。偏移落在代理对中间时向前取整；超出范围取末尾。
// 同一偏移处有哨兵时返回哨兵之前的位置。
func indexAt(cs []cell, off int) int {
	if off <= 0 {
		return 0
	}
	acc := 0
	for i, c := range cs {
		w := c.width()
		if w == 0 {
			continue
		}
		if acc+w > off {
			return i
		}
		acc += w
		if acc == off {
			// 跳到下一个非零宽单位之前（哨兵留在原处）
			return i + 1
		}
	}
	return len(cs)
}

// offsetAt 返回 cell 下标处的 UTF-16 偏移。
func offsetAt(cs []cell, idx int) int {
	n := 0
	for i := 0; i < idx && i < len(cs); i++ {
		n += cs[i].width()
	}
	return n
}

// spliceCells 用 ins 替换 cs[from:to]，返回新序列。
func spliceCells(cs []cell, from, to int, ins ...cell) []cell {
	out := make([]cell, 0, len(cs)-(to-from)+len(ins))
	out = append(out, cs[:from]...)
	out = append(out, ins...)
	out = append(out, cs[to:]...)
	return out
}

// takeSentinels 取走序列里的哨兵，返回去掉哨兵后的序列与锚点、焦点下标（没有时为 -1）。
func takeSentinels(cs []cell) ([]cell, int, int) {
	a, h := -1, -1
	out := make([]cell, 0, len(cs))
	for _, c := range cs {
		if c.isSentinel() {
			switch sentinelKind(c) {
			case "a":
				a = len(out)
			case "h":
				h = len(out)
			}
			continue
		}
		out = append(out, c)
	}
	return out, a, h
}

// stripSentinels 去掉哨兵。
func stripSentinels(cs []cell) []cell {
	out, _, _ := takeSentinels(cs)
	return out
}

// textCells 把字符串展开为带同一组标记的 cell；\n 在非代码块里由调用方决定是否换成 hardBreak。
func textCells(s string, marks []Mark) []cell {
	out := make([]cell, 0, len(s))
	for _, r := range s {
		out = append(out, cell{r: r, marks: marks})
	}
	return out
}

// textCellsInline 把字符串展开为行内 cell：换行变 hardBreak，\r 去掉。
func textCellsInline(s string, marks []Mark) []cell {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	out := make([]cell, 0, len(s))
	for _, r := range s {
		if r == '\n' {
			out = append(out, cell{node: &Node{Type: tHardBreak}})
			continue
		}
		if r == 0 {
			r = '�'
		}
		out = append(out, cell{r: r, marks: marks})
	}
	return out
}

// codeCells 把行内 cell 转成代码块可用的纯文本 cell：原子换成文字，标记去掉。
func codeCells(cs []cell) []cell {
	out := make([]cell, 0, len(cs))
	for _, c := range cs {
		switch {
		case c.isSentinel():
			out = append(out, c)
		case c.node != nil:
			for _, r := range inlineAtomText(c.node) {
				out = append(out, cell{r: r})
			}
		default:
			out = append(out, cell{r: c.r})
		}
	}
	return out
}

// inlineFromCode 把代码文本 cell 转成行内 cell（换行变 hardBreak）。
func inlineFromCode(cs []cell) []cell {
	out := make([]cell, 0, len(cs))
	for _, c := range cs {
		if c.node == nil && c.r == '\n' {
			out = append(out, cell{node: &Node{Type: tHardBreak}})
			continue
		}
		out = append(out, c)
	}
	return out
}

// ---------- 叶子内容 ----------

func leafCells(n *Node) []cell {
	if !isTextblock(n.Type) {
		return nil
	}
	return toCells(n.Content)
}

func setLeafCells(n *Node, cs []cell) {
	if n.Type == tCodeBlock {
		cs = codeCells(cs)
	}
	n.Content = fromCells(cs)
	if n.Type == tCodeBlock {
		for i := range n.Content {
			n.Content[i].Marks = nil
		}
	}
}

// marksBefore 返回插入点 idx 处新输入文字应继承的标记：取前一个字符的标记，去掉不向后扩展的链接与评论
// （与 CRDT §10.1 的格式扩展规则一致）；行首时取后一个字符的标记（同样去掉链接与评论）。
func marksBefore(cs []cell, idx int) []Mark {
	j := idx - 1
	for j >= 0 && cs[j].isSentinel() {
		j--
	}
	var src []Mark
	if j >= 0 {
		if cs[j].node != nil && cs[j].node.Type == tHardBreak {
			src = nil
		} else {
			src = cs[j].cellMarks()
		}
	} else {
		k := idx
		for k < len(cs) && cs[k].isSentinel() {
			k++
		}
		if k < len(cs) && cs[k].node == nil {
			src = cs[k].marks
		}
	}
	var out []Mark
	for _, m := range src {
		if m.Type == mLink || m.Type == mComment {
			continue
		}
		out = append(out, m)
	}
	return cloneMarks(out)
}

// isEmptyLeaf 判断文本块是否为空（哨兵不算内容）。
func isEmptyLeaf(n *Node) bool {
	if !isTextblock(n.Type) {
		return false
	}
	for _, c := range n.Content {
		if c.Type == tSel {
			continue
		}
		if c.Type == tText && c.Text == "" {
			continue
		}
		return false
	}
	return true
}
