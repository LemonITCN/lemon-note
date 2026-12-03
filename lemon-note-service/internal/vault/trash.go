package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MoveToTrash 把文件或文件夹移进系统回收站（§7.2）：
//   - macOS：移进该卷的回收站（主卷 ~/.Trash，其他卷 <卷根>/.Trashes/<uid>），重名加序号；不用 cgo，也不调用 Finder 自动化；
//   - Windows：SHFileOperationW（FOF_ALLOWUNDO）；
//   - Linux：按 freedesktop 回收站规范写 ~/.local/share/Trash/{files,info}（其他卷写 <卷根>/.Trash-<uid>）。
func MoveToTrash(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(abs); err != nil {
		return err
	}
	return moveToTrash(abs)
}

// trashName 回收站里没被占用的名字：name、name 2、name 3 …（扩展名保留）。
func trashName(dir, name string) string {
	if _, err := os.Lstat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 2; ; i++ {
		c := fmt.Sprintf("%s %d%s", stem, i, ext)
		if _, err := os.Lstat(filepath.Join(dir, c)); errors.Is(err, os.ErrNotExist) {
			return c
		}
	}
}
