package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/files"
)

// 实时消息、智能体运行事件与导出保存（docs/desktop.md §19.5 iOS 约定，桌面同样可用）。
//
// 对应关系：ws.sub {channel: "page:<id>"} 等同 page.open，ws.unsub 等同 page.close；ws.send 的 presence 等同 presence.send。

// ws.sub {ws, channel} → {}：订阅实时频道（目前只有 page:<id>）。本地仓库的引擎消息本来就全部推给界面，这里只对云端工作区订阅服务器的块直推与在线状态。
func (c *Core) mWSSub(ctx context.Context, p json.RawMessage) (any, error) { return c.wsSub(p, true) }

// ws.unsub {ws, channel} → {}
func (c *Core) mWSUnsub(ctx context.Context, p json.RawMessage) (any, error) {
	return c.wsSub(p, false)
}

func (c *Core) wsSub(p json.RawMessage, on bool) (any, error) {
	var in struct {
		WS      string `json:"ws"`
		Channel string `json:"channel"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	page, ok := strings.CutPrefix(in.Channel, "page:")
	if !ok || page == "" {
		return nil, badRequest("channel 应为 page:<页面 id>")
	}
	if s := c.syncerOf(in.WS); s != nil {
		if on {
			s.Watch(page)
		} else {
			s.Unwatch(page)
		}
	}
	return map[string]any{}, nil
}

// ws.send {ws, msg: {type, data}} → {}：经实时连接发消息。presence 交给同步引擎（§9.5）；
// client_tool_result 等交给引擎的实时处理器（本地仓库）或服务器的实时连接（云端工作区）。
func (c *Core) mWSSend(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS  string `json:"ws"`
		Msg struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		} `json:"msg"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.Msg.Type == "" {
		return nil, badRequest("缺少 msg.type")
	}
	it, ok := c.ws.get(in.WS)
	if !ok {
		return nil, Errf(CodeWSUnknown, "没有这个工作区")
	}
	if in.Msg.Type == "presence" {
		var d struct {
			Page  string          `json:"page"`
			State json.RawMessage `json:"state"`
		}
		_ = json.Unmarshal(in.Msg.Data, &d)
		if s := c.syncerOf(in.WS); s != nil && d.Page != "" {
			var st any
			_ = json.Unmarshal(d.State, &st)
			s.SendPresence(d.Page, st)
		}
		return map[string]any{}, nil
	}
	// 本地仓库：交给引擎的实时处理器（同网页版经 WebSocket 发来的消息）
	if it.Kind == wsVault {
		s, err := c.openVaultEngine(ctx, it, false)
		if err != nil {
			return nil, err
		}
		svc := s.a.Services()
		if h := svc.Web.WSHandlers[in.Msg.Type]; h != nil {
			if conn := svc.Hub.Conn(s.connID); conn != nil {
				h(conn, in.Msg.Data)
			}
		}
		return map[string]any{}, nil
	}
	s := c.syncerOf(in.WS)
	if s == nil || !s.SendWS(map[string]any{"type": in.Msg.Type, "data": in.Msg.Data}) {
		return nil, Errf(CodeServerOffline, "实时连接没有建立")
	}
	return map[string]any{}, nil
}

// ---------- agent.watch ----------

type agentWatch struct {
	cancel context.CancelFunc
}

var (
	agentMu      sync.Mutex
	agentWatches = map[string]*agentWatch{} // ws + run → 订阅
)

// agent.watch {ws, run_id, after?} → {}：订阅智能体一次运行的事件（同网页版 SSE /api/agent/runs/{id}/events），从 after 之后补发再实时推；
// 事件经 ws.event 推送：msg = {type: "run_event", data: {run_id, seq, type, data}}；运行结束后推 {type: "run_event", data: {run_id, type: "watch_end"}}。
func (c *Core) mAgentWatch(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS    string `json:"ws"`
		RunID string `json:"run_id"`
		After int64  `json:"after"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.RunID == "" {
		return nil, badRequest("缺少 run_id")
	}
	key := in.WS + "\x00" + in.RunID
	agentMu.Lock()
	if old := agentWatches[key]; old != nil {
		old.cancel()
	}
	wctx, cancel := context.WithCancel(context.Background())
	agentWatches[key] = &agentWatch{cancel: cancel}
	agentMu.Unlock()
	q := url.Values{}
	q.Set("after", strconv.FormatInt(in.After, 10))
	call := &apiCall{method: "GET", path: "/api/agent/runs/" + url.PathEscape(in.RunID) + "/events", query: q, headers: map[string]string{"Accept": "text/event-stream"}}
	resp, err := c.wsCall(wctx, in.WS, call)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		cancel()
		return nil, httpErrorOf(resp.StatusCode, data)
	}
	go func() {
		defer resp.Body.Close()
		defer func() {
			agentMu.Lock()
			if w := agentWatches[key]; w != nil {
				delete(agentWatches, key)
			}
			agentMu.Unlock()
			cancel()
		}()
		br := bufio.NewReaderSize(resp.Body, 64<<10)
		var dataBuf strings.Builder
		for {
			line, err := br.ReadString('\n')
			line = strings.TrimRight(line, "\r\n")
			if strings.HasPrefix(line, "data:") {
				dataBuf.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			} else if line == "" && dataBuf.Len() > 0 {
				var ev map[string]any
				if json.Unmarshal([]byte(dataBuf.String()), &ev) == nil {
					ev["run_id"] = in.RunID
					c.emit("ws.event", map[string]any{"ws": in.WS, "msg": map[string]any{"type": "run_event", "data": ev}})
				}
				dataBuf.Reset()
			}
			if err != nil {
				break
			}
		}
		if wctx.Err() == nil {
			c.emit("ws.event", map[string]any{"ws": in.WS, "msg": map[string]any{"type": "run_event", "data": map[string]any{"run_id": in.RunID, "type": "watch_end"}}})
		}
	}()
	return map[string]any{}, nil
}

// agent.unwatch {ws, run_id} → {}
func (c *Core) mAgentUnwatch(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS    string `json:"ws"`
		RunID string `json:"run_id"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	agentMu.Lock()
	if w := agentWatches[in.WS+"\x00"+in.RunID]; w != nil {
		w.cancel()
		delete(agentWatches, in.WS+"\x00"+in.RunID)
	}
	agentMu.Unlock()
	return map[string]any{}, nil
}

// wsCall 按工作区类型发一个请求（本地仓库进程内，云端按 §4.3 分流）。
func (c *Core) wsCall(ctx context.Context, ws string, call *apiCall) (*httpResponse, error) {
	it, ok := c.ws.get(ws)
	if !ok {
		return nil, Errf(CodeWSUnknown, "没有这个工作区")
	}
	if it.Kind == wsVault {
		s, err := c.openVaultEngine(ctx, it, false)
		if err != nil {
			return nil, err
		}
		return c.engineDo(ctx, s, call)
	}
	return c.serverAPI(ctx, it, call, "auto")
}

// ---------- api.save ----------

// api.save {ws, path, query?, to, name?} → {path, size}：把接口的响应（导出等二进制）流式存到本机文件夹 to，
// 文件名取 name，否则取响应的 Content-Disposition；重名加「 (2)」。
func (c *Core) mAPISave(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS    string         `json:"ws"`
		Path  string         `json:"path"`
		Query map[string]any `json:"query"`
		To    string         `json:"to"`
		Name  string         `json:"name"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(in.To) {
		return nil, badRequest("to 必须是本机文件夹的绝对路径")
	}
	q, err := queryValues(in.Query)
	if err != nil {
		return nil, err
	}
	resp, err := c.wsCall(ctx, in.WS, &apiCall{method: "GET", path: in.Path, query: q, headers: map[string]string{"Accept": "*/*"}})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, httpErrorOf(resp.StatusCode, data)
	}
	name := in.Name
	if name == "" {
		name = filenameFromDisposition(resp.Header.Get("Content-Disposition"))
	}
	if name == "" {
		name = "export"
	}
	name = files.CleanName(name)
	if err := os.MkdirAll(in.To, 0o755); err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	dst := filepath.Join(in.To, name)
	if _, err := os.Lstat(dst); err == nil {
		ext := filepath.Ext(name)
		base := strings.TrimSuffix(name, ext)
		for i := 2; ; i++ {
			dst = filepath.Join(in.To, base+" ("+strconv.Itoa(i)+")"+ext)
			if _, err := os.Lstat(dst); err != nil {
				break
			}
		}
	}
	tmp := dst + ".part"
	fh, err := os.Create(tmp)
	if err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	n, err := io.Copy(fh, resp.Body)
	fh.Close()
	if err != nil {
		os.Remove(tmp)
		return nil, toRPCError(err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	return map[string]any{"path": dst, "size": n}, nil
}
