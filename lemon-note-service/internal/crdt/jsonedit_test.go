package crdt

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"reflect"
	"strconv"
)

// 测试用：在通用 JSON 树上做各种编辑（模拟编辑器、网页版、智能体提交的整块内容）。

type jn = map[string]any

func parseJ(raw json.RawMessage) jn {
	var n jn
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&n); err != nil {
		panic(err)
	}
	return n
}

func dumpJ(n jn) json.RawMessage {
	b, err := json.Marshal(n)
	if err != nil {
		panic(err)
	}
	return b
}

func kids(n jn) []any { c, _ := n["content"].([]any); return c }

func setKids(n jn, c []any) {
	if len(c) == 0 {
		delete(n, "content")
		return
	}
	n["content"] = c
}

func attrs(n jn) jn {
	a, _ := n["attrs"].(map[string]any)
	if a == nil {
		a = jn{}
		n["attrs"] = a
	}
	return a
}

// rItem 是叶子内容展开后的一项：一个字（带格式）或一个行内节点。
type rItem struct {
	r     rune
	node  jn // 行内节点
	marks []any
}

func expand(leaf jn) []rItem {
	var out []rItem
	for _, x := range kids(leaf) {
		k, _ := x.(map[string]any)
		if typeOf(k) == "text" {
			ms, _ := k["marks"].([]any)
			for _, r := range k["text"].(string) {
				out = append(out, rItem{r: r, marks: ms})
			}
			continue
		}
		ms, _ := k["marks"].([]any)
		out = append(out, rItem{node: k, marks: ms})
	}
	return out
}

func collapse(leaf jn, items []rItem) {
	var c []any
	var cur jn
	var curMarks string
	for _, it := range items {
		if it.node != nil {
			nd := jn{}
			for k, v := range it.node {
				nd[k] = v
			}
			if len(it.marks) > 0 {
				nd["marks"] = it.marks
			} else {
				delete(nd, "marks")
			}
			c = append(c, nd)
			cur = nil
			continue
		}
		mb, _ := json.Marshal(it.marks)
		if cur != nil && string(mb) == curMarks {
			cur["text"] = cur["text"].(string) + string(it.r)
			continue
		}
		cur = jn{"type": "text", "text": string(it.r)}
		if len(it.marks) > 0 {
			cur["marks"] = it.marks
		}
		curMarks = string(mb)
		c = append(c, cur)
	}
	setKids(leaf, c)
}

// leafRef 是一个文本叶子及其位置。
type leafRef struct {
	node   jn
	parent jn // nil 表示根本身
	idx    int
	anc    []jn // 祖先（从根开始，不含自身）
}

func isTextLeafNode(t string) bool {
	return t == "paragraph" || t == "heading" || t == "toggleTitle" || t == "codeBlock"
}

func collect(root jn) []leafRef {
	var out []leafRef
	var walk func(n, parent jn, idx int, anc []jn)
	walk = func(n, parent jn, idx int, anc []jn) {
		if isTextLeafNode(typeOf(n)) {
			out = append(out, leafRef{n, parent, idx, append([]jn(nil), anc...)})
			return
		}
		for i, x := range kids(n) {
			k, _ := x.(map[string]any)
			if k == nil || inlineTypes[typeOf(k)] {
				continue
			}
			walk(k, n, i, append(anc, n))
		}
	}
	walk(root, nil, 0, nil)
	return out
}

// allNodes 返回全部块级节点（含根）及父节点。
type nodeRef struct {
	node, parent jn
	idx          int
}

func allNodes(root jn) []nodeRef {
	var out []nodeRef
	var walk func(n, parent jn, idx int)
	walk = func(n, parent jn, idx int) {
		out = append(out, nodeRef{n, parent, idx})
		for i, x := range kids(n) {
			k, _ := x.(map[string]any)
			if k == nil || inlineTypes[typeOf(k)] {
				continue
			}
			walk(k, n, i)
		}
	}
	walk(root, nil, 0)
	return out
}

const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789你好世界"

func randText(rng *rand.Rand, n int) string {
	rs := []rune(alphabet)
	var b []rune
	for i := 0; i < n; i++ {
		b = append(b, rs[rng.Intn(len(rs))])
	}
	return string(b)
}

func para(text string) jn {
	p := jn{"type": "paragraph"}
	if text != "" {
		p["content"] = []any{jn{"type": "text", "text": text}}
	}
	return p
}

func insertAt(c []any, i int, x any) []any {
	c = append(c, nil)
	copy(c[i+1:], c[i:])
	c[i] = x
	return c
}

func removeAt(c []any, i int) []any {
	return append(c[:i:i], c[i+1:]...)
}

var colors = []string{"red", "blue", "gray_background", "green"}

// mutateJSON 对整块 JSON 做一次随机结构或格式编辑；返回 false 表示这次没找到可做的编辑。
func mutateJSON(rng *rand.Rand, root jn) bool {
	leaves := collect(root)
	switch rng.Intn(17) {
	case 0, 1, 2: // 格式
		var cand []leafRef
		for _, l := range leaves {
			if typeOf(l.node) != "codeBlock" && len(kids(l.node)) > 0 {
				cand = append(cand, l)
			}
		}
		if len(cand) == 0 {
			return false
		}
		l := cand[rng.Intn(len(cand))]
		items := expand(l.node)
		a := rng.Intn(len(items))
		b := a + 1 + rng.Intn(len(items)-a)
		var mk jn
		switch rng.Intn(5) {
		case 0:
			mk = jn{"type": "bold"}
		case 1:
			mk = jn{"type": "italic"}
		case 2:
			mk = jn{"type": "link", "attrs": jn{"href": "https://x/" + strconv.Itoa(rng.Intn(3))}}
		case 3:
			mk = jn{"type": "comment", "attrs": jn{"threadId": "t" + strconv.Itoa(rng.Intn(3))}}
		default:
			mk = jn{"type": "textColor", "attrs": jn{"color": colors[rng.Intn(len(colors))]}}
		}
		remove := rng.Intn(3) == 0
		key, _ := markKey(pmMark{Type: typeOf(mk)})
		if typeOf(mk) == "comment" {
			key = "comment:" + mk["attrs"].(jn)["threadId"].(string)
		}
		for i := a; i < b; i++ {
			var ms []any
			for _, m := range items[i].marks {
				mm := m.(map[string]any)
				k := typeOf(mm)
				if k == "comment" {
					if at, ok := mm["attrs"].(map[string]any); ok {
						k = "comment:" + at["threadId"].(string)
					}
				}
				if k != key {
					ms = append(ms, m)
				}
			}
			if !remove {
				ms = append(ms, mk)
			}
			items[i].marks = ms
		}
		collapse(l.node, items)
		return true
	case 3: // 拆分叶子（回车）
		var cand []leafRef
		for _, l := range leaves {
			if l.parent != nil && typeOf(l.node) == "paragraph" {
				cand = append(cand, l)
			}
		}
		if len(cand) == 0 {
			return false
		}
		l := cand[rng.Intn(len(cand))]
		items := expand(l.node)
		at := 0
		if len(items) > 0 {
			at = rng.Intn(len(items) + 1)
		}
		tail := jn{"type": "paragraph"}
		collapse(tail, append([]rItem(nil), items[at:]...))
		collapse(l.node, items[:at])
		pt := typeOf(l.parent)
		if (pt == "listItem" || pt == "taskItem") && l.idx == 0 && len(l.anc) >= 2 {
			list := l.anc[len(l.anc)-2]
			li := -1
			for i, x := range kids(list) {
				if sameNode(x.(map[string]any), l.parent) {
					li = i
				}
			}
			if li >= 0 {
				item := jn{"type": pt, "content": []any{tail}}
				if pt == "taskItem" {
					item["attrs"] = jn{"checked": false}
				}
				setKids(list, insertAt(kids(list), li+1, item))
				return true
			}
		}
		setKids(l.parent, insertAt(kids(l.parent), l.idx+1, tail))
		return true
	case 4: // 合并相邻段落（行首退格）
		for _, i := range rng.Perm(len(leaves)) {
			l := leaves[i]
			if l.parent == nil || l.idx == 0 || typeOf(l.node) != "paragraph" {
				continue
			}
			prev, _ := kids(l.parent)[l.idx-1].(map[string]any)
			if typeOf(prev) != "paragraph" && typeOf(prev) != "heading" {
				continue
			}
			collapse(prev, append(expand(prev), expand(l.node)...))
			setKids(l.parent, removeAt(kids(l.parent), l.idx))
			return true
		}
		return false
	case 5: // 删除一个块
		nodes := allNodes(root)
		for _, i := range rng.Perm(len(nodes)) {
			nr := nodes[i]
			if nr.parent == nil {
				continue
			}
			pt := typeOf(nr.parent)
			c := kids(nr.parent)
			if len(c) <= 1 || pt == "toggle" || pt == "table" && len(c) <= 1 || pt == "columns" && len(c) <= 2 || pt == "tableRow" {
				continue
			}
			if (pt == "listItem" || pt == "taskItem") && nr.idx == 0 {
				continue
			}
			setKids(nr.parent, removeAt(c, nr.idx))
			return true
		}
		return false
	case 6: // 属性
		nodes := allNodes(root)
		nr := nodes[rng.Intn(len(nodes))]
		switch typeOf(nr.node) {
		case "taskItem":
			a := attrs(nr.node)
			b, _ := a["checked"].(bool)
			a["checked"] = !b
		case "toggle":
			a := attrs(nr.node)
			b, _ := a["open"].(bool)
			a["open"] = !b
		case "heading":
			attrs(nr.node)["level"] = 1 + rng.Intn(3)
		case "column":
			attrs(nr.node)["width"] = 0.25 * float64(1+rng.Intn(3))
		default:
			if rng.Intn(3) == 0 {
				delete(attrs(nr.node), "color")
			} else {
				attrs(nr.node)["color"] = colors[rng.Intn(len(colors))]
			}
		}
		return true
	case 7: // 转换类型
		for _, i := range rng.Perm(len(leaves)) {
			l := leaves[i]
			switch typeOf(l.node) {
			case "paragraph":
				if l.parent != nil && (typeOf(l.parent) == "listItem" || typeOf(l.parent) == "taskItem") && l.idx == 0 {
					continue
				}
				l.node["type"] = "heading"
				attrs(l.node)["level"] = 1 + rng.Intn(3)
				return true
			case "heading":
				l.node["type"] = "paragraph"
				delete(attrs(l.node), "level")
				return true
			}
		}
		for _, nr := range allNodes(root) {
			switch typeOf(nr.node) {
			case "bulletList":
				nr.node["type"] = "orderedList"
				return true
			case "orderedList":
				nr.node["type"] = "bulletList"
				return true
			}
		}
		return false
	case 8: // 列表缩进
		for _, nr := range allNodes(root) {
			t := typeOf(nr.node)
			if t != "bulletList" && t != "orderedList" && t != "taskList" {
				continue
			}
			c := kids(nr.node)
			if len(c) < 2 {
				continue
			}
			i := 1 + rng.Intn(len(c)-1)
			item := c[i].(map[string]any)
			prev := c[i-1].(map[string]any)
			pk := kids(prev)
			if last, ok := pk[len(pk)-1].(map[string]any); ok && typeOf(last) == t {
				setKids(last, append(kids(last), item))
			} else {
				setKids(prev, append(pk, jn{"type": t, "content": []any{item}}))
			}
			setKids(nr.node, removeAt(c, i))
			return true
		}
		return false
	case 9: // 列表取消缩进
		for _, nr := range allNodes(root) {
			t := typeOf(nr.node)
			if t != "listItem" && t != "taskItem" {
				continue
			}
			for ci, x := range kids(nr.node) {
				sub := x.(map[string]any)
				if st := typeOf(sub); st != "bulletList" && st != "orderedList" && st != "taskList" {
					continue
				}
				sc := kids(sub)
				item := sc[0]
				if len(sc) == 1 {
					setKids(nr.node, removeAt(kids(nr.node), ci))
				} else {
					setKids(sub, sc[1:])
				}
				outer := nr.parent
				oc := kids(outer)
				setKids(outer, insertAt(oc, nr.idx+1, item))
				return true
			}
		}
		return false
	case 10: // 表格加行 / 加列
		for _, nr := range allNodes(root) {
			if typeOf(nr.node) != "table" {
				continue
			}
			rows := kids(nr.node)
			if rng.Intn(2) == 0 {
				w := len(kids(rows[0].(map[string]any)))
				var cells []any
				for i := 0; i < w; i++ {
					cells = append(cells, jn{"type": "tableCell", "content": []any{para(randText(rng, rng.Intn(3)))}})
				}
				setKids(nr.node, insertAt(rows, rng.Intn(len(rows)+1), jn{"type": "tableRow", "content": cells}))
			} else {
				for _, r := range rows {
					rr := r.(map[string]any)
					setKids(rr, append(kids(rr), jn{"type": "tableCell", "content": []any{para("")}}))
				}
			}
			return true
		}
		return false
	case 11: // 插入块
		var cand []jn
		for _, nr := range allNodes(root) {
			switch typeOf(nr.node) {
			case "callout", "column", "toggleBody", "blockquote", "tableCell", "listItem", "syncedBlock":
				cand = append(cand, nr.node)
			}
		}
		if len(cand) == 0 {
			return false
		}
		n := cand[rng.Intn(len(cand))]
		var blk jn
		switch rng.Intn(5) {
		case 0:
			blk = jn{"type": "image", "attrs": jn{"src": "lemon://file/" + strconv.Itoa(rng.Intn(9))}}
		case 1:
			blk = jn{"type": "horizontalRule"}
		case 2:
			blk = jn{"type": "codeBlock", "attrs": jn{"language": "go"}, "content": []any{jn{"type": "text", "text": randText(rng, 4)}}}
		default:
			blk = para(randText(rng, 1+rng.Intn(4)))
		}
		c := kids(n)
		at := rng.Intn(len(c) + 1)
		if typeOf(n) == "listItem" && at == 0 {
			at = 1
		}
		setKids(n, insertAt(c, at, blk))
		return true
	case 12: // 插入提及
		var cand []leafRef
		for _, l := range leaves {
			if typeOf(l.node) != "codeBlock" {
				cand = append(cand, l)
			}
		}
		if len(cand) == 0 {
			return false
		}
		l := cand[rng.Intn(len(cand))]
		items := expand(l.node)
		at := rng.Intn(len(items) + 1)
		var nd jn
		if rng.Intn(2) == 0 {
			nd = jn{"type": "mention", "attrs": jn{"kind": "page", "id": "p" + strconv.Itoa(rng.Intn(5))}}
		} else {
			nd = jn{"type": "hardBreak"}
		}
		items = append(items[:at:at], append([]rItem{{node: nd}}, items[at:]...)...)
		collapse(l.node, items)
		return true
	case 14, 15: // 在任意块上下文的任意位置插入无属性空段落
		var cand []jn
		for _, nr := range allNodes(root) {
			switch typeOf(nr.node) {
			case "callout", "column", "toggleBody", "blockquote", "tableCell", "tableHeader", "listItem", "taskItem", "syncedBlock":
				cand = append(cand, nr.node)
			}
		}
		if len(cand) == 0 {
			return false
		}
		n := cand[rng.Intn(len(cand))]
		c := kids(n)
		at := rng.Intn(len(c) + 1)
		if (typeOf(n) == "listItem" || typeOf(n) == "taskItem") && at == 0 {
			at = 1
		}
		setKids(n, insertAt(c, at, jn{"type": "paragraph"}))
		return true
	case 16: // 清空一个文本叶子
		if len(leaves) == 0 {
			return false
		}
		l := leaves[rng.Intn(len(leaves))]
		delete(l.node, "content")
		delete(l.node, "attrs")
		return true
	default: // 文本属性（公式 / Mermaid）
		for _, nr := range allNodes(root) {
			name, ok := textAttrOf[typeOf(nr.node)]
			if !ok {
				continue
			}
			a := attrs(nr.node)
			s, _ := a[name].(string)
			rs := []rune(s)
			at := rng.Intn(len(rs) + 1)
			a[name] = string(rs[:at]) + randText(rng, 1+rng.Intn(2)) + string(rs[at:])
			return true
		}
		return false
	}
}

func sameNode(a, b jn) bool { return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer() }
