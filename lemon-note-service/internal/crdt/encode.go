package crdt

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"sync"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"
)

// 编码格式见 FORMAT.md。

const (
	encDoc   = 1
	encDelta = 2
	encVer   = 1
)

var magic = [4]byte{'L', 'N', 'C', 'R'}

var (
	zOnce sync.Once
	zEnc  *zstd.Encoder
	zDec  *zstd.Decoder
)

func zinit() {
	zOnce.Do(func() {
		var err error
		zEnc, err = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(1), zstd.WithLowerEncoderMem(true))
		if err != nil {
			panic(err)
		}
		zDec, err = zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecoderMaxMemory(256<<20))
		if err != nil {
			panic(err)
		}
	})
}

type delRec struct {
	id eid
	s  uint64
}

// payload 是一次编码的内容。
type payload struct {
	elems   []*elem // 因果顺序（文档：序列顺序）
	pending []*elem // 文档：来源未到达的插入
	dels    []delRec
	fmts    []*fmtOp
	writes  []ownedWrite
}

func (d *Doc) fullPayload() *payload {
	p := &payload{elems: d.seq, fmts: d.fmtList}
	for _, e := range d.seq {
		if e.del {
			p.dels = append(p.dels, delRec{e.id, e.delS})
		}
	}
	p.pending = d.pendingList(func(*elem) bool { return true })
	for _, id := range sortedEIDs(d.pendDel) {
		p.dels = append(p.dels, delRec{id, d.pendDel[id]})
	}
	p.writes = d.allWrites(func(*write) bool { return true })
	return p
}

func (d *Doc) pendingList(keep func(*elem) bool) []*elem {
	var out []*elem
	keys := make([]eid, 0, len(d.pendIns))
	for k := range d.pendIns {
		keys = append(keys, k)
	}
	sortEIDs(keys)
	for _, k := range keys {
		for _, e := range d.pendIns[k] {
			if keep(e) {
				out = append(out, e)
			}
		}
	}
	return out
}

func (d *Doc) allWrites(keep func(*write) bool) []ownedWrite {
	var out []ownedWrite
	ids := make([]eid, 0, len(d.owners))
	for id := range d.owners {
		ids = append(ids, id)
	}
	sortEIDs(ids)
	for _, id := range ids {
		o := d.owners[id]
		for _, f := range sortedKeys(o.fields) {
			r := o.fields[f]
			for i := len(r.writes) - 1; i >= 0; i-- {
				if w := r.writes[i]; keep(w) {
					out = append(out, ownedWrite{id, f, w})
				}
			}
		}
	}
	return out
}

func sortEIDs(ids []eid) {
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j].less(ids[j-1]); j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
}

func sortedEIDs[V any](m map[eid]V) []eid {
	ids := make([]eid, 0, len(m))
	for k := range m {
		ids = append(ids, k)
	}
	sortEIDs(ids)
	return ids
}

func after(s, base uint64) bool { return s == 0 || s > base }

func (d *Doc) deltaSince(s uint64) Delta {
	if s == 0 {
		if len(d.seq) == 0 && len(d.pendIns) == 0 && len(d.pendDel) == 0 && len(d.fmtList) == 0 && len(d.owners) == 0 {
			return nil
		}
		return Delta(d.encodePayload(encDelta, d.fullPayload()))
	}
	p := &payload{}
	for _, e := range d.seq {
		if after(e.s, s) {
			p.elems = append(p.elems, e)
		}
		if e.del && after(e.delS, s) {
			p.dels = append(p.dels, delRec{e.id, e.delS})
		}
	}
	p.elems = append(p.elems, d.pendingList(func(e *elem) bool { return after(e.s, s) })...)
	for _, id := range sortedEIDs(d.pendDel) {
		if after(d.pendDel[id], s) {
			p.dels = append(p.dels, delRec{id, d.pendDel[id]})
		}
	}
	for _, f := range d.fmtList {
		if after(f.s, s) {
			p.fmts = append(p.fmts, f)
		}
	}
	p.writes = d.allWrites(func(w *write) bool { return after(w.s, s) })
	if len(p.elems) == 0 && len(p.dels) == 0 && len(p.fmts) == 0 && len(p.writes) == 0 {
		return nil
	}
	return Delta(d.encodePayload(encDelta, p))
}

func (d *Doc) pendingDelta() Delta {
	p := &payload{}
	for _, e := range d.seq {
		if e.s == 0 {
			p.elems = append(p.elems, e)
		}
		if e.del && e.delS == 0 {
			p.dels = append(p.dels, delRec{e.id, 0})
		}
	}
	p.elems = append(p.elems, d.pendingList(func(e *elem) bool { return e.s == 0 })...)
	for _, id := range sortedEIDs(d.pendDel) {
		if d.pendDel[id] == 0 {
			p.dels = append(p.dels, delRec{id, 0})
		}
	}
	for _, f := range d.fmtList {
		if f.s == 0 {
			p.fmts = append(p.fmts, f)
		}
	}
	p.writes = d.allWrites(func(w *write) bool { return w.s == 0 })
	if len(p.elems) == 0 && len(p.dels) == 0 && len(p.fmts) == 0 && len(p.writes) == 0 {
		return nil
	}
	return Delta(d.encodePayload(encDelta, p))
}

func (d *Doc) encode(kind int, b *batch) []byte {
	if b == nil {
		return d.encodePayload(kind, d.fullPayload())
	}
	p := &payload{elems: b.elems, fmts: b.fmts, writes: b.writes}
	for _, e := range b.dels {
		p.dels = append(p.dels, delRec{e.id, 0})
	}
	return d.encodePayload(kind, p)
}

// ---------- 写 ----------

type wbuf struct {
	b    []byte
	reps map[ReplicaID]uint64
	repL []ReplicaID
	strs map[string]uint64
	strL []string
}

func (w *wbuf) uv(x uint64) { w.b = binary.AppendUvarint(w.b, x) }
func (w *wbuf) u8(x byte)   { w.b = append(w.b, x) }

func (w *wbuf) rep(r ReplicaID) uint64 {
	if i, ok := w.reps[r]; ok {
		return i
	}
	i := uint64(len(w.repL))
	w.reps[r] = i
	w.repL = append(w.repL, r)
	return i
}

func (w *wbuf) str(s string) uint64 {
	if i, ok := w.strs[s]; ok {
		return i
	}
	i := uint64(len(w.strL))
	w.strs[s] = i
	w.strL = append(w.strL, s)
	return i
}

// id 写元素 id；零值写 0。
func (w *wbuf) id(x eid) {
	w.uv(x.L)
	if x.L != 0 {
		w.uv(w.rep(x.R))
	}
}

func (d *Doc) encodePayload(kind int, p *payload) []byte {
	body := d.encodeBody(kind, p, d.genesis)
	zinit()
	return zEnc.EncodeAll(body, nil)
}

func (d *Doc) encodeBody(kind int, p *payload, genesis uint64) []byte {
	w := &wbuf{reps: map[ReplicaID]uint64{}, strs: map[string]uint64{}}
	// 先编码正文，再拼表头与表。
	writeRuns := func(list []*elem) {
		type run struct{ from, to int }
		var runs []run
		for i := 0; i < len(list); {
			j := i + 1
			if list[i].kind == kCh {
				for j < len(list) {
					a, c := list[j-1], list[j]
					if c.kind != kCh || c.id.R != a.id.R || c.id.L != a.id.L+1 || c.origin != a.id || c.s != a.s {
						break
					}
					j++
				}
			}
			runs = append(runs, run{i, j})
			i = j
		}
		w.uv(uint64(len(runs)))
		for _, r := range runs {
			e := list[r.from]
			w.u8(e.kind)
			w.id(e.id)
			w.id(e.origin)
			w.uv(e.s)
			switch e.kind {
			case kCh:
				var buf []byte
				for _, x := range list[r.from:r.to] {
					buf = utf8.AppendRune(buf, x.r)
				}
				w.uv(uint64(r.to - r.from))
				w.uv(uint64(len(buf)))
				w.b = append(w.b, buf...)
			case kInl:
				w.uv(w.str(e.inl.typ))
				w.uv(w.str(e.inl.attrs))
			}
		}
	}
	writeRuns(p.elems)
	writeRuns(p.pending)
	// 删除：同副本连续 lamport、同 delS 合成一段。
	type drun struct {
		id    eid
		n     uint64
		delS  uint64
	}
	var dr []drun
	for _, x := range p.dels {
		if k := len(dr) - 1; k >= 0 && dr[k].id.R == x.id.R && dr[k].id.L+dr[k].n == x.id.L && dr[k].delS == x.s {
			dr[k].n++
			continue
		}
		dr = append(dr, drun{x.id, 1, x.s})
	}
	w.uv(uint64(len(dr)))
	for _, r := range dr {
		w.id(r.id)
		w.uv(r.n)
		w.uv(r.delS)
	}
	w.uv(uint64(len(p.fmts)))
	for _, f := range p.fmts {
		w.id(f.id)
		w.uv(f.s)
		w.uv(w.str(f.key))
		w.uv(w.str(f.mtype))
		var fl byte
		if f.remove {
			fl |= 1
		}
		if f.start.after {
			fl |= 2
		}
		if f.end.after {
			fl |= 4
		}
		if f.end.end {
			fl |= 8
		}
		w.u8(fl)
		w.uv(w.str(f.attrs))
		w.id(f.start.e)
		if !f.end.end {
			w.id(f.end.e)
		}
	}
	// 寄存器：按拥有者分组（输入已按拥有者聚在一起）。
	type grp struct {
		owner eid
		ws    []ownedWrite
	}
	var gs []grp
	for _, x := range p.writes {
		if k := len(gs) - 1; k >= 0 && gs[k].owner == x.owner {
			gs[k].ws = append(gs[k].ws, x)
			continue
		}
		gs = append(gs, grp{x.owner, []ownedWrite{x}})
	}
	w.uv(uint64(len(gs)))
	for _, g := range gs {
		w.id(g.owner)
		w.uv(uint64(len(g.ws)))
		for _, x := range g.ws {
			w.uv(w.str(x.field))
			w.id(x.w.id)
			w.uv(x.w.s)
			w.u8(x.w.kind)
			if x.w.kind == vPath {
				w.uv(uint64(len(x.w.path)))
				for _, k := range x.w.path {
					w.id(k)
				}
			} else {
				w.uv(w.str(x.w.val))
			}
		}
	}
	main := w.b
	h := &wbuf{}
	h.b = append(h.b, magic[:]...)
	h.u8(encVer)
	h.u8(byte(kind))
	h.uv(d.epoch)
	h.b = binary.LittleEndian.AppendUint64(h.b, genesis)
	h.uv(d.clock)
	h.uv(d.maxSeq)
	h.uv(uint64(len(w.repL)))
	for _, r := range w.repL {
		h.uv(uint64(len(r)))
		h.b = append(h.b, r...)
	}
	h.uv(uint64(len(w.strL)))
	for _, s := range w.strL {
		h.uv(uint64(len(s)))
		h.b = append(h.b, s...)
	}
	return append(h.b, main...)
}

// ---------- 读 ----------

var errCorrupt = errors.New("crdt: 编码数据损坏")

type rbuf struct {
	b    []byte
	err  error
	reps []ReplicaID
	strs []string
}

func (r *rbuf) uv() uint64 {
	if r.err != nil {
		return 0
	}
	x, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.err = errCorrupt
		return 0
	}
	r.b = r.b[n:]
	return x
}

func (r *rbuf) u8() byte {
	if r.err != nil || len(r.b) < 1 {
		r.err = errCorrupt
		return 0
	}
	x := r.b[0]
	r.b = r.b[1:]
	return x
}

func (r *rbuf) bytes(n uint64) []byte {
	if r.err != nil || uint64(len(r.b)) < n {
		r.err = errCorrupt
		return nil
	}
	x := r.b[:n]
	r.b = r.b[n:]
	return x
}

func (r *rbuf) count() int {
	n := r.uv()
	if n > uint64(len(r.b)) { // 每一项至少占一个字节
		r.err = errCorrupt
		return 0
	}
	return int(n)
}

func (r *rbuf) id() eid {
	l := r.uv()
	if l == 0 {
		return eid{}
	}
	i := r.uv()
	if r.err != nil || i >= uint64(len(r.reps)) {
		r.err = errCorrupt
		return eid{}
	}
	return eid{L: l, R: r.reps[i]}
}

func (r *rbuf) str() string {
	i := r.uv()
	if r.err != nil || i >= uint64(len(r.strs)) {
		r.err = errCorrupt
		return ""
	}
	return r.strs[i]
}

type decoded struct {
	kind    int
	epoch   uint64
	genesis uint64
	clock   uint64
	maxSeq  uint64
	p       payload
	wOwners []eid
}

func decodeBytes(data []byte) (*decoded, error) {
	zinit()
	body, err := zDec.DecodeAll(data, nil)
	if err != nil {
		return nil, fmt.Errorf("crdt: 解压失败: %w", err)
	}
	r := &rbuf{b: body}
	if len(body) < 6 || [4]byte(body[:4]) != magic {
		return nil, errCorrupt
	}
	r.b = r.b[4:]
	if v := r.u8(); v != encVer {
		return nil, fmt.Errorf("crdt: 不支持的编码版本 %d", v)
	}
	out := &decoded{kind: int(r.u8())}
	out.epoch = r.uv()
	gb := r.bytes(8)
	if r.err == nil {
		out.genesis = binary.LittleEndian.Uint64(gb)
	}
	out.clock = r.uv()
	out.maxSeq = r.uv()
	for n := r.count(); n > 0 && r.err == nil; n-- {
		r.reps = append(r.reps, ReplicaID(r.bytes(r.uv())))
	}
	for n := r.count(); n > 0 && r.err == nil; n-- {
		r.strs = append(r.strs, string(r.bytes(r.uv())))
	}
	readRuns := func() []*elem {
		var list []*elem
		for n := r.count(); n > 0 && r.err == nil; n-- {
			kind := r.u8()
			id := r.id()
			origin := r.id()
			s := r.uv()
			if id.L == 0 {
				r.err = errCorrupt
				return nil
			}
			switch kind {
			case kCh:
				cnt := r.uv()
				buf := r.bytes(r.uv())
				prev := origin
				for i := uint64(0); i < cnt && r.err == nil; i++ {
					c, sz := utf8.DecodeRune(buf)
					if sz == 0 {
						r.err = errCorrupt
						break
					}
					buf = buf[sz:]
					e := &elem{id: eid{L: id.L + i, R: id.R}, origin: prev, kind: kCh, r: c, s: s}
					prev = e.id
					list = append(list, e)
				}
			case kInl:
				typ := r.str()
				attrs := r.str()
				if !validObjOrEmpty(attrs) || typ == "" {
					r.err = errCorrupt
					return nil
				}
				list = append(list, &elem{id: id, origin: origin, kind: kInl, inl: &inlVal{typ: typ, attrs: attrs}, s: s})
			case kMk:
				list = append(list, &elem{id: id, origin: origin, kind: kMk, s: s})
			default:
				r.err = errCorrupt
			}
		}
		return list
	}
	out.p.elems = readRuns()
	out.p.pending = readRuns()
	for n := r.count(); n > 0 && r.err == nil; n-- {
		id := r.id()
		cnt := r.uv()
		ds := r.uv()
		if cnt > 1<<24 {
			r.err = errCorrupt
			break
		}
		for i := uint64(0); i < cnt; i++ {
			out.p.dels = append(out.p.dels, delRec{eid{L: id.L + i, R: id.R}, ds})
		}
	}
	for n := r.count(); n > 0 && r.err == nil; n-- {
		f := &fmtOp{}
		f.id = r.id()
		f.s = r.uv()
		f.key = r.str()
		f.mtype = r.str()
		fl := r.u8()
		f.remove = fl&1 != 0
		f.start.after = fl&2 != 0
		f.end.after = fl&4 != 0
		f.end.end = fl&8 != 0
		f.attrs = r.str()
		f.start.e = r.id()
		if !f.end.end {
			f.end.e = r.id()
		}
		if !validObjOrEmpty(f.attrs) || f.id.zero() || f.start.e.zero() || f.key == "" || f.mtype == "" {
			r.err = errCorrupt
		}
		out.p.fmts = append(out.p.fmts, f)
	}
	for n := r.count(); n > 0 && r.err == nil; n-- {
		owner := r.id()
		for m := r.count(); m > 0 && r.err == nil; m-- {
			field := r.str()
			wr := &write{}
			wr.id = r.id()
			wr.s = r.uv()
			wr.kind = r.u8()
			if wr.kind == vPath {
				k := r.count()
				wr.path = make([]eid, 0, k)
				for ; k > 0 && r.err == nil; k-- {
					wr.path = append(wr.path, r.id())
				}
			} else {
				wr.val = r.str()
				if !json.Valid([]byte(wr.val)) {
					r.err = errCorrupt
				}
			}
			if wr.id.zero() {
				r.err = errCorrupt
			}
			out.p.writes = append(out.p.writes, ownedWrite{owner, field, wr})
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	if len(r.b) != 0 {
		return nil, errCorrupt
	}
	return out, nil
}

func decodeDoc(data []byte) (*Doc, error) {
	dc, err := decodeBytes(data)
	if err != nil {
		return nil, err
	}
	d := newDoc()
	d.epoch, d.genesis, d.born = dc.epoch, dc.genesis, true
	if dc.kind == encDoc {
		for _, e := range dc.p.elems {
			if !e.origin.zero() {
				if _, ok := d.byID[e.origin]; !ok {
					return nil, errCorrupt
				}
			}
			if _, dup := d.byID[e.id]; dup {
				return nil, errCorrupt
			}
			d.seq = append(d.seq, e)
			d.byID[e.id] = e
			d.observe(e.id)
			d.seeSeq(e.s)
		}
		for _, e := range dc.p.pending {
			d.integrate(e)
		}
		d.applyRest(&dc.p)
	} else {
		d.applyPayload(&dc.p)
	}
	if dc.clock > d.clock {
		d.clock = dc.clock
	}
	if dc.maxSeq > d.maxSeq {
		d.maxSeq = dc.maxSeq
	}
	return d, nil
}

func (d *Doc) applyPayload(p *payload) {
	for _, e := range p.elems {
		d.integrate(e)
	}
	for _, e := range p.pending {
		d.integrate(e)
	}
	d.applyRest(p)
}

func (d *Doc) applyRest(p *payload) {
	for _, x := range p.dels {
		d.markDeleted(x.id, x.s)
	}
	for _, f := range p.fmts {
		d.addFmt(f)
	}
	for _, x := range p.writes {
		d.addWrite(x.owner, x.field, x.w)
	}
}

func (d *Doc) applyDelta(delta Delta) error {
	if len(delta) == 0 {
		return nil
	}
	dc, err := decodeBytes(delta)
	if err != nil {
		return err
	}
	if d.born {
		if dc.epoch != d.epoch || dc.genesis != d.genesis {
			return ErrEpoch
		}
	} else {
		d.epoch, d.genesis, d.born = dc.epoch, dc.genesis, true
	}
	d.applyPayload(&dc.p)
	if dc.clock > d.clock {
		d.clock = dc.clock
	}
	d.structVer++
	return nil
}

// genesisHash 计算起源指纹（未压缩的文档正文的 FNV-64a，指纹字段写 0）。
func (d *Doc) genesisHash() uint64 {
	h := fnv.New64a()
	h.Write(d.encodeBody(encDoc, d.fullPayload(), 0))
	return h.Sum64()
}

func validObjOrEmpty(s string) bool {
	if s == "" {
		return true
	}
	var m map[string]json.RawMessage
	return json.Unmarshal([]byte(s), &m) == nil
}
