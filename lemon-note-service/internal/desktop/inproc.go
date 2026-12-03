package desktop

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// inprocTransport 把 HTTP 请求直接交给本机内核的处理器（进程内调用，不经网络），响应体经管道流式返回：
// 普通 JSON、文件下载与 SSE 都能用同一套客户端代码处理，本机与远程在调用方没有区别。
type inprocTransport struct {
	handler http.Handler
	// gate 引擎关闭时先关门、等进行中的请求做完（不为空时）
	gate *engineGate
	// host 请求的 Host（对外服务在运行时用它的地址，接口里按请求推断的链接才有意义）；https 对应对外服务是否用 TLS
	host func() (host string, https bool)
}

func (t *inprocTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	if t.gate != nil && !t.gate.enter() {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, errEngineClosed
	}
	r := req.Clone(req.Context())
	r.RemoteAddr = "local"
	r.RequestURI = r.URL.RequestURI()
	r.Proto, r.ProtoMajor, r.ProtoMinor = "HTTP/1.1", 1, 1
	if r.Body == nil {
		r.Body = http.NoBody
	}
	host, https := "localhost", false
	if t.host != nil {
		host, https = t.host()
	}
	r.Host = host
	if https {
		r.TLS = &tls.ConnectionState{HandshakeComplete: true}
	}
	pr, pw := io.Pipe()
	w := &pipeResponseWriter{header: http.Header{}, pw: pw, ready: make(chan struct{})}
	go func() {
		if t.gate != nil {
			defer t.gate.leave()
		}
		defer func() {
			if v := recover(); v != nil {
				// 处理器中途放弃（例如下载写到一半出错时 panic(http.ErrAbortHandler)）：让读的一方拿到错误，不当成正常结束
				w.markReady(500)
				if v == http.ErrAbortHandler {
					_ = pw.CloseWithError(errors.New("服务端中断了响应"))
				} else {
					_ = pw.CloseWithError(fmt.Errorf("服务端处理崩溃：%v", v))
				}
				return
			}
			w.markReady(200)
			if err := r.Context().Err(); err != nil {
				// 请求被取消时处理器可能直接返回：别让读的一方当成完整的响应
				_ = pw.CloseWithError(err)
				return
			}
			_ = pw.Close()
		}()
		t.handler.ServeHTTP(w, r)
	}()
	<-w.ready
	resp := &http.Response{
		Status:        fmt.Sprintf("%d %s", w.status, http.StatusText(w.status)),
		StatusCode:    w.status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        w.sent,
		Body:          pr,
		ContentLength: -1,
		Request:       req,
	}
	return resp, nil
}

// pipeResponseWriter 是进程内调用的 ResponseWriter：头写定后通知 RoundTrip 返回，正文写进管道。
type pipeResponseWriter struct {
	header http.Header
	sent   http.Header
	pw     *io.PipeWriter
	status int
	once   sync.Once
	ready  chan struct{}
}

func (w *pipeResponseWriter) Header() http.Header { return w.header }

func (w *pipeResponseWriter) markReady(status int) {
	w.once.Do(func() {
		w.status = status
		w.sent = w.header.Clone()
		close(w.ready)
	})
}

func (w *pipeResponseWriter) WriteHeader(status int) {
	if status < 200 && status != http.StatusSwitchingProtocols {
		return // 1xx 信息响应忽略
	}
	w.markReady(status)
}

func (w *pipeResponseWriter) Write(p []byte) (int, error) {
	w.markReady(200)
	return w.pw.Write(p)
}

// Flush SSE 需要（管道写入本来就是直达）。
func (w *pipeResponseWriter) Flush() {}

// errEngineClosed 请求到达时引擎正在关闭（engineDo 转成 ws_closed，界面重试时会重新打开引擎）。
var errEngineClosed = errors.New("工作区的引擎正在关闭")

// engineGate 记录进行中的进程内请求。关闭引擎时先 shut：不再接新请求，等已经进来的处理完
// （处理器写库要在统计外箱、停引擎之前结束，否则会漏记外箱条数，§5.2）。
type engineGate struct {
	mu     sync.Mutex
	n      int
	closed bool
	idle   chan struct{}
}

func (g *engineGate) enter() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	g.n++
	return true
}

func (g *engineGate) leave() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.n--
	if g.n == 0 && g.idle != nil {
		close(g.idle)
		g.idle = nil
	}
}

// busy 还有进行中的请求（例如 agent.watch 的事件流）：空闲关闭跳过这样的引擎。
func (g *engineGate) busy() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.n > 0
}

// shut 关门并等进行中的请求结束，最多等 timeout（读者一直不读完的流式响应不能把关闭卡死）。
func (g *engineGate) shut(timeout time.Duration) {
	g.mu.Lock()
	g.closed = true
	if g.n == 0 {
		g.mu.Unlock()
		return
	}
	if g.idle == nil {
		g.idle = make(chan struct{})
	}
	ch := g.idle
	g.mu.Unlock()
	select {
	case <-ch:
	case <-time.After(timeout):
	}
}
