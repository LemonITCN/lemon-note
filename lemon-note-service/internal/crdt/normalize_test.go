package crdt

import (
	"encoding/json"
	"testing"
)

// 物化规范化规则（FORMAT.md「物化规范化」R1–R23）逐条测试：直接构造并发才会出现的异常状态。

type rawBuilder struct {
	d    *Doc
	b    *batch
	last *elem
}

func newRaw(rootType string, rootAttrs map[string]string) *rawBuilder {
	d := newDoc()
	rb := &rawBuilder{d: d, b: d.newBatch("rrrrrrrrrr")}
	rb.b.setJSON(rootOwner, fType, canonValue(rootType))
	for k, v := range rootAttrs {
		rb.b.setJSON(rootOwner, fAttr+k, v)
	}
	return rb
}

// cont 新建容器。
func (rb *rawBuilder) cont(typ string, parent eid, attrs ...string) eid {
	k := rb.d.nextID("rrrrrrrrrr")
	rb.d.addWrite(k, fType, &write{id: rb.d.nextID("rrrrrrrrrr"), val: canonValue(typ)})
	if !parent.zero() {
		rb.d.addWrite(k, fPath, &write{id: rb.d.nextID("rrrrrrrrrr"), kind: vPath, path: []eid{parent}})
	}
	for i := 0; i+1 < len(attrs); i += 2 {
		rb.d.addWrite(k, fAttr+attrs[i], &write{id: rb.d.nextID("rrrrrrrrrr"), val: attrs[i+1]})
	}
	return k
}

// leaf 在末尾追加一个叶子标记与文字。
func (rb *rawBuilder) leaf(typ string, parent eid, text string, attrs ...string) *elem {
	mk := &elem{kind: kMk}
	rb.b.insertAfter(rb.last, mk)
	rb.last = mk
	rb.d.addWrite(mk.id, fType, &write{id: rb.d.nextID("rrrrrrrrrr"), val: canonValue(typ)})
	if !parent.zero() {
		rb.d.addWrite(mk.id, fPath, &write{id: rb.d.nextID("rrrrrrrrrr"), kind: vPath, path: []eid{parent}})
	}
	for i := 0; i+1 < len(attrs); i += 2 {
		rb.d.addWrite(mk.id, fAttr+attrs[i], &write{id: rb.d.nextID("rrrrrrrrrr"), val: attrs[i+1]})
	}
	rb.text(text)
	return mk
}

// text 在末尾追加文字（不新建叶子）。
func (rb *rawBuilder) text(s string) {
	for _, r := range s {
		e := &elem{kind: kCh, r: r}
		rb.b.insertAfter(rb.last, e)
		rb.last = e
	}
}

func (rb *rawBuilder) inl(typ, attrs string) {
	e := &elem{kind: kInl, inl: &inlVal{typ: typ, attrs: attrs}}
	rb.b.insertAfter(rb.last, e)
	rb.last = e
}

func (rb *rawBuilder) expect(t *testing.T, name, want string) {
	t.Helper()
	raw, err := rb.d.Materialize()
	if err != nil {
		t.Fatal(err)
	}
	if err := validatePM(raw); err != nil {
		t.Fatalf("%s：不合法 %v\n%s", name, err, raw)
	}
	checkNoLoss(t, rb.d, raw)
	if canonJSON(raw) != canonJSON(expandShorthand(json.RawMessage(want))) {
		t.Fatalf("%s\n期望 %s\n实际 %s", name, canonJSON(expandShorthand(json.RawMessage(want))), raw)
	}
	// 回写一次后再回写必须没有变化（规范化结果稳定）。
	if _, err := rb.d.ApplyJSON("wwwwwwwwww", raw); err != nil {
		t.Fatal(err)
	}
	raw2, _ := rb.d.Materialize()
	if canonJSON(raw2) != canonJSON(raw) {
		t.Fatalf("%s：回写后物化变了\n%s\n%s", name, raw, raw2)
	}
	if dl, _ := rb.d.ApplyJSON("wwwwwwwwww", raw2); len(dl) != 0 {
		t.Fatalf("%s：第二次回写仍有变化", name)
	}
}

var root0 = eid{}

func TestNormalizeRules(t *testing.T) {
	id := map[string]string{"id": `"b"`}

	// R1 根是文本块：多个叶子合并，中间补 hardBreak。
	rb := newRaw("paragraph", id)
	rb.leaf("paragraph", root0, "ab")
	rb.leaf("heading", root0, "cd")
	rb.expect(t, "R1", `{"type":"paragraph","attrs":{"id":"b"},"content":["ab",{"type":"hardBreak"},"cd"]}`)

	// R1 代码块根：叶子之间补换行。
	rb = newRaw("codeBlock", id)
	rb.leaf("codeBlock", root0, "x")
	rb.leaf("paragraph", root0, "y")
	rb.expect(t, "R1-代码", `{"type":"codeBlock","attrs":{"id":"b"},"content":["x\ny"]}`)

	// R2 原子根带字：两栏。
	rb = newRaw("image", map[string]string{"id": `"b"`, "src": `"s"`})
	rb.leaf("image", root0, "hi")
	rb.expect(t, "R2", `{"type":"columns","attrs":{"id":"b"},"content":[{"type":"column","content":[{"type":"image","attrs":{"src":"s"}}]},{"type":"column","content":[{"type":"paragraph","content":["hi"]}]}]}`)

	// R2b 文本根出现原子叶子：两栏。
	rb = newRaw("paragraph", id)
	rb.leaf("paragraph", root0, "t")
	rb.leaf("horizontalRule", root0, "")
	rb.expect(t, "R2b", `{"type":"columns","attrs":{"id":"b"},"content":[{"type":"column","content":[{"type":"paragraph","content":["t"]}]},{"type":"column","content":[{"type":"horizontalRule"}]}]}`)

	// R3 父容器不存在：挂到根下（列表根下的段落再按 R6 包进列表项）。
	rb = newRaw("bulletList", id)
	li := rb.cont("listItem", root0)
	rb.leaf("paragraph", li, "a")
	rb.leaf("paragraph", eid{L: 999, R: "qqqqqqqqqq"}, "b")
	rb.expect(t, "R3", `{"type":"bulletList","attrs":{"id":"b"},"content":[{"type":"listItem","content":[{"type":"paragraph","content":["a"]}]},{"type":"listItem","content":[{"type":"paragraph","content":["b"]}]}]}`)

	// R4 容器父指针成环：最后改父容器的挂到根。
	rb = newRaw("callout", id)
	x := rb.cont("blockquote", root0)
	y := rb.cont("blockquote", x)
	rb.d.addWrite(x, fPath, &write{id: rb.d.nextID("rrrrrrrrrr"), kind: vPath, path: []eid{y}}) // x 的父改成 y：成环，x 写得最晚
	rb.leaf("paragraph", y, "in")
	rb.expect(t, "R4", `{"type":"callout","attrs":{"id":"b"},"content":[{"type":"blockquote","content":[{"type":"blockquote","content":[{"type":"paragraph","content":["in"]}]}]}]}`)

	// R5 同一容器不连续出现：分成两个实例。
	rb = newRaw("callout", id)
	q := rb.cont("blockquote", root0)
	rb.leaf("paragraph", q, "1")
	rb.leaf("paragraph", root0, "2")
	rb.leaf("paragraph", q, "3")
	rb.expect(t, "R5", `{"type":"callout","attrs":{"id":"b"},"content":[{"type":"blockquote","content":[{"type":"paragraph","content":["1"]}]},{"type":"paragraph","content":["2"]},{"type":"blockquote","content":[{"type":"paragraph","content":["3"]}]}]}`)

	// R6 列表里的非列表项包进列表项；列表项类型与列表不一致时改类型。
	rb = newRaw("bulletList", id)
	ti := rb.cont("taskItem", root0, "checked", "true")
	rb.leaf("paragraph", ti, "t")
	rb.leaf("paragraph", root0, "p")
	rb.expect(t, "R6", `{"type":"bulletList","attrs":{"id":"b"},"content":[{"type":"listItem","content":[{"type":"paragraph","content":["t"]}]},{"type":"listItem","content":[{"type":"paragraph","content":["p"]}]}]}`)

	// R7 空列表补空列表项。
	rb = newRaw("orderedList", id)
	rb.expect(t, "R7", `{"type":"orderedList","attrs":{"id":"b"},"content":[{"type":"listItem","content":[{"type":"paragraph"}]}]}`)

	// R8 列表项第一个子节点不是段落：补空段落。
	rb = newRaw("bulletList", id)
	li = rb.cont("listItem", root0)
	rb.leaf("heading", li, "h", "level", "1")
	rb.expect(t, "R8", `{"type":"bulletList","attrs":{"id":"b"},"content":[{"type":"listItem","content":[{"type":"paragraph"},{"type":"heading","attrs":{"level":1},"content":["h"]}]}]}`)

	// R9 表格里的段落包进行与单元格；R10 补齐列数。
	rb = newRaw("table", id)
	r1 := rb.cont("tableRow", root0)
	c1 := rb.cont("tableCell", r1)
	c2 := rb.cont("tableCell", r1)
	rb.leaf("paragraph", c1, "a")
	rb.leaf("paragraph", c2, "b")
	rb.leaf("paragraph", root0, "x")
	rb.expect(t, "R9/R10", `{"type":"table","attrs":{"id":"b"},"content":[{"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph","content":["a"]}]},{"type":"tableCell","content":[{"type":"paragraph","content":["b"]}]}]},{"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph","content":["x"]}]},{"type":"tableCell","content":[{"type":"paragraph"}]}]}]}`)

	// R10 rowspan 占位。
	rb = newRaw("table", id)
	r1 = rb.cont("tableRow", root0)
	c1 = rb.cont("tableCell", r1, "rowspan", "2")
	c2 = rb.cont("tableCell", r1)
	r2 := rb.cont("tableRow", root0)
	c3 := rb.cont("tableCell", r2)
	rb.leaf("paragraph", c1, "a")
	rb.leaf("paragraph", c2, "b")
	rb.leaf("paragraph", c3, "c")
	rb.expect(t, "R10-rowspan", `{"type":"table","attrs":{"id":"b"},"content":[{"type":"tableRow","content":[{"type":"tableCell","attrs":{"rowspan":2},"content":[{"type":"paragraph","content":["a"]}]},{"type":"tableCell","content":[{"type":"paragraph","content":["b"]}]}]},{"type":"tableRow","content":[{"type":"tableCell","content":[{"type":"paragraph","content":["c"]}]}]}]}`)

	// R11 空标注框补空段落。
	rb = newRaw("callout", map[string]string{"id": `"b"`, "icon": `"i"`})
	rb.expect(t, "R11", `{"type":"callout","attrs":{"id":"b","icon":"i"},"content":[{"type":"paragraph"}]}`)

	// R12 columns 少于两栏补空栏；栏外的段落包进栏。
	rb = newRaw("columns", id)
	col := rb.cont("column", root0)
	rb.leaf("paragraph", col, "L")
	rb.expect(t, "R12", `{"type":"columns","attrs":{"id":"b"},"content":[{"type":"column","content":[{"type":"paragraph","content":["L"]}]},{"type":"column","content":[{"type":"paragraph"}]}]}`)
	rb = newRaw("columns", id)
	rb.leaf("paragraph", root0, "a")
	rb.leaf("paragraph", root0, "b")
	rb.expect(t, "R12-包栏", `{"type":"columns","attrs":{"id":"b"},"content":[{"type":"column","content":[{"type":"paragraph","content":["a"]},{"type":"paragraph","content":["b"]}]},{"type":"column","content":[{"type":"paragraph"}]}]}`)

	// R13 toggle：没有标题补空标题；第二个标题变段落；多个 toggleBody 合并。
	rb = newRaw("toggle", id)
	b1 := rb.cont("toggleBody", root0)
	b2 := rb.cont("toggleBody", root0)
	rb.leaf("paragraph", b1, "x")
	rb.leaf("toggleTitle", root0, "t2")
	rb.leaf("paragraph", b2, "y")
	rb.expect(t, "R13", `{"type":"toggle","attrs":{"id":"b"},"content":[{"type":"toggleTitle"},{"type":"toggleBody","content":[{"type":"paragraph","content":["x"]},{"type":"paragraph","content":["t2"]},{"type":"paragraph","content":["y"]}]}]}`)
	rb = newRaw("toggle", id)
	rb.leaf("toggleTitle", root0, "t")
	rb.expect(t, "R13-补内容", `{"type":"toggle","attrs":{"id":"b"},"content":[{"type":"toggleTitle","content":["t"]},{"type":"toggleBody"}]}`)

	// R14 块上下文里的列表项包进列表、栏包进 columns、toggleBody 拆开。
	rb = newRaw("callout", id)
	li = rb.cont("listItem", root0)
	rb.leaf("paragraph", li, "i")
	col = rb.cont("column", root0)
	rb.leaf("paragraph", col, "c")
	tb := rb.cont("toggleBody", root0)
	rb.leaf("paragraph", tb, "b")
	rb.expect(t, "R14", `{"type":"callout","attrs":{"id":"b"},"content":[{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":["i"]}]}]},{"type":"columns","content":[{"type":"column","content":[{"type":"paragraph","content":["c"]}]},{"type":"column","content":[{"type":"paragraph"}]}]},{"type":"paragraph","content":["b"]}]}`)

	// R15 原子叶子后面的字：补段落承接。
	rb = newRaw("callout", id)
	rb.leaf("image", root0, "zz", "src", `"s"`)
	rb.expect(t, "R15", `{"type":"callout","attrs":{"id":"b"},"content":[{"type":"image","attrs":{"src":"s"}},{"type":"paragraph","content":["zz"]}]}`)

	// R16 第一个标记前的字：开头补段落。
	rb = newRaw("callout", id)
	rb.text("pre")
	rb.leaf("paragraph", root0, "p")
	rb.expect(t, "R16", `{"type":"callout","attrs":{"id":"b"},"content":[{"type":"paragraph","content":["pre"]},{"type":"paragraph","content":["p"]}]}`)

	// R17 代码块里的行内节点按回退文字显示。
	rb = newRaw("callout", id)
	rb.leaf("codeBlock", root0, "a")
	rb.inl("hardBreak", "")
	rb.inl("mathInline", `{"latex":"x"}`)
	rb.text("b")
	rb.expect(t, "R17", `{"type":"callout","attrs":{"id":"b"},"content":[{"type":"codeBlock","content":["a\nxb"]}]}`)

	// R18 标记类型是中间容器类型：按段落显示。
	rb = newRaw("callout", id)
	rb.leaf("listItem", root0, "q")
	rb.expect(t, "R18", `{"type":"callout","attrs":{"id":"b"},"content":[{"type":"paragraph","content":["q"]}]}`)

	// R19 未知类型：内容模型为 inline 的当行内叶子。
	rb = newRaw("callout", id)
	mk := rb.leaf("fancyText", root0, "f")
	rb.d.addWrite(mk.id, fModel, &write{id: rb.d.nextID("rrrrrrrrrr"), val: `"inline"`})
	raw, _ := rb.d.Materialize()
	if canonJSON(raw) != canonJSON(json.RawMessage(`{"type":"callout","attrs":{"id":"b"},"content":[{"type":"fancyText","content":[{"type":"text","text":"f"}]}]}`)) {
		t.Fatalf("R19: %s", raw)
	}
}

// R21 思维导图：父被删挂根、成环挂根、多个根。
func TestNormalizeMindmap(t *testing.T) {
	d := newDoc()
	b := d.newBatch("rrrrrrrrrr")
	b.setJSON(rootOwner, fType, `"mindmap"`)
	set := func(node, f, v string) {
		d.addWrite(rootOwner, mmNode+node+"\x00"+f, &write{id: d.nextID("rrrrrrrrrr"), val: v})
	}
	set("r", "p", `""`)
	set("r", "f:text", `"root"`)
	set("a", "p", `"b"`) // a 与 b 互为父：成环
	set("b", "p", `"a"`)
	set("a", "f:text", `"A"`)
	set("b", "f:text", `"B"`)
	set("c", "p", `"gone"`) // 父不存在
	set("c", "f:text", `"C"`)
	set("r2", "p", `""`) // 第二个根，写得更晚：成为根
	set("r2", "f:text", `"R2"`)
	raw, _ := d.Materialize()
	got := canonJSON(raw)
	want := canonJSON(json.RawMessage(`{"type":"mindmap","attrs":{"data":{"root":{"id":"r2","text":"R2","children":[{"id":"a","text":"A","children":[]},{"id":"b","text":"B","children":[]},{"id":"c","text":"C","children":[]},{"id":"r","text":"root","children":[]}]}}}}`))
	if got != want {
		t.Fatalf("思维导图\n期望 %s\n实际 %s", want, got)
	}
}
