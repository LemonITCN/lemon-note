package editcore

import (
	"fmt"
	"strings"
)

// Validate 检查一串顶层块是否符合 spec §5.2 的内容规则（编辑命令的结果一定通过；界面也可以拿它自检）。
func Validate(blocks []Node) error {
	seen := map[string]bool{}
	for i := range blocks {
		b := &blocks[i]
		if !blockTypes[b.Type] {
			return fmt.Errorf("第 %d 个顶层块的类型 %q 不能出现在页面顶层", i+1, b.Type)
		}
		id := nodeID(b)
		if id == "" {
			return fmt.Errorf("第 %d 个顶层块缺少 id", i+1)
		}
		if seen[id] {
			return fmt.Errorf("顶层块 id 重复：%s", id)
		}
		seen[id] = true
		if err := validateNode(b, fmt.Sprintf("块 %s", id)); err != nil {
			return err
		}
	}
	return nil
}

func validateNode(n *Node, where string) error {
	for k := range n.Attrs {
		if strings.HasPrefix(k, "\x00") {
			return fmt.Errorf("%s：残留内部属性", where)
		}
	}
	at := func(i int) string { return fmt.Sprintf("%s/%s[%d]", where, n.Type, i) }
	kids := n.Content
	switch {
	case n.Type == tCodeBlock:
		for i, c := range kids {
			if c.Type != tText || len(c.Marks) > 0 || c.Text == "" {
				return fmt.Errorf("%s：代码块里只能有无标记的文字", at(i))
			}
		}
		return nil
	case isTextblock(n.Type):
		if n.Type == tHeading {
			lv := attrNum(n, "level", 0)
			if lv < 1 || lv > 3 {
				return fmt.Errorf("%s：标题级别必须是 1–3", where)
			}
		}
		for i := range kids {
			c := &kids[i]
			if !inlineTypes[c.Type] {
				return fmt.Errorf("%s：文本块里不能有 %s", at(i), c.Type)
			}
			if c.Type == tText && c.Text == "" {
				return fmt.Errorf("%s：空文字节点", at(i))
			}
			if c.Type != tText && (c.Text != "" || len(c.Content) > 0) {
				return fmt.Errorf("%s：行内原子不能有内容", at(i))
			}
			for k := range c.Attrs {
				if strings.HasPrefix(k, "\x00") {
					return fmt.Errorf("%s：残留内部属性", at(i))
				}
			}
			for _, m := range c.Marks {
				if _, ok := markRank[m.Type]; !ok {
					return fmt.Errorf("%s：未知标记 %s", at(i), m.Type)
				}
			}
			if i > 0 && c.Type == tText && kids[i-1].Type == tText && marksEqual(sortMarks(c.Marks), sortMarks(kids[i-1].Marks)) {
				return fmt.Errorf("%s：相邻文字标记相同却没有合并", at(i))
			}
		}
		return nil
	case isAtom(n):
		if len(kids) > 0 {
			return fmt.Errorf("%s：原子块不能有内容", where)
		}
		return nil
	}
	need := func(cond bool, msg string) error {
		if !cond {
			return fmt.Errorf("%s：%s", where, msg)
		}
		return nil
	}
	switch n.Type {
	case tBulletList, tOrderedList, tTaskList:
		if err := need(len(kids) > 0, "列表不能为空"); err != nil {
			return err
		}
		want := tListItem
		if n.Type == tTaskList {
			want = tTaskItem
		}
		for i := range kids {
			if kids[i].Type != want {
				return fmt.Errorf("%s：列表里只能有 %s", at(i), want)
			}
		}
	case tListItem, tTaskItem:
		if err := need(len(kids) > 0 && kids[0].Type == tParagraph, "列表项第一个子节点必须是段落"); err != nil {
			return err
		}
		for i := range kids {
			if !blockTypes[kids[i].Type] {
				return fmt.Errorf("%s：列表项里不能有 %s", at(i), kids[i].Type)
			}
		}
	case tToggle:
		if err := need(len(kids) == 2 && kids[0].Type == tToggleTitle && kids[1].Type == tToggleBody, "折叠块必须是标题 + 内容"); err != nil {
			return err
		}
	case tToggleBody, tSyncedBlock:
		if n.Type == tSyncedBlock && attrStr(n, "sourceId") != "" && len(kids) > 0 {
			return fmt.Errorf("%s：同步块引用不能有内容", where)
		}
		for i := range kids {
			if !blockTypes[kids[i].Type] {
				return fmt.Errorf("%s：不能有 %s", at(i), kids[i].Type)
			}
		}
	case tBlockquote, tCallout, tColumn:
		if err := need(len(kids) > 0, "不能为空"); err != nil {
			return err
		}
		for i := range kids {
			if !blockTypes[kids[i].Type] {
				return fmt.Errorf("%s：不能有 %s", at(i), kids[i].Type)
			}
		}
	case tColumns:
		if err := need(len(kids) >= 2, "分栏至少两列"); err != nil {
			return err
		}
		for i := range kids {
			if kids[i].Type != tColumn {
				return fmt.Errorf("%s：分栏里只能有列", at(i))
			}
		}
	case tTable:
		if err := need(len(kids) > 0, "表格不能为空"); err != nil {
			return err
		}
		for i := range kids {
			if kids[i].Type != tTableRow || len(kids[i].Content) == 0 {
				return fmt.Errorf("%s：表格里只能有非空的行", at(i))
			}
		}
	case tTableRow:
		for i := range kids {
			if !isCell(kids[i].Type) {
				return fmt.Errorf("%s：行里只能有单元格", at(i))
			}
		}
	case tTableCell, tTableHeader:
		if err := need(len(kids) > 0, "单元格不能为空"); err != nil {
			return err
		}
		for i := range kids {
			if kids[i].Type != tParagraph {
				return fmt.Errorf("%s：单元格里只能有段落", at(i))
			}
		}
	default:
		return fmt.Errorf("%s：未知节点类型 %s", where, n.Type)
	}
	for i := range kids {
		if err := validateNode(&kids[i], at(i)); err != nil {
			return err
		}
	}
	return nil
}
