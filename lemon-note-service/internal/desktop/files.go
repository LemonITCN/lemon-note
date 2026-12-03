package desktop

import (
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/files"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
)

// api.upload / api.download（docs/desktop.md §4.2）：本机文件 ⇄ 附件。

// api.upload {ws, local_path, page_id?, space_id?, name?, pasted?} → {file}（与 POST /api/files 相同的结构）
//
// 本地仓库直接按附件设置把文件放进仓库（§6.5，pasted 为真时按 attachment_name 设置可用时间戳命名）；
// 云端工作区以 multipart 流式上传。
func (c *Core) mAPIUpload(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS        string `json:"ws"`
		LocalPath string `json:"local_path"`
		PageID    string `json:"page_id"`
		SpaceID   string `json:"space_id"`
		Name      string `json:"name"`
		Pasted    bool   `json:"pasted"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(in.LocalPath) {
		return nil, badRequest("local_path 必须是绝对路径")
	}
	st, err := os.Stat(in.LocalPath)
	if err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	if st.IsDir() {
		return nil, badRequest("不能上传文件夹")
	}
	name := in.Name
	if name == "" {
		name = filepath.Base(in.LocalPath)
	}
	it, ok := c.ws.get(in.WS)
	if !ok {
		return nil, Errf(CodeWSUnknown, "没有这个工作区")
	}
	if it.Kind == wsVault {
		v, _, err := c.vaultOf(ctx, in.WS)
		if err != nil {
			return nil, err
		}
		svc := v.Services()
		spaceID := v.Info.SpaceID
		if in.PageID != "" {
			if m, ok := svc.Cat.Page(in.PageID); ok {
				spaceID = m.SpaceID
			} else {
				return nil, Errf("not_found", "页面不存在")
			}
		}
		fh, err := os.Open(in.LocalPath)
		if err != nil {
			return nil, Errf(CodeIOError, "%v", err)
		}
		defer fh.Close()
		f, err := svc.Files.SaveHint(ctx, v.Info.OwnerID, files.Hint{SpaceID: spaceID, PageID: in.PageID, Name: name, Pasted: in.Pasted}, fh, 0)
		if err != nil {
			return nil, err
		}
		return map[string]any{"file": f}, nil
	}
	// 云端：边读边写 multipart
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		err := func() error {
			if in.SpaceID != "" {
				if err := mw.WriteField("space_id", in.SpaceID); err != nil {
					return err
				}
			}
			if in.PageID != "" {
				if err := mw.WriteField("page_id", in.PageID); err != nil {
					return err
				}
			}
			part, err := mw.CreateFormFile("file", name)
			if err != nil {
				return err
			}
			fh, err := os.Open(in.LocalPath)
			if err != nil {
				return err
			}
			defer fh.Close()
			if _, err := io.Copy(part, fh); err != nil {
				return err
			}
			return mw.Close()
		}()
		_ = pw.CloseWithError(err)
	}()
	call := &apiCall{method: "POST", path: "/api/files", reader: pr, ctype: mw.FormDataContentType()}
	resp, err := c.serverAPI(ctx, it, call, "auto")
	if err != nil {
		_ = pr.Close()
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, httpErrorOf(resp.StatusCode, data)
	}
	return json.RawMessage(data), nil
}

// api.download {ws, file_id, to?} → {path, name, mime, size}
//
// 本地仓库直接给仓库里的文件路径（界面原生预览；to 不为空时复制到 to）；云端工作区下载到缓存目录 files/<id>/<名字>
// （已下载过且大小一致就直接给路径）。
func (c *Core) mAPIDownload(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS     string `json:"ws"`
		FileID string `json:"file_id"`
		To     string `json:"to"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.FileID == "" {
		return nil, badRequest("缺少 file_id")
	}
	if in.To != "" && !filepath.IsAbs(in.To) {
		return nil, badRequest("to 必须是绝对路径")
	}
	it, ok := c.ws.get(in.WS)
	if !ok {
		return nil, Errf(CodeWSUnknown, "没有这个工作区")
	}
	if it.Kind == wsVault {
		v, _, err := c.vaultOf(ctx, in.WS)
		if err != nil {
			return nil, err
		}
		var f model.File
		if err := v.Services().Inst.Store.Get(ctx, &f, "SELECT * FROM files WHERE id = ?", in.FileID); err != nil {
			return nil, Errf("not_found", "附件不存在")
		}
		src, ok := v.FilePath(f.SHA256)
		if !ok {
			return nil, Errf("file_missing", "附件文件缺失（可能被别的程序删掉了）")
		}
		out := src
		if in.To != "" {
			if err := copyFile(src, in.To); err != nil {
				return nil, Errf(CodeIOError, "%v", err)
			}
			out = in.To
		}
		return map[string]any{"path": out, "name": f.Name, "mime": f.Mime, "size": f.Size}, nil
	}
	dir := filepath.Join(c.cacheDir, "files", in.FileID)
	resp, err := c.serverAPI(ctx, it, &apiCall{method: "GET", path: "/api/files/" + url.PathEscape(in.FileID)}, "auto")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, httpErrorOf(resp.StatusCode, data)
	}
	name := filenameFromDisposition(resp.Header.Get("Content-Disposition"))
	if name == "" {
		name = in.FileID
	}
	dst := in.To
	if dst == "" {
		dst = filepath.Join(dir, files.CleanName(name))
	}
	if st, err := os.Stat(dst); err == nil && resp.ContentLength >= 0 && st.Size() == resp.ContentLength && in.To == "" {
		return map[string]any{"path": dst, "name": name, "mime": resp.Header.Get("Content-Type"), "size": st.Size()}, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	tmp := dst + ".part"
	fh, err := os.Create(tmp)
	if err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	n, err := io.Copy(fh, resp.Body)
	fh.Close()
	if err != nil {
		os.Remove(tmp)
		return nil, toRPCError(err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	return map[string]any{"path": dst, "name": name, "mime": resp.Header.Get("Content-Type"), "size": n}, nil
}

func filenameFromDisposition(h string) string {
	if h == "" {
		return ""
	}
	_, params, err := mimeParse(h)
	if err != nil {
		return ""
	}
	return params["filename"]
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}
