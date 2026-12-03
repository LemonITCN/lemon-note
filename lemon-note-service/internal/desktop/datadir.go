package desktop

import (
	"os"
	"path/filepath"
	"runtime"
)

// DefaultDataDir 客户端数据目录（docs/desktop.md §3.3），与同机的 Lemon Note 服务端分开。
func DefaultDataDir() string {
	switch runtime.GOOS {
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Application Support", "LemonNoteDesktop")
		}
	case "windows":
		if p := os.Getenv("LOCALAPPDATA"); p != "" {
			return filepath.Join(p, "LemonNoteDesktop")
		}
		if p, err := os.UserConfigDir(); err == nil {
			return filepath.Join(p, "LemonNoteDesktop")
		}
	default:
		if x := os.Getenv("XDG_DATA_HOME"); x != "" && filepath.IsAbs(x) {
			return filepath.Join(x, "lemon-note-desktop")
		}
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, ".local", "share", "lemon-note-desktop")
		}
	}
	return "lemon-note-desktop-data"
}

// DefaultCacheDir 客户端缓存目录（§3.3）：引擎工作库、全文索引、绘制缓存，可随时删除。
// 数据目录不是默认位置时（测试、--data 指定），缓存放在数据目录下的 cache/，互不干扰。
func DefaultCacheDir(dataDir string) string {
	if dataDir != "" && filepath.Clean(dataDir) != filepath.Clean(DefaultDataDir()) {
		return filepath.Join(dataDir, "cache")
	}
	switch runtime.GOOS {
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Caches", "LemonNoteDesktop")
		}
	case "windows":
		if p := os.Getenv("LOCALAPPDATA"); p != "" {
			return filepath.Join(p, "LemonNoteDesktop", "cache")
		}
	default:
		if x := os.Getenv("XDG_CACHE_HOME"); x != "" && filepath.IsAbs(x) {
			return filepath.Join(x, "lemon-note-desktop")
		}
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, ".cache", "lemon-note-desktop")
		}
	}
	return filepath.Join(dataDir, "cache")
}

// 数据目录布局（§3.3）：
//
//	client.json        客户端设置、窗口与标签布局、最近打开的仓库
//	workspaces.json    工作区列表
//	secrets/           设备令牌等（0600；Windows 再用 DPAPI 加密主密钥）
//	replicas/<ws>/     按需缓存模式的副本引擎数据目录
//	logs/              核心日志
//	desktop.lock       单实例锁
const (
	clientFileName     = "client.json"
	workspacesFileName = "workspaces.json"
	secretsDirName     = "secrets"
	replicasDirName    = "replicas"
	logsDirName        = "logs"
	lockName           = "desktop.lock"
)

// writeFileAtomic 写同目录临时文件再改名：失败不留半截文件。
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "~$"+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}
