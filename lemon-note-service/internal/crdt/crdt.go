// Package crdt 实现块文档 CRDT（docs/desktop.md §10），服务端与桌面核心共用。
//
// 一个顶层块对应一个 Doc。Doc 内部由以下几部分组成：
//
//   - 序列：RGA 式序列，元素 id = (lamport, 副本 id)，每个元素记左侧来源 origin；同一来源的并发
//     插入按 id 从大到小排。元素种类：ch（一个 Unicode 码点）、inl（行内节点，属性不可变）、
//     mk（叶子标记：每个文本块与块内原子节点在序列里以一个标记开头）。
//   - 寄存器：根（顶层节点）、标记、容器三类拥有者的逐字段 LWW 寄存器（type、path、attrs 的每个键），
//     白板与思维导图的结构化数据也拆成寄存器（按元素 / 节点 id）。
//   - 格式操作：Peritext 式，{id, 类型, attrs|null, 起点锚, 终点锚}，每个字符每种格式取覆盖它的
//     id 最大的操作。
//
// 物化（Materialize）对任意状态都给出合法的 ProseMirror JSON，任何可见字符都不会丢。
// 增量（Delta）的合并幂等、可交换、可结合；乱序到达的插入会暂存到来源到达后再整合。
//
// 编码格式见 FORMAT.md。
package crdt

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ReplicaID 是副本 id：10 位小写 base32（a-z2-7）。FromPM 生成的初始内容归属 GenesisReplica。
type ReplicaID string

// GenesisReplica 是从旧数据生成初始 CRDT 时使用的副本 id（§10.4）。
const GenesisReplica ReplicaID = "0000000000"

const b32 = "abcdefghijklmnopqrstuvwxyz234567"

// NewReplicaID 生成随机副本 id。
func NewReplicaID() ReplicaID {
	var b [10]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = b32[int(b[i])&31]
	}
	return ReplicaID(b[:])
}

// Valid 判断副本 id 是否合法（GenesisReplica 也算合法）。
func (r ReplicaID) Valid() bool {
	if r == GenesisReplica {
		return true
	}
	if len(r) != 10 {
		return false
	}
	for i := 0; i < len(r); i++ {
		c := r[i]
		if !((c >= 'a' && c <= 'z') || (c >= '2' && c <= '7')) {
			return false
		}
	}
	return true
}

// Clock 是文档内的 lamport 时钟（由 Doc 自己维护，收到更大的 id 时推进）。
type Clock struct {
	Lamport uint64 `json:"lamport"`
}

// Delta 是编码后的增量（与 Encode 同一格式，外层 zstd）。长度为 0 表示没有任何变化。
type Delta []byte

// Anchor 是光标锚点：元素 id + 侧。JSON 形如 {"e":"12.abcdefghij","a":true}。
//
// Elem 为空表示无法锚定（例如文档为空）；After 为真表示锚在该元素之后（光标跟随它左边的字）。
type Anchor struct {
	Elem  string `json:"e"`
	After bool   `json:"a,omitempty"`
}

// Stats 是文档的规模统计，用于墓碑回收判断（§10.4）。
type Stats struct {
	Elements   int    `json:"elements"`    // 序列元素总数（含墓碑）
	Visible    int    `json:"visible"`     // 可见元素数
	Tombstones int    `json:"tombstones"`  // 墓碑数
	Formats    int    `json:"formats"`     // 格式操作数
	Registers  int    `json:"registers"`   // 寄存器写入数（含保留的历史）
	Pending    int    `json:"pending"`     // 来源尚未到达、暂存未整合的插入数
	Bytes      int    `json:"bytes"`       // Encode 后的字节数
	MinDelSeq  uint64 `json:"min_del_seq"` // 已编号的删除里最小的服务器序号（0 = 没有），服务器据此换算最早删除时间
	MaxSeq     uint64 `json:"max_seq"`
	Epoch      uint64 `json:"epoch"`
}

// ErrEpoch 表示增量与文档的纪元 / 起源不一致（来自不同的初始数据或不同纪元），不能合并。
// 调用方应按 §10.4 用 Rebase 把本地改动迁移到新纪元。
var ErrEpoch = errors.New("crdt: 增量与文档的纪元不一致")

// ---------- 元素 id ----------

// eid 是元素 / 操作 / 容器的 id。L = 0 表示「无」（序列开头 / 根）。
type eid struct {
	L uint64
	R ReplicaID
}

func (a eid) zero() bool { return a.L == 0 }

// less 按 (lamport, 副本 id) 比较。
func (a eid) less(b eid) bool {
	if a.L != b.L {
		return a.L < b.L
	}
	return a.R < b.R
}

func (a eid) String() string {
	if a.L == 0 {
		return ""
	}
	return strconv.FormatUint(a.L, 10) + "." + string(a.R)
}

func parseEID(s string) (eid, error) {
	i := strings.IndexByte(s, '.')
	if i <= 0 {
		return eid{}, fmt.Errorf("crdt: 非法元素 id %q", s)
	}
	l, err := strconv.ParseUint(s[:i], 10, 64)
	if err != nil || l == 0 {
		return eid{}, fmt.Errorf("crdt: 非法元素 id %q", s)
	}
	return eid{L: l, R: ReplicaID(s[i+1:])}, nil
}

// ---------- 公开 API ----------

// New 返回空文档（尚无起源）。第一次 ApplyDelta 时采用增量的纪元与起源。
func New() *Doc { return newDoc() }

// FromPM 从旧数据（块 JSON）确定性地生成初始 CRDT：所有元素归属 GenesisReplica、s = 1、纪元 0。
// 不同节点对同一份数据各自生成的结果逐字节一致。
func FromPM(pm json.RawMessage) (*Doc, error) { return fromPM(pm, 0, 1) }

// Decode 解码 Encode 或 DeltaSince / PendingDelta 的输出。
func Decode(b []byte) (*Doc, error) { return decodeDoc(b) }

// Encode 编码整个文档（外层 zstd）。
func (d *Doc) Encode() []byte { return d.encode(encDoc, nil) }

// Materialize 物化为 ProseMirror JSON（顶层节点）。
func (d *Doc) Materialize() (json.RawMessage, error) { return d.materialize(cutAll) }

// MaterializeAt 只看服务器序号 ≤ s 的元素与操作（删除也只认 del_s ≤ s 的），给 §9.7 用。
func (d *Doc) MaterializeAt(s uint64) (json.RawMessage, error) {
	if s == cutAll {
		s--
	}
	return d.materialize(s)
}

// ApplyJSON 以当前内容为基准，把整块新内容 pm 与之做差异，生成最小的一组操作并应用，返回增量。
func (d *Doc) ApplyJSON(rep ReplicaID, pm json.RawMessage) (Delta, error) {
	return d.applyJSON(rep, cutAll, pm)
}

// ApplyJSONAt 以「物化到服务器序号 base 时刻」的内容为基准做差异（三方合并：base 之后别人合进来的
// 内容不会被覆盖），生成的操作应用到当前状态。base = 0 表示以当前内容为基准（同 ApplyJSON）。§9.7。
func (d *Doc) ApplyJSONAt(rep ReplicaID, base uint64, pm json.RawMessage) (Delta, error) {
	if base == 0 || base >= cutAll {
		return d.applyJSON(rep, cutAll, pm)
	}
	return d.applyJSON(rep, base, pm)
}

// ApplyText 在第 leaf 个文本块（§10.3 的叶子编号）的 UTF-16 区间 [from, to) 替换为 text。
// 新字的格式由格式操作的锚点决定（§10.1 的扩展规则：加粗等在末尾输入沿用，链接与评论不沿用）。
func (d *Doc) ApplyText(rep ReplicaID, leaf, from, to int, text string) (Delta, error) {
	return d.applyText(rep, leaf, from, to, text, nil)
}

// ApplyTextMarks 同 ApplyText，但新字的格式强制为 marks（ProseMirror 标记数组 JSON）；
// marks 为 nil 时等同 ApplyText，为 "[]" 时新字不带任何格式。
func (d *Doc) ApplyTextMarks(rep ReplicaID, leaf, from, to int, text string, marks json.RawMessage) (Delta, error) {
	if marks == nil {
		return d.applyText(rep, leaf, from, to, text, nil)
	}
	return d.applyText(rep, leaf, from, to, text, &marks)
}

// ApplyDelta 合并增量：幂等、可交换。纪元或起源不一致时返回 ErrEpoch 且文档不变。
func (d *Doc) ApplyDelta(delta Delta) error { return d.applyDelta(delta) }

// Merge 把 o 的全部内容合并进 d（等同 d.ApplyDelta(o.DeltaSince(0))）。
func (d *Doc) Merge(o *Doc) error { return d.applyDelta(o.DeltaSince(0)) }

// DeltaSince 返回服务器序号大于 s 的全部内容（含尚未编号的）；s = 0 表示全部。
func (d *Doc) DeltaSince(s uint64) Delta { return d.deltaSince(s) }

// PendingDelta 返回尚未被服务器编号（s == 0）的全部内容；没有时返回 nil。
func (d *Doc) PendingDelta() Delta { return d.pendingDelta() }

// AssignSeq 给所有尚未编号的元素、删除、格式操作、寄存器写入分配服务器序号。
// 每次调用最多调用一次 next()，同一批内容共用一个序号；没有未编号内容时不调用。
func (d *Doc) AssignSeq(next func() uint64) { d.assignSeq(next) }

// MaxSeq 返回已分配的最大服务器序号。
func (d *Doc) MaxSeq() uint64 { return d.maxSeq }

// Clock 返回文档的 lamport 时钟。
func (d *Doc) Clock() Clock { return Clock{Lamport: d.clock} }

// Epoch 返回纪元（Compact 每次 +1）。
func (d *Doc) Epoch() uint64 { return d.epoch }

// Genesis 返回起源指纹：同一纪元、同一份初始数据生成的文档指纹相同，增量只能在指纹相同的文档间合并。
func (d *Doc) Genesis() uint64 { return d.genesis }

// AnchorAt 返回第 leaf 个文本块 UTF-16 偏移 offset 处的光标锚点。
func (d *Doc) AnchorAt(leaf, offset int) Anchor { return d.anchorAt(leaf, offset) }

// Resolve 把锚点换算成当前的 (leaf, offset)。锚定的元素已被删除时取它左边最近的可见位置；
// 元素尚未到达或锚点非法时返回 (-1, -1)。
func (d *Doc) Resolve(a Anchor) (leaf, offset int) { return d.resolve(a) }

// Stats 返回规模统计。
func (d *Doc) Stats() Stats { return d.stats() }

// Clone 深拷贝。
func (d *Doc) Clone() *Doc { return d.clone() }

// Compact 生成新纪元：物化当前内容后重新生成（纪元 +1，所有元素归属 GenesisReplica，
// s = 原文档的 MaxSeq（至少 1）），丢弃全部墓碑与历史。结果是确定性的。
func Compact(d *Doc) (*Doc, error) {
	pm, err := d.Materialize()
	if err != nil {
		return nil, err
	}
	s := d.maxSeq
	if s == 0 {
		s = 1
	}
	return fromPM(pm, d.epoch+1, s)
}

// Rebase 把 old 上尚未被服务器编号的本地改动迁移到 fresh（通常是服务器下发的新纪元文档）上：
// 以 old 已同步部分的物化结果为共同基准，分别对「本地内容」与「fresh 内容」做差异，在临时 CRDT 里
// 合并后，再对 fresh 做一次 ApplyJSON。返回应用到 fresh 上的增量（没有本地改动时为 nil）。
func Rebase(old, fresh *Doc, rep ReplicaID) (Delta, error) { return rebase(old, fresh, rep) }

// TextLeaves 返回块 JSON 里各文本块（§10.3 的叶子编号顺序）相对顶层节点的子节点下标路径。
// 叶子 = paragraph、heading、toggleTitle、codeBlock 以及内容为行内节点的未知节点，按文档顺序编号；
// 根本身是文本块时它就是第 0 个叶子（路径为空）。
func TextLeaves(pm json.RawMessage) ([][]int, error) { return textLeaves(pm) }
