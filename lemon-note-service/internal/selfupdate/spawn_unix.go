//go:build unix

package selfupdate

import (
	"os/exec"
	"syscall"
)

// SpawnDetached 启动一个不随本进程退出的子进程（新会话，不接本进程的标准输入输出）。
// 客户端用它启动替换程序与重新打开界面。
func SpawnDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
