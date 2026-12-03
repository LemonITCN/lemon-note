package sync

import (
	"fmt"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// Action 是合并一条变化的结论。
type Action int

const (
	ActNone    Action = iota // 无需改动（本地已包含该变化）
	ActPut                   // 写入合并后的行
	ActDelete                // 执行删除
	ActKept                  // 远端删除被拒绝：本地有更晚的修改（修改胜）
	ActDeleted               // 远端修改被拒绝：本地墓碑更晚（删除胜）
)

// Plan 是合并计划：先算出结果，调用方检查权限之后再 Apply。
type Plan struct {
	Table  *store.Table
	Change Change
	Action Action
	Local  store.Row        // 本地现有行（不存在时为 nil）
	Tomb   *store.Tombstone // 本地墓碑（行不存在时）
	Row    store.Row        // 合并后的行（ActPut）
	Fresh  bool             // 本地从没有过这一行
}

// Exists 表示本地有这一行。
func (p *Plan) Exists() bool { return p.Local != nil }

// Before 返回合并前的行（本地行，或被复活的墓碑里的行）。
func (p *Plan) Before() store.Row {
	if p.Local != nil {
		return p.Local
	}
	if p.Tomb != nil {
		return p.Tomb.Row
	}
	return nil
}

func str(v any) string { s, _ := v.(string); return s }

func i64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case interface{ Int64() (int64, error) }:
		n, _ := x.Int64()
		return n
	}
	return 0
}

// skipField 是不按字段时钟合并的列。
func skipField(t *store.Table, c string) bool {
	return c == "id" || c == "clk" || (t.Name == "blocks" && (c == "crdt" || c == "seq"))
}

// PlanError 是变化本身不合法（字段类型不对、CRDT 数据坏了等），与数据库错误区分：前者拒收这一条，后者整批重试。
type PlanError struct{ Msg string }

func (e *PlanError) Error() string { return e.Msg }

// MakePlan 计算一条远端变化与本地状态的合并结果（不写入）。server 为真时按服务器规则维护块序号。
func MakePlan(tx *store.Tx, ch Change, server bool) (*Plan, error) {
	t, ok := store.TableByName(ch.T)
	if !ok || !t.Synced {
		return nil, &PlanError{fmt.Sprintf("不支持同步的表 %q", ch.T)}
	}
	if ch.ID == "" {
		return nil, &PlanError{"变化缺少 id"}
	}
	p := &Plan{Table: t, Change: ch}
	local, exists, err := tx.LoadRow(t.Name, ch.ID)
	if err != nil {
		return nil, err
	}
	if exists {
		p.Local = local
	}
	if ch.Del != "" {
		if !exists {
			return p, nil
		}
		if store.ParseClk(str(local["clk"])).Max() > ch.Del {
			p.Action = ActKept
			return p, nil
		}
		p.Action = ActDelete
		return p, nil
	}
	base := local
	var bclk store.Clk
	if exists {
		bclk = store.ParseClk(str(local["clk"]))
	} else {
		ts, err := tx.LoadTombstone(t.Name, ch.ID)
		if err != nil {
			return nil, err
		}
		if ts != nil {
			p.Tomb = ts
			if ch.Clk.Max() <= ts.HLC {
				p.Action = ActDeleted
				return p, nil
			}
			base = ts.Row
			if base != nil {
				bclk = store.ParseClk(str(base["clk"]))
			}
		}
		if base == nil {
			p.Fresh = true
			base = store.Row{}
			bclk = store.Clk{}
		}
	}
	merged := store.Row{}
	for k, v := range base {
		merged[k] = v
	}
	merged["id"] = ch.ID
	fields := map[string]string{}
	for _, c := range t.Columns {
		if skipField(t, c.Name) {
			continue
		}
		cur := bclk.Get(c.Name)
		fields[c.Name] = cur
		v, has := ch.Row[c.Name]
		if !has {
			if p.Fresh {
				merged[c.Name] = nil
			}
			continue
		}
		inc := ch.Clk.Get(c.Name)
		if p.Fresh || inc > cur {
			nv, err := store.NormalizeValue(c, v)
			if err != nil {
				return nil, &PlanError{fmt.Sprintf("%s.%s: %v", t.Name, c.Name, err)}
			}
			merged[c.Name] = nv
			if inc > cur || p.Fresh {
				fields[c.Name] = inc
			}
		}
	}
	if t.Name == "blocks" {
		if err := mergeBlock(tx, p, base, merged, fields, server); err != nil {
			return nil, &PlanError{err.Error()}
		}
	}
	merged["clk"] = buildClk(fields).String()
	if exists && rowsEqual(t, local, merged) {
		return p, nil
	}
	p.Row = merged
	p.Action = ActPut
	return p, nil
}

func mergeBlock(tx *store.Tx, p *Plan, base, merged store.Row, fields map[string]string, server bool) error {
	ch := p.Change
	lc, ld := str(base["crdt"]), str(base["data"])
	cd := store.Codec()
	switch {
	case ch.CRDT != "" && cd != nil:
		nc, md, err := cd.Merge(lc, ld, ch.CRDT, server, tx.ReplicaID())
		if err != nil {
			return fmt.Errorf("合并块 %s 的正文失败: %w", ch.ID, err)
		}
		merged["crdt"], merged["data"] = nc, md
		if inc := ch.Clk.Get("data"); inc > fields["data"] {
			fields["data"] = inc
		}
	case ch.CRDT != "":
		// 没有 CRDT 适配层：正文按字段时钟整体合并，CRDT 跟着胜出的一方
		if str(merged["data"]) == str(ch.Row["data"]) {
			merged["crdt"] = ch.CRDT
		} else {
			merged["crdt"] = lc
		}
	case lc != "" && !p.Fresh:
		// 本地已有 CRDT、远端没有：远端的正文只可能是生成 CRDT 之前的旧版本，保留本地
		merged["data"] = ld
		fields["data"] = store.ParseClk(str(base["clk"])).Get("data")
	default:
		merged["crdt"] = lc
	}
	seq := i64(base["seq"])
	if server {
		if str(merged["crdt"]) != lc && str(merged["crdt"]) != "" && cd != nil {
			st, ns, err := cd.Stamp(str(merged["crdt"]), seq+1)
			if err != nil {
				return err
			}
			merged["crdt"], seq = st, ns
		}
	} else if s := i64(ch.Row["seq"]); s > seq {
		seq = s
	}
	merged["seq"] = seq
	return nil
}

func rowsEqual(t *store.Table, a, b store.Row) bool {
	for _, c := range t.Columns {
		if !store.ValuesEqual(a[c.Name], b[c.Name]) {
			// clk 的 JSON 表示可能不同但含义相同
			if c.Name == "clk" && clkEquivalent(t, str(a["clk"]), str(b["clk"])) {
				continue
			}
			return false
		}
	}
	return true
}

func clkEquivalent(t *store.Table, a, b string) bool {
	ca, cb := store.ParseClk(a), store.ParseClk(b)
	for _, c := range t.Columns {
		if skipField(t, c.Name) {
			continue
		}
		if ca.Get(c.Name) != cb.Get(c.Name) {
			return false
		}
	}
	return true
}

// Apply 执行合并计划。
func (p *Plan) Apply(tx *store.Tx) error {
	switch p.Action {
	case ActPut:
		return tx.PutMerged(p.Table.Name, p.Row)
	case ActDelete:
		return tx.DeleteMerged(p.Table.Name, p.Change.ID, p.Change.Del)
	}
	return nil
}
