package crdt

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/rand"
	"testing"
)

func mat(t *testing.T, d *Doc) string {
	t.Helper()
	raw, err := d.Materialize()
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestReplicaID(t *testing.T) {
	r := NewReplicaID()
	if !r.Valid() || len(r) != 10 {
		t.Fatalf("副本 id 不合法: %q", r)
	}
	if ReplicaID("ABCDEFGHIJ").Valid() || ReplicaID("abc").Valid() || !GenesisReplica.Valid() {
		t.Fatal("副本 id 校验错误")
	}
	d := New()
	if _, err := d.ApplyText("bad", 0, 0, 0, "x"); err == nil {
		t.Fatal("非法副本 id 应报错")
	}
}

// FromPM 确定性：两次生成逐字节一致，起源指纹相同；物化与原数据一致（规范形式的输入）。
func TestFromPMDeterministicRoundtrip(t *testing.T) {
	for _, tpl := range fuzzTemplates {
		a, err := FromPM(json.RawMessage(tpl))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := FromPM(json.RawMessage(tpl))
		if !bytes.Equal(a.Encode(), b.Encode()) || a.Genesis() != b.Genesis() || a.Genesis() == 0 {
			t.Fatalf("FromPM 不确定: %s", tpl)
		}
		if got := mat(t, a); canonJSON(json.RawMessage(got)) != canonJSON(json.RawMessage(tpl)) {
			t.Fatalf("往返不一致\n原 %s\n得 %s", tpl, got)
		}
		if a.PendingDelta() != nil {
			t.Fatal("FromPM 不应有待推送内容")
		}
		if a.MaxSeq() != 1 {
			t.Fatalf("FromPM 的序号应为 1，得 %d", a.MaxSeq())
		}
	}
	// 不同数据指纹不同，增量不能互通。
	x, _ := FromPM(json.RawMessage(`{"type":"paragraph","attrs":{"id":"b"},"content":[{"type":"text","text":"a"}]}`))
	y, _ := FromPM(json.RawMessage(`{"type":"paragraph","attrs":{"id":"b"},"content":[{"type":"text","text":"b"}]}`))
	dl, _ := x.ApplyText("aaaaaaaaaa", 0, 1, 1, "z")
	before := mat(t, y)
	if err := y.ApplyDelta(dl); !errors.Is(err, ErrEpoch) {
		t.Fatalf("应返回 ErrEpoch，得 %v", err)
	}
	if mat(t, y) != before {
		t.Fatal("ErrEpoch 时文档不应变化")
	}
}

// 新建块：New + ApplyJSON 得到可推送的增量，另一端用 New 合并。
func TestNewBlock(t *testing.T) {
	a := New()
	if got := mat(t, a); got != `{"type":"paragraph"}` {
		t.Fatalf("空文档: %s", got)
	}
	dl, err := a.ApplyJSON("aaaaaaaaaa", json.RawMessage(`{"type":"heading","attrs":{"id":"n","level":2},"content":[{"type":"text","text":"hi"}]}`))
	if err != nil || len(dl) == 0 {
		t.Fatal(err)
	}
	b := New()
	if err := b.ApplyDelta(a.PendingDelta()); err != nil {
		t.Fatal(err)
	}
	if mat(t, a) != mat(t, b) {
		t.Fatal("新建块合并不一致")
	}
	full, err := Decode(a.DeltaSince(0))
	if err != nil || mat(t, full) != mat(t, a) {
		t.Fatalf("Decode 增量失败: %v", err)
	}
}

// 服务器序号：AssignSeq / DeltaSince / PendingDelta / MaterializeAt。
func TestServerSeq(t *testing.T) {
	srv, _ := FromPM(json.RawMessage(`{"type":"paragraph","attrs":{"id":"b"},"content":[{"type":"text","text":"abc"}]}`))
	cli := srv.Clone()
	seq := uint64(1)
	calls := 0
	next := func() uint64 { calls++; seq++; return seq }
	srv.AssignSeq(next)
	if calls != 0 {
		t.Fatal("没有未编号内容时不应调用 next")
	}
	cli.ApplyText("cccccccccc", 0, 3, 3, "d")
	cli.ApplyText("cccccccccc", 0, 0, 1, "")
	pd := cli.PendingDelta()
	if pd == nil {
		t.Fatal("应有待推送内容")
	}
	if err := srv.ApplyDelta(pd); err != nil {
		t.Fatal(err)
	}
	srv.AssignSeq(next)
	if calls != 1 || srv.MaxSeq() != 2 {
		t.Fatalf("一批应只取一个序号: calls=%d max=%d", calls, srv.MaxSeq())
	}
	if err := cli.ApplyDelta(srv.DeltaSince(1)); err != nil {
		t.Fatal(err)
	}
	if cli.PendingDelta() != nil {
		t.Fatal("服务器编号后客户端不应再有待推送内容")
	}
	if srv.DeltaSince(2) != nil {
		t.Fatal("没有更新时 DeltaSince 应为空")
	}
	if got := string(mustMat(srv.MaterializeAt(1))); canonJSON(json.RawMessage(got)) != canonJSON(json.RawMessage(`{"type":"paragraph","attrs":{"id":"b"},"content":[{"type":"text","text":"abc"}]}`)) {
		t.Fatalf("MaterializeAt(1): %s", got)
	}
	if got := mat(t, srv); got != `{"type":"paragraph","attrs":{"id":"b"},"content":[{"type":"text","text":"bcd"}]}` {
		t.Fatalf("当前: %s", got)
	}
	// 未编号的本地内容在 MaterializeAt 里看不到。
	srv.ApplyText("ssssssssss", 0, 0, 0, "!")
	if got := string(mustMat(srv.MaterializeAt(2))); got != `{"type":"paragraph","attrs":{"id":"b"},"content":[{"type":"text","text":"bcd"}]}` {
		t.Fatalf("MaterializeAt(2): %s", got)
	}
	if srv.DeltaSince(2) == nil {
		t.Fatal("未编号内容应包含在 DeltaSince 里")
	}
	st := srv.Stats()
	if st.Tombstones != 1 || st.MinDelSeq != 2 || st.MaxSeq != 2 || st.Bytes == 0 {
		t.Fatalf("统计不对: %+v", st)
	}
}

func mustMat(raw json.RawMessage, err error) json.RawMessage {
	if err != nil {
		panic(err)
	}
	return raw
}

// 增量乱序（来源后到）、重复、交换顺序结果一致。
func TestDeltaOrderIdempotent(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for it := 0; it < 200; it++ {
		base, _ := FromPM(json.RawMessage(fuzzTemplates[rng.Intn(len(fuzzTemplates))]))
		src := &fuzzReplica{id: "aaaaaaaaaa", doc: base.Clone()}
		var ds []Delta
		for k := 0; k < 30; k++ {
			dl, err := fuzzLocalEdit(rng, src)
			if err != nil {
				t.Fatal(err)
			}
			if dl != nil {
				ds = append(ds, dl)
			}
		}
		want := mat(t, src.doc)
		for pass := 0; pass < 3; pass++ {
			d := base.Clone()
			order := rng.Perm(len(ds))
			for _, i := range order {
				if err := d.ApplyDelta(ds[i]); err != nil {
					t.Fatal(err)
				}
				if rng.Intn(3) == 0 { // 重复投递
					if err := d.ApplyDelta(ds[i]); err != nil {
						t.Fatal(err)
					}
				}
			}
			if d.Stats().Pending != 0 {
				t.Fatal("全部到齐后不应有暂存插入")
			}
			if got := mat(t, d); got != want {
				t.Fatalf("乱序合并结果不同\n期望 %s\n实际 %s", want, got)
			}
			// 编解码往返（包含暂存插入的中间状态）。
			half := base.Clone()
			for _, i := range order[:len(order)/2] {
				half.ApplyDelta(ds[i])
			}
			h2, err := Decode(half.Encode())
			if err != nil {
				t.Fatal(err)
			}
			for _, i := range order[len(order)/2:] {
				h2.ApplyDelta(ds[i])
			}
			if got := mat(t, h2); got != want {
				t.Fatalf("带暂存的编解码后结果不同")
			}
		}
	}
}

func TestDecodeCorrupt(t *testing.T) {
	d, _ := FromPM(json.RawMessage(fuzzTemplates[2]))
	enc := d.Encode()
	if _, err := Decode(enc[:len(enc)/2]); err == nil {
		t.Fatal("截断的数据应报错")
	}
	if _, err := Decode([]byte("not zstd")); err == nil {
		t.Fatal("乱码应报错")
	}
	body, _ := decodeBytes(enc)
	_ = body
	rng := rand.New(rand.NewSource(1))
	zinit()
	raw, _ := zDec.DecodeAll(enc, nil)
	for i := 0; i < 2000; i++ {
		b := append([]byte(nil), raw...)
		b[4+rng.Intn(len(b)-4)] ^= byte(1 + rng.Intn(255))
		if rng.Intn(2) == 0 {
			b = b[:rng.Intn(len(b))]
		}
		// 不能崩溃；报错或得到某个文档都可以，但得到的文档必须能物化。
		if d2, err := Decode(zEnc.EncodeAll(b, nil)); err == nil {
			if _, err := d2.Materialize(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestAnchors(t *testing.T) {
	d, _ := FromPM(json.RawMessage(`{"type":"bulletList","attrs":{"id":"b"},"content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"hello"}]}]},{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"world"}]}]}]}`))
	a := d.AnchorAt(1, 3) // wor|ld
	raw, _ := json.Marshal(a)
	var back Anchor
	if err := json.Unmarshal(raw, &back); err != nil || back != a {
		t.Fatalf("锚点 JSON 往返失败: %s", raw)
	}
	if l, o := d.Resolve(a); l != 1 || o != 3 {
		t.Fatalf("Resolve = %d,%d", l, o)
	}
	other := d.Clone()
	other.ApplyText("bbbbbbbbbb", 1, 0, 0, "XY")   // 前面插两个字
	other.ApplyText("bbbbbbbbbb", 0, 5, 5, "!!!") // 别的叶子不影响
	if l, o := other.Resolve(a); l != 1 || o != 5 {
		t.Fatalf("前面插字后 Resolve = %d,%d", l, o)
	}
	other.ApplyText("bbbbbbbbbb", 1, 3, 5, "") // 删掉锚点所在的字（XYw|or|ld → 删 wo）
	if l, o := other.Resolve(a); l != 1 || o != 3 {
		t.Fatalf("锚点字被删后 Resolve = %d,%d", l, o)
	}
	start := d.AnchorAt(0, 0)
	if l, o := other.Resolve(start); l != 0 || o != 0 {
		t.Fatalf("开头锚点 Resolve = %d,%d", l, o)
	}
	if l, o := d.Resolve(Anchor{Elem: "999.zzzzzzzzzz"}); l != -1 || o != -1 {
		t.Fatal("未到达的元素应返回 -1")
	}
	// 根段落（没有标记）开头的锚点。
	p, _ := FromPM(json.RawMessage(`{"type":"paragraph","content":[{"type":"text","text":"ab"}]}`))
	s0 := p.AnchorAt(0, 0)
	p.ApplyText("cccccccccc", 0, 2, 2, "c")
	if l, o := p.Resolve(s0); l != 0 || o != 0 {
		t.Fatalf("根段落开头 Resolve = %d,%d", l, o)
	}
}

func TestTextLeaves(t *testing.T) {
	got, err := TextLeaves(json.RawMessage(`{"type":"toggle","content":[{"type":"toggleTitle"},{"type":"toggleBody","content":[{"type":"paragraph"},{"type":"mermaid","attrs":{"code":"x"}},{"type":"codeBlock"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	if string(b) != `[[0],[1,0],[1,2]]` {
		t.Fatalf("TextLeaves = %s", b)
	}
	got, _ = TextLeaves(json.RawMessage(`{"type":"paragraph"}`))
	if len(got) != 1 || len(got[0]) != 0 {
		t.Fatalf("根段落叶子 = %v", got)
	}
}

func TestCompactAndRebase(t *testing.T) {
	srv, _ := FromPM(json.RawMessage(fuzzTemplates[2]))
	cli := srv.Clone()
	seq := uint64(1)
	next := func() uint64 { seq++; return seq }
	// 服务器上有一些编辑（含删除）。
	rng := rand.New(rand.NewSource(5))
	sr := &fuzzReplica{id: "ssssssssss", doc: srv}
	for i := 0; i < 20; i++ {
		fuzzLocalEdit(rng, sr)
	}
	srv.AssignSeq(next)
	cli.ApplyDelta(srv.DeltaSince(0))
	// 客户端离线编辑（未推送）。
	cli.ApplyText("cccccccccc", 0, 0, 0, "LOCAL")
	// 服务器继续编辑后压缩成新纪元。
	srv.ApplyText("ssssssssss", 1, 0, 0, "SRV")
	srv.AssignSeq(next)
	nw, err := Compact(srv)
	if err != nil {
		t.Fatal(err)
	}
	if nw.Epoch() != srv.Epoch()+1 || nw.MaxSeq() != srv.MaxSeq() || nw.Stats().Tombstones != 0 {
		t.Fatalf("新纪元不对: %+v", nw.Stats())
	}
	if mat(t, nw) != mat(t, srv) {
		t.Fatal("压缩后内容变了")
	}
	nw2, _ := Compact(srv)
	if !bytes.Equal(nw.Encode(), nw2.Encode()) {
		t.Fatal("Compact 不确定")
	}
	// 旧纪元的增量不能用在新纪元上。
	if err := nw.ApplyDelta(cli.PendingDelta()); !errors.Is(err, ErrEpoch) {
		t.Fatalf("应返回 ErrEpoch，得 %v", err)
	}
	fresh := nw.Clone()
	dl, err := Rebase(cli, fresh, "cccccccccc")
	if err != nil || len(dl) == 0 {
		t.Fatalf("Rebase: %v", err)
	}
	got := mat(t, fresh)
	if !bytes.Contains([]byte(got), []byte("LOCAL")) || !bytes.Contains([]byte(got), []byte("SRV")) {
		t.Fatalf("迁移后丢了本地或服务器的改动: %s", got)
	}
	if err := nw.ApplyDelta(dl); err != nil || mat(t, nw) != got {
		t.Fatalf("迁移增量在服务器上合并失败: %v", err)
	}
	// 没有本地改动时 Rebase 不产生增量。
	nw.AssignSeq(next)
	if dl, _ := Rebase(nw.Clone(), nw.Clone(), "cccccccccc"); dl != nil {
		t.Fatal("无本地改动不应有增量")
	}
}
