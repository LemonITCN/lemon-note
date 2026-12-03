// Package files 管理附件：流式写入数据目录的内容寻址仓库，记录元数据。
package files

import (
	"bufio"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/datadir"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

type Service struct {
	st     *store.Store
	dir    *datadir.Dir
	tmpDir string
	blobs  Store
}

// Hint 是保存附件时的位置提示：仓库附件适配器据此决定文件放在仓库的哪个位置（docs/desktop.md §6.5）。
type Hint struct {
	SpaceID string
	PageID  string
	Name    string // 清理过的原文件名
	Path    string // 可选：希望放在仓库里的相对路径（导入 Obsidian 库时保留原位置）
	Pasted  bool   // 粘贴的图片（按 attachment_name 设置可用时间戳命名）
	Loose   bool   // 散落文件（导入时原样复制的非笔记文件，§6.6）
}

// Store 是附件内容的存放位置。默认是数据目录里按内容寻址的 blobs/；桌面仓库模式换成仓库附件适配器：
// 内容就是仓库里的那个文件，同一内容只存一份（docs/desktop.md §6.5）。
type Store interface {
	// Put 流式保存内容，返回 sha256 与大小；内容已存在时复用。maxSize<=0 表示不限。
	Put(r io.Reader, hint Hint, maxSize int64) (sha string, size int64, err error)
	// Open 按 sha256 打开内容。
	Open(sha string) (*os.File, error)
}

// dirStore 是默认的数据目录附件仓库。
type dirStore struct {
	dir    *datadir.Dir
	tmpDir string
}

func (d dirStore) Put(r io.Reader, _ Hint, maxSize int64) (string, int64, error) {
	return d.dir.PutBlob(r, d.tmpDir, maxSize)
}

func (d dirStore) Open(sha string) (*os.File, error) { return d.dir.OpenBlob(sha) }

func New(st *store.Store, dir *datadir.Dir, cacheDir string) *Service {
	tmp := filepath.Join(cacheDir, "tmp")
	return &Service{st: st, dir: dir, tmpDir: tmp, blobs: dirStore{dir: dir, tmpDir: tmp}}
}

// SetStore 换掉附件内容的存放位置（桌面仓库模式，在服务开始处理请求之前调用）。
func (s *Service) SetStore(b Store) { s.blobs = b }

// Blobs 返回当前的附件存放位置。
func (s *Service) Blobs() Store { return s.blobs }

// CleanName 清理文件名：去路径、控制字符，限制长度。
func CleanName(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, n)
	if n == "." || n == "/" || n == "" {
		n = "file"
	}
	if utf8.RuneCountInString(n) > 200 {
		r := []rune(n)
		n = string(r[:200])
	}
	return n
}

// Save 保存上传的文件。
func (s *Service) Save(ctx context.Context, actor, spaceID, pageID, name string, r io.Reader, maxSize int64) (*model.File, error) {
	return s.SaveHint(ctx, actor, Hint{SpaceID: spaceID, PageID: pageID, Name: name}, r, maxSize)
}

// SaveHint 同 Save，可带位置提示（仓库模式用）。
func (s *Service) SaveHint(ctx context.Context, actor string, hint Hint, r io.Reader, maxSize int64) (*model.File, error) {
	spaceID, pageID := hint.SpaceID, hint.PageID
	br := bufio.NewReaderSize(r, 4096)
	head, _ := br.Peek(512)
	name := CleanName(hint.Name)
	hint.Name = name
	mt := DetectMime(name, head)
	sha, size, err := s.blobs.Put(br, hint, maxSize)
	if err != nil {
		return nil, err
	}
	f := &model.File{ID: ids.New(), SpaceID: spaceID, PageID: model.StrPtr(pageID), SHA256: sha, Size: size, Mime: mt, Name: name, CreatedAt: model.Now(), CreatedBy: actor, Loose: hint.Loose}
	if strings.HasPrefix(mt, "image/") && mt != "image/svg+xml" {
		if fh, err := s.blobs.Open(sha); err == nil {
			if cfg, _, err := image.DecodeConfig(fh); err == nil {
				f.Width, f.Height = int64(cfg.Width), int64(cfg.Height)
			}
			fh.Close()
		}
	}
	_, err = s.st.Write(ctx, actor, func(tx *store.Tx) error { return tx.Put("files", f) })
	return f, err
}

// Get 读附件元数据。
func (s *Service) Get(ctx context.Context, id string) (*model.File, error) {
	var f model.File
	if err := s.st.Get(ctx, &f, "SELECT * FROM files WHERE id = ?", id); err != nil {
		return nil, errors.New("文件不存在")
	}
	return &f, nil
}

// Open 打开附件内容。
func (s *Service) Open(f *model.File) (*os.File, error) { return s.blobs.Open(f.SHA256) }

// DetectMime 按文件名与开头的内容判断类型（与 Save 同一套规则）。
func DetectMime(name string, head []byte) string {
	sniffed := http.DetectContentType(head)
	mt := sniffed
	if ext := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); ext != "" && (strings.HasPrefix(sniffed, "text/plain") || sniffed == "application/octet-stream" || strings.HasPrefix(sniffed, "application/zip")) {
		mt = ext
	}
	if strings.HasSuffix(strings.ToLower(name), ".svg") && strings.Contains(sniffed, "xml") || strings.HasPrefix(sniffed, "text/xml") && strings.HasSuffix(strings.ToLower(name), ".svg") {
		mt = "image/svg+xml"
	}
	if i := strings.Index(mt, ";"); i > 0 && !strings.HasPrefix(mt, "text/") {
		mt = mt[:i]
	}
	return mt
}

// InlineSafe 判断这种类型能否在浏览器里直接打开（否则一律下载）。
func InlineSafe(mt string) bool {
	switch {
	case strings.HasPrefix(mt, "image/") && mt != "image/svg+xml":
		return true
	case strings.HasPrefix(mt, "video/"), strings.HasPrefix(mt, "audio/"):
		return true
	case mt == "application/pdf", mt == "image/svg+xml":
		return true
	}
	return false
}
