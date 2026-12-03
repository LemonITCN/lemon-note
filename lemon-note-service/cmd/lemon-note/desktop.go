package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/signal"
	"syscall"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop"
)

// runDesktop 原生客户端的公共核心：lemon-note desktop --rpc stdio [--data 目录] [--lang zh-CN|en] [--selftest]
// 由界面拉起，经标准输入输出通信（docs/desktop.md §3.1、§4）。
func runDesktop(args []string) error {
	fs := flag.NewFlagSet("desktop", flag.ContinueOnError)
	rpc := fs.String("rpc", "", "通信方式，目前只有 stdio")
	data := fs.String("data", "", "客户端数据目录（默认 macOS ~/Library/Application Support/LemonNoteDesktop，Windows %LOCALAPPDATA%\\LemonNoteDesktop，Linux ~/.local/share/lemon-note-desktop）")
	cache := fs.String("cache", "", "客户端缓存目录（默认按平台）")
	lang := fs.String("lang", "", "界面语言 zh-CN | en")
	selftest := fs.Bool("selftest", false, "在临时目录里跑一遍 RPC 全部方法的冒烟测试后退出")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *selftest {
		return desktop.SelfTest(context.Background(), os.Stderr, desktopMethods())
	}
	if *rpc != "stdio" {
		return errors.New("用法：lemon-note desktop --rpc stdio [--data 目录] [--lang zh-CN|en] | --selftest")
	}
	// 标准输出只走协议：协议用原来的标准输出，之后任何代码误写标准输出的内容都改去标准错误
	proto := os.Stdout
	os.Stdout = os.Stderr
	ignoreSIGPIPE()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	opts := desktop.Options{DataDir: *data, CacheDir: *cache, Lang: *lang, In: os.Stdin, Out: proto, Stderr: os.Stderr, Methods: desktopMethods()}
	return desktop.Run(ctx, opts)
}

// desktopMethods 公共引擎（render.*、code.tokens、edit.*、md.*）注入的方法；各模块合并后在这里接上。
func desktopMethods() map[string]desktop.Handler {
	m := map[string]desktop.Handler{}
	for name, h := range desktop.BuiltinEngineMethods() {
		m[name] = h
	}
	return m
}
