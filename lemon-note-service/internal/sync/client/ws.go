package client

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	lnsync "github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync"
	"github.com/coder/websocket"
)

// wsConn 是到服务器的实时连接：收 sync.poke（去拉）、crdt（块 CRDT 直推）、presence；发 presence 与页面订阅。
type wsConn struct {
	s      *Syncer
	c      *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
}

func (s *Syncer) currentWS() *wsConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ws
}

func (s *Syncer) wsURL() string {
	u := strings.TrimRight(s.cfg.BaseURL, "/") + "/api/ws"
	if strings.HasPrefix(u, "https://") {
		return "wss://" + strings.TrimPrefix(u, "https://")
	}
	return "ws://" + strings.TrimPrefix(u, "http://")
}

// startWS 在后台建立实时连接；断开后由主循环下一轮再建。
func (s *Syncer) startWS() {
	s.mu.Lock()
	if s.ws != nil || s.closed || s.paused {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	w := &wsConn{s: s, ctx: ctx, cancel: cancel}
	s.ws = w
	tok := s.cfg.Token
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			cancel()
			s.mu.Lock()
			if s.ws == w {
				s.ws = nil
				s.connID = ""
			}
			s.mu.Unlock()
			s.kick() // 断开：主循环重新判断在线状态并重连
		}()
		dctx, dcancel := context.WithTimeout(ctx, 20*time.Second)
		h := http.Header{}
		h.Set("Authorization", "Bearer "+tok)
		h.Set("User-Agent", s.userAgent())
		c, _, err := websocket.Dial(dctx, s.wsURL(), &websocket.DialOptions{HTTPClient: s.cfg.HTTPClient, HTTPHeader: h})
		dcancel()
		if err != nil {
			return
		}
		c.SetReadLimit(64 << 20)
		w.mu.Lock()
		w.c = c
		w.mu.Unlock()
		defer c.CloseNow()
		w.send(map[string]any{"type": "sync.sub"})
		s.mu.Lock()
		pages := make([]string, 0, len(s.watched))
		for p := range s.watched {
			pages = append(pages, p)
		}
		s.mu.Unlock()
		for _, p := range pages {
			w.send(map[string]any{"type": "sub", "channel": "page:" + p})
		}
		go func() {
			t := time.NewTicker(25 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					pctx, pc := context.WithTimeout(ctx, 10*time.Second)
					err := c.Ping(pctx)
					pc()
					if err != nil {
						cancel()
						return
					}
				}
			}
		}()
		for {
			_, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			s.onWSMessage(data)
		}
	}()
}

func (w *wsConn) send(v any) {
	w.mu.Lock()
	c := w.c
	w.mu.Unlock()
	if c == nil {
		return
	}
	b, _ := json.Marshal(v)
	ctx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
	defer cancel()
	_ = c.Write(ctx, websocket.MessageText, b)
}

func (w *wsConn) close() {
	w.cancel()
	w.mu.Lock()
	c := w.c
	w.mu.Unlock()
	if c != nil {
		c.Close(websocket.StatusNormalClosure, "")
	}
}

func (s *Syncer) onWSMessage(data []byte) {
	var m struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(data, &m) != nil {
		return
	}
	switch m.Type {
	case "hello":
		var h struct {
			ConnID string `json:"conn_id"`
		}
		_ = json.Unmarshal(m.Data, &h)
		s.mu.Lock()
		s.connID = h.ConnID
		s.mu.Unlock()
	case "sync.poke":
		s.kick()
	case "crdt":
		var c struct {
			Page  string `json:"page"`
			Block string `json:"block"`
			Delta string `json:"delta"`
			Seq   int64  `json:"seq"`
		}
		if json.Unmarshal(m.Data, &c) == nil {
			s.applyCRDTPush(c.Page, c.Block, c.Delta, c.Seq)
		}
	case "presence", "presence.list":
		var v any
		_ = json.Unmarshal(m.Data, &v)
		s.emit(m.Type, v)
	case "pong":
	default:
		// 其他实时消息（client_tool、notifications、page、comments 等）原样交给核心（以 ws.event 转给界面）
		var v any
		_ = json.Unmarshal(m.Data, &v)
		s.emit("ws:"+m.Type, v)
	}
}

// ConnID 到服务器的实时连接 id（hello 给的；填进直连请求的 X-Lemon-Conn，智能体的界面工具才能找到这条连接）。
func (s *Syncer) ConnID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connID
}

// SendWS 经实时连接发一条消息（核心转发界面的 ws.send：client_tool_result、sub / unsub 等）。
func (s *Syncer) SendWS(msg any) bool {
	w := s.currentWS()
	if w == nil {
		return false
	}
	w.send(msg)
	return true
}

// applyCRDTPush 合并服务器直推的块 CRDT（只合并本地已有的块；新块等拉取）。
func (s *Syncer) applyCRDTPush(page, block, delta string, seq int64) {
	if delta == "" || store.Codec() == nil {
		s.kick()
		return
	}
	applied := false
	_, err := s.st.Write(s.ctx, "sync", func(tx *store.Tx) error {
		tx.SetOrigin("sync")
		if _, ok, err := tx.LoadRow("blocks", block); err != nil || !ok {
			return err
		}
		ch := lnsync.Change{T: "blocks", ID: block, CRDT: delta, Row: map[string]any{"seq": seq}}
		plan, err := lnsync.MakePlan(tx, ch, false)
		if err != nil {
			return err
		}
		applied = plan.Action == lnsync.ActPut
		return plan.Apply(tx)
	})
	if err != nil {
		s.cfg.Log.Warn("合并块直推失败", "block", block, "err", err)
		s.kick()
		return
	}
	if applied {
		s.emit("merged", []map[string]any{{"page": page, "block": block}})
	}
}

// Watch 订阅页面（打开页面时调用）：接收该页面块的 CRDT 直推与在线状态。
func (s *Syncer) Watch(page string) {
	s.mu.Lock()
	s.watched[page] = true
	w := s.ws
	s.mu.Unlock()
	if w != nil {
		w.send(map[string]any{"type": "sub", "channel": "page:" + page})
	}
}

// Unwatch 取消订阅页面（关闭页面时调用），同时发「离开」。
func (s *Syncer) Unwatch(page string) {
	s.mu.Lock()
	delete(s.watched, page)
	w := s.ws
	s.mu.Unlock()
	if w != nil {
		w.send(map[string]any{"type": "presence", "data": map[string]any{"page": page, "state": nil}})
		w.send(map[string]any{"type": "unsub", "channel": "page:" + page})
	}
}

// SendPresence 发自己在页面上的在线状态（§9.5）：state 为 {block, anchor, head, color, name}，nil 表示离开。
func (s *Syncer) SendPresence(page string, state any) {
	if w := s.currentWS(); w != nil {
		w.send(map[string]any{"type": "presence", "data": map[string]any{"page": page, "state": state}})
	}
}

// Online 表示当前能连上服务器。
func (s *Syncer) Online() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.online
}
