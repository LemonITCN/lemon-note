// Package editcore 是原生客户端共用的编辑语义（docs/desktop.md §11）：回车拆块、退格合并、缩进、Markdown
// 快捷输入、斜杠菜单、转换为、颜色、复制 / 删除 / 移动块、行内格式、链接、粘贴与复制、拖动、提及与日期插入。
//
// 全部是纯函数：输入一段连续的顶层块（窗口）、选区与命令，输出替换这段窗口的新块与新选区。三端界面只负责
// 在一个文本块里打字、选择与输入法，其余编辑行为都调这里，因此三端行为完全一致。
//
// 节点与属性以 docs/spec.md §5.2 为准（与网页版 TipTap 编辑器一致），JSON 结构复用 lnmd.Node。
// 选区偏移一律是 UTF-16（§11）；行内原子节点（hardBreak、mention、mathInline）各占 1 个单位。
package editcore

import (
	"encoding/json"
	"sort"
	"strconv"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
)

// Node 是 ProseMirror 节点（与 lnmd 同一结构）。
type Node = lnmd.Node

// Mark 是行内标记。
type Mark = lnmd.Mark

// 节点类型名（spec §5.2）。
const (
	tDoc            = "doc" // 内部：窗口的伪根
	tParagraph      = "paragraph"
	tHeading        = "heading"
	tBulletList     = "bulletList"
	tOrderedList    = "orderedList"
	tListItem       = "listItem"
	tTaskList       = "taskList"
	tTaskItem       = "taskItem"
	tToggle         = "toggle"
	tToggleTitle    = "toggleTitle"
	tToggleBody     = "toggleBody"
	tBlockquote     = "blockquote"
	tCallout        = "callout"
	tCodeBlock      = "codeBlock"
	tHorizontalRule = "horizontalRule"
	tImage          = "image"
	tFileBlock      = "fileBlock"
	tVideo          = "video"
	tAudio          = "audio"
	tBookmark       = "bookmark"
	tEmbed          = "embed"
	tTable          = "table"
	tTableRow       = "tableRow"
	tTableCell      = "tableCell"
	tTableHeader    = "tableHeader"
	tColumns        = "columns"
	tColumn         = "column"
	tMathBlock      = "mathBlock"
	tMermaid        = "mermaid"
	tGraphviz       = "graphviz"
	tMindmap        = "mindmap"
	tWhiteboard     = "whiteboard"
	tChart          = "chart"
	tChildPage      = "childPage"
	tChildDatabase  = "childDatabase"
	tLinkToPage     = "linkToPage"
	tSyncedBlock    = "syncedBlock"
	tTOC            = "tableOfContents"
	tBreadcrumb     = "breadcrumb"

	tText       = "text"
	tHardBreak  = "hardBreak"
	tMention    = "mention"
	tMathInline = "mathInline"

	// tSel 是处理过程中插在行内内容里的选区哨兵（零宽），结束前一定会被取走。
	tSel = "\x00sel"
	// aSel 是节点选区哨兵属性。
	aSel = "\x00sel"
)

// 行内标记名。
const (
	mBold        = "bold"
	mItalic      = "italic"
	mUnderline   = "underline"
	mStrike      = "strike"
	mCode        = "code"
	mLink        = "link"
	mTextColor   = "textColor"
	mHighlight   = "highlight"
	mSubscript   = "subscript"
	mSuperscript = "superscript"
	mComment     = "comment"
)

// markRank 与 lnmd 的标记顺序一致，评论排最后。
var markRank = map[string]int{
	mLink: 0, mTextColor: 1, mHighlight: 2, mBold: 3, mItalic: 4, mStrike: 5,
	mUnderline: 6, mSubscript: 7, mSuperscript: 8, mCode: 9, mComment: 10,
}

// blockTypes 是可以出现在块容器（页面、引用、标注框、折叠内容、分栏的列、列表项的子块、同步块原件）里的块。
// 与网页版 BLOCK_TYPES 相同：这些节点由编辑器分配 attrs.id。
var blockTypes = setOf(tParagraph, tHeading, tBulletList, tOrderedList, tTaskList, tBlockquote, tCodeBlock,
	tHorizontalRule, tTable, tCallout, tToggle, tColumns, tSyncedBlock, tMathBlock, tMermaid, tGraphviz, tMindmap,
	tWhiteboard, tChart, tChildPage, tChildDatabase, tLinkToPage, tImage, tFileBlock, tVideo, tAudio, tBookmark,
	tEmbed, tTOC, tBreadcrumb)

// atomTypes 是没有可编辑内容的块（同步块引用另算，见 isAtom）。
var atomTypes = setOf(tHorizontalRule, tImage, tFileBlock, tVideo, tAudio, tBookmark, tEmbed, tMathBlock, tMermaid,
	tGraphviz, tMindmap, tWhiteboard, tChart, tChildPage, tChildDatabase, tLinkToPage, tTOC, tBreadcrumb)

// textblockTypes 是直接装行内内容的块。
var textblockTypes = setOf(tParagraph, tHeading, tCodeBlock, tToggleTitle)

// inlineTypes 是行内节点。
var inlineTypes = setOf(tText, tHardBreak, tMention, tMathInline)

// colorTypes 是可以带块颜色的节点（与网页版 BlockColor 的 types 相同）。
var colorTypes = setOf(tParagraph, tHeading, tBulletList, tOrderedList, tTaskList, tBlockquote, tToggle, tCallout)

// COLORS 是命名颜色（与网页版 marks.ts 的 COLORS 相同）。
var COLORS = []string{"gray", "brown", "orange", "yellow", "green", "blue", "purple", "pink", "red"}

func setOf(xs ...string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func isList(t string) bool      { return t == tBulletList || t == tOrderedList || t == tTaskList }
func isItem(t string) bool      { return t == tListItem || t == tTaskItem }
func isTextblock(t string) bool { return textblockTypes[t] }
func isCell(t string) bool      { return t == tTableCell || t == tTableHeader }

// isAtom 判断块是不是原子块（没有可编辑内容）：同步块引用（sourceId 非空）也算。
func isAtom(n *Node) bool {
	if atomTypes[n.Type] {
		return true
	}
	return n.Type == tSyncedBlock && attrStr(n, "sourceId") != ""
}

// isLeaf 判断节点是不是叶子：文本块或原子块。叶子序号（选区的 leaf）按文档顺序数叶子。
func isLeaf(n *Node) bool { return isTextblock(n.Type) || isAtom(n) }

// acceptsBlocks 判断容器能不能直接装普通块。
func acceptsBlocks(t string) bool {
	switch t {
	case tDoc, tBlockquote, tCallout, tToggleBody, tColumn, tListItem, tTaskItem, tSyncedBlock:
		return true
	}
	return false
}

// ---------- 属性 ----------

func attrStr(n *Node, k string) string {
	if n.Attrs == nil {
		return ""
	}
	switch v := n.Attrs[k].(type) {
	case string:
		return v
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		if v {
			return "true"
		}
		return "false"
	}
	b, _ := json.Marshal(n.Attrs[k])
	return string(b)
}

func attrNum(n *Node, k string, def float64) float64 {
	if n.Attrs == nil {
		return def
	}
	switch v := n.Attrs[k].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case json.Number:
		f, err := v.Float64()
		if err == nil {
			return f
		}
	}
	return def
}

func attrBool(n *Node, k string) bool {
	if n.Attrs == nil {
		return false
	}
	switch v := n.Attrs[k].(type) {
	case bool:
		return v
	case string:
		return v == "true" || v == "1"
	case float64:
		return v != 0
	}
	return false
}

func setAttr(n *Node, k string, v any) {
	if v == nil {
		delAttr(n, k)
		return
	}
	if n.Attrs == nil {
		n.Attrs = map[string]any{}
	}
	n.Attrs[k] = v
}

func delAttr(n *Node, k string) {
	if n.Attrs == nil {
		return
	}
	delete(n.Attrs, k)
	if len(n.Attrs) == 0 {
		n.Attrs = nil
	}
}

func nodeID(n *Node) string { return attrStr(n, "id") }

// ---------- 拷贝与比较 ----------

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, vv := range x {
			m[k] = cloneValue(vv)
		}
		return m
	case []any:
		s := make([]any, len(x))
		for i, vv := range x {
			s[i] = cloneValue(vv)
		}
		return s
	}
	return v
}

func cloneAttrs(a map[string]any) map[string]any {
	if len(a) == 0 {
		return nil
	}
	return cloneValue(a).(map[string]any)
}

func cloneMarks(ms []Mark) []Mark {
	if len(ms) == 0 {
		return nil
	}
	out := make([]Mark, len(ms))
	for i, m := range ms {
		out[i] = Mark{Type: m.Type, Attrs: cloneAttrs(m.Attrs)}
	}
	return out
}

// clone 深拷贝节点。
func clone(n Node) Node {
	c := Node{Type: n.Type, Text: n.Text, Attrs: cloneAttrs(n.Attrs), Marks: cloneMarks(n.Marks)}
	if len(n.Content) > 0 {
		c.Content = make([]Node, len(n.Content))
		for i := range n.Content {
			c.Content[i] = clone(n.Content[i])
		}
	}
	return c
}

func cloneAll(ns []Node) []Node {
	if ns == nil {
		return nil
	}
	out := make([]Node, len(ns))
	for i := range ns {
		out[i] = clone(ns[i])
	}
	return out
}

// canonJSON 是稳定的 JSON 串（map 键排序），用于判断块有没有变化。
func canonJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func marksEqual(a, b []Mark) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || canonJSON(a[i].Attrs) != canonJSON(b[i].Attrs) {
			return false
		}
	}
	return true
}

// sortMarks 按固定顺序排列标记，同类型只留一个。
func sortMarks(ms []Mark) []Mark {
	if len(ms) == 0 {
		return nil
	}
	out := make([]Mark, 0, len(ms))
	seen := map[string]bool{}
	for _, m := range ms {
		key := m.Type
		if m.Type == mComment {
			key = mComment + ":" + attrStrMark(m, "threadId")
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool { return rankOf(out[i].Type) < rankOf(out[j].Type) })
	return out
}

func rankOf(t string) int {
	if r, ok := markRank[t]; ok {
		return r
	}
	return 50
}

func attrStrMark(m Mark, k string) string {
	if m.Attrs == nil {
		return ""
	}
	s, _ := m.Attrs[k].(string)
	return s
}

func hasMark(ms []Mark, t string) bool {
	for _, m := range ms {
		if m.Type == t {
			return true
		}
	}
	return false
}

func findMark(ms []Mark, t string) (Mark, bool) {
	for _, m := range ms {
		if m.Type == t {
			return m, true
		}
	}
	return Mark{}, false
}

func withoutMark(ms []Mark, t string) []Mark {
	var out []Mark
	for _, m := range ms {
		if m.Type != t {
			out = append(out, m)
		}
	}
	return out
}

// ---------- 构造 ----------

func para(content ...Node) Node { return Node{Type: tParagraph, Content: content} }

func textNode(s string, marks ...Mark) Node { return Node{Type: tText, Text: s, Marks: marks} }

// textAttrsForSplit 是拆块时新块继承的属性：颜色与对齐（与网页版 keepOnSplit 一致），不含 id。
func textAttrsForSplit(n *Node) map[string]any {
	var a map[string]any
	for _, k := range []string{"color", "textAlign"} {
		if n.Attrs != nil && n.Attrs[k] != nil {
			if a == nil {
				a = map[string]any{}
			}
			a[k] = n.Attrs[k]
		}
	}
	return a
}

// copyAttrsNoID 拷贝属性但去掉 id。
func copyAttrsNoID(a map[string]any) map[string]any {
	c := cloneAttrs(a)
	if c != nil {
		delete(c, "id")
		delete(c, aSel)
		if len(c) == 0 {
			c = nil
		}
	}
	return c
}
