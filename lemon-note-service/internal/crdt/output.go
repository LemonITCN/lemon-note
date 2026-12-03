package crdt

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

// computeMarks 计算每个序列位置上各格式种类的胜出操作（只保留「有该格式」的结果）。
// 调用前 e.pos 必须已写好。
func (d *Doc) computeMarks(cut uint64) [][]markVal {
	n := len(d.seq)
	if len(d.fmtList) == 0 || n == 0 {
		return nil
	}
	byKey := map[string][]*fmtOp{}
	for _, f := range d.fmtList {
		if f.visible(cut) {
			byKey[f.key] = append(byKey[f.key], f)
		}
	}
	if len(byKey) == 0 {
		return nil
	}
	out := make([][]markVal, n)
	nxt := make([]int32, n+1)
	keys := sortedKeys(byKey)
	for _, key := range keys {
		ops := byKey[key]
		lo, hi := n, -1
		type rng struct {
			a, b int
			op   *fmtOp
		}
		rs := make([]rng, 0, len(ops))
		for i := len(ops) - 1; i >= 0; i-- { // id 从大到小
			f := ops[i]
			a, b, ok := d.fmtRange(f)
			if !ok || a > b {
				continue
			}
			rs = append(rs, rng{a, b, f})
			if a < lo {
				lo = a
			}
			if b > hi {
				hi = b
			}
		}
		if len(rs) == 0 {
			continue
		}
		for i := lo; i <= hi+1; i++ {
			nxt[i] = int32(i)
		}
		var find func(i int) int
		find = func(i int) int {
			for int(nxt[i]) != i {
				nxt[i] = nxt[nxt[i]]
				i = int(nxt[i])
			}
			return i
		}
		for _, r := range rs {
			for p := find(r.a); p <= r.b; p = find(p) {
				if !r.op.remove {
					out[p] = append(out[p], markVal{key: key, op: r.op})
				}
				nxt[p] = int32(p + 1)
			}
		}
	}
	return out
}

// fmtRange 返回格式操作覆盖的序列下标闭区间 [a, b]。
func (d *Doc) fmtRange(f *fmtOp) (int, int, bool) {
	se := d.byID[f.start.e]
	if se == nil {
		return 0, 0, false
	}
	A := 2 * se.pos
	if f.start.after {
		A++
	}
	var b int
	if f.end.end {
		b = len(d.seq) - 1
	} else {
		ee := d.byID[f.end.e]
		if ee == nil {
			return 0, 0, false
		}
		B := 2 * ee.pos
		if f.end.after {
			B++
		}
		// 覆盖 p 当且仅当 A ≤ 2p 且 B ≥ 2p+1。
		b = (B - 1) / 2
		if B-1 < 0 {
			b = -1
		}
	}
	a := (A + 1) / 2
	return a, b, true
}

// ---------- 输出 ----------

type outMark struct {
	Type  string          `json:"type"`
	Attrs json.RawMessage `json:"attrs,omitempty"`
}

type outNode struct {
	Type    string                     `json:"type"`
	Attrs   map[string]json.RawMessage `json:"attrs,omitempty"`
	Content []*outNode                 `json:"content,omitempty"`
	Text    string                     `json:"text,omitempty"`
	Marks   []outMark                  `json:"marks,omitempty"`
}

func (d *Doc) materialize(cut uint64) (json.RawMessage, error) {
	v := d.buildView(cut, true)
	on := v.output(v.root)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(on); err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}

func rawAttrs(m map[string]string) map[string]json.RawMessage {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(m))
	for k, v := range m {
		out[k] = json.RawMessage(v)
	}
	return out
}

// marksAt 返回元素上的格式（已按输出顺序排序）。
func (v *view) marksAt(e *elem) []markVal {
	if v.marks == nil || e == nil || e.pos >= len(v.marks) {
		return nil
	}
	ms := v.marks[e.pos]
	if len(ms) > 1 {
		sort.Slice(ms, func(i, j int) bool { return markLess(ms[i].key, ms[j].key) })
	}
	return ms
}

func sameMarks(a, b []markVal) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].key != b[i].key || a[i].op.attrs != b[i].op.attrs {
			return false
		}
	}
	return true
}

func toOutMarks(ms []markVal) []outMark {
	if len(ms) == 0 {
		return nil
	}
	out := make([]outMark, len(ms))
	for i, m := range ms {
		out[i] = outMark{Type: m.op.mtype}
		if m.op.attrs != "" {
			out[i].Attrs = json.RawMessage(m.op.attrs)
		}
	}
	return out
}

func (v *view) output(n *vnode) *outNode {
	on := &outNode{Type: n.typ}
	attrs := n.attrs
	if n.leaf != nil {
		lf := n.leaf
		switch lf.kind {
		case lkInline:
			on.Content = v.inlineContent(lf)
		case lkCode:
			var b strings.Builder
			for _, it := range lf.items {
				b.WriteString(itemFallback(it))
			}
			if b.Len() > 0 {
				on.Content = []*outNode{{Type: "text", Text: b.String()}}
			}
		case lkTextAttr:
			var b strings.Builder
			for _, it := range lf.items {
				b.WriteString(itemFallback(it))
			}
			attrs = copyAttrs(attrs)
			attrs[textAttrOf[n.typ]] = canonValue(b.String())
		case lkAtom:
			if data, ok := v.structData(n.typ, lf); ok {
				attrs = copyAttrs(attrs)
				attrs["data"] = data
			}
		}
	}
	on.Attrs = rawAttrs(attrs)
	for _, k := range n.kids {
		on.Content = append(on.Content, v.output(k))
	}
	return on
}

func copyAttrs(m map[string]string) map[string]string {
	out := make(map[string]string, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (v *view) inlineContent(lf *vleaf) []*outNode {
	var out []*outNode
	var b strings.Builder
	var curMarks []markVal
	open := false
	flush := func() {
		if open && b.Len() > 0 {
			out = append(out, &outNode{Type: "text", Text: b.String(), Marks: toOutMarks(curMarks)})
		}
		b.Reset()
		open = false
	}
	for _, it := range lf.items {
		if it.e == nil {
			flush()
			out = append(out, &outNode{Type: "hardBreak"})
			continue
		}
		ms := v.marksAt(it.e)
		if it.e.kind == kCh {
			if !open || !sameMarks(ms, curMarks) {
				flush()
				curMarks = ms
				open = true
			}
			b.WriteRune(it.e.r)
			continue
		}
		flush()
		nd := &outNode{Type: it.e.inl.typ, Marks: toOutMarks(ms)}
		if it.e.inl.attrs != "" {
			var m map[string]json.RawMessage
			if json.Unmarshal([]byte(it.e.inl.attrs), &m) == nil && len(m) > 0 {
				nd.Attrs = m
			}
		}
		out = append(out, nd)
	}
	flush()
	return out
}
