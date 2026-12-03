package selfupdate

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// SpawnDetached 启动一个不随本进程退出的子进程（不挂控制台、独立进程组，能脱离作业对象时脱离）。
// 客户端用它启动替换程序与重新打开界面。
func SpawnDetached(exe string, args ...string) error {
	start := func(flags uint32) error {
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, HideWindow: true}
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	base := uint32(windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP)
	if err := start(base | windows.CREATE_BREAKAWAY_FROM_JOB); err == nil {
		return nil
	}
	return start(base)
}
