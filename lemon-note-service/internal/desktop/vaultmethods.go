package desktop

import (
	"context"
	"encoding/json"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/icons"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/vault"
)

// vault.* 方法（docs/desktop.md §4.2、§6.7、§7.3、§7.4）。

// vault.settings.get {ws} → {settings, vault_id, path, owner_name, settings_conflicts}
func (c *Core) mVaultSettingsGet(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	v, _, err := c.vaultOf(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	v.ProjectDailyTemplates(ctx) // 日记 / 模板以引擎为准（§6.7）
	return map[string]any{"settings": v.Settings(), "vault_id": v.Info.VaultID, "path": v.Root, "owner_name": v.Info.OwnerName,
		"settings_conflicts": nonNil(v.Conflicts)}, nil
}

// vault.settings.set {ws, settings: {部分字段}} → {settings}：合并后写 vault.json；链接写法等变了会整体重写文件。
func (c *Core) mVaultSettingsSet(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS       string          `json:"ws"`
		Settings json.RawMessage `json:"settings"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if len(in.Settings) == 0 {
		return nil, badRequest("缺少 settings")
	}
	v, _, err := c.vaultOf(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	// 日记 / 模板设置的真源是引擎（§6.7）：先写进引擎，vault.json 里这两项由投影写出
	var patch map[string]json.RawMessage
	if err := json.Unmarshal(in.Settings, &patch); err != nil {
		return nil, badRequest("settings 格式不正确")
	}
	if patch["daily"] != nil || patch["templates"] != nil {
		cur := v.Settings()
		d, t := cur.Daily, cur.Templates
		var dp, tp map[string]any
		_ = json.Unmarshal(patch["daily"], &dp)
		_ = json.Unmarshal(patch["templates"], &tp)
		// 只给了路径没给 id：按路径找页面（旧 id 作废）
		if _, ok := dp["folder"]; ok {
			if _, id := dp["parent_id"]; !id {
				d.ParentID = ""
			}
		}
		if _, ok := dp["template"]; ok {
			if _, id := dp["template_id"]; !id {
				d.TemplateID = ""
			}
		}
		if _, ok := tp["folder"]; ok {
			if _, id := tp["parent_id"]; !id {
				t.ParentID = ""
			}
		}
		if patch["daily"] != nil {
			if err := json.Unmarshal(patch["daily"], &d); err != nil {
				return nil, badRequest("daily 的值不正确：%v", err)
			}
		}
		if patch["templates"] != nil {
			if err := json.Unmarshal(patch["templates"], &t); err != nil {
				return nil, badRequest("templates 的值不正确：%v", err)
			}
		}
		if err := v.SetDailyTemplates(ctx, d, t); err != nil {
			return nil, badRequest("%v", err)
		}
		delete(patch, "daily")
		delete(patch, "templates")
		in.Settings, _ = json.Marshal(patch)
	}
	var perr error
	s, err := v.SetSettings(func(s *vault.Settings) {
		// 部分更新：先把现值转成 JSON，再把补丁合并进去
		b, _ := json.Marshal(s)
		var cur map[string]any
		_ = json.Unmarshal(b, &cur)
		var patch map[string]any
		if err := json.Unmarshal(in.Settings, &patch); err != nil {
			perr = badRequest("settings 格式不正确")
			return
		}
		mergeSettings(cur, patch)
		nb, _ := json.Marshal(cur)
		var next vault.Settings
		if err := json.Unmarshal(nb, &next); err != nil {
			perr = badRequest("settings 的值不正确：%v", err)
			return
		}
		*s = next
	})
	if perr != nil {
		return nil, perr
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"settings": s}, nil
}

// vault.files {ws, dir?} → {files: [{path, page_id, kind, size, mtime, ext, icon}]}：非笔记文件（散落文件与附件，§6.6）。
func (c *Core) mVaultFiles(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS  string `json:"ws"`
		Dir string `json:"dir"`
		All bool   `json:"all"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	v, _, err := c.vaultOf(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	type item struct {
		vault.FileInfo
		Icon string `json:"icon"`
	}
	list := v.Files(in.Dir)
	if in.All {
		list = v.AllFiles()
	}
	out := make([]item, 0, len(list))
	for _, f := range list {
		out = append(out, item{FileInfo: f, Icon: icons.FileKind(f.Path)})
	}
	return map[string]any{"files": out, "show_all_files": v.Settings().ShowAllFiles}, nil
}

// vault.conflicts {ws} → {files}：同步盘冲突副本（§7.3）。
func (c *Core) mVaultConflicts(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	v, _, err := c.vaultOf(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	list := v.ConflictFiles()
	if list == nil {
		list = []vault.FileInfo{}
	}
	return map[string]any{"files": list}, nil
}

// vault.resolve_conflict {ws, path, action: "discard"|"take_theirs"} → {}
func (c *Core) mVaultResolveConflict(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS     string `json:"ws"`
		Path   string `json:"path"`
		Action string `json:"action"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.Action != "discard" && in.Action != "take_theirs" {
		return nil, badRequest("action 只能是 discard 或 take_theirs")
	}
	v, _, err := c.vaultOf(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	if err := v.ResolveConflict(ctx, in.Path, in.Action); err != nil {
		return nil, toRPCError(err)
	}
	return map[string]any{}, nil
}

// vault.recovery {ws, days?} → {items: [{page_id, title, version_id, reason, created_at, trashed}]}
//
// 「设置 → 文件恢复」（§7.4）：最近被外部覆盖、冲突、删除的页面的历史版本。恢复用网页版同一个接口
// POST /api/pages/{id}/versions/{vid}/restore（回收站里的先 /restore）。
func (c *Core) mVaultRecovery(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS   string `json:"ws"`
		Days int    `json:"days"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	v, _, err := c.vaultOf(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	if in.Days <= 0 {
		in.Days = v.Settings().FileRecoveryKeep
	}
	items, err := v.RecoveryItems(ctx, time.Duration(in.Days)*24*time.Hour)
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": items}, nil
}
