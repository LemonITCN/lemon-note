package crdt

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ApplyText 的快速路径：直接在叶子的元素上删除与插入，不经过整块差异。
// 遇到规范化补出来的结构（没有真实标记的叶子、代码块里的行内节点、半个代理对）时退回慢路径：
// 把物化结果展平、在词元上替换后走 ApplyJSON 的同一套逻辑。

func (d *Doc) applyText(rep ReplicaID, leaf, from, to int, text string, marks *json.RawMessage) (Delta, error) {
	if !rep.Valid() {
		return nil, errors.New("crdt: 非法副本 id")
	}
	if from < 0 || to < from {
		return nil, fmt.Errorf("crdt: 非法区间 [%d, %d)", from, to)
	}
	var want []tMark
	if marks != nil {
		var ms []pmMark
		if err := json.Unmarshal(*marks, &ms); err != nil {
			return nil, fmt.Errorf("crdt: 格式不是标记数组: %w", err)
		}
		want = marksOf(ms)
		if want == nil {
			want = []tMark{}
		}
	}
	if li, ok := d.cachedLeaf(leaf); ok && li.simple {
		return d.applyTextFast(rep, li, from, to, text, want)
	}
	v := d.buildView(cutAll, false)
	if leaf < 0 || leaf >= len(v.edit) {
		return nil, fmt.Errorf("crdt: 叶子 %d 不存在（共 %d 个）", leaf, len(v.edit))
	}
	lf := v.edit[leaf]
	pos := 0
	var origin *elem
	slow := !lf.simple
	if lf.mk != nil {
		origin = lf.mk
	} else if !lf.node.isRoot {
		slow = true
	}
	var dels []*elem
	for _, it := range lf.items {
		if slow {
			break
		}
		l := itemLen(lf.kind, it)
		if pos+l <= from {
			if it.e != nil {
				origin = it.e
			} else if it.proxy != nil {
				origin = it.proxy
			}
			pos += l
			continue
		}
		if pos >= to {
			break
		}
		if pos < from || pos+l > to {
			slow = true
			break
		}
		if lf.kind != lkInline && it.e != nil && it.e.kind == kInl {
			slow = true
			break
		}
		if it.e != nil {
			dels = append(dels, it.e)
		} else if it.proxy != nil {
			dels = append(dels, it.proxy)
		} else {
			slow = true
			break
		}
		pos += l
	}
	if !slow {
		total := 0
		for _, it := range lf.items {
			total += itemLen(lf.kind, it)
		}
		if to > total {
			return nil, fmt.Errorf("crdt: 区间 [%d, %d) 超出叶子长度 %d", from, to, total)
		}
	}
	if slow {
		d.structVer++
		return d.applyTextSlow(rep, v, leaf, from, to, text, want)
	}
	return d.replaceText(rep, lf.kind, origin, dels, text, want, v)
}

// cachedLeaf 返回缓存的叶子信息（结构版本变了就重建）。
func (d *Doc) cachedLeaf(leaf int) (leafInfo, bool) {
	if d.lc == nil || d.lc.ver != d.structVer {
		v := d.buildView(cutAll, false)
		lc := &leafCache{ver: d.structVer, leaves: make([]leafInfo, len(v.edit))}
		for i, lf := range v.edit {
			lc.leaves[i] = leafInfo{mk: lf.mk, kind: lf.kind, simple: lf.simple && (lf.mk != nil || lf.node.isRoot)}
		}
		d.lc = lc
	}
	if leaf < 0 || leaf >= len(d.lc.leaves) {
		return leafInfo{}, false
	}
	return d.lc.leaves[leaf], true
}

// applyTextFast 在「简单叶子」上直接扫描序列：标记之后、下一个可见标记之前的可见元素就是叶子内容。
func (d *Doc) applyTextFast(rep ReplicaID, li leafInfo, from, to int, text string, want []tMark) (Delta, error) {
	start := 0
	origin := li.mk
	if li.mk != nil {
		start = d.indexOf(li.mk) + 1
		if start == 0 {
			return nil, errors.New("crdt: 叶子缓存失效")
		}
	}
	pos := 0
	var dels []*elem
	for i := start; i < len(d.seq) && pos < to; i++ {
		e := d.seq[i]
		if e.del {
			continue
		}
		if e.kind == kMk {
			break
		}
		l := elemLen(li.kind, e)
		if pos+l <= from {
			origin = e
			pos += l
			continue
		}
		if pos < from || pos+l > to || (li.kind != lkInline && e.kind == kInl) {
			// 落在半个字符或代码块里的行内节点上：走慢路径。
			d.structVer++
			v := d.buildView(cutAll, false)
			return d.applyTextSlow(rep, v, d.leafIndexOf(v, li), from, to, text, want)
		}
		dels = append(dels, e)
		pos += l
	}
	if pos < to || pos < from {
		return nil, fmt.Errorf("crdt: 区间 [%d, %d) 超出叶子长度 %d", from, to, pos)
	}
	return d.replaceText(rep, li.kind, origin, dels, text, want, nil)
}

func (d *Doc) leafIndexOf(v *view, li leafInfo) int {
	for i, lf := range v.edit {
		if lf.mk == li.mk {
			return i
		}
	}
	return 0
}

func elemLen(kind int, e *elem) int {
	if e.kind == kCh {
		if e.r >= 0x10000 {
			return 2
		}
		return 1
	}
	if kind == lkInline {
		return 1
	}
	return utf16Len(inlFallback(e.inl))
}

// replaceText 删除 dels、在 origin 后插入 text；want 非 nil 时把新字的格式设成 want。
func (d *Doc) replaceText(rep ReplicaID, kind int, origin *elem, dels []*elem, text string, want []tMark, v *view) (Delta, error) {
	b := d.newBatch(rep)
	for _, e := range dels {
		b.del(e)
	}
	var inserted []*elem
	var inh []markVal
	if want != nil && kind == lkInline && text != "" {
		if v == nil {
			for i, e := range d.seq {
				e.pos = i
			}
			v = &view{d: d, cut: cutAll}
		}
		inh = v.inheritedAt(origin) // 插入前计算（位置还是旧的）
	}
	o := origin
	for _, r := range text {
		e := &elem{kind: kCh, r: r}
		b.insertAfter(o, e)
		o = e
		inserted = append(inserted, e)
	}
	if want != nil && kind == lkInline && len(inserted) > 0 {
		tl := &tLeaf{kind: lkInline}
		toks := make([]ntok, len(inserted))
		base := make([][]markVal, len(inserted))
		for i := range inserted {
			tl.toks = append(tl.toks, tTok{r: inserted[i].r, marks: want})
			toks[i] = ntok{leaf: tl, tok: i}
			base[i] = inh
		}
		d.leafMarks(b, tl, toks, base, inserted)
	}
	return b.delta(), nil
}

// applyTextSlow 在物化结果的词元上做替换后走整块差异。
func (d *Doc) applyTextSlow(rep ReplicaID, v *view, leaf, from, to int, text string, want []tMark) (Delta, error) {
	pm := v.output(v.root)
	raw, err := json.Marshal(pm)
	if err != nil {
		return nil, err
	}
	n, err := parsePM(raw)
	if err != nil {
		return nil, err
	}
	t := flattenPM(n)
	var edits []*tLeaf
	for _, lf := range t.leaves {
		if isEditLeaf(lf.kind) {
			edits = append(edits, lf)
		}
	}
	if leaf >= len(edits) {
		return nil, fmt.Errorf("crdt: 叶子 %d 不存在", leaf)
	}
	lf := edits[leaf]
	// UTF-16 偏移 → 词元下标。
	idx := func(off int) (int, error) {
		p := 0
		for i, tk := range lf.toks {
			if p >= off {
				return i, nil
			}
			if tk.inl != nil || tk.r < 0x10000 {
				p++
			} else {
				p += 2
			}
		}
		if p >= off {
			return len(lf.toks), nil
		}
		return 0, fmt.Errorf("crdt: 偏移 %d 超出叶子长度 %d", off, p)
	}
	fi, err := idx(from)
	if err != nil {
		return nil, err
	}
	ti, err := idx(to)
	if err != nil {
		return nil, err
	}
	var ms []tMark
	if want != nil {
		ms = want
	} else if fi > 0 {
		for _, m := range lf.toks[fi-1].marks {
			if markExpands(m.key) {
				ms = append(ms, m)
			}
		}
	}
	var mid []tTok
	for _, r := range text {
		mid = append(mid, tTok{r: r, marks: ms})
	}
	nt := append([]tTok{}, lf.toks[:fi]...)
	nt = append(nt, mid...)
	nt = append(nt, lf.toks[ti:]...)
	lf.toks = nt
	b := d.newBatch(rep)
	d.applyTarget(b, cutAll, t)
	return b.delta(), nil
}

// ---------- 光标锚点 ----------

func (d *Doc) anchorAt(leaf, offset int) Anchor {
	v := d.buildView(cutAll, false)
	if leaf < 0 || leaf >= len(v.edit) {
		return Anchor{}
	}
	lf := v.edit[leaf]
	if offset <= 0 {
		if lf.mk != nil {
			return Anchor{Elem: lf.mk.id.String(), After: true}
		}
		for _, it := range lf.items {
			if e := itemElem(it); e != nil {
				return Anchor{Elem: e.id.String()}
			}
		}
		return Anchor{}
	}
	pos := 0
	var last *elem
	for _, it := range lf.items {
		e := itemElem(it)
		if e != nil {
			last = e
		}
		pos += itemLen(lf.kind, it)
		if pos >= offset {
			break
		}
	}
	if last == nil {
		if lf.mk != nil {
			return Anchor{Elem: lf.mk.id.String(), After: true}
		}
		return Anchor{}
	}
	return Anchor{Elem: last.id.String(), After: true}
}

func itemElem(it vitem) *elem {
	if it.e != nil {
		return it.e
	}
	return it.proxy
}

func (d *Doc) resolve(a Anchor) (int, int) {
	if a.Elem == "" {
		return -1, -1
	}
	id, err := parseEID(a.Elem)
	if err != nil {
		return -1, -1
	}
	target := d.byID[id]
	if target == nil {
		return -1, -1
	}
	v := d.buildView(cutAll, false)
	type loc struct{ leaf, off, n int }
	where := map[*elem]loc{}
	for li, lf := range v.edit {
		if lf.mk != nil {
			where[lf.mk] = loc{li, 0, 0}
		}
		p := 0
		for _, it := range lf.items {
			l := itemLen(lf.kind, it)
			if e := itemElem(it); e != nil {
				where[e] = loc{li, p, l}
			}
			p += l
		}
	}
	after := a.After
	i := d.indexOf(target)
	for i >= 0 {
		e := d.seq[i]
		if l, ok := where[e]; ok && e.visible(cutAll) {
			if after {
				return l.leaf, l.off + l.n
			}
			return l.leaf, l.off
		}
		// 已删除或不在可编辑叶子里：退到左边最近的位置，落在它之后。
		after = true
		i--
	}
	if len(v.edit) == 0 {
		return -1, -1
	}
	return 0, 0
}
