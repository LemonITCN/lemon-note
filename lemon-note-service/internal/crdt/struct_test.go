package crdt

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"testing"
)

// 白板、思维导图的随机并发：多副本随机增删改、移动、重排，最终一致。

func wbMutate(rng *rand.Rand, root jn) {
	data := attrs(root)["data"].(map[string]any)
	els, _ := data["elements"].([]any)
	switch k := rng.Intn(5); {
	case k == 0 || len(els) == 0: // 新元素
		els = append(els, jn{"id": fmt.Sprintf("e%d", rng.Intn(1e6)), "type": "rectangle", "x": json.Number("0"), "version": json.Number("1"), "versionNonce": json.Number(fmt.Sprint(rng.Intn(1000)))})
	case k == 1: // 删除
		i := rng.Intn(len(els))
		els = append(els[:i:i], els[i+1:]...)
	case k == 2: // 重排
		i, j := rng.Intn(len(els)), rng.Intn(len(els))
		els[i], els[j] = els[j], els[i]
	default: // 修改（版本 +1）
		e := els[rng.Intn(len(els))].(map[string]any)
		v, _ := e["version"].(json.Number).Int64()
		e["version"] = json.Number(fmt.Sprint(v + 1))
		e["versionNonce"] = json.Number(fmt.Sprint(rng.Intn(1000)))
		e["x"] = json.Number(fmt.Sprint(rng.Intn(500)))
	}
	data["elements"] = els
	if rng.Intn(4) == 0 {
		app, _ := data["appState"].(map[string]any)
		if app == nil {
			app = jn{}
		}
		app["zoom"] = json.Number(fmt.Sprint(rng.Intn(5)))
		data["appState"] = app
	}
}

func mmAll(n map[string]any, parent map[string]any, out *[][2]map[string]any) {
	*out = append(*out, [2]map[string]any{n, parent})
	cs, _ := n["children"].([]any)
	for _, c := range cs {
		mmAll(c.(map[string]any), n, out)
	}
}

func mmMutate(rng *rand.Rand, root jn) {
	data := attrs(root)["data"].(map[string]any)
	r := data["root"].(map[string]any)
	var all [][2]map[string]any
	mmAll(r, nil, &all)
	pick := all[rng.Intn(len(all))]
	n, parent := pick[0], pick[1]
	kids := func(m map[string]any) []any { c, _ := m["children"].([]any); return c }
	switch rng.Intn(5) {
	case 0, 1: // 加子节点
		n["children"] = append(kids(n), jn{"id": fmt.Sprintf("n%d", rng.Intn(1e6)), "text": randText(rng, 3), "children": []any{}})
	case 2: // 删除（非根）
		if parent == nil {
			return
		}
		cs := kids(parent)
		for i, c := range cs {
			if sameNode(c.(map[string]any), n) {
				parent["children"] = append(cs[:i:i], cs[i+1:]...)
				break
			}
		}
	case 3: // 改文字
		n["text"] = randText(rng, 4)
	default: // 移到另一个节点下（不能移到自己的子孙下）
		if parent == nil {
			return
		}
		var sub [][2]map[string]any
		mmAll(n, nil, &sub)
		bad := map[*map[string]any]bool{}
		_ = bad
		target := all[rng.Intn(len(all))][0]
		for _, s := range sub {
			if sameNode(s[0], target) {
				return
			}
		}
		cs := kids(parent)
		for i, c := range cs {
			if sameNode(c.(map[string]any), n) {
				parent["children"] = append(cs[:i:i], cs[i+1:]...)
				break
			}
		}
		target["children"] = append(kids(target), n)
	}
}

func TestFuzzStructData(t *testing.T) {
	tpls := []string{
		`{"type":"whiteboard","attrs":{"id":"w","data":{"elements":[{"id":"a","type":"rectangle","x":0,"version":1,"versionNonce":1}],"appState":{"zoom":1}}}}`,
		`{"type":"mindmap","attrs":{"id":"m","data":{"layout":"logicalStructure","root":{"id":"r","text":"center","children":[{"id":"c","text":"child","children":[]}]}}}}`,
	}
	rng := rand.New(rand.NewSource(11))
	for game := 0; game < 300; game++ {
		tpl := tpls[game%2]
		base, _ := FromPM(json.RawMessage(tpl))
		reps := make([]*Doc, 3)
		for i := range reps {
			reps[i] = base.Clone()
		}
		var outs []Delta
		for r := 0; r < 40; r++ {
			i := rng.Intn(3)
			if rng.Intn(4) == 0 && len(outs) > 0 {
				reps[i].ApplyDelta(outs[rng.Intn(len(outs))])
				continue
			}
			raw, _ := reps[i].Materialize()
			root := parseJ(raw)
			if game%2 == 0 {
				wbMutate(rng, root)
			} else {
				mmMutate(rng, root)
			}
			dl, err := reps[i].ApplyJSON(ReplicaID(string(b32[i])+"bbbbbbbbb"), dumpJ(root))
			if err != nil {
				t.Fatal(err)
			}
			if dl != nil {
				outs = append(outs, dl)
			}
		}
		for _, d := range reps {
			for _, dl := range outs {
				d.ApplyDelta(dl)
			}
		}
		want := mat(t, reps[0])
		mustValid(t, json.RawMessage(want))
		for _, d := range reps[1:] {
			if got := mat(t, d); got != want {
				t.Fatalf("局 %d 不一致\n%s\n%s", game, want, got)
			}
		}
		// 回写：最多一次修正（孤儿节点落地父字段、重复顺序键重排），内容不变，第二次无变化。
		reps[0].ApplyJSON("zzzzzzzzzz", json.RawMessage(want))
		if got := mat(t, reps[0]); got != want {
			t.Fatalf("局 %d 回写改变了内容\n%s\n%s", game, want, got)
		}
		if dl, _ := reps[0].ApplyJSON("zzzzzzzzzz", json.RawMessage(want)); dl != nil {
			t.Fatalf("局 %d 第二次回写仍有变化", game)
		}
	}
}
