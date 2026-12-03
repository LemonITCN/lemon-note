package vault

import (
	"context"
	"os"
	"path"
	"sort"
	"strings"
)

// 给核心（internal/desktop）用的查询与操作。

// FileInfo 是仓库里的一个文件（冲突副本、散落文件）。
type FileInfo struct {
	Path    string `json:"path"`
	PageID  string `json:"page_id,omitempty"`
	Kind    string `json:"kind"`
	Size    int64  `json:"size"`
	MtimeMS int64  `json:"mtime"`
	Ext     string `json:"ext,omitempty"`
}

func recInfo(r fileRec) FileInfo {
	return FileInfo{Path: r.Path, PageID: r.PageID, Kind: r.Kind, Size: r.Size, MtimeMS: r.MtimeNS / 1e6, Ext: strings.TrimPrefix(strings.ToLower(path.Ext(r.Path)), ".")}
}

// ConflictFiles 同步盘冲突副本（§7.3「设置 → 仓库 → 同步盘冲突」）。
func (v *Vault) ConflictFiles() []FileInfo {
	var out []FileInfo
	for _, r := range v.ix.all() {
		if r.Kind == kindConflict {
			out = append(out, recInfo(r))
		}
	}
	return out
}

// Files 非笔记文件（散落文件与附件）；dir 不为空时只列这个文件夹里的（不含子文件夹）。
func (v *Vault) Files(dir string) []FileInfo {
	dir = strings.Trim(dir, "/")
	var out []FileInfo
	for _, r := range v.ix.all() {
		if r.Kind != kindLoose && r.Kind != kindAttach {
			continue
		}
		if dir != "" || strings.Contains(r.Path, "/") {
			if !strings.EqualFold(dirOf(r.Path), dir) {
				continue
			}
		}
		out = append(out, recInfo(r))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// pageIDByPath 文件路径 → 页面 id。
func (v *Vault) pageIDByPath(rel string) (string, bool) {
	r, ok := v.ix.get(rel)
	if !ok || r.PageID == "" {
		return "", false
	}
	return r.PageID, true
}

// PageIDByPath 同 pageIDByPath（导出给核心）。
func (v *Vault) PageIDByPath(rel string) (string, bool) { return v.pageIDByPath(rel) }

// ResolveConflict 处理一个冲突副本：discard 丢弃（移到回收站）；keep_mine 同 discard；
// take_theirs 用副本内容覆盖原文件（原内容先存历史版本，随后由读回写进引擎）。
func (v *Vault) ResolveConflict(ctx context.Context, rel, action string) error {
	r, ok := v.ix.get(rel)
	if !ok || r.Kind != kindConflict {
		return os.ErrNotExist
	}
	switch action {
	case "take_theirs":
		orig, ok := v.ix.ofPage(r.PageID)
		if !ok {
			return os.ErrNotExist
		}
		b, err := os.ReadFile(v.abs(rel))
		if err != nil {
			return err
		}
		if _, err := v.svc.Pages.SaveVersion(ctx, v.Info.OwnerID, r.PageID, "conflict", map[string]any{"path": orig.Path}); err != nil {
			return err
		}
		if err := os.WriteFile(v.abs(orig.Path), b, 0o644); err != nil {
			return err
		}
		fallthrough
	default:
		v.fsMu.Lock()
		err := v.deleteFile(v.abs(rel))
		v.ix.remove(ctx, rel)
		v.fsMu.Unlock()
		if err != nil {
			return err
		}
		_, _, err = v.Reconcile(ctx)
		return err
	}
}

// AbsPath 仓库内相对路径 → 本机绝对路径。
func (v *Vault) AbsPath(rel string) string { return v.abs(rel) }

// AllFiles 全部非笔记文件。
func (v *Vault) AllFiles() []FileInfo {
	var out []FileInfo
	for _, r := range v.ix.all() {
		if r.Kind == kindLoose || r.Kind == kindAttach {
			out = append(out, recInfo(r))
		}
	}
	return out
}
