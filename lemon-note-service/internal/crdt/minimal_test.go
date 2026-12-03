package crdt

import (
	"encoding/json"
	"math/rand"
	"testing"
)

// 差异最小性（§10.5）：随机编辑后 ApplyJSON 产生的元素数量 = 真实插入字数。

func deltaCounts(t *testing.T, dl Delta) (elems, dels, fmts, writes int) {
	t.Helper()
	if len(dl) == 0 {
		return
	}
	dc, err := decodeBytes(dl)
	if err != nil {
		t.Fatal(err)
	}
	return len(dc.p.elems), len(dc.p.dels), len(dc.p.fmts), len(dc.p.writes)
}

func TestDiffMinimal(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for it := 0; it < 3000; it++ {
		d, err := FromPM(json.RawMessage(fuzzTemplates[rng.Intn(len(fuzzTemplates))]))
		if err != nil {
			t.Fatal(err)
		}
		// 先随机演化几步，让文档有格式、行内节点和墓碑。
		p := &fuzzReplica{id: "zzzzzzzzzz", doc: d}
		for k := 0; k < 5; k++ {
			if _, err := fuzzLocalEdit(rng, p); err != nil {
				t.Fatal(err)
			}
		}
		raw, _ := d.Materialize()
		root := parseJ(raw)
		var cand []leafRef
		for _, l := range collect(root) {
			if typeOf(l.node) != "codeBlock" {
				cand = append(cand, l)
			}
		}
		if len(cand) == 0 {
			continue
		}
		l := cand[rng.Intn(len(cand))]
		items := expand(l.node)
		mode := rng.Intn(3)
		at := rng.Intn(len(items) + 1)
		var ins, del int
		switch mode {
		case 0: // 插入 k 个字（字母表很小，故意制造重复字）
			k := 1 + rng.Intn(6)
			var add []rItem
			for i := 0; i < k; i++ {
				var ms []any
				if at > 0 {
					ms = items[at-1].marks
				} else if len(items) > 0 {
					ms = items[0].marks
				}
				add = append(add, rItem{r: rune("ab"[rng.Intn(2)]), marks: ms})
			}
			items = append(items[:at:at], append(add, items[at:]...)...)
			ins = k
		case 1: // 删除一段
			if len(items) == 0 {
				continue
			}
			if at == len(items) {
				at--
			}
			m := 1 + rng.Intn(len(items)-at)
			items = append(items[:at:at], items[at+m:]...)
			del = m
		default: // 只改格式
			if len(items) == 0 {
				continue
			}
			if at == len(items) {
				at--
			}
			for i := at; i < len(items); i++ {
				items[i].marks = append(append([]any(nil), items[i].marks...), map[string]any{"type": "underline"})
			}
		}
		collapse(l.node, items)
		dl, err := d.ApplyJSON("yyyyyyyyyy", dumpJ(root))
		if err != nil {
			t.Fatal(err)
		}
		e, dd, f, w := deltaCounts(t, dl)
		switch mode {
		case 0:
			if e != ins || dd != 0 {
				t.Fatalf("第 %d 次：插入 %d 字，增量里元素 %d 删除 %d\n%s", it, ins, e, dd, raw)
			}
		case 1:
			if e != 0 || dd != del {
				t.Fatalf("第 %d 次：删除 %d 字，增量里元素 %d 删除 %d", it, del, e, dd)
			}
		default:
			if e != 0 || dd != 0 || w != 0 || f == 0 {
				t.Fatalf("第 %d 次：只改格式，增量里元素 %d 删除 %d 写入 %d 格式 %d", it, e, dd, w, f)
			}
		}
		// 再提交一次同样的内容：没有任何变化。
		if dl2, _ := d.ApplyJSON("yyyyyyyyyy", dumpJ(root)); len(dl2) != 0 {
			e, dd, f, w := deltaCounts(t, dl2)
			t.Fatalf("第 %d 次：重复提交仍有变化 元素 %d 删除 %d 格式 %d 写入 %d", it, e, dd, f, w)
		}
	}
}

func TestDiffStructuralMinimal(t *testing.T) {
	d, _ := FromPM(json.RawMessage(`{"type":"bulletList","attrs":{"id":"b"},"content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"one"}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"two"}]}]}]}`))
	// 在两项之间插入新项「xy」：1 个标记 + 2 个字，1 个新容器（类型 + 父容器两次写入以内）。
	dl, _ := d.ApplyJSON("yyyyyyyyyy", json.RawMessage(`{"type":"bulletList","attrs":{"id":"b"},"content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"one"}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"xy"}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"two"}]}]}]}`))
	e, dd, _, _ := deltaCounts(t, dl)
	if e != 3 || dd != 0 {
		t.Fatalf("插入一项：元素 %d 删除 %d", e, dd)
	}
	// 新项插在前面而不是拿走旧项的标记：旧项的标记仍在第三项。
	v := d.buildView(cutAll, false)
	if v.edit[2].mk == nil || v.edit[2].mk.id.R != GenesisReplica {
		t.Fatalf("旧项标记被新段落占用")
	}
	// 回车拆分：1 个标记。
	dl, _ = d.ApplyJSON("yyyyyyyyyy", json.RawMessage(`{"type":"bulletList","attrs":{"id":"b"},"content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"o"}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"ne"}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"xy"}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"two"}]}]}]}`))
	if e, dd, _, _ := deltaCounts(t, dl); e != 1 || dd != 0 {
		t.Fatalf("拆分：元素 %d 删除 %d", e, dd)
	}
}

// Myers 结果与暴力最长公共子序列长度一致。
func TestMyersOptimal(t *testing.T) {
	rng := rand.New(rand.NewSource(9))
	for it := 0; it < 3000; it++ {
		a := make([]int64, rng.Intn(14))
		b := make([]int64, rng.Intn(14))
		for i := range a {
			a[i] = int64(rng.Intn(3))
		}
		for i := range b {
			b[i] = int64(rng.Intn(3))
		}
		var ops []editOp
		if it%2 == 0 {
			ops = diffScript(a, b, func(int) bool { return false }, func(int) bool { return false })
		} else {
			// 把 0 当叶子标记：滑动后脚本仍须连贯、相等数不变。
			ops = diffScript(a, b, func(i int) bool { return a[i] == 0 }, func(j int) bool { return b[j] == 0 })
		}
		eq, ia, ib := 0, 0, 0
		for _, op := range ops {
			switch op.kind {
			case opEq:
				if op.i != ia || op.j != ib || a[op.i] != b[op.j] {
					t.Fatalf("脚本错位")
				}
				eq++
				ia++
				ib++
			case opDel:
				if op.i != ia {
					t.Fatalf("删除错位")
				}
				ia++
			case opIns:
				if op.j != ib {
					t.Fatalf("插入错位")
				}
				ib++
			}
		}
		if ia != len(a) || ib != len(b) {
			t.Fatalf("脚本不完整")
		}
		dp := make([][]int, len(a)+1)
		for i := range dp {
			dp[i] = make([]int, len(b)+1)
		}
		for i := len(a) - 1; i >= 0; i-- {
			for j := len(b) - 1; j >= 0; j-- {
				if a[i] == b[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else {
					dp[i][j] = max(dp[i+1][j], dp[i][j+1])
				}
			}
		}
		if eq != dp[0][0] {
			t.Fatalf("%v %v：相等 %d，最长公共子序列 %d", a, b, eq, dp[0][0])
		}
	}
}
