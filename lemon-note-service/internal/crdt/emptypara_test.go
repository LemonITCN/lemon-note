package crdt

import (
	"encoding/json"
	"math/rand"
	"testing"
)

// 空段落（没有属性、没有内容）在任意容器、任意位置都必须保持；TextLeaves 与物化视图的叶子数始终一致。

// genBlock 生成一个合法（已规范化）的块，空段落出现概率很高。
func genBlock(rng *rand.Rand, depth int) jn {
	if depth <= 0 {
		return genLeaf(rng)
	}
	switch rng.Intn(14) {
	case 0, 1, 2, 3, 4:
		return genLeaf(rng)
	case 5, 6:
		lt := []string{"bulletList", "orderedList", "taskList"}[rng.Intn(3)]
		it := "listItem"
		if lt == "taskList" {
			it = "taskItem"
		}
		var items []any
		for i := 0; i < 1+rng.Intn(3); i++ {
			kids := []any{genPara(rng)}
			for k := 0; k < rng.Intn(3); k++ {
				kids = append(kids, genBlock(rng, depth-1))
			}
			item := jn{"type": it, "content": kids}
			if it == "taskItem" {
				item["attrs"] = jn{"checked": rng.Intn(2) == 0}
			}
			items = append(items, item)
		}
		return jn{"type": lt, "content": items}
	case 7:
		return jn{"type": []string{"blockquote", "callout"}[rng.Intn(2)], "content": genBlocks(rng, depth-1, 1)}
	case 8:
		title := jn{"type": "toggleTitle"}
		if rng.Intn(2) == 0 {
			title["content"] = []any{jn{"type": "text", "text": randText(rng, 3)}}
		}
		body := jn{"type": "toggleBody"}
		if bs := genBlocks(rng, depth-1, 0); len(bs) > 0 {
			body["content"] = bs
		}
		return jn{"type": "toggle", "attrs": jn{"open": true}, "content": []any{title, body}}
	case 9:
		var cols []any
		for i := 0; i < 2+rng.Intn(2); i++ {
			cols = append(cols, jn{"type": "column", "content": genBlocks(rng, depth-1, 1)})
		}
		return jn{"type": "columns", "content": cols}
	case 10:
		w := 1 + rng.Intn(3)
		var rows []any
		for r := 0; r < 1+rng.Intn(3); r++ {
			var cells []any
			for c := 0; c < w; c++ {
				var ps []any
				for k := 0; k < 1+rng.Intn(2); k++ {
					ps = append(ps, genPara(rng))
				}
				cells = append(cells, jn{"type": []string{"tableCell", "tableHeader"}[rng.Intn(2)], "content": ps})
			}
			rows = append(rows, jn{"type": "tableRow", "content": cells})
		}
		return jn{"type": "table", "content": rows}
	case 11:
		n := jn{"type": "syncedBlock"}
		if bs := genBlocks(rng, depth-1, 0); len(bs) > 0 {
			n["content"] = bs
		}
		return n
	default:
		return genLeaf(rng)
	}
}

func genBlocks(rng *rand.Rand, depth, min int) []any {
	var out []any
	for i := 0; i < min+rng.Intn(4); i++ {
		out = append(out, genBlock(rng, depth))
	}
	return out
}

func genPara(rng *rand.Rand) jn {
	if rng.Intn(2) == 0 {
		return jn{"type": "paragraph"} // 无属性空段落
	}
	p := jn{"type": "paragraph"}
	var items []rItem
	for _, r := range randText(rng, 1+rng.Intn(4)) {
		var ms []any
		if rng.Intn(3) == 0 {
			ms = []any{jn{"type": "bold"}}
		}
		items = append(items, rItem{r: r, marks: ms})
	}
	collapse(p, items)
	return p
}

func genLeaf(rng *rand.Rand) jn {
	switch rng.Intn(9) {
	case 0:
		h := genPara(rng)
		h["type"] = "heading"
		h["attrs"] = jn{"level": json.Number("2")}
		return h
	case 1:
		c := jn{"type": "codeBlock"}
		if rng.Intn(2) == 0 {
			c["content"] = []any{jn{"type": "text", "text": randText(rng, 3)}}
		}
		return c
	case 2:
		return jn{"type": "image", "attrs": jn{"src": "lemon://file/1"}}
	case 3:
		return jn{"type": "horizontalRule"}
	case 4:
		return jn{"type": "mathBlock", "attrs": jn{"latex": randText(rng, rng.Intn(3))}}
	default:
		return genPara(rng)
	}
}

func viewLeafCount(d *Doc) int { return len(d.buildView(cutAll, false).edit) }

func checkLeafCounts(t testing.TB, d *Doc, raw json.RawMessage) {
	t.Helper()
	tl, err := TextLeaves(raw)
	if err != nil {
		t.Fatal(err)
	}
	if n := viewLeafCount(d); n != len(tl) {
		t.Fatalf("叶子数不一致：物化视图 %d，TextLeaves %d\n%s", n, len(tl), raw)
	}
}

func TestEmptyParagraphRoundtrip(t *testing.T) {
	rng := rand.New(rand.NewSource(17))
	for it := 0; it < 5000; it++ {
		root := genBlock(rng, 3)
		if rng.Intn(3) == 0 {
			root = jn{"type": []string{"blockquote", "callout", "syncedBlock"}[rng.Intn(3)], "content": genBlocks(rng, 3, 1)}
		}
		if rng.Intn(2) == 0 {
			attrs(root)["id"] = "b"
		}
		in := dumpJ(root)
		d, err := FromPM(in)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := d.Materialize()
		if canonJSON(out) != canonJSON(in) {
			t.Fatalf("第 %d 个：往返不一致\n原 %s\n得 %s", it, canonJSON(in), canonJSON(out))
		}
		tin, _ := TextLeaves(in)
		tout, _ := TextLeaves(out)
		if len(tin) != len(tout) {
			t.Fatalf("叶子数变了 %d → %d", len(tin), len(tout))
		}
		checkLeafCounts(t, d, out)
		// New + ApplyJSON（新建块的路径）同样不丢。
		n := New()
		n.ApplyJSON("nnnnnnnnnn", in)
		if o2, _ := n.Materialize(); canonJSON(o2) != canonJSON(in) {
			t.Fatalf("New+ApplyJSON 往返不一致\n原 %s\n得 %s", canonJSON(in), canonJSON(o2))
		}
		// 再提交同样内容没有变化。
		if dl, _ := d.ApplyJSON("mmmmmmmmmm", in); dl != nil {
			t.Fatalf("重复提交有变化：%s", in)
		}
	}
}

// 补位产生的空叶子（R8 列表项首段落、R13 空标题）：两个副本各自原样提交物化结果，合并后不出现重复的空段落。
func TestSyntheticNoDuplicate(t *testing.T) {
	build := func() *rawBuilder {
		rb := newRaw("bulletList", map[string]string{"id": `"b"`})
		li := rb.cont("listItem", root0)
		rb.leaf("heading", li, "h", "level", "1")
		tg := rb.cont("toggle", li)
		body := rb.cont("toggleBody", tg)
		rb.leaf("paragraph", body, "x")
		return rb
	}
	rb := build()
	want, _ := rb.d.Materialize()
	a, b := rb.d.Clone(), rb.d.Clone()
	da, _ := a.ApplyJSON("aaaaaaaaaa", want)
	db, _ := b.ApplyJSON("bbbbbbbbbb", want)
	if da != nil || db != nil {
		t.Fatalf("原样提交补位结构不应产生变化")
	}
	// 在别处改字时也不落地补位叶子。
	raw := parseJ(want)
	leaves := collect(raw)
	l := leaves[len(leaves)-1]
	collapse(l.node, append(expand(l.node), rItem{r: 'y'}))
	da, _ = a.ApplyJSON("aaaaaaaaaa", dumpJ(raw))
	db, _ = b.ApplyJSON("bbbbbbbbbb", dumpJ(raw))
	a.ApplyDelta(db)
	b.ApplyDelta(da)
	ga, gb := mat(t, a), mat(t, b)
	if ga != gb {
		t.Fatal("不一致")
	}
	tl, _ := TextLeaves(json.RawMessage(ga))
	tw, _ := TextLeaves(want)
	if len(tl) != len(tw) {
		t.Fatalf("出现重复叶子：%d → %d\n%s", len(tw), len(tl), ga)
	}
}
