package sync

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/crdt"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// blockCodec 把 internal/crdt 接到存储层（store.BlockCodec）：blocks.crdt 列存 base64 编码的 CRDT 文档。
type blockCodec struct{}

func init() { store.SetBlockCodec(blockCodec{}) }

func decodeDoc(s string) (*crdt.Doc, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("块 CRDT 编码不对: %w", err)
	}
	return crdt.Decode(b)
}

func encodeDoc(d *crdt.Doc) (string, string, error) {
	pm, err := d.Materialize()
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(d.Encode()), string(pm), nil
}

// loadDoc 读本地文档：有 CRDT 就解码，没有就从旧数据确定性生成。
func loadDoc(crdtStr, data string) (*crdt.Doc, error) {
	if crdtStr != "" {
		return decodeDoc(crdtStr)
	}
	return crdt.FromPM(json.RawMessage(data))
}

func rep(replica string) crdt.ReplicaID {
	r := crdt.ReplicaID(replica)
	if !r.Valid() {
		return crdt.GenesisReplica
	}
	return r
}

func (blockCodec) New(data, replica string) (string, string, error) {
	d := crdt.New()
	if _, err := d.ApplyJSON(rep(replica), json.RawMessage(data)); err != nil {
		return "", "", err
	}
	return encodeDoc(d)
}

func (blockCodec) Edit(crdtStr, data string, baseSeq int64, newData, replica string) (string, string, error) {
	d, err := loadDoc(crdtStr, data)
	if err != nil {
		return "", "", err
	}
	if baseSeq < 0 {
		_, err = d.ApplyJSON(rep(replica), json.RawMessage(newData))
	} else {
		_, err = d.ApplyJSONAt(rep(replica), uint64(baseSeq), json.RawMessage(newData))
	}
	if err != nil {
		return "", "", err
	}
	return encodeDoc(d)
}

func (blockCodec) Edit3(crdtStr, data, baseData, newData, replica string) (string, string, error) {
	d, err := loadDoc(crdtStr, data)
	if err != nil {
		return "", "", err
	}
	cur, err := d.Materialize()
	if err != nil {
		return "", "", err
	}
	// 在临时文档里以 base 为共同起点，分别做「base → 当前」与「base → 提交」，合并后再应用到真实文档
	x1, err := crdt.FromPM(json.RawMessage(baseData))
	if err != nil {
		return "", "", err
	}
	x2 := x1.Clone()
	const ra, rb crdt.ReplicaID = "aaaaaaaaaa", "bbbbbbbbbb"
	if _, err := x1.ApplyJSON(rb, cur); err != nil {
		return "", "", err
	}
	dl, err := x2.ApplyJSON(ra, json.RawMessage(newData))
	if err != nil {
		return "", "", err
	}
	if err := x1.ApplyDelta(dl); err != nil {
		return "", "", err
	}
	merged, err := x1.Materialize()
	if err != nil {
		return "", "", err
	}
	if _, err := d.ApplyJSON(rep(replica), merged); err != nil {
		return "", "", err
	}
	return encodeDoc(d)
}

func (blockCodec) Merge(crdtStr, data, remote string, server bool, replica string) (string, string, error) {
	rd, err := decodeDoc(remote)
	if err != nil {
		return "", "", err
	}
	if crdtStr == "" && data == "" {
		return encodeDoc(rd)
	}
	ld, err := loadDoc(crdtStr, data)
	if err != nil {
		return "", "", err
	}
	err = ld.Merge(rd)
	if errors.Is(err, crdt.ErrEpoch) {
		// 起源或纪元不同（§10.4）：以服务器的整份文档为准，把另一方未编号的改动迁移过去
		ld, _ = loadDoc(crdtStr, data) // Merge 失败可能改过一半，重新读
		auth, other := rd, ld
		if server {
			auth, other = ld, rd
		}
		if _, err := crdt.Rebase(other, auth, rep(replica)); err != nil {
			return "", "", err
		}
		return encodeDoc(auth)
	}
	if err != nil {
		return "", "", err
	}
	return encodeDoc(ld)
}

func (blockCodec) Stamp(crdtStr string, minSeq int64) (string, int64, error) {
	if crdtStr == "" {
		return "", 0, nil
	}
	d, err := decodeDoc(crdtStr)
	if err != nil {
		return "", 0, err
	}
	if len(d.PendingDelta()) == 0 {
		return crdtStr, int64(d.MaxSeq()), nil
	}
	next := uint64(minSeq)
	if m := d.MaxSeq() + 1; m > next {
		next = m
	}
	d.AssignSeq(func() uint64 { return next })
	return base64.StdEncoding.EncodeToString(d.Encode()), int64(d.MaxSeq()), nil
}
