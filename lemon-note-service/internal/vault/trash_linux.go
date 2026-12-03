//go:build linux || freebsd || openbsd || netbsd

package vault

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/datadir"
)

func moveToTrash(abs string) error {
	home, _ := os.UserHomeDir()
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	trash := filepath.Join(dataHome, "Trash")
	origPath := abs
	if !sameDevice(abs, dataHome) && !sameDevice(abs, home) {
		root := volumeRoot(abs)
		trash = filepath.Join(root, ".Trash-"+strconv.Itoa(os.Getuid()))
		if rel, err := filepath.Rel(root, abs); err == nil {
			origPath = rel
		}
	}
	filesDir, infoDir := filepath.Join(trash, "files"), filepath.Join(trash, "info")
	if err := os.MkdirAll(filesDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(infoDir, 0o700); err != nil {
		return err
	}
	name := trashName(filesDir, filepath.Base(abs))
	for {
		if _, err := os.Lstat(filepath.Join(infoDir, name+".trashinfo")); err != nil {
			break
		}
		name = trashName(filesDir, name+"_")
	}
	u := (&url.URL{Path: origPath}).EscapedPath()
	info := fmt.Sprintf("[Trash Info]\nPath=%s\nDeletionDate=%s\n", u, time.Now().Format("2006-01-02T15:04:05"))
	if err := datadir.WriteFileAtomic(filepath.Join(infoDir, name+".trashinfo"), []byte(info), 0o600); err != nil {
		return err
	}
	if err := os.Rename(abs, filepath.Join(filesDir, name)); err != nil {
		_ = os.Remove(filepath.Join(infoDir, name+".trashinfo"))
		return fmt.Errorf("移到回收站失败：%w", err)
	}
	return nil
}

func devOf(p string) (uint64, bool) {
	var st syscall.Stat_t
	if err := syscall.Stat(p, &st); err != nil {
		return 0, false
	}
	return uint64(st.Dev), true
}

func sameDevice(a, b string) bool {
	da, ok1 := devOf(a)
	db, ok2 := devOf(b)
	return ok1 && ok2 && da == db
}

func volumeRoot(p string) string {
	d, ok := devOf(p)
	if !ok {
		return filepath.Dir(p)
	}
	cur := p
	for {
		parent := filepath.Dir(cur)
		if parent == cur || strings.TrimSpace(parent) == "" {
			return cur
		}
		if pd, ok := devOf(parent); !ok || pd != d {
			return cur
		}
		cur = parent
	}
}
