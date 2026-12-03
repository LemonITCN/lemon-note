package client

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	lnsync "github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync"
)

type scope struct {
	Spaces []string `json:"spaces"`
	Pages  []string `json:"pages"`
}

type revoked struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type pullResp struct {
	Changes []lnsync.Change `json:"changes"`
	Cursor  string          `json:"cursor"`
	More    bool            `json:"more"`
	Reset   bool            `json:"reset"`
	Revoked []revoked       `json:"revoked"`
	Scope   scope           `json:"scope"`
	HLC     string          `json:"server_hlc"`
	Missing []lnsync.RowRef `json:"missing"`
}

func (s *Syncer) cursor() string {
	var c string
	s.loadState(keyCursor, &c)
	return c
}

func (s *Syncer) cachedPages(ctx context.Context) []string {
	if s.cfg.Mode != ModeOnDemand {
		return nil
	}
	var out []string
	_ = s.st.Select(ctx, &out, "SELECT id FROM sync_cache")
	return out
}

// pullAll 拉到没有更多为止。整体重新同步（reset）时游标只在扫描完成后才保存：中途断开下次从头再来（合并幂等）。
func (s *Syncer) pullAll(ctx context.Context) error {
	cur := s.cursor()
	var sc scope
	hadScope := s.loadState(keyScope, &sc)
	resetting := false
	var seen map[string]bool
	for {
		req := map[string]any{"cursor": cur, "mode": string(s.cfg.Mode)}
		if s.cfg.Mode == ModeOnDemand {
			req["cached"] = s.cachedPages(ctx)
		}
		if hadScope {
			req["scope"] = sc
		}
		var out pullResp
		if err := s.call(ctx, "POST", "/api/sync/pull", req, &out); err != nil {
			return err
		}
		s.st.Clock().Observe(out.HLC)
		if out.Reset && !resetting {
			resetting = true
			seen = map[string]bool{}
		}
		if len(out.Revoked) > 0 {
			if err := s.handleRevoked(ctx, out.Revoked); err != nil {
				return err
			}
		}
		save := !resetting
		if err := s.applyChanges(ctx, out.Changes, seen, func(tx *store.Tx) error {
			if save {
				if err := putState(tx, keyCursor, out.Cursor); err != nil {
					return err
				}
				return putState(tx, keyScope, out.Scope)
			}
			return nil
		}); err != nil {
			return err
		}
		sc, hadScope = out.Scope, true
		cur = out.Cursor
		if resetting && !out.More {
			if err := s.reconcile(ctx, seen); err != nil {
				return err
			}
			if _, err := s.st.Write(ctx, "sync", func(tx *store.Tx) error {
				if err := putState(tx, keyCursor, out.Cursor); err != nil {
					return err
				}
				return putState(tx, keyScope, out.Scope)
			}); err != nil {
				return err
			}
			resetting = false
			seen = nil
			s.emit("reset", nil)
		}
		if !out.More {
			return nil
		}
	}
}

// applyChanges 在一个事务里合并一批远端变化。
func (s *Syncer) applyChanges(ctx context.Context, changes []lnsync.Change, seen map[string]bool, extra func(tx *store.Tx) error) error {
	var crdtTouched []map[string]any
	_, err := s.st.Write(ctx, "sync", func(tx *store.Tx) error {
		tx.SetOrigin("sync")
		crdtTouched = crdtTouched[:0]
		for _, ch := range changes {
			if seen != nil && ch.Del == "" {
				seen[ch.T+":"+ch.ID] = true
			}
			if err := s.applyOne(tx, ch); err != nil {
				return err
			}
			if ch.T == "blocks" && ch.CRDT != "" {
				crdtTouched = append(crdtTouched, map[string]any{"page": ch.Row["page_id"], "block": ch.ID})
			}
		}
		if extra != nil {
			return extra(tx)
		}
		return nil
	})
	if err == nil && len(crdtTouched) > 0 {
		s.emit("merged", crdtTouched)
	}
	return err
}

func (s *Syncer) isDirty(tx *store.Tx, table, id string) bool {
	var n int
	_ = tx.QueryRow("SELECT count(*) FROM sync_dirty WHERE id = ?", table+":"+id).Scan(&n)
	return n > 0
}

func (s *Syncer) applyOne(tx *store.Tx, ch lnsync.Change) error {
	t, ok := store.TableByName(ch.T)
	if !ok || !t.Synced {
		return nil // 新版本服务器的新表：忽略
	}
	plan, err := lnsync.MakePlan(tx, ch, false)
	if err != nil {
		var pe *lnsync.PlanError
		if errors.As(err, &pe) {
			s.cfg.Log.Warn("跳过无法合并的变化", "t", ch.T, "id", ch.ID, "err", err)
			return nil
		}
		return err
	}
	switch plan.Action {
	case lnsync.ActDelete:
		if s.isDirty(tx, ch.T, ch.ID) {
			// 远端删除晚于本地未推的修改：先把本地内容另存进「未能同步」，再删（§9.6，不丢）
			if err := s.saveIssue(tx, plan.Local, ch.T, "deleted_remotely", "这条内容已在别处被删除"); err != nil {
				return err
			}
			if err := s.clearDirty(tx, ch.T, ch.ID); err != nil {
				return err
			}
		}
	case lnsync.ActKept:
		// 远端删除早于本地修改：修改胜。确保本地这一行会推上去让服务器复活它
		if !s.isDirty(tx, ch.T, ch.ID) {
			return tx.Touch(ch.T, ch.ID)
		}
		return nil
	}
	return plan.Apply(tx)
}

func (s *Syncer) clearDirty(tx *store.Tx, table, id string) error {
	var n int
	if err := tx.QueryRow("SELECT count(*) FROM sync_dirty WHERE id = ?", table+":"+id).Scan(&n); err != nil || n == 0 {
		return err
	}
	return tx.Delete("sync_dirty", table+":"+id)
}

// saveIssue 把一行本地内容存进「未能同步」列表（保存完整的行，之后可以重试或另存为页面副本）。
func (s *Syncer) saveIssue(tx *store.Tx, row store.Row, table, code, msg string) error {
	if row == nil || table == "page_versions" {
		return nil // 历史快照不是用户的编辑，被拒收就算了
	}
	id, _ := row["id"].(string)
	var fj string
	_ = tx.QueryRow("SELECT fields FROM sync_dirty WHERE id = ?", table+":"+id).Scan(&fj)
	var fields []string
	_ = json.Unmarshal([]byte(fj), &fields)
	if len(fields) > 0 && onlyBookkeeping(table, fields) {
		return nil // 只动了修改时间、版本号这类记账字段
	}
	ch := lnsync.ChangeFromRow(table, row, 0)
	if c, ok := row["crdt"].(string); ok {
		ch.CRDT = c
	}
	b, _ := json.Marshal(ch)
	_, page := store.RowScope(table, row)
	if table == "pages" {
		page = ch.ID
	}
	return tx.Put("sync_issues", store.Row{"id": ids.New(), "t": table, "row_id": ch.ID, "page_id": nilIfEmpty(page), "code": code,
		"message": msg, "change": string(b), "created_at": model.Now()})
}

// onlyBookkeeping 判断本地改动是不是只涉及记账字段（编辑块时页面的 content_rev、修改时间等）。
func onlyBookkeeping(table string, fields []string) bool {
	for _, f := range fields {
		switch f {
		case "updated_at", "updated_by", "content_rev", "version":
		default:
			return false
		}
	}
	return true
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// reconcile 整体重新同步完成后：本地有、服务器这次没给、也不在外箱里的行，从副本里清掉。
func (s *Syncer) reconcile(ctx context.Context, seen map[string]bool) error {
	for _, t := range store.SyncedTables() {
		if t.Name == "page_versions" {
			continue
		}
		var ids []string
		if err := s.st.Select(ctx, &ids, "SELECT id FROM "+t.Name); err != nil {
			return err
		}
		var drop []string
		for _, id := range ids {
			if t.Name == "settings" && !strings.HasPrefix(id, "user:") && !strings.HasPrefix(id, "space:") {
				continue // 本机的系统级设置不从服务器同步
			}
			if !seen[t.Name+":"+id] {
				drop = append(drop, id)
			}
		}
		if len(drop) == 0 {
			continue
		}
		if s.cfg.Mode == ModeOnDemand && isContent(t.Name) {
			// 按需缓存：只核对已缓存页面的内容
			cached := map[string]bool{}
			for _, p := range s.cachedPages(ctx) {
				cached[p] = true
			}
			kept := drop[:0]
			for _, id := range drop {
				if page := s.rowPage(ctx, t.Name, id); page == "" || cached[page] {
					kept = append(kept, id)
				}
			}
			drop = kept
		}
		if _, err := s.st.Write(ctx, "sync", func(tx *store.Tx) error {
			for _, id := range drop {
				if s.isDirty(tx, t.Name, id) {
					continue
				}
				if err := tx.PurgeLocal(t.Name, id); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

func isContent(table string) bool {
	switch table {
	case "blocks", "comment_threads", "comments", "files":
		return true
	}
	return false
}

func (s *Syncer) rowPage(ctx context.Context, table, id string) string {
	var p *string
	col := "page_id"
	if table == "pages" {
		col = "database_id"
	}
	_ = s.st.QueryRow(ctx, "SELECT "+col+" FROM "+table+" WHERE id = ?", id).Scan(&p)
	if p == nil {
		return ""
	}
	return *p
}

// handleRevoked 空间访问权或分享被收回：先把该范围里外箱未推的改动存进「未能同步」，再删除该范围的数据（§9.6）。
func (s *Syncer) handleRevoked(ctx context.Context, list []revoked) error {
	for _, r := range list {
		var pageIDs []string
		switch r.Kind {
		case "space":
			if err := s.st.Select(ctx, &pageIDs, "SELECT id FROM pages WHERE space_id = ?", r.ID); err != nil {
				return err
			}
		case "page":
			pageIDs = append(pageIDs, r.ID)
			pageIDs = append(pageIDs, s.descendants(ctx, r.ID)...)
		default:
			continue
		}
		inScope := map[string]bool{}
		for _, p := range pageIDs {
			inScope[p] = true
		}
		_, err := s.st.Write(ctx, "sync", func(tx *store.Tx) error {
			tx.SetOrigin("sync")
			// 1. 外箱里属于该范围的改动另存
			dirty, err := tx.LoadRows("sync_dirty", "")
			if err != nil {
				return err
			}
			for _, d := range dirty {
				table, id := d["t"].(string), d["row_id"].(string)
				row, ok, err := tx.LoadRow(table, id)
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
				space, page := store.RowScope(table, row)
				if table == "pages" {
					page = id
				}
				if inScope[page] || (r.Kind == "space" && space == r.ID) {
					if err := s.saveIssue(tx, row, table, "revoked", "访问权限已被收回"); err != nil {
						return err
					}
					if err := tx.Delete("sync_dirty", d["id"].(string)); err != nil {
						return err
					}
				}
			}
			// 2. 删掉该范围的数据（不写墓碑、不进外箱）
			for _, table := range []string{"blocks", "comment_threads", "comments", "files", "db_views"} {
				col := "page_id"
				if table == "db_views" {
					col = "database_id"
				}
				for _, p := range pageIDs {
					rows, err := tx.LoadRows(table, col+" = ?", p)
					if err != nil {
						return err
					}
					for _, row := range rows {
						if err := tx.PurgeLocal(table, row["id"].(string)); err != nil {
							return err
						}
					}
				}
			}
			for _, p := range pageIDs {
				for _, table := range []string{"databases", "pages"} {
					if err := tx.PurgeLocal(table, p); err != nil {
						return err
					}
				}
				if _, err := tx.ExecLocal("DELETE FROM sync_cache WHERE id = ?", p); err != nil {
					return err
				}
			}
			if r.Kind == "space" {
				for _, table := range []string{"space_members", "files"} {
					rows, err := tx.LoadRows(table, "space_id = ?", r.ID)
					if err != nil {
						return err
					}
					for _, row := range rows {
						if err := tx.PurgeLocal(table, row["id"].(string)); err != nil {
							return err
						}
					}
				}
				if err := tx.PurgeLocal("spaces", r.ID); err != nil {
					return err
				}
				rows, err := tx.LoadRows("settings", "id LIKE ?", "space:"+r.ID+":%")
				if err != nil {
					return err
				}
				for _, row := range rows {
					if err := tx.PurgeLocal("settings", row["id"].(string)); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		s.emit("revoked", r)
	}
	return nil
}

func (s *Syncer) descendants(ctx context.Context, root string) []string {
	var out []string
	queue := []string{root}
	seen := map[string]bool{root: true}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		var kids []string
		_ = s.st.Select(ctx, &kids, "SELECT id FROM pages WHERE parent_id = ?", cur)
		for _, k := range kids {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
				queue = append(queue, k)
			}
		}
	}
	return out
}

// fetchExact 取服务器上指定行的当前状态并原样覆盖本地（推送被拒收之后用，保证本地与服务器一致）。
func (s *Syncer) fetchExact(ctx context.Context, refs []lnsync.RowRef) error {
	for len(refs) > 0 {
		n := min(len(refs), 2000)
		batch := refs[:n]
		refs = refs[n:]
		var out pullResp
		if err := s.call(ctx, "POST", "/api/sync/pull", map[string]any{"cursor": s.cursor(), "rows": batch}, &out); err != nil {
			return err
		}
		_, err := s.st.Write(ctx, "sync", func(tx *store.Tx) error {
			tx.SetOrigin("sync")
			for _, ch := range out.Changes {
				t, ok := store.TableByName(ch.T)
				if !ok || !t.Synced {
					continue
				}
				row := store.Row{}
				for _, c := range t.Columns {
					if v, has := ch.Row[c.Name]; has {
						nv, err := store.NormalizeValue(c, v)
						if err != nil {
							return err
						}
						row[c.Name] = nv
					}
				}
				row["id"] = ch.ID
				row["clk"] = ch.Clk.String()
				if ch.T == "blocks" {
					row["crdt"] = ch.CRDT
				}
				// 本地有、服务器不下发的列（例如用户的私密字段）保留本地值
				if local, ok, err := tx.LoadRow(ch.T, ch.ID); err == nil && ok {
					for k, v := range local {
						if _, has := row[k]; !has {
							row[k] = v
						}
					}
				}
				if err := tx.PutMerged(ch.T, row); err != nil {
					return err
				}
			}
			for _, m := range out.Missing {
				if t, ok := store.TableByName(m.T); ok && t.Synced {
					if err := tx.PurgeLocal(m.T, m.ID); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
