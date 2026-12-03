//go:build !darwin

package desktop

import (
	"errors"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/selfupdate"
)

func (h *updateHelper) installApp() error {
	return errors.New("LemonNote.app 只能在 macOS 上安装")
}

// relaunchApp 重新打开 Lemon Note（界面程序或 AppImage 独立启动，不随替换程序退出）。
func relaunchApp(kind, p string) error { return selfupdate.SpawnDetached(p) }
