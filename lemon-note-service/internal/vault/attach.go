package vault

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/app"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/datadir"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/files"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
)

// 仓库附件适配器（§6.5）：files 表照记元数据与 sha256，内容就是仓库里的那个文件（不复制到 .lemon/data/blobs）；
// 按 sha256 → 仓库相对路径建索引，同一内容只存一份文件。

type attachStore struct {
	v *Vault
}

func newAttachStore(v *Vault, s *app.Services) files.Store { return &attachStore{v: v} }

// ErrMissing 附件文件被外部删掉了（界面显示「文件缺失」）。
var ErrMissing = errors.New("附件文件缺失")

func (a *attachStore) tmpDir() string { return filepath.Join(a.v.Root, MetaDir, "tmp") }

// Put 先写仓库里的临时文件并算 sha256；内容已有就复用已有文件，否则按附件位置设置放好并记索引。
func (a *attachStore) Put(r io.Reader, hint files.Hint, maxSize int64) (string, int64, error) {
	v := a.v
	if err := os.MkdirAll(a.tmpDir(), 0o755); err != nil {
		return "", 0, err
	}
	tmp := datadir.TempPath(a.tmpDir())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(tmp)
	h := sha256.New()
	src := r
	if maxSize > 0 {
		src = io.LimitReader(r, maxSize+1)
	}
	n, err := io.Copy(io.MultiWriter(f, h), src)
	if err == nil {
		err = f.Sync()
	}
	f.Close()
	if err != nil {
		return "", 0, err
	}
	if maxSize > 0 && n > maxSize {
		return "", 0, fmt.Errorf("文件超过大小上限 %d 字节", maxSize)
	}
	sha := hex.EncodeToString(h.Sum(nil))
	if hint.Path == "" && v.pageOutside(hint.PageID) {
		// 投影范围外的页面（托管仓库里同一账号其他空间的内容）：附件放本机缓存，不进仓库文件夹
		dst := filepath.Join(v.outsideDir(), sha)
		if st, err := os.Stat(dst); err == nil && st.Size() == n {
			return sha, n, nil
		}
		if err := datadir.MoveIntoPlace(tmp, dst, 0o644); err != nil {
			return "", 0, err
		}
		return sha, n, nil
	}
	v.fsMu.Lock()
	defer v.fsMu.Unlock()
	rel := a.target(hint)
	if rec, ok := v.ix.bySha(sha); ok && (hint.Path == "" || strings.EqualFold(rec.Path, rel)) {
		// 同一内容只存一份（明确给了位置的导入文件除外：照原位置放一份）
		if st, err := os.Stat(v.abs(rec.Path)); err == nil && st.Size() == n {
			return sha, n, nil
		}
	}
	dst := v.abs(rel)
	if _, err := os.Lstat(dst); err == nil {
		rel = a.freeAttachName(rel)
		dst = v.abs(rel)
	}
	if err := datadir.MoveIntoPlace(tmp, dst, 0o644); err != nil {
		return "", 0, err
	}
	var mt int64
	if st, err := os.Stat(dst); err == nil {
		mt = st.ModTime().UnixNano()
	}
	kind := kindAttach
	if hint.Path != "" && hint.Loose {
		kind = kindLoose
	}
	v.ix.put(context.Background(), fileRec{Path: rel, PageID: hint.PageID, Kind: kind, SHA256: sha, Size: n, MtimeNS: mt, WrittenAt: time.Now().UnixMilli()})
	return sha, n, nil
}

// target 附件的仓库内路径（§6.5 attachment_location + attachment_name；导入时优先用原位置）。
func (a *attachStore) target(hint files.Hint) string {
	v := a.v
	name := hint.Name
	if name == "" {
		name = "file"
	}
	if hint.Path != "" {
		if p := cleanRel(hint.Path); p != "" && !strings.HasPrefix(p, MetaDir+"/") {
			return p
		}
	}
	s := v.Settings()
	if s.AttachmentName == "timestamp" && hint.Pasted {
		ext := path.Ext(name)
		if ext == "" {
			ext = ".png"
		}
		name = "Pasted image " + time.Now().Format("20060102150405") + ext
	}
	name = safeFileName(name)
	pageFolder := ""
	if hint.PageID != "" {
		pageFolder = v.pageFolder(hint.PageID)
	}
	switch s.AttachmentLocation {
	case "root":
		return name
	case "folder":
		return path.Join(s.AttachmentFolder, name)
	case "same":
		return path.Join(pageFolder, name)
	}
	return strings.TrimPrefix(path.Join(pageFolder, s.AttachmentSubfolder, name), "/")
}

// safeFileName 附件文件名：保留扩展名，主干按页面文件名规则清理。
func safeFileName(name string) string {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	stem = SafeName(stem, "file")
	ext = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 0x20 {
			return -1
		}
		return r
	}, ext)
	return stem + ext
}

// freeAttachName 重名时加「 1」「 2」（Obsidian 习惯）。
func (a *attachStore) freeAttachName(rel string) string {
	ext := path.Ext(rel)
	base := strings.TrimSuffix(rel, ext)
	for i := 1; ; i++ {
		c := fmt.Sprintf("%s %d%s", base, i, ext)
		if _, err := os.Lstat(a.v.abs(c)); err != nil {
			if _, ok := a.v.ix.get(c); !ok {
				return c
			}
		}
	}
}

// Open 按 sha256 打开仓库里的文件。
func (a *attachStore) Open(sha string) (*os.File, error) {
	rec, ok := a.v.ix.bySha(sha)
	if !ok {
		if p, ok := a.v.outsideFile(sha); ok {
			return os.Open(p)
		}
		return nil, ErrMissing
	}
	f, err := os.Open(a.v.abs(rec.Path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrMissing
	}
	return f, err
}

// FilePath 附件在本机的绝对路径（api.download 直接给路径，界面原生预览）。
func (v *Vault) FilePath(sha string) (string, bool) {
	rec, ok := v.ix.bySha(sha)
	if !ok {
		return v.outsideFile(sha)
	}
	p := v.abs(rec.Path)
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	return p, true
}

// pageFolder 页面文件所在的文件夹（文件夹页就是它自己）。页面还没写出时按上级的位置与标题推算。
func (v *Vault) pageFolder(id string) string {
	if r, ok := v.ix.ofPage(id); ok {
		switch r.Kind {
		case kindFolder:
			return r.Path
		case kindDatabase:
			return path.Dir(r.Path)
		}
		return dirOf(r.Path)
	}
	m, ok := v.svc.Cat.Page(id)
	if !ok || m.ParentID == "" {
		return ""
	}
	if r, ok := v.ix.ofPage(m.ParentID); ok {
		return pageDir(r)
	}
	parent, _ := v.svc.Cat.Page(m.ParentID)
	return path.Join(v.pageFolder(m.ParentID), SafeName(parent.Title, v.untitled()))
}

// SyncBlobs 给同步引擎用的附件存储（sync/client.Blobs）：内容就是仓库里的文件。下载的附件按 files 表里的名字与所属页面放到附件位置。
func (v *Vault) SyncBlobs() *SyncBlobStore { return &SyncBlobStore{v: v} }

// SyncBlobStore 实现 sync/client.Blobs。
type SyncBlobStore struct{ v *Vault }

func (b *SyncBlobStore) Has(sha string) bool {
	_, ok := b.v.FilePath(sha)
	return ok
}

func (b *SyncBlobStore) Open(sha string) (io.ReadCloser, int64, error) {
	p, ok := b.v.FilePath(sha)
	if !ok {
		return nil, 0, ErrMissing
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

func (b *SyncBlobStore) Put(sha string, r io.Reader) error {
	v := b.v
	var f struct {
		Name   string  `db:"name"`
		PageID *string `db:"page_id"`
		Loose  bool    `db:"loose"`
	}
	_ = v.svc.Inst.Store.Get(context.Background(), &f, "SELECT name, page_id, loose FROM files WHERE sha256 = ? LIMIT 1", sha)
	name := f.Name
	if name == "" {
		name = sha[:12]
	}
	hint := files.Hint{Name: name, PageID: deref(f.PageID)}
	if f.Loose {
		// 散落文件放回它所在文件夹页的文件夹里
		hint.Path = path.Join(v.pageFolderOf(hint.PageID), safeFileName(name))
		hint.Loose = true
	}
	got, _, err := (&attachStore{v: v}).Put(r, hint, 0)
	if err != nil {
		return err
	}
	if got != sha {
		return fmt.Errorf("附件内容与哈希不一致")
	}
	return nil
}

// pageFolderOf 文件夹页本身的文件夹（散落文件所在位置）。
func (v *Vault) pageFolderOf(id string) string {
	if id == "" {
		return ""
	}
	if r, ok := v.ix.ofPage(id); ok {
		return pageDir(r)
	}
	return v.pageFolder(id)
}

// outsideDir 投影范围外的附件放在本机缓存里（不同步、可以随时重新下载）：<缓存>/engines/<仓库 id>/outside-blobs/<sha256>。
// 托管仓库的同步引擎拉的是整个账号能看到的内容（§8.4），其他空间的附件不该塞进仓库文件夹。
func (v *Vault) outsideDir() string {
	if v.opts.CacheRoot == "" {
		return filepath.Join(v.Root, MetaDir, "cache", "outside-blobs")
	}
	return filepath.Join(v.opts.CacheRoot, "engines", v.Info.VaultID, "outside-blobs")
}

func (v *Vault) outsideFile(sha string) (string, bool) {
	if len(sha) != 64 || strings.ContainsAny(sha, "/\\.") {
		return "", false
	}
	p := filepath.Join(v.outsideDir(), sha)
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	return p, true
}

// pageOutside 页面在投影范围之外（只有托管仓库会有：同一账号其他空间、托管页面以外的页面）。
// 不认识的页面当作范围内（沿用原来的放法）。
func (v *Vault) pageOutside(pageID string) bool {
	if pageID == "" || v.svc == nil || v.opts.MultiSpace || v.Settings().Remote == nil {
		return false
	}
	m, ok := v.svc.Cat.Page(pageID)
	if !ok {
		return false
	}
	_, in := v.scopeOf(&model.Page{ID: m.ID, SpaceID: m.SpaceID})
	return !in
}
