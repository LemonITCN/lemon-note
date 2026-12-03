package vault

import (
	"context"
	"sort"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// 页面历史与文件恢复（§7.4）：编辑中每 file_recovery_minutes 自动存一版（reason=auto），保留 file_recovery_keep_days 天；
// 外部改动（external）、冲突（conflict）照常存。

// maybeAutoVersion 页面写出时：距上一个版本超过 N 分钟就存一版。
func (v *Vault) maybeAutoVersion(ctx context.Context, pageID string) {
	mins := v.Settings().FileRecoveryMinutes
	var last int64
	_ = v.svc.Inst.Store.QueryRow(ctx, "SELECT COALESCE(max(created_at), 0) FROM page_versions WHERE page_id = ?", pageID).Scan(&last)
	if time.Since(time.UnixMilli(last)) < time.Duration(mins)*time.Minute {
		return
	}
	if _, err := v.svc.Pages.SaveVersion(ctx, v.Info.OwnerID, pageID, "auto", nil); err != nil {
		v.log.Debug("自动存版本失败", "page", pageID, "err", err)
	}
}

// pruneAutoVersions 删除超过保留天数的自动版本（每个页面至少留最近 5 个）。
func (v *Vault) pruneAutoVersions(ctx context.Context) {
	keep := time.Duration(v.Settings().FileRecoveryKeep) * 24 * time.Hour
	cut := time.Now().Add(-keep).UnixMilli()
	var old []struct {
		ID     string `db:"id"`
		PageID string `db:"page_id"`
	}
	if err := v.svc.Inst.Store.Select(ctx, &old, "SELECT id, page_id FROM page_versions WHERE reason = 'auto' AND created_at < ? LIMIT 2000", cut); err != nil {
		return
	}
	for _, r := range old {
		var n int
		if v.svc.Inst.Store.QueryRow(ctx, "SELECT count(*) FROM page_versions WHERE page_id = ?", r.PageID).Scan(&n) != nil || n <= 5 {
			continue
		}
		_, _ = v.svc.Inst.Store.Write(ctx, v.Info.OwnerID, func(tx *store.Tx) error {
			tx.SetOrigin(originReader)
			return tx.DeleteHint("page_versions", r.ID, store.Row{"page_id": r.PageID})
		})
	}
}

// RecoveryItem 是文件恢复列表的一项。
type RecoveryItem struct {
	PageID    string `json:"page_id"`
	Title     string `json:"title"`
	VersionID string `json:"version_id,omitempty"`
	Reason    string `json:"reason"` // external | conflict | auto | deleted
	CreatedAt int64  `json:"created_at"`
	Trashed   bool   `json:"trashed"`
	Path      string `json:"path,omitempty"`
}

// RecoveryItems 最近被外部覆盖、冲突、删除的页面（新的在前）。
func (v *Vault) RecoveryItems(ctx context.Context, within time.Duration) ([]RecoveryItem, error) {
	since := time.Now().Add(-within).UnixMilli()
	var vers []model.PageVersion
	if err := v.svc.Inst.Store.Select(ctx, &vers, "SELECT id, page_id, reason, title, created_at, created_by, size, meta, '' AS data FROM page_versions WHERE created_at >= ? AND reason IN ('external', 'conflict') ORDER BY created_at DESC LIMIT 500", since); err != nil {
		// 有的引擎不接受 '' AS data 的写法：退回取全部列
		if err := v.svc.Inst.Store.Select(ctx, &vers, "SELECT * FROM page_versions WHERE created_at >= ? AND reason IN ('external', 'conflict') ORDER BY created_at DESC LIMIT 500", since); err != nil {
			return nil, err
		}
	}
	out := []RecoveryItem{}
	for _, pv := range vers {
		it := RecoveryItem{PageID: pv.PageID, Title: pv.Title, VersionID: pv.ID, Reason: pv.Reason, CreatedAt: pv.CreatedAt}
		if m, ok := v.svc.Cat.Page(pv.PageID); ok {
			it.Trashed = m.TrashedAt != 0
		}
		if r, ok := v.ix.ofPage(pv.PageID); ok {
			it.Path = r.Path
		}
		out = append(out, it)
	}
	var trashed []model.Page
	if err := v.svc.Inst.Store.Select(ctx, &trashed, "SELECT * FROM pages WHERE trashed_at >= ? AND trash_root = id ORDER BY trashed_at DESC LIMIT 500", since); err == nil {
		for _, p := range trashed {
			out = append(out, RecoveryItem{PageID: p.ID, Title: p.Title, Reason: "deleted", CreatedAt: *p.TrashedAt, Trashed: true})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}
