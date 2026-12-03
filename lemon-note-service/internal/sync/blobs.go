package sync

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	gosync "sync"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/web"
	"github.com/go-chi/chi/v5"
)

// 附件内容按 sha256 寻址（desktop.md §9.4）：
//
//	GET  /api/sync/blobs/{sha}            下载（要求能读到引用它的某个附件）
//	HEAD /api/sync/blobs/{sha}            已有返回 200；没有返回 404，带 X-Upload-Offset（续传时已收到的字节数）
//	PUT  /api/sync/blobs/{sha}            上传；可带 Content-Range: bytes 起-止/总 分段续传，收齐后校验 sha256
//	GET|POST /api/sync/blobs/missing      ?sha=…&sha=… 或 {"sha":[…]}，返回服务器上缺的

var shaRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *Service) handleMissing(w http.ResponseWriter, r *http.Request) error {
	shas := r.URL.Query()["sha"]
	if r.Method == http.MethodPost {
		var in struct {
			SHA []string `json:"sha"`
		}
		if err := web.ReadJSONLimit(r, &in, 4<<20); err != nil {
			return err
		}
		shas = append(shas, in.SHA...)
	}
	if len(shas) > 20000 {
		return web.Bad("一次最多查询 20000 个")
	}
	missing := []string{}
	seen := map[string]bool{}
	for _, sha := range shas {
		sha = strings.ToLower(sha)
		if !shaRe.MatchString(sha) || seen[sha] {
			continue
		}
		seen[sha] = true
		if !s.Dir.HasBlob(sha) {
			missing = append(missing, sha)
		}
	}
	return web.OK(w, map[string]any{"missing": missing})
}

// canReadBlob 判断用户能否读到引用这个内容的某个附件。
func (s *Service) canReadBlob(r *http.Request, sha string) bool {
	v := s.viewerOf(r)
	var files []model.File
	if err := s.Store.Select(r.Context(), &files, "SELECT * FROM files WHERE sha256 = ?", sha); err != nil {
		return false
	}
	for _, f := range files {
		if v.rowRole(f.SpaceID, model.Deref(f.PageID), nil) != model.RoleNone {
			return true
		}
	}
	return false
}

func (s *Service) handleGetBlob(w http.ResponseWriter, r *http.Request) error {
	sha := strings.ToLower(chi.URLParam(r, "sha"))
	if !shaRe.MatchString(sha) || !s.Dir.HasBlob(sha) || !s.canReadBlob(r, sha) {
		return web.NotFound("附件")
	}
	f, err := s.Dir.OpenBlob(sha)
	if err != nil {
		return web.NotFound("附件")
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("Content-Disposition", "attachment")
	st, _ := f.Stat()
	http.ServeContent(w, r, sha, st.ModTime(), f) // 支持 Range，断点续传下载
	return nil
}

func (s *Service) partPath(userID, sha string) string {
	return filepath.Join(s.CacheDir, "sync-upload", userID+"-"+sha+".part")
}

func (s *Service) handleHeadBlob(w http.ResponseWriter, r *http.Request) error {
	sha := strings.ToLower(chi.URLParam(r, "sha"))
	if !shaRe.MatchString(sha) {
		w.WriteHeader(http.StatusBadRequest)
		return nil
	}
	if s.Dir.HasBlob(sha) {
		w.WriteHeader(http.StatusOK)
		return nil
	}
	off := int64(0)
	if st, err := os.Stat(s.partPath(web.AuthOf(r).User.ID, sha)); err == nil {
		off = st.Size()
	}
	w.Header().Set("X-Upload-Offset", strconv.FormatInt(off, 10))
	w.WriteHeader(http.StatusNotFound)
	return nil
}

var rangeRe = regexp.MustCompile(`^bytes (\d+)-(\d+)/(\d+)$`)

func (s *Service) handlePutBlob(w http.ResponseWriter, r *http.Request) error {
	a := web.AuthOf(r)
	if !a.CanWrite {
		return web.Forbidden()
	}
	sha := strings.ToLower(chi.URLParam(r, "sha"))
	if !shaRe.MatchString(sha) {
		return web.Bad("内容哈希不合法")
	}
	if s.Dir.HasBlob(sha) {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 64<<20))
		return web.OK(w, map[string]any{"ok": true, "complete": true})
	}
	maxSize := int64(s.Settings.System(r.Context()).MaxUploadMB) << 20
	if maxSize <= 0 {
		maxSize = 200 << 20
	}
	start, total := int64(0), int64(-1)
	if cr := r.Header.Get("Content-Range"); cr != "" {
		m := rangeRe.FindStringSubmatch(cr)
		if m == nil {
			return web.Bad("Content-Range 格式不对")
		}
		start, _ = strconv.ParseInt(m[1], 10, 64)
		end, _ := strconv.ParseInt(m[2], 10, 64)
		total, _ = strconv.ParseInt(m[3], 10, 64)
		if end < start || end >= total {
			return web.Bad("Content-Range 范围不对")
		}
	}
	if total > maxSize {
		return &web.APIError{Status: 413, Code: "too_large", Message: fmt.Sprintf("附件不能超过 %d MB", maxSize>>20)}
	}
	part := s.partPath(a.User.ID, sha)
	// 同一个半截文件同一时间只让一个请求写；不同附件并发上传互不等待
	mu := s.partLock(part)
	mu.Lock()
	defer mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(part), 0o700); err != nil {
		return err
	}
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	if start != have {
		if start == 0 {
			have = 0
		} else {
			w.Header().Set("X-Upload-Offset", strconv.FormatInt(have, 10))
			return &web.APIError{Status: 409, Code: "offset_mismatch", Message: "续传位置不对", Extra: map[string]any{"offset": have}}
		}
	}
	flags := os.O_CREATE | os.O_WRONLY
	if start == 0 {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_APPEND
	}
	f, err := os.OpenFile(part, flags, 0o600)
	if err != nil {
		return err
	}
	limit := maxSize - start
	n, err := io.Copy(f, io.LimitReader(r.Body, limit+1))
	cerr := f.Close()
	if err != nil {
		// 连接中断：保留已收到的部分，客户端用 HEAD 查位置后续传
		return &web.APIError{Status: 400, Code: "upload_interrupted", Message: "上传中断", Extra: map[string]any{"offset": start + n}}
	}
	if cerr != nil {
		return cerr
	}
	got := start + n
	if got > maxSize {
		os.Remove(part)
		return &web.APIError{Status: 413, Code: "too_large", Message: fmt.Sprintf("附件不能超过 %d MB", maxSize>>20)}
	}
	if total >= 0 && got < total {
		return web.OK(w, map[string]any{"ok": true, "complete": false, "offset": got})
	}
	// 收齐：放进附件存储（按内容寻址，算出的哈希必须与地址一致）
	rf, err := os.Open(part)
	if err != nil {
		return err
	}
	got256, _, err := s.Dir.PutBlob(rf, filepath.Join(s.CacheDir, "tmp"), maxSize)
	rf.Close()
	os.Remove(part)
	if err != nil {
		return err
	}
	if got256 != sha {
		return &web.APIError{Status: 400, Code: "sha_mismatch", Message: "内容与哈希不一致，请重新上传"}
	}
	return web.OK(w, map[string]any{"ok": true, "complete": true})
}

// partLock 每个半截文件一把锁（用完不回收：数量与同时上传过的附件数相同，量很小）。
func (s *Service) partLock(part string) *gosync.Mutex {
	v, _ := s.uploadLocks.LoadOrStore(part, &gosync.Mutex{})
	return v.(*gosync.Mutex)
}
