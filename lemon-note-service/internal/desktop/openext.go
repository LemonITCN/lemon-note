package desktop

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// 在文件管理器里显示、用系统默认程序打开（ws.reveal / ws.open_external）。不经 shell，路径作为单独的参数传。

func revealInFileManager(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", "-R", path).Start()
	case "windows":
		return exec.Command("explorer.exe", "/select,", path).Start()
	default:
		// freedesktop 文件管理器接口（Nautilus、Dolphin、Nemo 等都实现），没有时退回打开所在文件夹
		uri := "file://" + filepath.ToSlash(path)
		if err := exec.Command("dbus-send", "--session", "--dest=org.freedesktop.FileManager1", "--type=method_call",
			"/org/freedesktop/FileManager1", "org.freedesktop.FileManager1.ShowItems", "array:string:"+uri, "string:").Run(); err == nil {
			return nil
		}
		dir := path
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			dir = filepath.Dir(path)
		}
		return exec.Command("xdg-open", dir).Start()
	}
}

func openWithDefault(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", path).Start()
	case "windows":
		return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", path).Start()
	case "linux", "freebsd", "openbsd", "netbsd":
		return exec.Command("xdg-open", path).Start()
	}
	return errors.New("这个系统不支持用默认程序打开")
}
