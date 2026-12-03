package sync

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/crdt"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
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

// CompactThreshold：块的 CRDT 里墓碑超过这个数（且块已存在超过 90 天）时生成新纪元（§10.4）。
// compactMinBytes：只检查编码后超过这个大小的块（墓碑少的块很小，不必逐个解码）。测试里用 SetCompactThresholds 调小。
var (
	CompactThreshold = 20000
	compactMinBytes  = 64 << 10
)

// SetCompactThresholds 测试用：改墓碑回收的门槛，返回恢复函数。
func SetCompactThresholds(tombstones, minBytes int) func() {
	a, b := CompactThreshold, compactMinBytes
	CompactThreshold, compactMinBytes = tombstones, minBytes
	return func() { CompactThreshold, compactMinBytes = a, b }
}

// CompactBlocks 墓碑回收：重新生成墓碑过多的块的 CRDT（新纪元，确定性）。客户端拉到纪元变化时，
// 合并会返回 ErrEpoch，按服务器的新文档为准用 Rebase 迁移本地未推的改动（见 blockCodec.Merge）。
func (s *Service) CompactBlocks(ctx context.Context, minAge time.Duration) (int, error) {
	type row struct {
		ID string `db:"id"`
	}
	var rows []row
	cut := time.Now().Add(-minAge).UnixMilli()
	if err := s.Store.Select(ctx, &rows, "SELECT id FROM blocks WHERE length(crdt) > ? AND created_at < ?", compactMinBytes, cut); err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		changed := false
		_, err := s.Store.Write(ctx, "system", func(tx *store.Tx) error {
			var b model.Block
			if err := tx.Get(&b, "SELECT * FROM blocks WHERE id = ?"+tx.ForUpdate(), r.ID); err != nil {
				return nil
			}
			d, err := decodeDoc(b.CRDT)
			if err != nil {
				return nil
			}
			if d.Stats().Tombstones <= CompactThreshold {
				return nil
			}
			nd, err := crdt.Compact(d)
			if err != nil {
				return err
			}
			b.CRDT, b.Data, err = encodeDoc(nd)
			if err != nil {
				return err
			}
			changed = true
			return tx.Put("blocks", b)
		})
		if err != nil {
			return n, err
		}
		if changed {
			n++
		}
	}
	return n, nil
}
