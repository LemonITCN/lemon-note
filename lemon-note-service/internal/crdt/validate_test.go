package crdt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
)

// validatePM 按 spec §5.2（与网页版 TipTap 的内容表达式）检查物化结果是否合法。
func validatePM(raw json.RawMessage) error {
	var n map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&n); err != nil {
		return err
	}
	return vNode(n, true)
}

func kidsOf(n map[string]any) []map[string]any {
	c, _ := n["content"].([]any)
	out := make([]map[string]any, 0, len(c))
	for _, x := range c {
		m, _ := x.(map[string]any)
		out = append(out, m)
	}
	return out
}

func typeOf(n map[string]any) string { s, _ := n["type"].(string); return s }

var inlineTypes = map[string]bool{"text": true, "hardBreak": true, "mention": true, "mathInline": true}

func isBlockType(t string) bool {
	switch t {
	case "listItem", "taskItem", "toggleTitle", "toggleBody", "tableRow", "tableCell", "tableHeader", "column":
		return false
	}
	return !inlineTypes[t] && t != ""
}

func vNode(n map[string]any, root bool) error {
	if n == nil {
		return fmt.Errorf("空节点")
	}
	t := typeOf(n)
	kids := kidsOf(n)
	need := func(cond bool, f string, a ...any) error {
		if !cond {
			return fmt.Errorf("%s: %s", t, fmt.Sprintf(f, a...))
		}
		return nil
	}
	allBlocks := func(min int) error {
		if len(kids) < min {
			return fmt.Errorf("%s: 至少 %d 个子块", t, min)
		}
		for _, k := range kids {
			if !isBlockType(typeOf(k)) {
				return fmt.Errorf("%s 里不能放 %s", t, typeOf(k))
			}
			if err := vNode(k, false); err != nil {
				return err
			}
		}
		return nil
	}
	switch t {
	case "paragraph", "heading", "toggleTitle":
		var prevMarks string
		prevText := false
		for _, k := range kids {
			kt := typeOf(k)
			if !inlineTypes[kt] {
				return fmt.Errorf("%s 里不能放 %s", t, kt)
			}
			if kt == "text" {
				s, _ := k["text"].(string)
				if s == "" {
					return fmt.Errorf("空文字节点")
				}
				mb, _ := json.Marshal(k["marks"])
				if prevText && string(mb) == prevMarks {
					return fmt.Errorf("相邻文字节点格式相同未合并")
				}
				prevMarks, prevText = string(mb), true
			} else {
				prevText = false
				if kids := kidsOf(k); len(kids) > 0 {
					return fmt.Errorf("行内节点不能有内容")
				}
			}
		}
		return nil
	case "codeBlock":
		for _, k := range kids {
			if typeOf(k) != "text" || k["marks"] != nil {
				return fmt.Errorf("codeBlock 只能放无格式文字")
			}
		}
		return need(len(kids) <= 1, "文字没合并")
	case "mermaid", "graphviz", "mathBlock":
		a, _ := n["attrs"].(map[string]any)
		name := textAttrOf[t]
		if _, ok := a[name].(string); !ok {
			return fmt.Errorf("%s 缺少文本属性 %s", t, name)
		}
		return need(len(kids) == 0, "不能有内容")
	case "bulletList", "orderedList", "taskList":
		item := "listItem"
		if t == "taskList" {
			item = "taskItem"
		}
		if len(kids) == 0 {
			return fmt.Errorf("%s 不能为空", t)
		}
		for _, k := range kids {
			if typeOf(k) != item {
				return fmt.Errorf("%s 里不能放 %s", t, typeOf(k))
			}
			if err := vNode(k, false); err != nil {
				return err
			}
		}
		return nil
	case "listItem", "taskItem":
		if len(kids) == 0 || typeOf(kids[0]) != "paragraph" {
			return fmt.Errorf("%s 第一个子节点必须是段落", t)
		}
		return allBlocks(1)
	case "toggle":
		if len(kids) != 2 || typeOf(kids[0]) != "toggleTitle" || typeOf(kids[1]) != "toggleBody" {
			return fmt.Errorf("toggle 必须是 标题 + 内容")
		}
		if err := vNode(kids[0], false); err != nil {
			return err
		}
		return vNode(kids[1], false)
	case "toggleBody", "syncedBlock":
		return allBlocks(0)
	case "blockquote", "callout", "column", "tableCell", "tableHeader":
		return allBlocks(1)
	case "columns":
		if len(kids) < 2 {
			return fmt.Errorf("columns 至少两栏")
		}
		for _, k := range kids {
			if typeOf(k) != "column" {
				return fmt.Errorf("columns 里不能放 %s", typeOf(k))
			}
			if err := vNode(k, false); err != nil {
				return err
			}
		}
		return nil
	case "table":
		if len(kids) == 0 {
			return fmt.Errorf("表格不能为空")
		}
		occ := make([]int, len(kids))
		for i, r := range kids {
			if typeOf(r) != "tableRow" {
				return fmt.Errorf("table 里不能放 %s", typeOf(r))
			}
			cells := kidsOf(r)
			if len(cells) == 0 {
				return fmt.Errorf("空行")
			}
			for _, c := range cells {
				if ct := typeOf(c); ct != "tableCell" && ct != "tableHeader" {
					return fmt.Errorf("tableRow 里不能放 %s", ct)
				}
				if err := vNode(c, false); err != nil {
					return err
				}
				a, _ := c["attrs"].(map[string]any)
				cs, rs := 1, 1
				if a != nil {
					if v, ok := toInt(a["colspan"]); ok && v >= 1 {
						cs = v
					}
					if v, ok := toInt(a["rowspan"]); ok && v >= 1 {
						rs = v
					}
				}
				for k := 0; k < rs && i+k < len(kids); k++ {
					occ[i+k] += cs
				}
			}
		}
		for _, o := range occ {
			if o != occ[0] {
				return fmt.Errorf("表格各行列数不一致 %v", occ)
			}
		}
		return nil
	case "":
		return fmt.Errorf("缺少类型")
	}
	if inlineTypes[t] {
		return fmt.Errorf("块位置出现行内节点 %s", t)
	}
	// 原子块。
	return need(len(kids) == 0, "原子块不能有内容")
}

func mustValid(t testing.TB, raw json.RawMessage) {
	t.Helper()
	if err := validatePM(raw); err != nil {
		t.Fatalf("物化结果不合法: %v\n%s", err, raw)
	}
}

// runeCounts 统计物化结果里出现的全部字符（文字节点、代码、文本属性）。
func runeCounts(raw json.RawMessage) map[rune]int {
	var n map[string]any
	_ = json.Unmarshal(raw, &n)
	out := map[rune]int{}
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		if s, ok := n["text"].(string); ok {
			for _, r := range s {
				out[r]++
			}
		}
		if a, ok := n["attrs"].(map[string]any); ok {
			if name, ok := textAttrOf[typeOf(n)]; ok {
				if s, ok := a[name].(string); ok {
					for _, r := range s {
						out[r]++
					}
				}
			}
		}
		for _, k := range kidsOf(n) {
			walk(k)
		}
	}
	walk(n)
	return out
}

// checkNoLoss 检查每个可见字符都出现在物化结果里。
func checkNoLoss(t testing.TB, d *Doc, raw json.RawMessage) {
	t.Helper()
	want := map[rune]int{}
	for _, e := range d.seq {
		if e.kind == kCh && !e.del {
			want[e.r]++
		}
	}
	got := runeCounts(raw)
	for r, n := range want {
		if got[r] < n {
			t.Fatalf("物化丢字 %q：可见 %d 个，结果里只有 %d 个\n%s", r, n, got[r], raw)
		}
	}
}
