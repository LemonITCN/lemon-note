package crdt

import (
	"math"
	"sort"
)

// cutAll 表示「看全部内容，包括尚未编号的」。
const cutAll = math.MaxUint64

// 元素种类。
const (
	kCh  uint8 = 1 // 一个码点
	kInl uint8 = 2 // 行内节点
	kMk  uint8 = 3 // 叶子标记
)

// elem 是序列元素。
type elem struct {
	id     eid
	origin eid // 左侧来源；L = 0 表示序列开头
	kind   uint8
	r      rune    // kCh
	inl    *inlVal // kInl
	s      uint64  // 服务器序号，0 = 未编号
	del    bool
	delS   uint64 // 删除的服务器序号，0 = 未编号（del 为真时有意义）
	pos    int    // 物化时临时写入的序列下标
}

// inlVal 是行内节点的不可变内容。
type inlVal struct {
	typ   string
	attrs string // 规范化的 JSON 对象；空串表示没有属性
}

// visible 判断元素在截止序号 cut 时是否可见。
func (e *elem) visible(cut uint64) bool {
	if e.s == 0 {
		if cut != cutAll {
			return false
		}
	} else if e.s > cut {
		return false
	}
	if e.del {
		if e.delS == 0 {
			return cut != cutAll
		}
		return e.delS > cut
	}
	return true
}

// existsAt 判断元素在 cut 时是否已插入（不管是否删除）。
func (e *elem) existsAt(cut uint64) bool {
	if e.s == 0 {
		return cut == cutAll
	}
	return e.s <= cut
}

// anchorRef 是格式操作的锚点。
type anchorRef struct {
	e     eid
	after bool
	end   bool // 文档末尾（只用于终点）
}

// fmtOp 是格式操作。
type fmtOp struct {
	id     eid
	key    string // 格式种类：bold、link、comment:<threadId>…
	mtype  string // ProseMirror 标记名
	attrs  string // 规范化 JSON 对象，空串表示无属性
	remove bool   // 去掉该格式
	start  anchorRef
	end    anchorRef
	s      uint64
}

func (f *fmtOp) visible(cut uint64) bool {
	if f.s == 0 {
		return cut == cutAll
	}
	return f.s <= cut
}

// 寄存器值种类。
const (
	vJSON uint8 = 0
	vPath uint8 = 1
)

// write 是寄存器的一次写入。
type write struct {
	id   eid
	s    uint64
	kind uint8
	val  string // vJSON：规范化 JSON（"null" 表示删除）
	path []eid  // vPath

	// 白板元素的 version / versionNonce 缓存
	wv, wn  int64
	wparsed bool
}

func (w *write) visible(cut uint64) bool {
	if w.s == 0 {
		return cut == cutAll
	}
	return w.s <= cut
}

func (w *write) isNull() bool { return w.kind == vJSON && (w.val == "null" || w.val == "") }

// maxHistory 是每个寄存器最多保留的写入条数（超过后丢最旧的，并标记历史不完整）。
const maxHistory = 8

// reg 是一个 LWW 寄存器：按胜出顺序从大到小保存若干次写入。
type reg struct {
	field  string
	writes []*write // 按 order 从大到小
	pruned bool     // 丢弃过历史
}

// owner 是寄存器拥有者（根、标记元素或容器）。
type owner struct {
	id     eid
	fields map[string]*reg
}

// Doc 是一个顶层块的 CRDT 文档。不是并发安全的，调用方自己加锁。
type Doc struct {
	epoch   uint64
	genesis uint64
	born    bool // 已有起源（FromPM / Decode / 第一次 ApplyDelta）
	clock   uint64
	maxSeq  uint64

	seq  []*elem
	byID map[eid]*elem
	hint int // 上次定位的下标，加速连续输入

	pendIns map[eid][]*elem // 来源未到达的插入，按来源分组
	pendN   int
	pendDel map[eid]uint64 // 元素未到达的删除（值为 delS）

	fmts    map[eid]*fmtOp
	fmtList []*fmtOp // 按 id 从小到大

	owners map[eid]*owner

	// 叶子缓存：结构版本没变时 ApplyText 不必重建整个视图。
	structVer uint64
	lc        *leafCache
}

// leafCache 缓存 §10.3 叶子编号对应的叶子标记。
type leafCache struct {
	ver    uint64
	leaves []leafInfo
}

type leafInfo struct {
	mk     *elem // nil 表示根叶子且没有标记（内容从序列开头算起）
	kind   int
	simple bool // 叶子内容正好是「标记后面到下一个可见标记前」的全部可见元素
}

func newDoc() *Doc {
	return &Doc{
		byID:    map[eid]*elem{},
		pendIns: map[eid][]*elem{},
		pendDel: map[eid]uint64{},
		fmts:    map[eid]*fmtOp{},
		owners:  map[eid]*owner{},
	}
}

func (d *Doc) observe(id eid) {
	if id.L > d.clock {
		d.clock = id.L
	}
}

func (d *Doc) seeSeq(s uint64) {
	if s > d.maxSeq {
		d.maxSeq = s
	}
}

// nextID 分配本地新 id。
func (d *Doc) nextID(rep ReplicaID) eid {
	d.clock++
	return eid{L: d.clock, R: rep}
}

// mergeS 合并两个服务器序号：已编号优先，都编号取小者。
func mergeS(a, b uint64) uint64 {
	if a == 0 {
		return b
	}
	if b == 0 || a < b {
		return a
	}
	return b
}

// ---------- 序列 ----------

// indexOf 返回元素在序列中的下标（从提示位置向两侧找）。
func (d *Doc) indexOf(e *elem) int {
	n := len(d.seq)
	h := d.hint
	if h >= n {
		h = n - 1
	}
	if h < 0 {
		h = 0
	}
	for k := 0; k < n; k++ {
		if i := h + k; i < n && d.seq[i] == e {
			d.hint = i
			return i
		}
		if i := h - k - 1; i >= 0 && d.seq[i] == e {
			d.hint = i
			return i
		}
		if h+k >= n && h-k-1 < 0 {
			break
		}
	}
	return -1
}

// integrate 整合一个插入（RGA）。元素已存在时只合并服务器序号。返回是否新整合。
func (d *Doc) integrate(e *elem) bool {
	d.observe(e.id)
	d.seeSeq(e.s)
	if old, ok := d.byID[e.id]; ok {
		old.s = mergeS(old.s, e.s)
		return false
	}
	if !e.origin.zero() {
		if _, ok := d.byID[e.origin]; !ok {
			// 来源未到达：暂存（同 id 只存一份）。
			for _, p := range d.pendIns[e.origin] {
				if p.id == e.id {
					p.s = mergeS(p.s, e.s)
					return false
				}
			}
			d.pendIns[e.origin] = append(d.pendIns[e.origin], e)
			d.pendN++
			return false
		}
	}
	d.place(e)
	// 依赖它的暂存插入。
	queue := []eid{e.id}
	for len(queue) > 0 {
		o := queue[0]
		queue = queue[1:]
		ws := d.pendIns[o]
		if len(ws) == 0 {
			continue
		}
		delete(d.pendIns, o)
		d.pendN -= len(ws)
		for _, w := range ws {
			if _, ok := d.byID[w.id]; ok {
				continue
			}
			d.place(w)
			queue = append(queue, w.id)
		}
	}
	return true
}

// place 把来源已存在的新元素放进序列。
func (d *Doc) place(e *elem) {
	p := 0
	if !e.origin.zero() {
		p = d.indexOf(d.byID[e.origin]) + 1
	}
	for p < len(d.seq) && e.id.less(d.seq[p].id) {
		p++
	}
	d.seq = append(d.seq, nil)
	copy(d.seq[p+1:], d.seq[p:])
	d.seq[p] = e
	d.hint = p
	d.byID[e.id] = e
	if ds, ok := d.pendDel[e.id]; ok {
		delete(d.pendDel, e.id)
		e.del = true
		e.delS = ds
	}
}

// insertAfterIndex 本地插入：放在下标 idx 的元素后面（按 RGA 规则跳过 id 更大的元素）。
func (d *Doc) insertAfterIndex(idx int, e *elem) {
	p := idx + 1
	for p < len(d.seq) && e.id.less(d.seq[p].id) {
		p++
	}
	d.seq = append(d.seq, nil)
	copy(d.seq[p+1:], d.seq[p:])
	d.seq[p] = e
	d.hint = p
	d.byID[e.id] = e
	d.observe(e.id)
}

// markDeleted 记录删除。返回是否产生了新信息。
func (d *Doc) markDeleted(id eid, delS uint64) bool {
	d.seeSeq(delS)
	if e, ok := d.byID[id]; ok {
		if !e.del {
			e.del = true
			e.delS = delS
			return true
		}
		ns := mergeS(e.delS, delS)
		ch := ns != e.delS
		e.delS = ns
		return ch
	}
	old, ok := d.pendDel[id]
	if !ok {
		d.pendDel[id] = delS
		return true
	}
	ns := mergeS(old, delS)
	d.pendDel[id] = ns
	return ns != old
}

// ---------- 格式 ----------

func (d *Doc) addFmt(f *fmtOp) bool {
	d.observe(f.id)
	d.seeSeq(f.s)
	if old, ok := d.fmts[f.id]; ok {
		old.s = mergeS(old.s, f.s)
		return false
	}
	d.fmts[f.id] = f
	i := sort.Search(len(d.fmtList), func(i int) bool { return f.id.less(d.fmtList[i].id) })
	d.fmtList = append(d.fmtList, nil)
	copy(d.fmtList[i+1:], d.fmtList[i:])
	d.fmtList[i] = f
	return true
}

// ---------- 寄存器 ----------

func (d *Doc) owner(id eid, create bool) *owner {
	o := d.owners[id]
	if o == nil && create {
		o = &owner{id: id, fields: map[string]*reg{}}
		d.owners[id] = o
	}
	return o
}

// regOrderLess 判断 a 是否输给 b（同一寄存器内的 LWW 顺序）。
func regOrderLess(field string, a, b *write) bool {
	if isWBElemField(field) {
		va, na := wbVersion(a)
		vb, nb := wbVersion(b)
		if va != vb {
			return va < vb
		}
		if na != nb {
			return na < nb
		}
	}
	return a.id.less(b.id)
}

// addWrite 合并一次寄存器写入。返回是否新增。
func (d *Doc) addWrite(ownerID eid, field string, w *write) bool {
	d.observe(w.id)
	d.observe(ownerID)
	d.seeSeq(w.s)
	o := d.owner(ownerID, true)
	r := o.fields[field]
	if r == nil {
		r = &reg{field: field}
		o.fields[field] = r
	}
	for _, x := range r.writes {
		if x.id == w.id {
			x.s = mergeS(x.s, w.s)
			r.prune()
			return false
		}
	}
	// 按顺序插入（从大到小）。
	i := 0
	for i < len(r.writes) && !regOrderLess(field, r.writes[i], w) {
		i++
	}
	r.writes = append(r.writes, nil)
	copy(r.writes[i+1:], r.writes[i:])
	r.writes[i] = w
	r.prune()
	return true
}

// sKey 把服务器序号换成可比较的「可见起点」：未编号视为无穷大。
func sKey(s uint64) uint64 {
	if s == 0 {
		return math.MaxUint64
	}
	return s
}

// prune 去掉永远不会胜出的写入：存在一个顺序更大且可见起点不晚于它的写入。
func (r *reg) prune() {
	if len(r.writes) <= 1 {
		return
	}
	out := r.writes[:0]
	minS := uint64(math.MaxUint64)
	first := true
	for _, w := range r.writes {
		k := sKey(w.s)
		if !first && minS <= k {
			continue // 被更大的写入支配（都未编号时更大的那个在任何截止点都至少同样可见）
		}
		out = append(out, w)
		if k < minS {
			minS = k
		}
		first = false
	}
	for i := len(out); i < len(r.writes); i++ {
		r.writes[i] = nil
	}
	r.writes = out
	if len(r.writes) > maxHistory {
		for i := maxHistory; i < len(r.writes); i++ {
			r.writes[i] = nil
		}
		r.writes = r.writes[:maxHistory]
		r.pruned = true
	}
}

// at 返回 cut 时刻胜出的写入；没有时返回 nil。
func (r *reg) at(cut uint64) *write {
	if r == nil {
		return nil
	}
	for _, w := range r.writes {
		if w.visible(cut) {
			return w
		}
	}
	if r.pruned && len(r.writes) > 0 {
		return r.writes[len(r.writes)-1] // 历史不完整：取保留下来的最旧一次
	}
	return nil
}

// get 返回拥有者某字段在 cut 时刻的值。
func (d *Doc) get(ownerID eid, field string, cut uint64) *write {
	o := d.owners[ownerID]
	if o == nil {
		return nil
	}
	return o.fields[field].at(cut)
}

// ---------- 服务器序号 ----------

func (d *Doc) hasUnassigned() bool {
	for _, e := range d.seq {
		if e.s == 0 || (e.del && e.delS == 0) {
			return true
		}
	}
	for _, ws := range d.pendIns {
		for _, e := range ws {
			if e.s == 0 || (e.del && e.delS == 0) {
				return true
			}
		}
	}
	for _, s := range d.pendDel {
		if s == 0 {
			return true
		}
	}
	for _, f := range d.fmtList {
		if f.s == 0 {
			return true
		}
	}
	for _, o := range d.owners {
		for _, r := range o.fields {
			for _, w := range r.writes {
				if w.s == 0 {
					return true
				}
			}
		}
	}
	return false
}

func (d *Doc) assignSeq(next func() uint64) {
	if !d.hasUnassigned() {
		return
	}
	s := next()
	if s == 0 {
		return
	}
	d.seeSeq(s)
	for _, e := range d.seq {
		if e.s == 0 {
			e.s = s
		}
		if e.del && e.delS == 0 {
			e.delS = s
		}
	}
	for _, ws := range d.pendIns {
		for _, e := range ws {
			if e.s == 0 {
				e.s = s
			}
		}
	}
	for k, v := range d.pendDel {
		if v == 0 {
			d.pendDel[k] = s
		}
	}
	for _, f := range d.fmtList {
		if f.s == 0 {
			f.s = s
		}
	}
	for _, o := range d.owners {
		for _, r := range o.fields {
			for _, w := range r.writes {
				if w.s == 0 {
					w.s = s
				}
			}
			r.prune()
		}
	}
}

// ---------- 统计与拷贝 ----------

func (d *Doc) stats() Stats {
	st := Stats{Elements: len(d.seq), Formats: len(d.fmtList), Pending: d.pendN, MaxSeq: d.maxSeq, Epoch: d.epoch}
	for _, e := range d.seq {
		if e.del {
			st.Tombstones++
			if e.delS != 0 && (st.MinDelSeq == 0 || e.delS < st.MinDelSeq) {
				st.MinDelSeq = e.delS
			}
		} else {
			st.Visible++
		}
	}
	for _, o := range d.owners {
		for _, r := range o.fields {
			st.Registers += len(r.writes)
		}
	}
	st.Bytes = len(d.Encode())
	return st
}

func (d *Doc) clone() *Doc {
	n := newDoc()
	n.epoch, n.genesis, n.born, n.clock, n.maxSeq = d.epoch, d.genesis, d.born, d.clock, d.maxSeq
	n.seq = make([]*elem, len(d.seq))
	cp := func(e *elem) *elem {
		c := *e
		return &c
	}
	for i, e := range d.seq {
		c := cp(e)
		n.seq[i] = c
		n.byID[c.id] = c
	}
	for k, ws := range d.pendIns {
		cs := make([]*elem, len(ws))
		for i, e := range ws {
			cs[i] = cp(e)
		}
		n.pendIns[k] = cs
	}
	n.pendN = d.pendN
	for k, v := range d.pendDel {
		n.pendDel[k] = v
	}
	for _, f := range d.fmtList {
		c := *f
		n.fmts[c.id] = &c
		n.fmtList = append(n.fmtList, &c)
	}
	for id, o := range d.owners {
		no := &owner{id: id, fields: make(map[string]*reg, len(o.fields))}
		for f, r := range o.fields {
			nr := &reg{field: f, pruned: r.pruned, writes: make([]*write, len(r.writes))}
			for i, w := range r.writes {
				c := *w
				if w.path != nil {
					c.path = append([]eid(nil), w.path...)
				}
				nr.writes[i] = &c
			}
			no.fields[f] = nr
		}
		n.owners[id] = no
	}
	return n
}
