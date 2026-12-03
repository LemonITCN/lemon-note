package vault

import (
	"context"
	"path"
	"sort"
	"strings"
	"sync"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// 文件记录（§7.2 vault_files）：仓库内相对路径（斜杠分隔）→ 页面 / 附件。内存里一份索引，写盘的同时写本机表。

// 记录类型。
const (
	kindPage     = "page"     // 页面文件 X.md（子页面在同级的 X/ 里）
	kindNote     = "note"     // 文件夹笔记 X/X.md（子页面就在 X/ 里，folder_note = inside 或 Obsidian 习惯）
	kindFolder   = "folder"   // 文件夹页（没有同名 .md 的文件夹）
	kindDatabase = "database" // 数据库文件夹里的 _database.json
	kindAttach   = "attachment"
	kindLoose    = "loose"
	kindConflict = "conflict"
)

// dbFileName 是数据库文件夹里的结构文件。
const dbFileName = "_database.json"

// fileRec 是一条文件记录。
type fileRec struct {
	Path      string `db:"id"`
	PageID    string `db:"page_id"`
	Kind      string `db:"kind"`
	SHA256    string `db:"sha256"`
	Size      int64  `db:"size"`
	MtimeNS   int64  `db:"mtime_ns"`
	WrittenAt int64  `db:"written_at"`
}

// index 是内存里的文件索引。
type index struct {
	mu     sync.RWMutex
	byPath map[string]*fileRec // 小写路径 → 记录
	page   map[string]*fileRec // 页面 id → 页面文件 / 文件夹 / _database.json 记录
	bySHA  map[string]*fileRec // 附件与散落文件：sha256 → 记录（同一内容取第一个）
	st     *store.Store
}

func newIndex(st *store.Store) *index {
	return &index{byPath: map[string]*fileRec{}, page: map[string]*fileRec{}, bySHA: map[string]*fileRec{}, st: st}
}

func (ix *index) load(ctx context.Context) error {
	var recs []fileRec
	if err := ix.st.Select(ctx, &recs, "SELECT * FROM vault_files"); err != nil {
		return err
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for i := range recs {
		ix.putLocked(&recs[i])
	}
	return nil
}

func (ix *index) putLocked(r *fileRec) {
	k := lowerKey(r.Path)
	if old := ix.byPath[k]; old != nil {
		ix.dropLocked(old)
	}
	ix.byPath[k] = r
	switch r.Kind {
	case kindPage, kindNote, kindFolder, kindDatabase:
		if r.PageID != "" {
			if old := ix.page[r.PageID]; old != nil && old != r {
				delete(ix.byPath, lowerKey(old.Path))
			}
			ix.page[r.PageID] = r
		}
	case kindAttach, kindLoose:
		if r.SHA256 != "" {
			if _, ok := ix.bySHA[r.SHA256]; !ok {
				ix.bySHA[r.SHA256] = r
			}
		}
	}
}

func (ix *index) dropLocked(r *fileRec) {
	delete(ix.byPath, lowerKey(r.Path))
	if ix.page[r.PageID] == r {
		delete(ix.page, r.PageID)
	}
	if r.SHA256 != "" && ix.bySHA[r.SHA256] == r {
		delete(ix.bySHA, r.SHA256)
		for _, o := range ix.byPath {
			if o.SHA256 == r.SHA256 && (o.Kind == kindAttach || o.Kind == kindLoose) {
				ix.bySHA[r.SHA256] = o
				break
			}
		}
	}
}

// put 记录（覆盖同路径的旧记录）并写本机表。
func (ix *index) put(ctx context.Context, r fileRec) {
	ix.mu.Lock()
	cp := r
	ix.putLocked(&cp)
	ix.mu.Unlock()
	_ = ix.st.PutLocal(ctx, "vault_files", store.Row{"id": r.Path, "page_id": r.PageID, "kind": r.Kind, "sha256": r.SHA256,
		"size": r.Size, "mtime_ns": r.MtimeNS, "written_at": r.WrittenAt})
}

// remove 删记录。
func (ix *index) remove(ctx context.Context, p string) {
	ix.mu.Lock()
	r := ix.byPath[lowerKey(p)]
	if r != nil {
		ix.dropLocked(r)
	}
	ix.mu.Unlock()
	if r != nil {
		_, _ = ix.st.ExecLocal(ctx, "DELETE FROM vault_files WHERE id = ?", r.Path)
	}
}

// rename 把一个路径（以及它下面的所有路径）改到新位置（文件夹改名时子孙一起改）。
func (ix *index) rename(ctx context.Context, from, to string) {
	ix.mu.Lock()
	var moved []fileRec
	var olds []string
	lf := lowerKey(from)
	for k, r := range ix.byPath {
		if k == lf || strings.HasPrefix(k, lf+"/") {
			nr := *r
			nr.Path = to + r.Path[len(from):]
			moved = append(moved, nr)
			olds = append(olds, r.Path)
		}
	}
	for _, o := range olds {
		if r := ix.byPath[lowerKey(o)]; r != nil {
			ix.dropLocked(r)
		}
	}
	for i := range moved {
		cp := moved[i]
		ix.putLocked(&cp)
	}
	ix.mu.Unlock()
	for _, o := range olds {
		_, _ = ix.st.ExecLocal(ctx, "DELETE FROM vault_files WHERE id = ?", o)
	}
	for _, r := range moved {
		_ = ix.st.PutLocal(ctx, "vault_files", store.Row{"id": r.Path, "page_id": r.PageID, "kind": r.Kind, "sha256": r.SHA256,
			"size": r.Size, "mtime_ns": r.MtimeNS, "written_at": r.WrittenAt})
	}
}

func (ix *index) get(p string) (fileRec, bool) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	r := ix.byPath[lowerKey(p)]
	if r == nil {
		return fileRec{}, false
	}
	return *r, true
}

func (ix *index) ofPage(id string) (fileRec, bool) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	r := ix.page[id]
	if r == nil {
		return fileRec{}, false
	}
	return *r, true
}

func (ix *index) bySha(sha string) (fileRec, bool) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	r := ix.bySHA[sha]
	if r == nil {
		return fileRec{}, false
	}
	return *r, true
}

// all 全部记录（副本，按路径排序）。
func (ix *index) all() []fileRec {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]fileRec, 0, len(ix.byPath))
	for _, r := range ix.byPath {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// pageDir 页面的子页面所在的文件夹（仓库内相对路径；空串是仓库根）。
func pageDir(r fileRec) string {
	switch r.Kind {
	case kindFolder:
		return r.Path
	case kindDatabase, kindNote:
		return path.Dir(r.Path)
	}
	// X.md → X
	return strings.TrimSuffix(r.Path, path.Ext(r.Path))
}

// pageStem 页面占用的名字（所在文件夹里的条目名，不含 .md）。
func pageStem(r fileRec) string {
	d := pageDir(r)
	return path.Base(d)
}

// parentDir 页面占用的名字所在的文件夹。
func parentDirOf(r fileRec) string {
	d := path.Dir(pageDir(r))
	if d == "." {
		return ""
	}
	return d
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// isRow 页面是数据库的行。
func isRow(p *model.Page) bool { return p.DatabaseID != nil && *p.DatabaseID != "" }
