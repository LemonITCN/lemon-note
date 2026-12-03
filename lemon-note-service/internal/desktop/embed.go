package desktop

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

// 与传输无关的入口（docs/desktop.md §4.1、§19.2）：桌面用标准输入输出（Run），移动端在应用进程内
// 用 Embedded（gomobile 绑定的 mobile/mobilecore 包装它）。消息都是 §4 的一行一条 JSON，格式完全相同。

// Embedded 是在宿主进程里运行的核心：Send 送一行请求，onLine 收到一行响应或事件。
type Embedded struct {
	inW    *io.PipeWriter
	done   chan error
	once   sync.Once
	cancel context.CancelFunc
}

// lineSink 把核心写出的字节流按行交给回调（核心每条消息整行写出并刷新）。
type lineSink struct {
	mu  sync.Mutex
	buf []byte
	fn  func(line string)
}

func (s *lineSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.buf = append(s.buf, p...)
	var lines []string
	for {
		i := bytes.IndexByte(s.buf, '\n')
		if i < 0 {
			break
		}
		lines = append(lines, string(s.buf[:i]))
		s.buf = s.buf[i+1:]
	}
	if len(s.buf) == 0 {
		s.buf = nil
	}
	s.mu.Unlock()
	for _, l := range lines {
		s.fn(l)
	}
	return len(p), nil
}

// StartEmbedded 在后台启动一个核心。opts.In / opts.Out 由这里提供，调用方不要填。
// onLine 在核心的协程里调用，宿主要尽快返回（需要切到主线程时自己转发）。
func StartEmbedded(opts Options, onLine func(line string)) (*Embedded, error) {
	if onLine == nil {
		return nil, errors.New("缺少消息回调")
	}
	inR, inW := io.Pipe()
	opts.In = inR
	opts.Out = &lineSink{fn: onLine}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Embedded{inW: inW, done: make(chan error, 1), cancel: cancel}
	go func() {
		err := Run(ctx, opts)
		_ = inR.Close()
		e.done <- err
	}()
	return e, nil
}

// Send 送一行请求（末尾的换行可有可无）。核心已退出时返回错误。
func (e *Embedded) Send(line string) error {
	b := []byte(line)
	if len(b) == 0 || b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	_, err := e.inW.Write(b)
	return err
}

// Stop 让核心正常退出（刷外箱、关引擎），最多等 timeout。
func (e *Embedded) Stop(timeout time.Duration) error {
	var err error
	e.once.Do(func() {
		_ = e.inW.Close()
		select {
		case err = <-e.done:
		case <-time.After(timeout):
			e.cancel()
			err = errors.New("核心没有在限定时间内退出")
		}
	})
	return err
}
