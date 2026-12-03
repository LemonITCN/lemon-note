package desktop

import (
	"context"
	"encoding/json"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop/icons"
)

// core.icons {names?} → {icons: {名字: Icon}, file_kinds: {扩展名: 图标名}}（docs/desktop.md §12.2，格式同 Lemi §8.2）。
// 不带 names 返回全部（约 500 个，界面启动时取一次缓存）；Lucide 图标名字带 lucide: 前缀，文件类型图标带 file: 前缀。
func (c *Core) mIcons(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Names []string `json:"names"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	out := map[string]icons.Icon{}
	if len(in.Names) == 0 {
		for k, v := range icons.All() {
			out[k] = v
		}
	} else {
		for _, n := range in.Names {
			if ic, ok := icons.Get(n); ok {
				out[n] = ic
			}
		}
	}
	kinds := map[string]string{}
	for _, ext := range []string{"pdf", "png", "jpg", "jpeg", "gif", "webp", "svg", "heic", "mp4", "mov", "webm", "mp3", "wav", "m4a", "zip", "rar", "7z", "gz",
		"doc", "docx", "pages", "xls", "xlsx", "numbers", "csv", "ppt", "pptx", "key", "json", "yaml", "md", "txt", "go", "js", "ts", "py", "html", "css"} {
		kinds[ext] = icons.FileKind("x." + ext)
	}
	return map[string]any{"icons": out, "file_kinds": kinds, "default_file": "file:generic"}, nil
}
