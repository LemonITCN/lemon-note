package importer

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// 本地路径导入（docs/desktop.md §7.8）：原生客户端直接读本机的文件夹或文件，不经上传。
// 源文件夹只读，不做任何修改。

// LocalOptions 本地导入的选项。
type LocalOptions struct {
	// KeepPaths 附件与散落文件保留在库里的原相对路径（「导入 Obsidian 库」转换成新仓库时用：仓库附件适配器按这个路径放文件）
	KeepPaths bool
	// Flatten 不建外层「库名」页面，顶层的笔记与文件夹直接放在目标位置
	Flatten bool
	// OnDone 任务结束（成功或失败）后回调
	OnDone func(JobView)
}

// openDir 把本机文件夹当作只读的导入包（跳过符号链接；隐藏文件由各来源自己过滤）。
func openDir(dir string, lim Limits, tmpDir string, warn func(Warning)) (*vfs, error) {
	v := newVFS(lim, tmpDir, warn)
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil
		}
		if p == root {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == ".trash" || d.Name() == ".Trash" {
				return filepath.SkipDir
			}
			v.addDir(rel)
			return nil
		}
		if junk(rel) || strings.HasPrefix(d.Name(), "~$") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		v.count++
		if lim.MaxEntries > 0 && v.count > lim.MaxEntries {
			return errTooMany
		}
		v.files[rel] = &vfile{path: rel, disk: p, size: info.Size()}
		return nil
	})
	if err != nil {
		return nil, err
	}
	v.index()
	return v, nil
}

// StartLocal 从本机路径（文件夹、zip 或单个文件）启动导入任务。
func (s *Service) StartLocal(ctx context.Context, userID, kind string, tgt Target, src string, o LocalOptions) (*JobView, error) {
	if !ValidFileKind(kind) {
		return nil, fail("不支持的导入来源")
	}
	st, err := os.Stat(src)
	if err != nil {
		return nil, fail("找不到要导入的文件或文件夹")
	}
	j, err := s.newJob(ctx, userID, kind)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(filepath.Clean(src))
	wrapped := func(ctx context.Context, b *builder) error {
		b.keepPaths, b.flatten = o.KeepPaths, o.Flatten
		// 本机文件不经上传：不受服务器上传大小上限限制
		b.maxFile = 1 << 50
		var v *vfs
		var err error
		if st.IsDir() {
			v, err = openDir(src, s.Limits, s.tmpDir, j.warn)
		} else {
			if !isZip(src) && kind != KindCSV && !strings.HasSuffix(strings.ToLower(name), ".md") && !strings.HasSuffix(strings.ToLower(name), ".markdown") {
				name += ".md"
			}
			v, err = openPackage(src, name, s.Limits, s.tmpDir, j.warn, kind == KindNotionZip)
		}
		if err != nil {
			return err
		}
		defer v.Close()
		if kind == KindNotionZip {
			return s.notionZipWork(v)(ctx, b)
		}
		return s.vaultWork(v, kind, name)(ctx, b)
	}
	j.onDone = o.OnDone
	s.start(j, userID, tgt, nil, wrapped)
	v := j.view()
	return &v, nil
}
