package client

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// HostTarget 是托管的目标位置（desktop.md §8.4）。
type HostTarget struct {
	Kind    string `json:"kind"` // new_space | space | page
	Name    string `json:"name,omitempty"`
	SpaceID string `json:"space_id,omitempty"`
	PageID  string `json:"page_id,omitempty"`
}

// hostState 记在 sync_state 里，中途退出后能接着传。
type hostState struct {
	Target  HostTarget `json:"target"`
	SpaceID string     `json:"space_id"` // 服务器上的目标空间
	PageID  string     `json:"page_id,omitempty"`
	Phase   string     `json:"phase"` // prepared | done
	Total   int        `json:"total"`
}

// HostProgress 是托管进度（Config.OnEvent 的 host.progress 事件）。
type HostProgress struct {
	Done  int    `json:"done"`
	Total int    `json:"total"`
	Phase string `json:"phase"`
	// Bytes / BytesTotal 附件内容已上传与要上传的字节数（大附件上传期间外箱条数不动，靠它看出在前进）
	Bytes      int64 `json:"bytes"`
	BytesTotal int64 `json:"bytes_total"`
}

// 托管时按上级在前的顺序推送的表
var hostTables = []string{"pages", "databases", "db_views", "blocks", "comment_threads", "comments", "files", "page_versions",
	"bookmark_groups", "favorites", "settings"}

// Host 把本地仓库的引擎托管到服务器（§8.4、§9.4 最后一段）：
//  1. 确定目标空间（new_space 时在服务器上新建共享空间）；
//  2. 在本地把仓库的页面挂到目标位置（顶层页面的空间改成目标空间，target=page 时上级改成目标页面）；
//  3. 把工作库设为副本角色，全部行按上级在前的顺序放进外箱；
//  4. 启动同步引擎，外箱照常推送：先查缺失附件并上传（可续传），再分批推行。完成前本地照常可编辑。
//
// 中途退出后再调用 Host（同样的参数）会跳过前三步、接着推。返回的 Syncer 就是之后的同步引擎。
func Host(ctx context.Context, cfg Config, target HostTarget) (*Syncer, error) {
	cfg.defaults()
	st := cfg.Store
	probe := newSyncer(cfg)
	probe.ctx = ctx
	var hs hostState
	if !probe.loadState(keyHost, &hs) || hs.Phase == "" {
		if err := probe.hello(ctx); err != nil {
			return nil, err
		}
		user := probe.User()
		hs = hostState{Target: target}
		switch target.Kind {
		case "new_space":
			var out struct {
				Space struct {
					ID string `json:"id"`
				} `json:"space"`
			}
			name := target.Name
			if name == "" {
				name = "我的笔记"
			}
			if err := probe.call(ctx, "POST", "/api/spaces", map[string]any{"name": name}, &out); err != nil {
				return nil, fmt.Errorf("新建空间失败: %w", err)
			}
			hs.SpaceID = out.Space.ID
		case "space":
			hs.SpaceID = target.SpaceID
		case "page":
			var out struct {
				Page struct {
					SpaceID string `json:"space_id"`
				} `json:"page"`
				Role string `json:"role"`
			}
			if err := probe.call(ctx, "GET", "/api/pages/"+target.PageID, nil, &out); err != nil {
				return nil, fmt.Errorf("找不到目标页面: %w", err)
			}
			if !model.RoleAtLeast(out.Role, model.RoleEditor) {
				return nil, errors.New("没有目标页面的编辑权限")
			}
			hs.SpaceID, hs.PageID = out.Page.SpaceID, target.PageID
		default:
			return nil, fmt.Errorf("未知的托管目标 %q", target.Kind)
		}
		if hs.SpaceID == "" {
			return nil, errors.New("没有目标空间")
		}
		n, err := prepareHost(ctx, st, user.ID, &hs)
		if err != nil {
			return nil, err
		}
		hs.Total = n
	}
	s, err := Start(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s.hostDone = make(chan struct{})
	go s.watchHost(hs)
	return s, nil
}

// prepareHost 本地重新挂载并把全部行放进外箱（一个事务）。返回外箱条数。
func prepareHost(ctx context.Context, st *store.Store, userID string, hs *hostState) (int, error) {
	total := 0
	_, err := st.Write(ctx, userID, func(tx *store.Tx) error {
		// 1. 本地空间的页面挂到目标位置（先不设副本角色：这些是普通本地改动，之后整体进外箱）
		pages, err := tx.LoadRows("pages", "")
		if err != nil {
			return err
		}
		for _, p := range pages {
			changed := false
			if p["space_id"] != hs.SpaceID {
				p["space_id"] = hs.SpaceID
				changed = true
			}
			if hs.PageID != "" && p["parent_id"] == nil && p["id"] != hs.PageID {
				p["parent_id"] = hs.PageID
				changed = true
			}
			if changed {
				if err := tx.Put("pages", p); err != nil {
					return err
				}
			}
		}
		files, err := tx.LoadRows("files", "")
		if err != nil {
			return err
		}
		for _, f := range files {
			if f["space_id"] != hs.SpaceID {
				f["space_id"] = hs.SpaceID
				if err := tx.Put("files", f); err != nil {
					return err
				}
			}
		}
		hs.Phase = "prepared"
		return putState(tx, keyHost, hs)
	})
	if err != nil {
		return 0, err
	}
	if err := st.SetSyncRole(store.SyncReplica); err != nil {
		return 0, err
	}
	// 2. 全部行放进外箱：页面按深度排序（上级先推）
	_, err = st.Write(ctx, userID, func(tx *store.Tx) error {
		for _, table := range hostTables {
			rows, err := tx.LoadRows(table, "")
			if err != nil {
				return err
			}
			if table == "pages" {
				sortByDepth(rows)
			}
			for _, r := range rows {
				id, _ := r["id"].(string)
				if table == "settings" && !(len(id) > 5 && id[:5] == "user:") {
					continue // 本机的系统设置不上传
				}
				if table == "favorites" || table == "bookmark_groups" {
					r["user_id"] = userID
					if err := tx.Put(table, r); err != nil {
						return err
					}
				}
				if err := tx.Touch(table, id); err != nil {
					return err
				}
				total++
			}
		}
		return nil
	})
	return total, err
}

func sortByDepth(rows []store.Row) {
	parent := map[string]string{}
	for _, r := range rows {
		id, _ := r["id"].(string)
		p, _ := r["parent_id"].(string)
		parent[id] = p
	}
	depth := func(id string) int {
		d := 0
		seen := map[string]bool{}
		for cur := parent[id]; cur != "" && !seen[cur]; cur = parent[cur] {
			seen[cur] = true
			d++
		}
		return d
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return depth(rows[i]["id"].(string)) < depth(rows[j]["id"].(string))
	})
}

// watchHost 托管上传期间按外箱剩余条数报告进度，推完标记完成。
func (s *Syncer) watchHost(hs hostState) {
	defer close(s.hostDone)
	s.emit("host.progress", HostProgress{Done: 0, Total: hs.Total, Phase: "uploading"})
	ch := make(chan struct{}, 1)
	s.st.Subscribe(func(c store.Commit) {
		for _, op := range c.Ops {
			if op.T == "sync_dirty" && op.O == "del" {
				select {
				case ch <- struct{}{}:
				default:
				}
				return
			}
		}
	})
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var lastSent HostProgress
	for {
		var n int
		_ = s.st.QueryRow(context.Background(), "SELECT count(*) FROM sync_dirty").Scan(&n)
		done := max(hs.Total-n, 0)
		if n == 0 {
			hs.Phase = "done"
			_, _ = s.st.Write(context.Background(), s.User().ID, func(tx *store.Tx) error { return putState(tx, keyHost, hs) })
			s.emit("host.progress", HostProgress{Done: hs.Total, Total: hs.Total, Phase: "done", Bytes: s.upDone.Load(), BytesTotal: s.upTotal.Load()})
			return
		}
		cur := HostProgress{Done: done, Total: hs.Total, Phase: "uploading", Bytes: s.upDone.Load(), BytesTotal: s.upTotal.Load()}
		if cur != lastSent {
			s.emit("host.progress", cur)
			lastSent = cur
		}
		select {
		case <-s.ctx.Done():
			return
		case <-ch:
		case <-tick.C: // 附件上传期间外箱条数不变：每秒报一次已传字节数
		}
	}
}

// HostDone 返回托管上传完成时关闭的通道（不是托管启动的同步引擎返回 nil）。
func (s *Syncer) HostDone() <-chan struct{} { return s.hostDone }

// Unhost 取消托管 / 解除副本与服务器的绑定：工作库变回纯本地（内容保留到最后一次同步的状态加本机外箱里的改动），
// 清掉同步状态、外箱与未能同步列表。服务器上的内容不删。调用前先 Close 同步引擎。
func Unhost(ctx context.Context, st *store.Store) error {
	if err := st.SetSyncRole(store.SyncNone); err != nil {
		return err
	}
	_, err := st.Write(ctx, "system", func(tx *store.Tx) error {
		for _, table := range []string{"sync_state", "sync_dirty", "sync_issues"} {
			rows, err := tx.LoadRows(table, "")
			if err != nil {
				return err
			}
			for _, r := range rows {
				if err := tx.Delete(table, r["id"].(string)); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	_, err = st.ExecLocal(ctx, "DELETE FROM sync_cache")
	return err
}
