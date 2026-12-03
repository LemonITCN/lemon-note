package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	lnsync "github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync"
)

// pushBatch 每批最多推多少条（测试里改小以覆盖多批与续传）。
var pushBatch = 2000

const (
	pushBytes    = 6 << 20 // 留余量，服务器上限 8 MB
	maxTransient = 5       // 暂时性拒收（上级或附件还没到）重试几次后转进「未能同步」
	uploadChunk  = 8 << 20
)

// uploadWorkers 附件内容同时上传几个。
var uploadWorkers = 4

type dirtyRow struct {
	ID    string  `db:"id"`
	T     string  `db:"t"`
	RowID string  `db:"row_id"`
	Gen   int64   `db:"gen"`
	Del   string  `db:"del"`
	Page  *string `db:"page_id"`
}

// pushAll 把外箱按顺序推完（每批最多 2000 条 / 约 6 MB）。被拒收的转进「未能同步」并用服务器版本覆盖本地。
func (s *Syncer) pushAll(ctx context.Context) error {
	skip := map[string]bool{} // 本轮暂时推不上去的（等下一轮）
	for {
		var dirty []dirtyRow
		if err := s.st.Select(ctx, &dirty, "SELECT id, t, row_id, gen, del, page_id FROM sync_dirty ORDER BY first_seq LIMIT "+strconv.Itoa(pushBatch+len(skip))); err != nil {
			return err
		}
		var batch []lnsync.Change
		var gens []dirtyRow
		var batchSha []string // 与 batch 对应：files 行的内容哈希（其他表为空）
		size := 0
		var shas []string
		for _, d := range dirty {
			if skip[d.ID] {
				continue
			}
			var ch lnsync.Change
			if d.Del != "" {
				ch = lnsync.Change{T: d.T, ID: d.RowID, Del: d.Del}
			} else {
				rows, err := s.st.LoadRows(ctx, d.T, "id = ?", d.RowID)
				if err != nil {
					return err
				}
				if len(rows) == 0 {
					// 行已被本机清掉（例如权限收回），外箱条目作废
					if _, err := s.st.Write(ctx, "sync", func(tx *store.Tx) error { return s.clearDirty(tx, d.T, d.RowID) }); err != nil {
						return err
					}
					continue
				}
				ch = lnsync.ChangeFromRow(d.T, rows[0], 0)
			}
			sha := ""
			if d.T == "files" && d.Del == "" {
				sha, _ = ch.Row["sha256"].(string)
			}
			n := approx(ch)
			if len(batch) > 0 && size+n > pushBytes {
				break
			}
			if sha != "" {
				shas = append(shas, sha)
			}
			batch = append(batch, ch)
			batchSha = append(batchSha, sha)
			gens = append(gens, d)
			size += n
			if len(batch) >= pushBatch {
				break
			}
		}
		if len(batch) == 0 {
			return nil
		}
		if len(shas) > 0 {
			rejected, err := s.uploadMissing(ctx, shas)
			if err != nil {
				return err
			}
			if len(rejected) > 0 {
				// 服务器不收的附件内容（超过大小上限等）：这几条 files 行转进「未能同步」，同一批其余的照常推，不挡后面的外箱
				var keepB []lnsync.Change
				var keepG []dirtyRow
				var dropped []dirtyRow
				var why []*APIError
				for i := range batch {
					if e := rejected[batchSha[i]]; e != nil {
						dropped, why = append(dropped, gens[i]), append(why, e)
						continue
					}
					keepB, keepG = append(keepB, batch[i]), append(keepG, gens[i])
				}
				if _, err := s.st.Write(ctx, "sync", func(tx *store.Tx) error {
					for i, d := range dropped {
						if row, ok, err := tx.LoadRow(d.T, d.RowID); err != nil {
							return err
						} else if ok {
							if err := s.saveIssue(tx, row, d.T, why[i].Code, why[i].Message); err != nil {
								return err
							}
						}
						if err := tx.Delete("sync_dirty", d.ID); err != nil {
							return err
						}
					}
					return nil
				}); err != nil {
					return err
				}
				s.emit("issue", map[string]any{"count": len(dropped)})
				s.cfg.Log.Warn("附件被服务器拒收，转进未能同步", "count", len(dropped), "reason", why[0].Message)
				batch, gens = keepB, keepG
				if len(batch) == 0 {
					continue
				}
			}
		}
		var out struct {
			Results []lnsync.PushResult `json:"results"`
		}
		if err := s.call(ctx, "POST", "/api/sync/push", map[string]any{"changes": batch}, &out); err != nil {
			return err
		}
		if len(out.Results) != len(batch) {
			return fmt.Errorf("服务器返回的结果条数不对")
		}
		var exact []lnsync.RowRef
		progress := false
		_, err := s.st.Write(ctx, "sync", func(tx *store.Tx) error {
			exact = exact[:0]
			for i, r := range out.Results {
				d := gens[i]
				key := d.T + ":" + d.RowID
				if r.OK {
					delete(s.attempts, key)
					progress = true
					// 推送期间本地又改过（gen 变了）就留着下次再推
					var gen int64
					if err := tx.QueryRow("SELECT gen FROM sync_dirty WHERE id = ?", d.ID).Scan(&gen); err == nil && gen == d.Gen {
						if err := tx.Delete("sync_dirty", d.ID); err != nil {
							return err
						}
					}
					continue
				}
				switch r.Code {
				case "id_conflict":
					progress = true
					if err := s.reid(tx, d.T, d.RowID); err != nil {
						return err
					}
					continue
				case "blob_missing", "parent_missing":
					s.attempts[key]++
					if s.attempts[key] < maxTransient {
						skip[d.ID] = true
						continue
					}
				}
				// 拒收：保存原始改动，用服务器的版本覆盖本地
				progress = true
				delete(s.attempts, key)
				row, ok, err := tx.LoadRow(d.T, d.RowID)
				if err != nil {
					return err
				}
				if ok {
					if err := s.saveIssue(tx, row, d.T, r.Code, r.Message); err != nil {
						return err
					}
				} else if d.Del != "" {
					if err := s.saveDelIssue(tx, d, r); err != nil {
						return err
					}
				}
				if err := tx.Delete("sync_dirty", d.ID); err != nil {
					return err
				}
				exact = append(exact, lnsync.RowRef{T: d.T, ID: d.RowID})
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(exact) > 0 {
			if err := s.fetchExact(ctx, exact); err != nil {
				return err
			}
			s.emit("issue", map[string]any{"count": len(exact)})
		}
		if !progress {
			return nil
		}
	}
}

func (s *Syncer) saveDelIssue(tx *store.Tx, d dirtyRow, r lnsync.PushResult) error {
	ts, err := tx.LoadTombstone(d.T, d.RowID)
	if err != nil || ts == nil || ts.Row == nil {
		return err
	}
	return s.saveIssue(tx, ts.Row, d.T, r.Code, "删除未能同步："+r.Message)
}

func approx(ch lnsync.Change) int {
	b, _ := json.Marshal(ch)
	return len(b)
}

// reid 服务器上别的空间已有同 id 的内容：换一个新 id，改写引用后重推（§9.4）。
func (s *Syncer) reid(tx *store.Tx, table, oldID string) error {
	row, ok, err := tx.LoadRow(table, oldID)
	if err != nil || !ok {
		return err
	}
	newID := ids.New()
	nr := store.Row{}
	for k, v := range row {
		nr[k] = v
	}
	nr["id"] = newID
	if table == "blocks" {
		var node map[string]any
		if json.Unmarshal([]byte(row["data"].(string)), &node) == nil {
			if a, ok := node["attrs"].(map[string]any); ok {
				a["id"] = newID
				b, _ := json.Marshal(node)
				nr["data"] = string(b)
			}
		}
		nr["crdt"], nr["seq"] = "", int64(0)
	}
	if err := tx.Put(table, nr); err != nil {
		return err
	}
	move := func(t, col string) error {
		rows, err := tx.LoadRows(t, col+" = ?", oldID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			r[col] = newID
			if err := tx.Put(t, r); err != nil {
				return err
			}
		}
		return nil
	}
	switch table {
	case "pages":
		for _, m := range [][2]string{{"pages", "parent_id"}, {"pages", "database_id"}, {"blocks", "page_id"}, {"comment_threads", "page_id"},
			{"comments", "page_id"}, {"files", "page_id"}, {"page_versions", "page_id"}, {"db_views", "database_id"}, {"favorites", "page_id"}} {
			if err := move(m[0], m[1]); err != nil {
				return err
			}
		}
		if db, ok, err := tx.LoadRow("databases", oldID); err != nil {
			return err
		} else if ok {
			db["id"] = newID
			if err := tx.Put("databases", db); err != nil {
				return err
			}
			if err := s.clearDirty(tx, "databases", oldID); err != nil {
				return err
			}
			if err := tx.PurgeLocal("databases", oldID); err != nil {
				return err
			}
		}
	case "comment_threads":
		if err := move("comments", "thread_id"); err != nil {
			return err
		}
	case "bookmark_groups":
		if err := move("favorites", "group_id"); err != nil {
			return err
		}
	}
	if err := s.clearDirty(tx, table, oldID); err != nil {
		return err
	}
	return tx.PurgeLocal(table, oldID)
}

// uploadMissing 先问服务器缺哪些附件内容，再并发上传（每个可续传）。返回服务器明确不收的（超过大小上限、内容与哈希不符）：
// 这些不是暂时性问题，重试也没用，由调用方把对应的 files 行转进「未能同步」；网络、登录失效等错误照常返回（整轮稍后重试）。
func (s *Syncer) uploadMissing(ctx context.Context, shas []string) (map[string]*APIError, error) {
	if s.cfg.Blobs == nil {
		return nil, nil
	}
	var out struct {
		Missing []string `json:"missing"`
	}
	if err := s.call(ctx, "POST", "/api/sync/blobs/missing", map[string]any{"sha": shas}, &out); err != nil {
		return nil, err
	}
	var todo []string
	seen := map[string]bool{}
	for _, sha := range out.Missing {
		if seen[sha] || !s.cfg.Blobs.Has(sha) {
			continue // 本机也没有（按需缓存没下载过）：服务器会以 blob_missing 拒收，稍后重试
		}
		seen[sha] = true
		todo = append(todo, sha)
		if rc, size, err := s.cfg.Blobs.Open(sha); err == nil {
			rc.Close()
			s.upTotal.Add(size)
		}
	}
	if len(todo) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	rejected := map[string]*APIError{}
	var firstErr error
	jobs := make(chan string)
	var wg sync.WaitGroup
	for i := 0; i < min(uploadWorkers, len(todo)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for sha := range jobs {
				err := s.uploadBlob(ctx, sha)
				if err == nil {
					continue
				}
				var ae *APIError
				mu.Lock()
				if errors.As(err, &ae) && (ae.Status == http.StatusRequestEntityTooLarge || ae.Code == "too_large" || ae.Code == "sha_mismatch") {
					rejected[sha] = ae
				} else if firstErr == nil {
					firstErr = err
					cancel()
				}
				mu.Unlock()
			}
		}()
	}
	for _, sha := range todo {
		select {
		case jobs <- sha:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return rejected, nil
}

// uploadBlob 上传一个附件内容：先 HEAD 查服务器已收到多少，再从断点按块续传。
func (s *Syncer) uploadBlob(ctx context.Context, sha string) error {
	path := "/api/sync/blobs/" + sha
	req, err := s.newRequest(ctx, "HEAD", path, nil)
	if err != nil {
		return err
	}
	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		return &netError{err}
	}
	resp.Body.Close()
	if resp.StatusCode == 200 {
		return nil
	}
	if resp.StatusCode == 401 {
		return ErrAuth
	}
	off, _ := strconv.ParseInt(resp.Header.Get("X-Upload-Offset"), 10, 64)
	f, size, err := s.cfg.Blobs.Open(sha)
	if err != nil {
		return nil
	}
	defer f.Close()
	s.upDone.Add(off) // 续传：服务器已有的部分算已传
	rs, seekable := f.(io.ReadSeeker)
	if !seekable || off > size {
		off = 0
	}
	if off > 0 {
		if _, err := rs.Seek(off, io.SeekStart); err != nil {
			return err
		}
	}
	for off < size || size == 0 {
		n := min(int64(uploadChunk), size-off)
		req, err := s.newRequest(ctx, "PUT", path, io.LimitReader(f, n))
		if err != nil {
			return err
		}
		req.ContentLength = n
		req.Header.Set("Content-Type", "application/octet-stream")
		if size > 0 {
			req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, off+n-1, size))
		}
		resp, err := s.do(req)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("上传附件失败：%s", resp.Status)
		}
		s.upDone.Add(n)
		off += n
		if size == 0 {
			break
		}
	}
	return nil
}
