package vault

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func moveToTrash(abs string) error {
	home, _ := os.UserHomeDir()
	var dir string
	if sameDevice(abs, home) {
		dir = filepath.Join(home, ".Trash")
	} else {
		root := volumeRoot(abs)
		dir = filepath.Join(root, ".Trashes", strconv.Itoa(os.Getuid()))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	dst := filepath.Join(dir, trashName(dir, filepath.Base(abs)))
	if err := os.Rename(abs, dst); err != nil {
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

// volumeRoot 往上找到设备号变化的地方（挂载点）。
func volumeRoot(p string) string {
	d, ok := devOf(p)
	if !ok {
		return filepath.Dir(p)
	}
	cur := p
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur
		}
		if pd, ok := devOf(parent); !ok || pd != d {
			return cur
		}
		if strings.Count(parent, string(filepath.Separator)) == 0 {
			return parent
		}
		cur = parent
	}
}
