package crdt

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

// 叶子种类。
const (
	lkInline   = 1 // 内容为行内节点（paragraph、heading、toggleTitle）
	lkCode     = 2 // 内容为纯文本（codeBlock）
	lkTextAttr = 3 // 文本存在某个属性里（mermaid / graphviz 的 code、mathBlock 的 latex）
	lkAtom     = 4 // 原子节点
)

var inlineLeafTypes = map[string]bool{"paragraph": true, "heading": true, "toggleTitle": true}

// textAttrOf 是文本型属性块的属性名。
var textAttrOf = map[string]string{"mermaid": "code", "graphviz": "code", "mathBlock": "latex"}

// containerTypes 是中间容器。
var containerTypes = map[string]bool{
	"bulletList": true, "orderedList": true, "taskList": true, "listItem": true, "taskItem": true,
	"toggle": true, "toggleBody": true, "blockquote": true, "callout": true,
	"table": true, "tableRow": true, "tableCell": true, "tableHeader": true,
	"columns": true, "column": true, "syncedBlock": true,
}

// knownLeafTypes 是已知的原子块。
var knownAtomTypes = map[string]bool{
	"horizontalRule": true, "image": true, "fileBlock": true, "video": true, "audio": true, "bookmark": true,
	"embed": true, "mindmap": true, "whiteboard": true, "chart": true, "childPage": true, "childDatabase": true,
	"linkToPage": true, "tableOfContents": true, "breadcrumb": true,
}

// 已知行内节点。
var knownInlineTypes = map[string]bool{"hardBreak": true, "mention": true, "mathInline": true}

// expandingMarks 之外的标记在范围末尾不扩展（链接、评论）。
func markExpands(key string) bool {
	return !(key == "link" || strings.HasPrefix(key, "comment:"))
}

// 标记的输出顺序。
var markOrder = map[string]int{
	"bold": 1, "italic": 2, "underline": 3, "strike": 4, "code": 5, "link": 6,
	"textColor": 7, "highlight": 8, "subscript": 9, "superscript": 10,
}

func markLess(a, b string) bool {
	oa, ob := markOrder[a], markOrder[b]
	if oa == 0 {
		oa = 100
	}
	if ob == 0 {
		ob = 100
	}
	if oa != ob {
		return oa < ob
	}
	return a < b
}

// leafKindOf 返回已知类型的叶子种类；ok 为假表示未知类型。
func leafKindOf(typ string) (int, bool) {
	if inlineLeafTypes[typ] {
		return lkInline, true
	}
	if typ == "codeBlock" {
		return lkCode, true
	}
	if _, ok := textAttrOf[typ]; ok {
		return lkTextAttr, true
	}
	if knownAtomTypes[typ] || containerTypes[typ] {
		return lkAtom, true
	}
	return 0, false
}

// isTextLeafKind：可以放字的叶子。
func isTextLeafKind(k int) bool { return k == lkInline || k == lkCode || k == lkTextAttr }

// isEditLeaf：§10.3 叶子编号里计入的叶子（行内文本块与代码块）。
func isEditLeaf(k int) bool { return k == lkInline || k == lkCode }

// ---------- ProseMirror JSON ----------

type pmMark struct {
	Type  string                     `json:"type"`
	Attrs map[string]json.RawMessage `json:"attrs,omitempty"`
}

type pmNode struct {
	Type    string                     `json:"type"`
	Attrs   map[string]json.RawMessage `json:"attrs,omitempty"`
	Content []*pmNode                  `json:"content,omitempty"`
	Text    string                     `json:"text,omitempty"`
	Marks   []pmMark                   `json:"marks,omitempty"`
}

func parsePM(raw json.RawMessage) (*pmNode, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return nil, errors.New("crdt: 块内容不是 JSON 对象")
	}
	var n pmNode
	if err := json.Unmarshal(raw, &n); err != nil {
		return nil, err
	}
	if n.Type == "" {
		return nil, errors.New("crdt: 块缺少类型")
	}
	return &n, nil
}

// canonJSON 把任意 JSON 值规范化（紧凑、键排序、数字原样、不转义 HTML）。
func canonJSON(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "null"
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return "null"
	}
	return canonValue(v)
}

func canonValue(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "null"
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func decodeValue(s string) any {
	var v any
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil
	}
	return v
}

// canonAttrs 把属性表规范化为 键 → 规范 JSON，去掉 null。
func canonAttrs(m map[string]json.RawMessage) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		c := canonJSON(v)
		if c == "null" {
			continue
		}
		out[k] = c
	}
	return out
}

// attrsString 把属性表编码成规范 JSON 对象；空表返回空串。
func attrsString(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	keys := sortedKeys(m)
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(canonValue(k))
		b.WriteByte(':')
		b.WriteString(m[k])
	}
	b.WriteByte('}')
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// markKey 返回标记的格式种类与规范化属性。
func markKey(m pmMark) (key, attrs string) {
	a := canonAttrs(m.Attrs)
	if m.Type == "comment" {
		tid := ""
		if v, ok := a["threadId"]; ok {
			if s, ok := decodeValue(v).(string); ok {
				tid = s
			} else {
				tid = v
			}
		}
		return "comment:" + tid, attrsString(a)
	}
	return m.Type, attrsString(a)
}

// mtypeOfKey 由格式种类得到标记名。
func mtypeOfKey(key string) string {
	if strings.HasPrefix(key, "comment:") {
		return "comment"
	}
	return key
}

// textLeaves 实现 TextLeaves。
func textLeaves(raw json.RawMessage) ([][]int, error) {
	n, err := parsePM(raw)
	if err != nil {
		return nil, err
	}
	var out [][]int
	var walk func(n *pmNode, path []int)
	walk = func(n *pmNode, path []int) {
		k := classify(n)
		switch k {
		case ckLeaf:
			lk, _ := leafKindForNode(n)
			if isEditLeaf(lk) {
				out = append(out, append([]int(nil), path...))
			}
			return
		case ckContainer:
			for i, c := range n.Content {
				walk(c, append(path, i))
			}
		}
	}
	walk(n, nil)
	return out, nil
}

// 节点分类。
const (
	ckLeaf      = 1
	ckContainer = 2
	ckDrop      = 3 // 空的中间容器（物化时由规范化补回）
)

func isInlineNode(n *pmNode) bool {
	if n.Type == "text" || knownInlineTypes[n.Type] {
		return true
	}
	if inlineLeafTypes[n.Type] || n.Type == "codeBlock" || containerTypes[n.Type] || knownAtomTypes[n.Type] {
		return false
	}
	if _, ok := textAttrOf[n.Type]; ok {
		return false
	}
	return false
}

// classify 判断块级节点是叶子还是容器。
func classify(n *pmNode) int {
	if _, ok := leafKindOf(n.Type); ok && !containerTypes[n.Type] {
		return ckLeaf
	}
	if containerTypes[n.Type] {
		if len(n.Content) > 0 {
			return ckContainer
		}
		if n.Type == "syncedBlock" {
			return ckLeaf // 引用型同步块：原子
		}
		return ckDrop
	}
	// 未知类型：按内容判断。
	if len(n.Content) == 0 {
		return ckLeaf
	}
	for _, c := range n.Content {
		if !isInlineNode(c) {
			return ckContainer
		}
	}
	return ckLeaf
}

// leafKindForNode 返回叶子节点的种类与（未知类型时）需要记录的内容模型。
func leafKindForNode(n *pmNode) (int, string) {
	if k, ok := leafKindOf(n.Type); ok {
		return k, ""
	}
	if len(n.Content) > 0 {
		return lkInline, "inline"
	}
	return lkAtom, "atom"
}
