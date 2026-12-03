//go:build !unix && !windows

package selfupdate

import "errors"

// SpawnDetached 当前系统不支持。
func SpawnDetached(string, ...string) error {
	return errors.New("当前系统不支持启动独立进程，请手动重新打开 Lemon Note")
}
