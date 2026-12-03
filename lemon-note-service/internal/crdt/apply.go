package crdt

import (
	"encoding/json"
	"errors"
)

// batch 收集一次本地编辑产生的全部内容，用于生成增量。
type batch struct {
	d      *Doc
	rep    ReplicaID
	wid    eid
	elems  []*elem
	dels   []*elem
	fmts   []*fmtOp
	writes []ownedWrite
	mine   map[*elem]bool // 本批新建的元素
}

type ownedWrite struct {
	owner eid
	field string
	w     *write
}

func (d *Doc) newBatch(rep ReplicaID) *batch { return &batch{d: d, rep: rep} }

func (b *batch) writeID() eid {
	if b.wid.zero() {
		b.wid = b.d.nextID(b.rep)
	}
	return b.wid
}

// insertAfter 在 origin 后面插入新元素（origin 为 nil 表示序列开头）。
func (b *batch) insertAfter(origin *elem, e *elem) {
	d := b.d
	e.id = d.nextID(b.rep)
	idx := -1
	if origin != nil {
		e.origin = origin.id
		idx = d.indexOf(origin)
	}
	d.insertAfterIndex(idx, e)
	b.elems = append(b.elems, e)
	if b.mine == nil {
		b.mine = map[*elem]bool{}
	}
	b.mine[e] = true
}

func (b *batch) del(e *elem) {
	if e == nil || e.del {
		return
	}
	e.del = true
	e.delS = 0
	b.dels = append(b.dels, e)
}

func (b *batch) setJSON(ownerID eid, field, val string) {
	w := &write{id: b.writeID(), kind: vJSON, val: val}
	if b.d.addWrite(ownerID, field, w) {
		b.writes = append(b.writes, ownedWrite{ownerID, field, w})
	}
}

func (b *batch) setPath(ownerID eid, path []eid) {
	w := &write{id: b.writeID(), kind: vPath, path: append([]eid{}, path...)}
	if b.d.addWrite(ownerID, fPath, w) {
		b.writes = append(b.writes, ownedWrite{ownerID, fPath, w})
	}
}

func (b *batch) addFmt(f *fmtOp) {
	f.id = b.d.nextID(b.rep)
	b.d.addFmt(f)
	b.fmts = append(b.fmts, f)
}

func (b *batch) empty() bool {
	return len(b.elems) == 0 && len(b.dels) == 0 && len(b.fmts) == 0 && len(b.writes) == 0
}

func (b *batch) delta() Delta {
	if b.empty() {
		return nil
	}
	b.d.born = true
	return Delta(b.d.encode(encDelta, b))
}

// ---------- 词元 ----------

const (
	sigMkText int64 = -1
	sigBase   int64 = -1 << 20
)

type btok struct {
	leaf  *vleaf
	item  int // -1 表示叶子标记
	marks []markVal
}

type ntok struct {
	leaf *tLeaf
	tok  int // -1 表示叶子标记
}

type sigTable struct {
	m    map[string]int64
	next int64
}

func (s *sigTable) of(key string) int64 {
	if v, ok := s.m[key]; ok {
		return v
	}
	s.next--
	s.m[key] = s.next
	return s.next
}

func (s *sigTable) mk(typ string, kind int) int64 {
	if isTextLeafKind(kind) {
		return sigMkText
	}
	return s.of("\x01mk\x00" + typ)
}

func (s *sigTable) inl(v *inlVal) int64 { return s.of("\x02" + v.typ + "\x00" + v.attrs) }

var hardBreakVal = &inlVal{typ: "hardBreak"}

// baseTokens 把视图展平成词元（与 flattenPM 对物化结果的展平一致）。
func (v *view) baseTokens(st *sigTable) ([]btok, []int64) {
	var toks []btok
	var sigs []int64
	fallback := int64(sigBase)
	for _, lf := range v.leaves {
		toks = append(toks, btok{leaf: lf, item: -1})
		sigs = append(sigs, st.mk(lf.node.typ, lf.kind))
		for i, it := range lf.items {
			var sig int64
			switch {
			case it.e == nil:
				if lf.kind == lkInline {
					sig = st.inl(hardBreakVal)
				} else {
					sig = '\n'
				}
			case it.e.kind == kCh:
				sig = int64(it.e.r)
			default:
				if lf.kind == lkInline {
					sig = st.inl(it.e.inl)
				} else {
					fallback--
					sig = fallback // 代码类叶子里的行内节点：永远不与新内容相等，提交时换成文字
				}
			}
			var ms []markVal
			if lf.kind == lkInline && it.e != nil {
				ms = v.marksAt(it.e)
			}
			toks = append(toks, btok{leaf: lf, item: i, marks: ms})
			sigs = append(sigs, sig)
		}
	}
	return toks, sigs
}

func (t *target) tokens(st *sigTable) ([]ntok, []int64) {
	var toks []ntok
	var sigs []int64
	for _, lf := range t.leaves {
		typ := lf.typ
		if lf.isRoot {
			typ = t.rootType
		}
		toks = append(toks, ntok{leaf: lf, tok: -1})
		sigs = append(sigs, st.mk(typ, lf.kind))
		for i, tk := range lf.toks {
			var sig int64
			if tk.inl != nil {
				sig = st.inl(tk.inl)
			} else {
				sig = int64(tk.r)
			}
			toks = append(toks, ntok{leaf: lf, tok: i})
			sigs = append(sigs, sig)
		}
	}
	return toks, sigs
}

// ---------- ApplyJSON ----------

func (d *Doc) applyJSON(rep ReplicaID, cut uint64, raw json.RawMessage) (Delta, error) {
	if !rep.Valid() {
		return nil, errors.New("crdt: 非法副本 id")
	}
	n, err := parsePM(raw)
	if err != nil {
		return nil, err
	}
	t := flattenPM(n)
	b := d.newBatch(rep)
	d.applyTarget(b, cut, t)
	d.structVer++
	return b.delta(), nil
}

func (d *Doc) applyTarget(b *batch, cut uint64, t *target) {
	v := d.buildView(cut, true)
	st := &sigTable{m: map[string]int64{}, next: sigBase * 2}
	bt, bs := v.baseTokens(st)
	nt, ns := t.tokens(st)
	script := diffScript(bs, ns, func(i int) bool { return bt[i].item < 0 }, func(j int) bool { return nt[j].item() < 0 })

	// 1. 叶子配对。
	inserted := map[*tLeaf]bool{}
	for _, op := range script {
		switch op.kind {
		case opEq:
			if nt[op.j].tok < 0 {
				nt[op.j].leaf.base = bt[op.i].leaf
			}
		case opIns:
			if nt[op.j].tok >= 0 {
				inserted[nt[op.j].leaf] = true
			}
		}
	}

	// 2. 容器配对。
	d.assignContainers(b, t)

	// 3. 元素。
	elemOf := make([]*elem, len(nt))      // 新词元对应的元素
	inherit := make([][]markVal, len(nt)) // 新插入字符继承的格式
	var origin *elem                      // 最近的真实元素（新插入的放在它后面）
	var baseOrigin *elem                  // 最近的基准元素（继承格式的位置）
	var inh []markVal
	inhValid := false
	for _, op := range script {
		switch op.kind {
		case opEq:
			tk := bt[op.i]
			if tk.item < 0 {
				lf := nt[op.j].leaf
				if tk.leaf.mk != nil {
					origin, baseOrigin = tk.leaf.mk, tk.leaf.mk
					lf.mk = tk.leaf.mk
					inhValid = false
				} else if needRealize(t, lf, tk.leaf, inserted[lf]) {
					mk := &elem{kind: kMk}
					b.insertAfter(origin, mk)
					lf.mk = mk
					origin = mk
				}
				continue
			}
			it := tk.leaf.items[tk.item]
			if it.e != nil {
				origin, baseOrigin = it.e, it.e
				elemOf[op.j] = it.e
				inhValid = false
			} else if it.proxy != nil {
				origin, baseOrigin = it.proxy, it.proxy
				inhValid = false
			}
		case opDel:
			tk := bt[op.i]
			if tk.item < 0 {
				b.del(tk.leaf.mk)
				continue
			}
			it := tk.leaf.items[tk.item]
			if it.e != nil {
				b.del(it.e)
			} else if it.proxy != nil {
				b.del(it.proxy)
			}
		case opIns:
			ntk := nt[op.j]
			lf := ntk.leaf
			if ntk.tok < 0 {
				if cut != cutAll {
					origin = d.advanceOrigin(b, origin, cut)
				}
				mk := &elem{kind: kMk}
				b.insertAfter(origin, mk)
				lf.mk = mk
				origin = mk
				continue
			}
			tk := lf.toks[ntk.tok]
			e := &elem{kind: kCh, r: tk.r}
			if tk.inl != nil {
				e.kind, e.r, e.inl = kInl, 0, tk.inl
			}
			b.insertAfter(origin, e)
			origin = e
			elemOf[op.j] = e
			if lf.kind == lkInline {
				if !inhValid {
					inh = v.inheritedAt(baseOrigin)
					inhValid = true
				}
				inherit[op.j] = inh
			}
		}
	}

	// 4. 寄存器。
	d.writeRoot(b, cut, t)
	for _, lf := range t.leaves {
		d.writeLeaf(b, cut, t, lf)
	}
	for _, c := range t.conts {
		d.writeContainer(b, cut, c)
	}

	// 5. 格式。
	d.writeMarks(b, t, nt, bt, script, elemOf, inherit)
}

func (n ntok) item() int { return n.tok }

// advanceOrigin 用于按旧基准提交（三方合并）时插入新叶子标记：跳过来源后面基准时刻看不到的
// 非标记元素（别人在基准之后接在这个叶子末尾输入的字、墓碑），让新叶子从这些字之后开始，
// 而不是把它们划进新叶子。遇到标记或基准可见的元素就停。
func (d *Doc) advanceOrigin(b *batch, origin *elem, cut uint64) *elem {
	i := 0
	if origin != nil {
		i = d.indexOf(origin) + 1
	}
	for ; i < len(d.seq); i++ {
		e := d.seq[i]
		if e.kind == kMk || e.visible(cut) || b.mine[e] {
			break
		}
		origin = e
	}
	return origin
}

// needRealize 判断补出来的叶子标记是否需要变成真实元素。根叶子不需要。其余只在「规范化在新状态下
// 一定会在同一位置重新补出它」时不落地（避免多个副本各自落地出重复的空段落），逐条对应补位规则：
//   - R8 列表项的首段落：它是同一列表项的第一个子节点，且下一个子节点不是段落（或没有下一个）；
//   - R13 折叠块的空标题：它是同一折叠块的第一个子节点，类型是 toggleTitle，下一个不是 toggleTitle；
//   - R11 空的根容器（标注框 / 引用）补的段落：它是根唯一的子节点。
//
// 非根容器还必须有别的叶子（容器只靠叶子存在）。
// 并且它仍为空、类型与属性都没变。其余情况（例如空文档的补位根段落被配到容器里的空段落上）一律落地。
func needRealize(t *target, lf *tLeaf, base *vleaf, hasInserted bool) bool {
	if lf.isRoot {
		return false
	}
	if hasInserted || lf.data != nil || len(lf.attrs) > 0 || lf.typ != base.node.typ || len(lf.toks) > 0 || len(base.items) > 0 {
		return true
	}
	bn := base.node
	p := bn.parent
	if bn.isRoot || p == nil || len(p.kids) == 0 || p.kids[0] != bn {
		return true
	}
	var kids []tKid
	var ptype string
	if p.isRoot {
		if lf.parent != nil || !containerTypes[t.rootType] {
			return true
		}
		kids, ptype = t.rootKids, t.rootType
	} else {
		if p.key.zero() || lf.parent == nil || lf.parent.key != p.key {
			return true
		}
		kids, ptype = lf.parent.kids, lf.parent.typ
	}
	if ptype != p.typ || len(kids) == 0 || kids[0].leaf != lf {
		return true
	}
	nextIs := func(typ string) bool { return len(kids) > 1 && kids[1].leaf != nil && kids[1].leaf.typ == typ }
	// 容器只靠叶子存在：非根容器里必须还有别的叶子，否则容器本身会消失，补位也就不会再出现。
	hasOthers := p.isRoot || len(lf.parent.leaves) >= 2
	switch {
	case isItemType(ptype):
		return lf.typ != "paragraph" || nextIs("paragraph") || !hasOthers
	case ptype == "toggle":
		return lf.typ != "toggleTitle" || nextIs("toggleTitle") || !hasOthers
	case isCellType(ptype), ptype == "blockquote", ptype == "callout", ptype == "column":
		return lf.typ != "paragraph" || len(kids) != 1 || !p.isRoot
	}
	return true
}

// inheritedAt 返回插在基准元素 o 后面的新字会带上的格式。
func (v *view) inheritedAt(o *elem) []markVal {
	if o == nil {
		return nil
	}
	gapLo := 2*o.pos + 1 // 新字位于 (2p+1, 2p+2) 之间
	best := map[string]*fmtOp{}
	for _, f := range v.d.fmtList {
		if !f.visible(v.cut) {
			continue
		}
		se := v.d.byID[f.start.e]
		if se == nil {
			continue
		}
		A := 2 * se.pos
		if f.start.after {
			A++
		}
		if A > gapLo {
			continue
		}
		if !f.end.end {
			ee := v.d.byID[f.end.e]
			if ee == nil {
				continue
			}
			B := 2 * ee.pos
			if f.end.after {
				B++
			}
			if B < gapLo+1 {
				continue
			}
		}
		if cur := best[f.key]; cur == nil || cur.id.less(f.id) {
			best[f.key] = f
		}
	}
	var out []markVal
	for _, k := range sortedKeys(best) {
		if f := best[k]; !f.remove {
			out = append(out, markVal{key: k, op: f})
		}
	}
	return out
}

// ---------- 容器配对 ----------

var containerFamily = map[string]string{
	"listItem": "item", "taskItem": "item",
	"bulletList": "list", "orderedList": "list", "taskList": "list",
	"tableCell": "cell", "tableHeader": "cell",
	"callout": "box", "blockquote": "box",
}

func compatibleType(a, b string) bool {
	if a == b {
		return true
	}
	fa, fb := containerFamily[a], containerFamily[b]
	return fa != "" && fa == fb
}

func (d *Doc) assignContainers(b *batch, t *target) {
	claimed := map[eid]bool{}
	for _, c := range t.conts {
		for _, lf := range c.leaves {
			if lf.base == nil {
				continue
			}
			dn := 0
			for p := lf.parent; p != nil && p != c; p = p.parent {
				dn++
			}
			dn++
			var best *vnode
			bestScore, bestExact := 1<<30, false
			do := 0
			for p := lf.base.node.parent; p != nil && !p.isRoot; p = p.parent {
				do++
				if p.key.zero() || claimed[p.key] || !compatibleType(p.typ, c.typ) {
					continue
				}
				score := do - dn
				if score < 0 {
					score = -score
				}
				exact := p.typ == c.typ
				if score < bestScore || (score == bestScore && exact && !bestExact) {
					best, bestScore, bestExact = p, score, exact
				}
			}
			if best != nil {
				c.key = best.key
				claimed[best.key] = true
				break
			}
		}
		if c.key.zero() {
			c.key = b.d.nextID(b.rep)
			c.fresh = true
		}
	}
}

// path 返回叶子标记要写的 p 字段：直接父容器（根下为空）。
func (lf *tLeaf) path() []eid {
	if lf.parent == nil {
		return nil
	}
	return []eid{lf.parent.key}
}

func (c *tCont) path() []eid {
	if c.parent == nil {
		return nil
	}
	return []eid{c.parent.key}
}

func samePath(a, b []eid) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ---------- 寄存器写入 ----------

// writeAttrs 写入属性差异（base → want）。keepID 为真时不删除 id 属性。
func (b *batch) writeAttrs(ownerID eid, base, want map[string]string, keepID bool) {
	for _, k := range sortedKeys(want) {
		if base[k] != want[k] {
			b.setJSON(ownerID, fAttr+k, want[k])
		}
	}
	for _, k := range sortedKeys(base) {
		if _, ok := want[k]; ok {
			continue
		}
		if keepID && k == "id" {
			continue
		}
		b.setJSON(ownerID, fAttr+k, "null")
	}
}

func (d *Doc) writeRoot(b *batch, cut uint64, t *target) {
	if rt, _ := d.strField(rootOwner, fType, cut); rt != t.rootType {
		b.setJSON(rootOwner, fType, canonValue(t.rootType))
	}
	if m, _ := d.strField(rootOwner, fModel, cut); m != t.rootModel && !(m == "" && t.rootModel == "") {
		if t.rootModel == "" {
			b.setJSON(rootOwner, fModel, "null")
		} else {
			b.setJSON(rootOwner, fModel, canonValue(t.rootModel))
		}
	}
	b.writeAttrs(rootOwner, d.attrsAt(rootOwner, cut), t.rootAttrs, true)
	if t.rootLeaf && t.rootData != nil {
		d.writeStruct(b, cut, rootOwner, t.rootType, t.rootData, true)
	}
}

func (d *Doc) writeLeaf(b *batch, cut uint64, t *target, lf *tLeaf) {
	if lf.mk == nil {
		return // 没落地的补出叶子，或根叶子标记缺失
	}
	id := lf.mk.id
	fresh := lf.base == nil || lf.base.mk != lf.mk
	typ := lf.typ
	if lf.isRoot {
		typ = t.rootType
	}
	var baseType string
	var baseAttrs map[string]string
	var basePath []eid
	var baseModel string
	if !fresh {
		baseType, _ = d.strField(id, fType, cut)
		if !lf.isRoot && lf.base.node.typ != baseType {
			// 物化时改过显示类型：以用户看到的为准。
			if typ == lf.base.node.typ {
				baseType = typ
			}
		}
		baseAttrs = d.attrsAt(id, cut)
		basePath = d.pathAt(id, cut)
		baseModel, _ = d.strField(id, fModel, cut)
	}
	if baseType != typ {
		b.setJSON(id, fType, canonValue(typ))
	}
	model := lf.model
	if lf.isRoot {
		model = ""
		if _, known := leafKindOf(typ); !known {
			model = t.rootModel
		}
	}
	if model != baseModel {
		if model == "" {
			b.setJSON(id, fModel, "null")
		} else {
			b.setJSON(id, fModel, canonValue(model))
		}
	}
	if lf.isRoot {
		if len(basePath) > 0 {
			b.setPath(id, nil)
		}
		if len(baseAttrs) > 0 {
			b.writeAttrs(id, baseAttrs, map[string]string{}, false)
		}
		return
	}
	want := lf.path()
	if !samePath(basePath, want) && !(fresh && len(want) == 0) {
		b.setPath(id, want)
	}
	b.writeAttrs(id, baseAttrs, lf.attrs, false)
	if lf.data != nil {
		d.writeStruct(b, cut, id, lf.typ, lf.data, !fresh)
	}
}

func (d *Doc) writeContainer(b *batch, cut uint64, c *tCont) {
	var baseType string
	var baseAttrs map[string]string
	var basePath []eid
	if !c.fresh {
		baseType, _ = d.containerType(c.key, cut)
		baseAttrs = d.attrsAt(c.key, cut)
		basePath = d.pathAt(c.key, cut)
	}
	if baseType != c.typ {
		b.setJSON(c.key, fType, canonValue(c.typ))
	}
	if want := c.path(); !samePath(basePath, want) && !(c.fresh && len(want) == 0) {
		b.setPath(c.key, want)
	}
	b.writeAttrs(c.key, baseAttrs, c.attrs, false)
}

func (d *Doc) writeStruct(b *batch, cut uint64, ownerID eid, typ string, data map[string]json.RawMessage, hasBase bool) {
	mode := structMode(typ)
	var keys []string
	var ws map[string]*write
	if hasBase {
		keys, ws = d.fieldsWithPrefix(ownerID, mode+"\x00", cut)
	}
	var writes []fieldWrite
	switch mode {
	case "w":
		writes = wbDiff(wbRead(keys, ws), data)
	case "m":
		writes = mmDiff(mmRead(keys, ws), data)
	}
	for _, w := range writes {
		b.setJSON(ownerID, w.field, w.val)
	}
}

// ---------- 格式 ----------

func (d *Doc) writeMarks(b *batch, t *target, nt []ntok, bt []btok, script []editOp, elemOf []*elem, inherit [][]markVal) {
	// 新词元的基准格式。
	baseMarks := make([][]markVal, len(nt))
	for _, op := range script {
		if op.kind == opEq {
			baseMarks[op.j] = bt[op.i].marks
		} else if op.kind == opIns {
			baseMarks[op.j] = inherit[op.j]
		}
	}
	// 按叶子处理。
	start := 0
	for start < len(nt) {
		lf := nt[start].leaf
		end := start + 1
		for end < len(nt) && nt[end].leaf == lf {
			end++
		}
		if lf.kind == lkInline {
			d.leafMarks(b, lf, nt[start+1:end], baseMarks[start+1:end], elemOf[start+1:end])
		}
		start = end
	}
}

func markValOf(ms []markVal, key string) (string, bool) {
	for _, m := range ms {
		if m.key == key {
			return m.op.attrs, true
		}
	}
	return "", false
}

func tMarkOf(ms []tMark, key string) (tMark, bool) {
	for _, m := range ms {
		if m.key == key {
			return m, true
		}
	}
	return tMark{}, false
}

func (d *Doc) leafMarks(b *batch, lf *tLeaf, toks []ntok, base [][]markVal, elems []*elem) {
	keySet := map[string]string{} // key → mtype
	for i, tk := range toks {
		for _, m := range lf.toks[tk.tok].marks {
			keySet[m.key] = m.mtype
		}
		for _, m := range base[i] {
			keySet[m.key] = m.op.mtype
		}
	}
	if len(keySet) == 0 {
		return
	}
	type pend struct {
		first, last *elem
		has         bool
		attrs       string
	}
	for _, key := range sortedKeys(keySet) {
		var cur *pend
		flush := func() {
			if cur == nil {
				return
			}
			f := &fmtOp{key: key, mtype: keySet[key], attrs: cur.attrs, remove: !cur.has}
			if !cur.has {
				f.attrs = ""
			}
			f.start = anchorRef{e: cur.first.id}
			if markExpands(key) {
				if nx := d.nextElem(cur.last); nx != nil {
					f.end = anchorRef{e: nx.id}
				} else {
					f.end = anchorRef{end: true}
				}
			} else {
				f.end = anchorRef{e: cur.last.id, after: true}
			}
			b.addFmt(f)
			cur = nil
		}
		for i, tk := range toks {
			e := elems[i]
			if e == nil {
				flush()
				continue
			}
			want, wantHas := tMarkOf(lf.toks[tk.tok].marks, key)
			have, haveHas := markValOf(base[i], key)
			differ := wantHas != haveHas || (wantHas && want.attrs != have)
			if !differ {
				flush()
				continue
			}
			if cur != nil && (cur.has != wantHas || cur.attrs != want.attrs) {
				flush()
			}
			if cur == nil {
				cur = &pend{first: e, has: wantHas, attrs: want.attrs}
				if wantHas {
					keySet[key] = want.mtype
				}
			}
			cur.last = e
		}
		flush()
	}
}

// nextElem 返回序列里紧跟 e 的元素。
func (d *Doc) nextElem(e *elem) *elem {
	i := d.indexOf(e)
	if i < 0 || i+1 >= len(d.seq) {
		return nil
	}
	return d.seq[i+1]
}
