package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/sync/client"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/vault"
)

// 托管与取消托管（docs/desktop.md §8.4）。
//
// 实现决定（写进契约 §8.4）：托管后仓库在工作区列表里仍是一个「本地仓库」条目，带服务器绑定（vault.json settings.remote），
// 同步状态照常显示；同一个服务器账号的工作区条目保留（浏览账号里其他空间用）。仓库根对应目标空间（target=page 时是该页面下面），
// 文件布局不变。

// hostSyncConfig 托管后的仓库的同步配置（令牌来自绑定的服务器工作区）。
func (c *Core) hostSyncConfig(ws string, rm *vault.Remote, v *vault.Vault) (client.Config, error) {
	sv, ok := c.ws.get(rm.ServerWS)
	if !ok {
		return client.Config{}, Errf(CodeWSUnknown, "托管绑定的服务器工作区已被移除，请重新登录或取消托管")
	}
	r, err := c.remoteFor(sv)
	if err != nil {
		return client.Config{}, err
	}
	tok := r.token()
	if tok == "" {
		return client.Config{}, Errf(CodeAuthRequired, "需要登录服务器")
	}
	return client.Config{BaseURL: r.origin, Token: tok, HTTPClient: &http.Client{Transport: r.tr}, Mode: client.ModeFull,
		Store: v.Services().Inst.Store, Blobs: v.SyncBlobs(), DeviceName: c.hostname(), Log: c.log.With("ws", ws),
		TmpDir: filepath.Join(c.cacheDir, "engines", v.Info.VaultID, "tmp"),
		OnStatus: func(st client.Status) {
			p := map[string]any{}
			b, _ := json.Marshal(st)
			_ = json.Unmarshal(b, &p)
			p["ws"] = ws
			c.emit("sync.state", p)
		},
		OnEvent: func(ev client.Event) { c.syncEvent(ws, ev) },
	}, nil
}

// startHostedSync 打开托管后的仓库时启动同步（上传没完成就接着传）。在读回与处理请求之前调用。
func (c *Core) startHostedSync(ctx context.Context, ws string, v *vault.Vault) (*client.Syncer, error) {
	rm := v.Settings().Remote
	if rm == nil {
		return nil, nil
	}
	cfg, err := c.hostSyncConfig(ws, rm, v)
	if err != nil {
		// 没登录：外箱照常记录（副本角色已写在工作库里），登录后再推
		v.Services().Inst.Store.SetSyncRole(store.SyncReplica)
		c.log.Info("托管仓库暂时不能同步", "ws", ws, "err", err)
		return nil, nil
	}
	if !rm.HostDone {
		tgt := client.HostTarget{Kind: "space", SpaceID: rm.SpaceID}
		if root := deref(rm.RootPageID); root != "" {
			// 托管到某个页面下：顶层页面挂到这个页面下面（client.Host 只有 kind=page 时才用 PageID）
			tgt = client.HostTarget{Kind: "page", SpaceID: rm.SpaceID, PageID: root}
		}
		return client.Host(ctx, cfg, tgt)
	}
	return client.Start(ctx, cfg)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ws.host {ws, server_ws, target: {kind: new_space|space|page, name?, space_id?, page_id?}} → {task}
func (c *Core) mWSHost(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS       string            `json:"ws"`
		ServerWS string            `json:"server_ws"`
		Target   client.HostTarget `json:"target"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, ok := c.ws.get(in.WS)
	if !ok || it.Kind != wsVault {
		return nil, Errf(CodeWSUnknown, "没有这个本地仓库")
	}
	sv, r, err := c.serverItem(in.ServerWS)
	if err != nil {
		return nil, err
	}
	if r.token() == "" || sv.UserID == "" {
		return nil, Errf(CodeAuthRequired, "需要先登录服务器")
	}
	info, _, err := vault.ReadInfo(it.Path)
	if err != nil {
		return nil, Errf(CodeVaultInvalid, "%v", err)
	}
	if info.Settings.Remote != nil {
		return nil, badRequest("这个仓库已经托管到服务器")
	}
	var spaceID, rootPage string
	switch in.Target.Kind {
	case "new_space", "":
		name := strings.TrimSpace(in.Target.Name)
		if name == "" {
			name = it.Name
		}
		var out struct {
			Space struct {
				ID string `json:"id"`
			} `json:"space"`
		}
		if err := r.json(ctx, "POST", "/api/spaces", map[string]any{"name": name}, &out, false); err != nil {
			return nil, err
		}
		spaceID = out.Space.ID
	case "space":
		spaceID = in.Target.SpaceID
	case "page":
		var out struct {
			Page struct {
				SpaceID string `json:"space_id"`
			} `json:"page"`
			Role string `json:"role"`
		}
		if err := r.json(ctx, "GET", "/api/pages/"+in.Target.PageID, nil, &out, false); err != nil {
			return nil, err
		}
		if !model.RoleAtLeast(out.Role, model.RoleEditor) {
			return nil, Errf("forbidden", "没有目标页面的编辑权限")
		}
		spaceID, rootPage = out.Page.SpaceID, in.Target.PageID
	default:
		return nil, badRequest("target.kind 只能是 new_space、space、page")
	}
	if spaceID == "" {
		return nil, badRequest("没有目标空间")
	}
	// 关掉仓库引擎（写出投影、写快照），写上绑定，再打开：打开时把全部内容放进外箱开始上传
	c.closeEngine(it.ID, "host")
	info.Settings.Remote = &vault.Remote{ServerWS: sv.ID, URL: sv.URL, SpaceID: spaceID, RootPageID: model.StrPtr(rootPage), UserID: sv.UserID}
	if err := vault.WriteInfo(it.Path, info); err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	c.emit("ws.task", map[string]any{"ws": it.ID, "task": "host:" + it.ID, "kind": "host", "status": "running", "progress": map[string]any{"phase": "preparing"}})
	go func() {
		if _, err := c.openVaultEngine(context.Background(), it, false); err != nil {
			c.emit("ws.task", map[string]any{"ws": it.ID, "task": "host:" + it.ID, "kind": "host", "status": "failed", "error": toRPCError(err)})
		}
	}()
	return map[string]any{"task": "host:" + it.ID, "space_id": spaceID}, nil
}

// markHostDone 托管上传完成：记进 vault.json（之后打开只启动同步，不再走托管）。
func (c *Core) markHostDone(ws string, v *vault.Vault, syncer *client.Syncer) {
	st, _ := v.SetSettings(func(s *vault.Settings) {
		if s.Remote != nil {
			s.Remote.HostDone = true
		}
	})
	c.recordHostingWhenPulled(ws, st.Remote, syncer)
}

// ws.unhost {ws} → {}：取消托管，仓库变回纯本地（内容保留到最后一次同步的状态加本机外箱）；服务器上的内容不删。
func (c *Core) mWSUnhost(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, ok := c.ws.get(in.WS)
	if !ok || it.Kind != wsVault {
		return nil, Errf(CodeWSUnknown, "没有这个本地仓库")
	}
	info, _, err := vault.ReadInfo(it.Path)
	if err != nil {
		return nil, Errf(CodeVaultInvalid, "%v", err)
	}
	rm := info.Settings.Remote
	if rm == nil {
		return map[string]any{}, nil
	}
	c.closeEngine(it.ID, "unhost")
	// 用一次专门的打开：解除副本角色、把内容挪回仓库自己的空间、清掉绑定，然后关掉按普通仓库重开
	v, err := vault.Open(ctx, vault.Options{Root: it.Path, CacheRoot: c.cacheDir, NoWatch: true, Locale: c.effectiveLang(), Log: c.log,
		OnServices: func(v *vault.Vault) error {
			st := v.Services().Inst.Store
			if err := client.Unhost(ctx, st); err != nil {
				return err
			}
			root := deref(rm.RootPageID)
			_, err := st.Write(ctx, v.Info.OwnerID, func(tx *store.Tx) error {
				pages, err := tx.LoadRows("pages", "")
				if err != nil {
					return err
				}
				for _, pg := range pages {
					if pg["space_id"] != rm.SpaceID {
						continue
					}
					pg["space_id"] = v.Info.SpaceID
					if root != "" && pg["parent_id"] == root {
						pg["parent_id"] = nil
					}
					if err := tx.Put("pages", pg); err != nil {
						return err
					}
				}
				files, err := tx.LoadRows("files", "")
				if err != nil {
					return err
				}
				for _, f := range files {
					if f["space_id"] == rm.SpaceID {
						f["space_id"] = v.Info.SpaceID
						if err := tx.Put("files", f); err != nil {
							return err
						}
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			_, err = v.SetSettings(func(s *vault.Settings) { s.Remote = nil })
			return err
		}})
	if err != nil {
		return nil, vaultOpenError(err)
	}
	_ = v.Flush(ctx)
	_ = v.Close(ctx)
	if _, err := c.openVaultEngine(ctx, it, false); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

// vaultRemote 托管后的仓库绑定的服务器工作区 id（没托管为空）。
func (c *Core) vaultRemote(it wsItem) string {
	info, _, err := vault.ReadInfo(it.Path)
	if err != nil || info.Settings.Remote == nil {
		return ""
	}
	return info.Settings.Remote.ServerWS
}
