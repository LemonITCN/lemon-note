package desktop

import (
	"context"
	"encoding/json"
	"strings"
)

// 本地仓库的智能体模型密钥（docs/desktop.md §7.6）：仓库可能在同步盘上，默认「密钥只存本机」——存客户端 secrets/，不进仓库；
// 选择存进仓库时用仓库 config/secret.key 加密存进 .lemon/data（随仓库同步到别的电脑）。

// vault.secret.set {ws, api_key, local_only?: true, enabled?: true} → {has_key, local_only}
func (c *Core) mVaultSecretSet(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS        string `json:"ws"`
		APIKey    string `json:"api_key"`
		LocalOnly *bool  `json:"local_only"`
		Enabled   *bool  `json:"enabled"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	v, _, err := c.vaultOf(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	svc := v.Services()
	actor := v.App.Owner().ID
	local := in.LocalOnly == nil || *in.LocalOnly
	key := strings.TrimSpace(in.APIKey)
	if local {
		pid, err := svc.Agent.SetProviderKeyLocal(ctx, actor)
		if err != nil {
			return nil, err
		}
		if key != "" {
			if err := c.secrets.set("key", v.Info.VaultID+"/"+pid, key); err != nil {
				return nil, err
			}
		}
	} else {
		enabled := in.Enabled == nil || *in.Enabled
		st := svc.Agent.ProviderStatus(ctx)
		if key == "" && st.LocalOnly {
			// 从本机挪进仓库
			key = c.secrets.get("key", v.Info.VaultID+"/"+st.ID)
		}
		if err := svc.Agent.SaveProvider(ctx, actor, key, "", enabled); err != nil {
			return nil, err
		}
		if st.ID != "" {
			_ = c.secrets.set("key", v.Info.VaultID+"/"+st.ID, "")
		}
	}
	return svc.Agent.ProviderStatus(ctx), nil
}

// vault.secret.get {ws} → {id, kind, enabled, has_key, local_only}（从不返回密钥本身）
func (c *Core) mVaultSecretGet(ctx context.Context, p json.RawMessage) (any, error) {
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
	return v.Services().Agent.ProviderStatus(ctx), nil
}
