package desktop

import (
	"context"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
)

// 离线外箱（docs/desktop.md §5.2）：有外箱的云端工作区（含托管后的仓库）在线时保持引擎打开直到推完；离线时照样空闲关闭，
// 关闭时把剩下的条数记进 workspaces.json（Outbox）。outboxLoop 定期探测这些工作区的服务器，联网后在后台短暂打开引擎推送，
// 推完（且不是当前工作区）再关。

func (c *Core) syncOnline(ws string) bool {
	s := c.syncerOf(ws)
	if s == nil {
		return false
	}
	st := s.Status().State
	return st == client.StateOnline || st == client.StateSyncing
}

func (c *Core) outboxLoop() {
	defer c.bg.Done()
	t := time.NewTicker(c.opts.OutboxInterval)
	defer t.Stop()
	for {
		select {
		case <-c.stop:
			return
		case <-t.C:
		}
		c.flushClosedOutboxes()
	}
}

// flushClosedOutboxes 对引擎没开、还有外箱的工作区：服务器能连上就打开引擎推送，推完关闭。
func (c *Core) flushClosedOutboxes() {
	list, active := c.ws.list()
	for _, it := range list {
		if it.Outbox <= 0 || c.closing.Load() {
			continue
		}
		if st, _ := c.engineState(it.ID); st == engReady || st == engStarting {
			continue
		}
		if !c.serverReachable(it) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		var s *engineSlot
		var err error
		if it.Kind == wsServer {
			// 云端工作区自己的外箱（借用托管仓库之前留下的）：打开自己的副本推，推完由 retireReplica 删掉
			s, err = c.openOwnReplica(ctx, it)
		} else {
			s, _, err = c.engineFor(ctx, it.ID)
		}
		if err != nil {
			cancel()
			c.log.Info("后台推送外箱：打不开引擎", "ws", it.ID, "err", err)
			continue
		}
		if s.syncer != nil {
			_ = s.syncer.SyncNow(ctx)
		}
		cancel()
		pending := 0
		if s.syncer != nil {
			pending = s.syncer.Status().Pending
		}
		c.log.Info("后台推送外箱", "ws", it.ID, "remaining", pending)
		if _, covered := c.coverOf(it); covered && pending == 0 {
			c.closeEngine(it.ID, "outbox_flushed")
			c.retireReplica(it)
		} else if it.ID != active && pending == 0 && !c.tasks.busy(it.ID) {
			c.closeEngine(it.ID, "outbox_flushed")
		} else {
			_, _ = c.ws.update(it.ID, func(x *wsItem) error { x.Outbox = pending; return nil })
		}
	}
}

// serverReachable 工作区的服务器现在能不能连上（GET /api/bootstrap，5 秒超时）。
func (c *Core) serverReachable(it wsItem) bool {
	sv := it
	if it.Kind == wsVault {
		rm := c.vaultRemote(it)
		if rm == "" {
			return false
		}
		x, ok := c.ws.get(rm)
		if !ok {
			return false
		}
		sv = x
	}
	r, err := c.remoteFor(sv)
	if err != nil || r.token() == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = r.probe(ctx)
	return err == nil
}
