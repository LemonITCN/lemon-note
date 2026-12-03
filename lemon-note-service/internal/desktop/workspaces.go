package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
)

// workspaces.json（docs/desktop.md §5.1）：工作区列表与当前工作区。

// 工作区类型。
const (
	wsVault  = "vault"
	wsServer = "server"
)

// wsItem 是一个工作区（持久化部分）。
type wsItem struct {
	ID       string  `json:"id"`
	Kind     string  `json:"kind"` // vault | server
	Name     string  `json:"name"`
	Icon     *string `json:"icon"`
	OpenedAt int64   `json:"opened_at,omitempty"`
	// 本地仓库
	Path string `json:"path,omitempty"`
	// 服务器数据源
	URL          string  `json:"url,omitempty"`
	UserID       string  `json:"user_id,omitempty"`
	Username     string  `json:"username,omitempty"`
	DisplayName  string  `json:"display_name,omitempty"`
	CacheMode    string  `json:"cache_mode,omitempty"` // full | ondemand
	Folder       string  `json:"folder,omitempty"`     // full 模式的本机文件夹
	CacheLimitMB *int64  `json:"cache_limit_mb,omitempty"`
	HostedFrom   *string `json:"hosted_from"` // 由哪个本地仓库托管而来（仓库的 vault_id）
	// MCP 本机 MCP 是否开启（§7.7，只对本地仓库）；MCPTokenID 是给它发的个人访问令牌（重置时撤销）
	MCP        bool   `json:"mcp,omitempty"`
	MCPTokenID string `json:"mcp_token_id,omitempty"`
	// HostServer / HostUser 本地仓库托管完成后绑定的服务器工作区与账号（§8.4 去重：这个账号的云端工作区借用仓库的引擎）
	HostServer string `json:"host_server,omitempty"`
	HostUser   string `json:"host_user,omitempty"`
	// Outbox 引擎关闭时还没推到服务器的外箱条数（§5.2：离线时引擎不保持打开，联网后核心在后台短暂打开推送）
	Outbox int `json:"outbox,omitempty"`
}

type wsFile struct {
	Version int      `json:"version"`
	Active  string   `json:"active"`
	Items   []wsItem `json:"items"`
}

type workspaces struct {
	path string
	mu   sync.Mutex
	f    wsFile
}

func loadWorkspaces(path string) (*workspaces, error) {
	w := &workspaces{path: path, f: wsFile{Version: 1, Items: []wsItem{}}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return w, nil
	}
	if err != nil {
		return w, err
	}
	var f wsFile
	if err := json.Unmarshal(b, &f); err != nil {
		_ = os.Rename(path, path+".broken")
		return w, fmt.Errorf("workspaces.json 格式错误，已改名为 workspaces.json.broken：%w", err)
	}
	if f.Items == nil {
		f.Items = []wsItem{}
	}
	f.Version = 1
	w.f = f
	return w, nil
}

func (w *workspaces) saveLocked() error {
	b, err := json.MarshalIndent(w.f, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(w.path, b, 0o600)
}

// list 返回全部工作区（副本）与当前工作区。
func (w *workspaces) list() ([]wsItem, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]wsItem(nil), w.f.Items...), w.f.Active
}

// get 按 id 取工作区。
func (w *workspaces) get(id string) (wsItem, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, it := range w.f.Items {
		if it.ID == id {
			return it, true
		}
	}
	return wsItem{}, false
}

func (w *workspaces) active() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.f.Active
}

// findVault 按路径找本地仓库（路径比较忽略大小写差异只在不区分大小写的系统上）。
func (w *workspaces) findVault(path string) (wsItem, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, it := range w.f.Items {
		if it.Kind == wsVault && samePath(it.Path, path) {
			return it, true
		}
	}
	return wsItem{}, false
}

// findServer 按服务器地址与文件夹找云端工作区（托管后合并成一个条目时用）。
func (w *workspaces) findFolder(folder string) (wsItem, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, it := range w.f.Items {
		if it.Kind == wsServer && it.Folder != "" && samePath(it.Folder, folder) {
			return it, true
		}
	}
	return wsItem{}, false
}

// update 改一个工作区并保存；fn 返回错误时不保存。
func (w *workspaces) update(id string, fn func(it *wsItem) error) (wsItem, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.f.Items {
		if w.f.Items[i].ID == id {
			next := w.f.Items[i]
			if err := fn(&next); err != nil {
				return wsItem{}, err
			}
			old := w.f.Items[i]
			w.f.Items[i] = next
			if err := w.saveLocked(); err != nil {
				w.f.Items[i] = old
				return wsItem{}, err
			}
			return next, nil
		}
	}
	return wsItem{}, Errf(CodeWSUnknown, "没有这个工作区")
}

// add 加一个工作区（id 为空时生成）。
func (w *workspaces) add(it wsItem) (wsItem, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if it.ID == "" {
		it.ID = "w_" + ids.New()
	}
	w.f.Items = append(w.f.Items, it)
	if err := w.saveLocked(); err != nil {
		w.f.Items = w.f.Items[:len(w.f.Items)-1]
		return wsItem{}, err
	}
	return it, nil
}

// remove 从列表移除。
func (w *workspaces) remove(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, it := range w.f.Items {
		if it.ID == id {
			old := append([]wsItem(nil), w.f.Items...)
			oldActive := w.f.Active
			w.f.Items = append(w.f.Items[:i:i], w.f.Items[i+1:]...)
			if w.f.Active == id {
				w.f.Active = ""
				if len(w.f.Items) > 0 {
					w.f.Active = w.f.Items[0].ID
				}
			}
			if err := w.saveLocked(); err != nil {
				w.f.Items, w.f.Active = old, oldActive
				return err
			}
			return nil
		}
	}
	return Errf(CodeWSUnknown, "没有这个工作区")
}

// setActive 设当前工作区并更新打开时间。
func (w *workspaces) setActive(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	found := false
	for i := range w.f.Items {
		if w.f.Items[i].ID == id {
			w.f.Items[i].OpenedAt = time.Now().UnixMilli()
			found = true
		}
	}
	if !found {
		return Errf(CodeWSUnknown, "没有这个工作区")
	}
	w.f.Active = id
	return w.saveLocked()
}

// samePath 比较两个本机路径（macOS、Windows 默认不区分大小写）。
func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
