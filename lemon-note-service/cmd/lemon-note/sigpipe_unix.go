//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// ignoreSIGPIPE 界面进程退出后再写标准输出会收到 SIGPIPE；接住它，让写操作返回 EPIPE，核心走正常的退出流程
// （刷投影、写快照、关引擎），而不是被信号直接杀掉。
func ignoreSIGPIPE() { signal.Notify(make(chan<- os.Signal, 1), syscall.SIGPIPE) }
