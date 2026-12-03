package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/crdt"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// edit.text {ws, page, block, leaf, from, to, text, marks?} → {block: {id, data, seq, version}}
//
// 界面的细粒度输入（docs/desktop.md §11、§10.3）：在工作区的本机引擎里直接对块的 CRDT 做 ApplyText（叶子编号同 Selection.leaf，
// 偏移是 UTF-16），最能保留输入意图；结果照常进外箱与实时消息（ws.event 的 blocks 不回发给本连接）。
// marks 给出时按显式格式插入（ApplyTextMarks），否则新字按锚点扩展规则沿用格式。
func (c *Core) mEditText(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS    string          `json:"ws"`
		Page  string          `json:"page"`
		Block string          `json:"block"`
		Leaf  int             `json:"leaf"`
		From  int             `json:"from"`
		To    int             `json:"to"`
		Text  string          `json:"text"`
		Marks json.RawMessage `json:"marks"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.Block == "" || in.From < 0 || in.To < in.From || in.Leaf < 0 {
		return nil, badRequest("block、leaf、from、to 不正确")
	}
	s, _, err := c.engineFor(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	s.touch()
	svc := s.a.Services()
	owner := s.a.Owner()
	st := svc.Inst.Store
	var out map[string]any
	_, err = st.Write(ctx, owner.ID, func(tx *store.Tx) error {
		tx.SetOrigin(s.connID)
		rows, err := tx.LoadRows("blocks", "id = ?", in.Block)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return &Error{Code: "not_found", Message: "块不存在", Status: 404}
		}
		row := rows[0]
		if in.Page != "" && row["page_id"] != in.Page {
			return &Error{Code: "not_found", Message: "块不在这个页面里", Status: 404}
		}
		pageID, _ := row["page_id"].(string)
		if !svc.Cat.CanEdit(owner.ID, pageID) {
			return &Error{Code: "forbidden", Message: "没有编辑权限", Status: 403}
		}
		var doc *crdt.Doc
		if cs, _ := row["crdt"].(string); cs != "" {
			b, err := base64.StdEncoding.DecodeString(cs)
			if err != nil {
				return err
			}
			if doc, err = crdt.Decode(b); err != nil {
				return err
			}
		} else {
			data, _ := row["data"].(string)
			if doc, err = crdt.FromPM(json.RawMessage(data)); err != nil {
				return err
			}
		}
		rep := crdt.ReplicaID(st.ReplicaID())
		if !rep.Valid() {
			rep = crdt.NewReplicaID()
		}
		if len(in.Marks) > 0 && string(in.Marks) != "null" {
			_, err = doc.ApplyTextMarks(rep, in.Leaf, in.From, in.To, in.Text, in.Marks)
		} else {
			_, err = doc.ApplyText(rep, in.Leaf, in.From, in.To, in.Text)
		}
		if err != nil {
			return badRequest("%v", err)
		}
		pm, err := doc.Materialize()
		if err != nil {
			return err
		}
		ver, _ := row["version"].(int64)
		if f, ok := row["version"].(float64); ok {
			ver = int64(f)
		}
		now := model.Now()
		row["data"], row["crdt"], row["version"], row["updated_at"], row["updated_by"] = string(pm), base64.StdEncoding.EncodeToString(doc.Encode()), ver+1, now, owner.ID
		if err := tx.Put("blocks", row); err != nil {
			return err
		}
		pages, err := tx.LoadRows("pages", "id = ?", pageID)
		if err == nil && len(pages) == 1 {
			pg := pages[0]
			rev, _ := pg["content_rev"].(int64)
			pg["content_rev"], pg["updated_at"], pg["updated_by"] = rev+1, now, owner.ID
			if err := tx.Put("pages", pg); err != nil {
				return err
			}
		}
		out = map[string]any{"id": in.Block, "data": json.RawMessage(pm), "seq": int64(doc.MaxSeq()), "version": ver + 1}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"block": out}, nil
}
