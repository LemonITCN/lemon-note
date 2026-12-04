package desktop

import (
	"context"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
	"os"
	"sync"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/vault"
)

// 托管仓库与账号工作区去重（docs/desktop.md §8.4）。
//
// 本地仓库托管到服务器后，它的同步引擎拉的是这个账号能看到的全部内容（服务器的同步不按空间筛选），
// 也就是说仓库引擎本身就是这个账号的完整副本，只是文件只投影托管的那个空间（或页面下面）。
// 同一账号的云端工作区如果再开自己的副本，同样的数据就在本机存了两份。做法：
//   - 托管完成（host_done）后，仓库条目记下 host_server / host_user；
//   - 这个服务器工作区（同一账号）之后的请求、实时订阅、同步状态都交给仓库的引擎，不再打开自己的副本；
//   - 它原来的副本：外箱推完后删掉（replicas/<ws> 与引擎缓存），完整副本选过的文件夹不动、之后不再更新；
//   - 仓库文件夹不在了（移动硬盘没插）或打不开时，临时退回用自己的副本；
//   - 投影范围外的附件（其他空间的）放本机缓存 engines/<仓库 id>/outside-blobs，不进仓库文件夹。

// recordHostingWhenPulled 打开仓库或托管完成时：没托管或还没传完就立即清掉绑定；托管完成的，等仓库的同步引擎在这之后
// 完整推拉一轮（这个账号的空间、成员、页面树都拉到了）再记下绑定，账号工作区这时才改为借用仓库引擎——
// 否则切过去的请求会因为仓库引擎还不认识别的空间被拒。已经记下的（以前完整同步过）保留。
func (c *Core) recordHostingWhenPulled(ws string, rm *vault.Remote, syncer *client.Syncer) {
	if rm == nil || !rm.HostDone {
		c.recordHosting(ws, nil)
		return
	}
	if it, ok := c.ws.get(ws); ok && it.HostServer == rm.ServerWS && it.HostUser == rm.UserID {
		return
	}
	if syncer == nil {
		return // 没登录：同步引擎没启动，账号工作区继续用自己的副本
	}
	r := *rm
	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-c.stop:
				cancel()
			case <-ctx.Done():
			}
		}()
		if err := syncer.WaitRound(ctx); err != nil {
			return
		}
		c.recordHosting(ws, &r)
		c.log.Info("托管仓库已完整同步，账号工作区改由仓库引擎代管", "ws", ws, "server_ws", r.ServerWS)
	}()
}

// recordHosting 记下（rm 为空时清掉）托管绑定。
func (c *Core) recordHosting(ws string, rm *vault.Remote) {
	server, user := "", ""
	if rm != nil && rm.HostDone {
		server, user = rm.ServerWS, rm.UserID
	}
	it, ok := c.ws.get(ws)
	if !ok || (it.HostServer == server && it.HostUser == user) {
		return
	}
	_, _ = c.ws.update(ws, func(x *wsItem) error { x.HostServer, x.HostUser = server, user; return nil })
	if server != "" {
		c.retiredMu.Lock()
		delete(c.retired, server)
		c.retiredMu.Unlock()
	}
}

// coverOf 这个服务器工作区由哪个本地仓库的引擎代管（同一服务器工作区、同一账号、仓库文件夹在）。
func (c *Core) coverOf(it wsItem) (wsItem, bool) {
	if it.Kind != wsServer || it.UserID == "" || c.isMobile() {
		return wsItem{}, false
	}
	list, _ := c.ws.list()
	for _, x := range list {
		if x.Kind != wsVault || x.HostServer != it.ID || x.HostUser != it.UserID {
			continue
		}
		if st, err := os.Stat(x.Path); err != nil || !st.IsDir() {
			continue
		}
		return x, true
	}
	return wsItem{}, false
}

// liveSlot 工作区当前在用的引擎槽：自己的，或（服务器工作区被代管时）仓库的。没打开返回 nil。
func (c *Core) liveSlot(ws string) *engineSlot {
	c.engMu.Lock()
	s := c.engines[ws]
	c.engMu.Unlock()
	if s != nil {
		s.mu.Lock()
		open := s.state == engReady || s.state == engStarting
		s.mu.Unlock()
		if open {
			return s
		}
	}
	if it, ok := c.ws.get(ws); ok {
		if vw, ok := c.coverOf(it); ok {
			c.engMu.Lock()
			vs := c.engines[vw.ID]
			c.engMu.Unlock()
			if vs != nil {
				return vs
			}
		}
	}
	return s
}

// retireReplica 被代管的服务器工作区：关掉自己的副本引擎；外箱推完了就删掉副本数据（同一份数据不存两遍）。
func (c *Core) retireReplica(it wsItem) {
	c.retiredMu.Lock()
	done := c.retired[it.ID]
	c.retiredMu.Unlock()
	if done {
		return
	}
	if st, _ := c.engineState(it.ID); st == engReady {
		c.closeEngine(it.ID, "covered")
	}
	cur, ok := c.ws.get(it.ID)
	if !ok || cur.Outbox > 0 {
		return // 外箱还没推完：outboxLoop 联网后打开自己的副本推，推完再删
	}
	if _, err := os.Stat(c.replicaDir(it.ID)); err == nil {
		c.dropReplica(it)
		c.log.Info("云端工作区改由托管仓库代管，删除重复的副本", "ws", it.ID)
	}
	c.retiredMu.Lock()
	c.retired[it.ID] = true
	c.retiredMu.Unlock()
}

type retiredSet struct {
	retiredMu sync.Mutex
	retired   map[string]bool
}
