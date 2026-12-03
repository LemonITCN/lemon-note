package vault

import (
	"context"
	"encoding/json"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/fracidx"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// 读回的合并基准（docs/desktop.md §7.3）：核心自己发起的整块写入也必须带基准。读回外部改动时，基准是这个文件上次写出时
// 对应的块内容（本机表 vault_bases），而不是读回时引擎里的当前内容——这样外部编辑与同时到达的同步改动（别人的字）三方合并都保留。

// blockDataMap 页面当前各块的 data（块 id → data）。
func (v *Vault) blockDataMap(ctx context.Context, pageID string) (map[string]string, error) {
	bs, err := v.svc.Pages.Blocks(ctx, pageID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(bs))
	for _, b := range bs {
		out[b.ID] = b.Data
	}
	return out, nil
}

func (v *Vault) saveBase(ctx context.Context, pageID string, m map[string]string) {
	b, _ := json.Marshal(m)
	_ = v.svc.Inst.Store.PutLocal(ctx, "vault_bases", store.Row{"id": pageID, "data": string(b), "updated_at": time.Now().UnixMilli()})
}

// loadBase 文件上次写出时的块内容；没有记录（缓存目录丢了）时返回 nil，读回按当前内容为基准。
func (v *Vault) loadBase(ctx context.Context, pageID string) map[string]string {
	var s string
	if err := v.svc.Inst.Store.QueryRow(ctx, "SELECT data FROM vault_bases WHERE id = ?", pageID).Scan(&s); err != nil {
		return nil
	}
	var m map[string]string
	if json.Unmarshal([]byte(s), &m) != nil {
		return nil
	}
	return m
}

// sameBlocks 两组块内容是否一样（按渲染出的增强 Markdown 比较：存储层物化的 JSON 与解析出的 JSON 写法可能不同，内容一样就算一样）。
// 子页面块不写进文件，不参与比较。
func sameBlocks(a, b map[string]string) bool {
	norm := func(m map[string]string) map[string]string {
		out := map[string]string{}
		for k, x := range m {
			var n lnmd.Node
			if json.Unmarshal([]byte(x), &n) != nil {
				out[k] = x
				continue
			}
			if n.Type == "childPage" {
				continue
			}
			delete(n.Attrs, "id")
			out[k] = lnmd.RenderBlock(n, lnmd.RenderOptions{})
		}
		return out
	}
	na, nb := norm(a), norm(b)
	if len(na) != len(nb) {
		return false
	}
	for k, x := range na {
		if nb[k] != x {
			return false
		}
	}
	return true
}

// replaceWithBase 把页面的块换成文件读出的 desired：
//   - 文件里有、基准里也有的块：带 base_data 提交（三方合并，引擎里别人刚合并进来的字不会被当成删除）；
//   - 文件里新出现的块：新建；
//   - 文件里删掉的块：只有引擎里的内容与基准相同（没人在此期间改过）才删除，否则保留（宁可多不丢字）；
//   - 基准里没有、文件里也没有的块（写出之后别人新加的）：保留。
//
// 没有基准时（缓存目录丢了）退回以当前内容为基准。
func (v *Vault) replaceWithBase(tx *store.Tx, pageID string, desired []pages.BlockDoc, base map[string]string) error {
	if base == nil {
		_, err := v.svc.Pages.ReplaceBlocksTx(tx, v.actor(), pageID, desired)
		return err
	}
	var existing []model.Block
	if err := tx.Select(&existing, "SELECT * FROM blocks WHERE page_id = ?", pageID); err != nil {
		return err
	}
	byID := map[string]model.Block{}
	for _, b := range existing {
		byID[b.ID] = b
	}
	wanted := map[string]bool{}
	for _, d := range desired {
		if d.ID != "" {
			wanted[d.ID] = true
		}
	}
	// 顺序：文件里的块按文件顺序；引擎里多出来要保留的块插回它们原来的前一个块后面
	type item struct {
		doc  *pages.BlockDoc
		keep *model.Block
	}
	var order []item
	sortedExisting := append([]model.Block(nil), existing...)
	sortBlocksByPos(sortedExisting)
	keepAfter := map[string][]model.Block{} // 前一个块 id → 要保留的块
	prev := ""
	for _, b := range sortedExisting {
		if !wanted[b.ID] {
			bd, inBase := base[b.ID]
			if !inBase || bd != b.Data {
				keepAfter[prev] = append(keepAfter[prev], b)
				continue // 位置记在 prev 后面
			}
		}
		prev = b.ID
	}
	for _, kb := range keepAfter[""] {
		k := kb
		order = append(order, item{keep: &k})
	}
	for i := range desired {
		d := &desired[i]
		order = append(order, item{doc: d})
		if d.ID != "" {
			for _, kb := range keepAfter[d.ID] {
				k := kb
				order = append(order, item{keep: &k})
			}
		}
	}
	var ops []pages.BlockOp
	prevPos := ""
	for idx, it := range order {
		// 位置：尽量沿用原位置，否则在前后之间重新分配
		var curPos string
		id := ""
		if it.keep != nil {
			id = it.keep.ID
		} else {
			id = it.doc.ID
		}
		if b, ok := byID[id]; ok && b.Position > prevPos && (idx == len(order)-1 || b.Position < nextPos(order[idx+1:], byID, func(x item) string {
			if x.keep != nil {
				return x.keep.ID
			}
			return x.doc.ID
		})) {
			curPos = b.Position
		} else {
			p, err := fracidx.Between(prevPos, nextPos(order[idx+1:], byID, func(x item) string {
				if x.keep != nil {
					return x.keep.ID
				}
				return x.doc.ID
			}))
			if err != nil {
				p, err = fracidx.Between(prevPos, "")
				if err != nil {
					return err
				}
			}
			curPos = p
		}
		prevPos = curPos
		if it.keep != nil {
			if it.keep.Position != curPos {
				ops = append(ops, pages.BlockOp{Op: "move", ID: it.keep.ID, Position: curPos, BaseVersion: it.keep.Version})
			}
			continue
		}
		d := it.doc
		data, typ, err := pages.NormalizeBlockData(d.ID, d.Type, d.Data)
		if err != nil {
			return err
		}
		if b, ok := byID[d.ID]; ok {
			if b.Data == data && b.Position == curPos && b.Type == typ {
				continue
			}
			op := pages.BlockOp{Op: "put", ID: d.ID, Type: typ, Data: json.RawMessage(data), Position: curPos, BaseVersion: b.Version}
			if bd, ok := base[d.ID]; ok {
				op.BaseData = json.RawMessage(bd)
			}
			ops = append(ops, op)
			continue
		}
		if d.ID == "" {
			d.ID = newBlockID()
		}
		ops = append(ops, pages.BlockOp{Op: "put", ID: d.ID, Type: typ, Data: json.RawMessage(data), Position: curPos})
	}
	for _, b := range existing {
		if wanted[b.ID] {
			continue
		}
		if bd, ok := base[b.ID]; ok && bd == b.Data {
			ops = append(ops, pages.BlockOp{Op: "del", ID: b.ID, BaseVersion: b.Version})
		}
	}
	if len(ops) == 0 {
		return nil
	}
	_, err := v.svc.Pages.ApplyOpsTx(tx, v.actor(), pageID, ops, false)
	return err
}

// nextPos 后面第一个保留原位置的已有块的位置（没有为空串）。
func nextPos[T any](rest []T, byID map[string]model.Block, idOf func(T) string) string {
	for _, x := range rest {
		if b, ok := byID[idOf(x)]; ok {
			return b.Position
		}
	}
	return ""
}

func sortBlocksByPos(bs []model.Block) {
	for i := 1; i < len(bs); i++ {
		for j := i; j > 0 && (bs[j].Position < bs[j-1].Position || bs[j].Position == bs[j-1].Position && bs[j].ID < bs[j-1].ID); j-- {
			bs[j], bs[j-1] = bs[j-1], bs[j]
		}
	}
}
