package sync

import (
	"encoding/json"
	gosync "sync"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/realtime"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// onCommit 把提交里同步表的变化通知给客户端同步引擎的连接：
//   - sync.poke：有新变化，客户端去拉（只发给能看到其中至少一行的连接）；
//   - crdt：块的 CRDT 直推给打开了该页面的客户端（低延迟，客户端合并后照常从拉取里再收一次，幂等）。
func (s *Service) onCommit(c store.Commit) {
	type touched struct{ space, page string }
	var rows []touched
	type crdtMsg struct {
		page, block, crdt string
		seq               int64
	}
	var crdts []crdtMsg
	for _, op := range c.Ops {
		t, ok := store.TableByName(op.T)
		if !ok || !t.Synced || op.T == "page_versions" {
			continue
		}
		space, page := store.RowScope(op.T, op.Row)
		rows = append(rows, touched{space, page})
		if op.T == "blocks" && op.O == "put" {
			if cr, _ := op.Row["crdt"].(string); cr != "" {
				crdts = append(crdts, crdtMsg{page: page, block: op.ID, crdt: cr, seq: i64(op.Row["seq"])})
			}
		}
	}
	if len(rows) == 0 {
		return
	}
	poke, _ := json.Marshal(realtime.Message{Type: "sync.poke", Data: map[string]any{"cursor": cursor{epoch: s.curEpoch(), sseq: c.Seq}.String()}})
	type target struct {
		conn *realtime.Conn
		user string
	}
	var targets []target
	s.Hub.ForEach(func(conn *realtime.Conn) {
		if conn.Flag("sync") {
			targets = append(targets, target{conn, conn.UserID})
		}
	})
	if len(targets) == 0 {
		return
	}
	for _, tg := range targets {
		see := false
		for _, r := range rows {
			if r.page != "" {
				if s.Cat.CanRead(tg.user, r.page) {
					see = true
				}
			} else if r.space == "user:"+tg.user || r.space == "users" {
				see = true
			} else if r.space != "" && r.space != "system" && s.Cat.SpaceRole(tg.user, r.space) != model.RoleNone {
				see = true
			}
			if see {
				break
			}
		}
		if see {
			tg.conn.SendRaw(poke)
		}
		if tg.conn.ID == c.Origin {
			continue
		}
		for _, m := range crdts {
			if tg.conn.Subscribed("page:"+m.page) && s.Cat.CanRead(tg.user, m.page) {
				tg.conn.Send(realtime.Message{Type: "crdt", Data: map[string]any{"page": m.page, "block": m.block, "delta": m.crdt, "seq": m.seq}})
			}
		}
	}
}

// ---------- 在线状态（desktop.md §9.5） ----------

// 在线状态不落库：客户端打开页面时发 {type:"presence", data:{page, state:{block, anchor, head, color, name}}}，
// 服务器转发给同页面的其他连接；state 为 null 表示离开；30 秒没有更新视为离开。
// 客户端发出第一条某页面的在线状态时，服务器回一条 presence.list 告诉它当前页面上已有的人。
type presenceEntry struct {
	conn  *realtime.Conn
	user  string
	page  string
	state json.RawMessage
	at    time.Time
}

type presenceHub struct {
	s    *Service
	mu   gosync.Mutex
	by   map[string]*presenceEntry // conn id → 当前页面的在线状态
	quit chan struct{}
	once gosync.Once
}

// PresenceTimeout 多久没有更新视为离开。
const PresenceTimeout = 30 * time.Second

func newPresenceHub(s *Service) *presenceHub {
	p := &presenceHub{s: s, by: map[string]*presenceEntry{}, quit: make(chan struct{})}
	go p.sweep()
	return p
}

func (p *presenceHub) stop() { p.once.Do(func() { close(p.quit) }) }

func (p *presenceHub) sweep() {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-p.quit:
			return
		case <-t.C:
			var gone []*presenceEntry
			p.mu.Lock()
			for id, e := range p.by {
				if time.Since(e.at) > PresenceTimeout {
					gone = append(gone, e)
					delete(p.by, id)
				}
			}
			p.mu.Unlock()
			for _, e := range gone {
				p.broadcast(e.conn, e.user, e.page, nil)
			}
		}
	}
}

func (p *presenceHub) userInfo(uid string) map[string]any {
	u, _ := p.s.Cat.User(uid)
	return map[string]any{"id": uid, "name": u.DisplayName, "username": u.Username, "avatar": u.Avatar}
}

func (p *presenceHub) broadcast(from *realtime.Conn, uid, page string, state json.RawMessage) {
	msg, _ := json.Marshal(realtime.Message{Type: "presence", Data: map[string]any{"page": page, "conn": from.ID, "user": p.userInfo(uid), "state": state}})
	p.s.Hub.ForEach(func(c *realtime.Conn) {
		if c.ID != from.ID && c.Subscribed("page:"+page) && p.s.Cat.CanRead(c.UserID, page) {
			c.SendRaw(msg)
		}
	})
}

func (p *presenceHub) onMessage(c *realtime.Conn, data []byte) {
	var in struct {
		Page  string          `json:"page"`
		State json.RawMessage `json:"state"`
	}
	if json.Unmarshal(data, &in) != nil || in.Page == "" || len(data) > 8<<10 {
		return
	}
	leaving := len(in.State) == 0 || string(in.State) == "null"
	if !leaving && !p.s.Cat.CanRead(c.UserID, in.Page) {
		return
	}
	p.mu.Lock()
	prev := p.by[c.ID]
	if leaving {
		delete(p.by, c.ID)
	} else {
		p.by[c.ID] = &presenceEntry{conn: c, user: c.UserID, page: in.Page, state: in.State, at: time.Now()}
	}
	var peers []map[string]any
	first := !leaving && (prev == nil || prev.page != in.Page)
	if first {
		for _, e := range p.by {
			if e.page == in.Page && e.conn.ID != c.ID {
				peers = append(peers, map[string]any{"conn": e.conn.ID, "user": p.userInfo(e.user), "state": e.state})
			}
		}
	}
	p.mu.Unlock()
	if prev != nil && prev.page != in.Page {
		p.broadcast(c, c.UserID, prev.page, nil)
	}
	if first {
		if peers == nil {
			peers = []map[string]any{}
		}
		c.Send(realtime.Message{Type: "presence.list", Data: map[string]any{"page": in.Page, "peers": peers}})
	}
	if leaving {
		if prev != nil {
			p.broadcast(c, c.UserID, prev.page, nil)
		}
		return
	}
	p.broadcast(c, c.UserID, in.Page, in.State)
}

func (p *presenceHub) connClosed(c *realtime.Conn) {
	p.mu.Lock()
	e := p.by[c.ID]
	delete(p.by, c.ID)
	p.mu.Unlock()
	if e != nil {
		p.broadcast(c, e.user, e.page, nil)
	}
}
