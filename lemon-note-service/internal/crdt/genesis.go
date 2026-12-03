package crdt

import (
	"encoding/json"
	"errors"
)

// fromPM 从块 JSON 确定性生成文档：在空文档上以 GenesisReplica 做一次 ApplyJSON，
// 再把全部内容的服务器序号设为 s。
func fromPM(raw json.RawMessage, epoch, s uint64) (*Doc, error) {
	n, err := parsePM(raw)
	if err != nil {
		return nil, err
	}
	d := newDoc()
	d.epoch = epoch
	b := d.newBatch(GenesisReplica)
	d.applyTarget(b, cutAll, flattenPM(n))
	d.assignSeq(func() uint64 { return s })
	d.maxSeq = s
	d.born = true
	d.genesis = d.genesisHash()
	return d, nil
}

// rebase 见 Rebase。
func rebase(old, fresh *Doc, rep ReplicaID) (Delta, error) {
	if old == nil || fresh == nil {
		return nil, errors.New("crdt: 文档为空")
	}
	if !rep.Valid() {
		return nil, errors.New("crdt: 非法副本 id")
	}
	if !old.hasUnassigned() {
		return nil, nil
	}
	base, err := old.materialize(old.maxSeq)
	if err != nil {
		return nil, err
	}
	if old.maxSeq == 0 {
		// 从未同步过：共同基准就是 fresh 本身之外的空内容，直接把本地内容并进去。
		base = nil
	}
	local, err := old.Materialize()
	if err != nil {
		return nil, err
	}
	remote, err := fresh.Materialize()
	if err != nil {
		return nil, err
	}
	var x1, x2 *Doc
	if base != nil {
		if x1, err = fromPM(base, 0, 1); err != nil {
			return nil, err
		}
		x2 = x1.Clone()
	} else {
		x1, x2 = newDoc(), newDoc()
	}
	const ra, rb ReplicaID = "aaaaaaaaaa", "bbbbbbbbbb"
	if _, err := x1.ApplyJSON(rb, remote); err != nil {
		return nil, err
	}
	dl, err := x2.ApplyJSON(ra, local)
	if err != nil {
		return nil, err
	}
	if err := x1.ApplyDelta(dl); err != nil {
		return nil, err
	}
	merged, err := x1.Materialize()
	if err != nil {
		return nil, err
	}
	return fresh.ApplyJSON(rep, merged)
}
