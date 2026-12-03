package client

import (
	"context"
	"fmt"
	"io"
	"sort"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// IsCached 判断页面正文在副本里可用（完整副本模式总是可用）。
func (s *Syncer) IsCached(pageID string) bool {
	if s.cfg.Mode != ModeOnDemand {
		return true
	}
	var n int
	_ = s.st.QueryRow(context.Background(), "SELECT count(*) FROM sync_cache WHERE id = ?", pageID).Scan(&n)
	return n > 0
}

// EnsurePages 确保这些页面的正文（块、评论、附件元数据；数据库页面再加它的行）在副本里：
// 没缓存的从服务器拉取并缓存；已缓存的更新最近使用时间。离线又没缓存时返回 ErrNotCached。
// 完整副本模式下直接返回。
func (s *Syncer) EnsurePages(ctx context.Context, pageIDs []string) error {
	if s.cfg.Mode != ModeOnDemand || len(pageIDs) == 0 {
		return nil
	}
	now := model.Now()
	var need []string
	for _, p := range pageIDs {
		if s.IsCached(p) {
			_, _ = s.st.ExecLocal(ctx, "UPDATE sync_cache SET last_used = ? WHERE id = ?", now, p)
			continue
		}
		if s.hasLocalContent(ctx, p) {
			// 本机新建、还没推上去的页面：内容本来就在副本里
			if err := s.st.PutLocal(ctx, "sync_cache", store.Row{"id": p, "last_used": now, "bytes": int64(0), "pinned": int64(0)}); err != nil {
				return err
			}
			continue
		}
		need = append(need, p)
	}
	if len(need) == 0 {
		return nil
	}
	for len(need) > 0 {
		n := min(len(need), 200)
		batch := need[:n]
		need = need[n:]
		var out pullResp
		if err := s.call(ctx, "POST", "/api/sync/pull", map[string]any{"cursor": s.cursor(), "mode": string(ModeOnDemand), "pages": batch}, &out); err != nil {
			if IsOffline(err) {
				return ErrNotCached
			}
			return err
		}
		if err := s.applyChanges(ctx, out.Changes, nil, func(tx *store.Tx) error {
			for _, p := range batch {
				if err := tx.PutLocal("sync_cache", store.Row{"id": p, "last_used": now, "bytes": int64(0), "pinned": int64(0)}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
		for _, p := range batch {
			s.updateCacheSize(ctx, p)
		}
	}
	return nil
}

// Pin 让页面在按需缓存模式下常驻（不被淘汰）。
func (s *Syncer) Pin(ctx context.Context, pageID string, pinned bool) error {
	if err := s.EnsurePages(ctx, []string{pageID}); err != nil {
		return err
	}
	v := int64(0)
	if pinned {
		v = 1
	}
	_, err := s.st.ExecLocal(ctx, "UPDATE sync_cache SET pinned = ? WHERE id = ?", v, pageID)
	return err
}

func (s *Syncer) hasLocalContent(ctx context.Context, pageID string) bool {
	var n int
	_ = s.st.QueryRow(ctx, "SELECT count(*) FROM sync_dirty WHERE page_id = ? OR id = ?", pageID, "pages:"+pageID).Scan(&n)
	return n > 0
}

func (s *Syncer) updateCacheSize(ctx context.Context, pageID string) {
	var n int64
	_ = s.st.QueryRow(ctx, "SELECT COALESCE(sum(length(data) + length(crdt)), 0) FROM blocks WHERE page_id = ?", pageID).Scan(&n)
	var f int64
	_ = s.st.QueryRow(ctx, "SELECT COALESCE(sum(size), 0) FROM files WHERE page_id = ?", pageID).Scan(&f)
	_, _ = s.st.ExecLocal(ctx, "UPDATE sync_cache SET bytes = ? WHERE id = ?", n+f, pageID)
}

type cacheRow struct {
	ID       string `db:"id"`
	LastUsed int64  `db:"last_used"`
	Bytes    int64  `db:"bytes"`
	Pinned   int64  `db:"pinned"`
}

// evict 超过缓存上限时按最近使用淘汰正文与附件；有外箱改动的页面永不淘汰。
func (s *Syncer) evict(ctx context.Context) error {
	if s.cfg.CacheLimit < 0 {
		return nil
	}
	var rows []cacheRow
	if err := s.st.Select(ctx, &rows, "SELECT id, last_used, bytes, pinned FROM sync_cache"); err != nil {
		return err
	}
	var total int64
	for _, r := range rows {
		total += r.Bytes
	}
	if total <= s.cfg.CacheLimit {
		return nil
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].LastUsed < rows[j].LastUsed })
	s.mu.Lock()
	watched := map[string]bool{}
	for p := range s.watched {
		watched[p] = true
	}
	s.mu.Unlock()
	for _, r := range rows {
		if total <= s.cfg.CacheLimit*9/10 {
			break
		}
		if r.Pinned != 0 || watched[r.ID] || s.hasPending(ctx, r.ID) {
			continue
		}
		if err := s.evictPage(ctx, r.ID); err != nil {
			return err
		}
		total -= r.Bytes
	}
	return nil
}

func (s *Syncer) hasPending(ctx context.Context, pageID string) bool {
	var n int
	_ = s.st.QueryRow(ctx, "SELECT count(*) FROM sync_dirty WHERE page_id = ? OR id = ?", pageID, "pages:"+pageID).Scan(&n)
	if n > 0 {
		return true
	}
	// 数据库页面：任何一行有外箱改动也不淘汰
	_ = s.st.QueryRow(ctx, "SELECT count(*) FROM sync_dirty d JOIN pages p ON d.row_id = p.id WHERE d.t = 'pages' AND p.database_id = ?", pageID).Scan(&n)
	return n > 0
}

func (s *Syncer) evictPage(ctx context.Context, pageID string) error {
	var shas []string
	_, err := s.st.Write(ctx, "sync", func(tx *store.Tx) error {
		tx.SetOrigin("sync")
		for _, table := range []string{"blocks", "comment_threads", "comments", "files"} {
			rows, err := tx.LoadRows(table, "page_id = ?", pageID)
			if err != nil {
				return err
			}
			for _, row := range rows {
				if table == "files" {
					if sha, _ := row["sha256"].(string); sha != "" {
						shas = append(shas, sha)
					}
				}
				if err := tx.PurgeLocal(table, row["id"].(string)); err != nil {
					return err
				}
			}
		}
		// 数据库页面：行也是缓存内容（行页面里自己被单独缓存的正文跟着行一起清）
		rows, err := tx.LoadRows("pages", "database_id = ?", pageID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := tx.PurgeLocal("pages", row["id"].(string)); err != nil {
				return err
			}
		}
		_, err = tx.ExecLocal("DELETE FROM sync_cache WHERE id = ?", pageID)
		return err
	})
	if err != nil {
		return err
	}
	if del, ok := s.cfg.Blobs.(BlobDeleter); ok {
		for _, sha := range shas {
			var n int
			if s.st.QueryRow(ctx, "SELECT count(*) FROM files WHERE sha256 = ?", sha).Scan(&n) == nil && n == 0 {
				_ = del.Delete(sha)
			}
		}
	}
	return nil
}

// downloadBlobs 完整副本模式：把副本里引用到、本机还没有的附件内容都下载下来。
func (s *Syncer) downloadBlobs(ctx context.Context) error {
	if s.cfg.Blobs == nil {
		return nil
	}
	var shas []string
	if err := s.st.Select(ctx, &shas, "SELECT DISTINCT sha256 FROM files WHERE deleted_at IS NULL"); err != nil {
		return err
	}
	for _, sha := range shas {
		if sha == "" || s.cfg.Blobs.Has(sha) {
			continue
		}
		if err := s.FetchBlob(ctx, sha); err != nil {
			if IsOffline(err) || ctx.Err() != nil {
				return err
			}
			s.cfg.Log.Warn("下载附件失败", "sha", sha, "err", err)
		}
	}
	return nil
}

// FetchBlob 确保附件内容在本机（按需缓存模式打开附件前调用）。
func (s *Syncer) FetchBlob(ctx context.Context, sha string) error {
	if s.cfg.Blobs == nil {
		return fmt.Errorf("没有附件存储")
	}
	if s.cfg.Blobs.Has(sha) {
		return nil
	}
	req, err := s.newRequest(ctx, "GET", "/api/sync/blobs/"+sha, nil)
	if err != nil {
		return err
	}
	resp, err := s.do(req)
	if err != nil {
		if IsOffline(err) {
			return ErrNotCached
		}
		return err
	}
	defer resp.Body.Close()
	return s.cfg.Blobs.Put(sha, io.Reader(resp.Body))
}
