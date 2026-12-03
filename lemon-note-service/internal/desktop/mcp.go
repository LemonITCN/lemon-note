package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/vault"
)

// 本机 MCP（docs/desktop.md §7.7）：按工作区开关（默认关）；核心在 127.0.0.1 上监听一个端口（默认 47310，被占用时顺延），
// 路径 /v/<vault_id>/mcp 由对应仓库引擎的 MCP 处理器服务（工具与服务端完全相同），请求到来时按需打开引擎。
// 认证用每个仓库一个个人访问令牌（读写），只显示一次；校验 Host（防 DNS 重绑定），拒绝带 Origin 的浏览器请求。

type mcpListener struct {
	c    *Core
	mu   sync.Mutex
	srv  *http.Server
	ln   net.Listener
	port int
}

func newMCPListener(c *Core) *mcpListener { return &mcpListener{c: c} }

func (m *mcpListener) close() {
	m.mu.Lock()
	srv := m.srv
	m.srv, m.ln, m.port = nil, nil, 0
	m.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

// ensure 有仓库开了 MCP 时确保在监听，返回端口。
func (m *mcpListener) ensure() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.srv != nil {
		return m.port, nil
	}
	start := 47310
	if f, ok := toFloat(m.c.client.get("mcp_port")); ok && f >= 1024 {
		start = int(f)
	}
	var ln net.Listener
	var err error
	port := start
	for i := 0; i < 50; i++ {
		port = start + i
		ln, err = net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err == nil {
			break
		}
	}
	if err != nil {
		return 0, fmt.Errorf("本机 MCP 找不到可用端口：%w", err)
	}
	m.ln, m.port = ln, port
	m.srv = &http.Server{Handler: http.HandlerFunc(m.serve), ReadHeaderTimeout: 15 * time.Second}
	go func() {
		if err := m.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.c.log.Warn("本机 MCP 监听异常退出", "err", err)
		}
	}()
	_, _ = m.c.client.setSettings(map[string]any{"mcp_ports": map[string]any{"listen": float64(port)}}, "")
	m.c.log.Info("本机 MCP 已监听", "port", port)
	return port, nil
}

func (m *mcpListener) currentPort() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.port
}

// serve 处理 /v/<vault_id>/mcp。
func (m *mcpListener) serve(w http.ResponseWriter, r *http.Request) {
	port := strconv.Itoa(m.currentPort())
	host := strings.ToLower(r.Host)
	if host != "127.0.0.1:"+port && host != "localhost:"+port {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	if r.Header.Get("Origin") != "" {
		http.Error(w, "browser requests are not allowed", http.StatusForbidden)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/v/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	vid, sub, _ := strings.Cut(rest, "/")
	if sub != "mcp" && !strings.HasPrefix(sub, "mcp/") {
		http.NotFound(w, r)
		return
	}
	it, ok := m.c.wsByVaultID(vid)
	if !ok || !it.MCP {
		http.NotFound(w, r)
		return
	}
	s, err := m.c.openVaultEngine(r.Context(), it, false)
	if err != nil {
		http.Error(w, "vault unavailable", http.StatusServiceUnavailable)
		return
	}
	s.touch()
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/" + sub
	r2.RequestURI = r2.URL.RequestURI()
	r2.Host = "127.0.0.1:" + port
	s.v.Handler().ServeHTTP(w, r2)
}

// wsByVaultID 按仓库 id 找本地仓库工作区（读 vault.json）。
func (c *Core) wsByVaultID(id string) (wsItem, bool) {
	list, _ := c.ws.list()
	for _, it := range list {
		if it.Kind != wsVault {
			continue
		}
		c.engMu.Lock()
		s := c.engines[it.ID]
		c.engMu.Unlock()
		if s != nil && s.v != nil && s.v.Info.VaultID == id {
			return it, true
		}
		if info, _, err := vault.ReadInfo(it.Path); err == nil && info.VaultID == id {
			return it, true
		}
	}
	return wsItem{}, false
}

func (c *Core) startMCP() {
	list, _ := c.ws.list()
	for _, it := range list {
		if it.MCP && it.Kind == wsVault {
			if _, err := c.mcp.ensure(); err != nil {
				c.log.Warn("本机 MCP 启动失败", "err", err)
			}
			return
		}
	}
}

func (c *Core) mcpEnabled(ws string) bool {
	it, ok := c.ws.get(ws)
	return ok && it.MCP
}

// setMCP 关掉某个工作区的 MCP（移除工作区时）；没有工作区开着就停监听。
func (c *Core) setMCP(ws string, on bool) {
	if !on {
		_, _ = c.ws.update(ws, func(it *wsItem) error { it.MCP = false; return nil })
		list, _ := c.ws.list()
		for _, it := range list {
			if it.MCP {
				return
			}
		}
		c.mcp.close()
	}
}

// mcpInfo 状态与配置片段（token 为空时片段里用占位符）。
func (c *Core) mcpInfo(it wsItem, vaultID, token string) map[string]any {
	port := c.mcp.currentPort()
	out := map[string]any{"enabled": it.MCP, "port": port}
	if !it.MCP || port == 0 {
		return out
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/v/%s/mcp", port, vaultID)
	tok := token
	if tok == "" {
		tok = "<令牌>"
		if c.effectiveLang() == "en" {
			tok = "<token>"
		}
	}
	name := "lemon-note"
	out["url"] = url
	out["token"] = token
	out["snippets"] = map[string]string{
		"claude_code": fmt.Sprintf("claude mcp add --transport http %s %s --header \"Authorization: Bearer %s\"", name, url, tok),
		"cursor":      fmt.Sprintf("{\n  \"mcpServers\": {\n    \"%s\": {\n      \"url\": \"%s\",\n      \"headers\": { \"Authorization\": \"Bearer %s\" }\n    }\n  }\n}", name, url, tok),
		"codex":       fmt.Sprintf("[mcp_servers.%s]\nurl = \"%s\"\nhttp_headers = { Authorization = \"Bearer %s\" }", strings.ReplaceAll(name, "-", "_"), url, tok),
	}
	return out
}

func (c *Core) mcpVault(ctx context.Context, ws string) (wsItem, *vault.Vault, error) {
	it, ok := c.ws.get(ws)
	if !ok {
		return wsItem{}, nil, Errf(CodeWSUnknown, "没有这个工作区")
	}
	if it.Kind != wsVault {
		return wsItem{}, nil, badRequest("云端工作区不开本机 MCP，请直接用服务器的 MCP")
	}
	v, _, err := c.vaultOf(ctx, ws)
	return it, v, err
}

// newMCPToken 发一个新的个人访问令牌（读写），撤销旧的。
func (c *Core) newMCPToken(ctx context.Context, it wsItem, v *vault.Vault) (string, error) {
	svc := v.Services()
	owner := v.App.Owner()
	if it.MCPTokenID != "" {
		_, _ = svc.Inst.Store.Write(ctx, owner.ID, func(tx *store.Tx) error {
			var t model.APIToken
			if err := tx.Get(&t, "SELECT * FROM api_tokens WHERE id = ? AND user_id = ?", it.MCPTokenID, owner.ID); err != nil {
				return nil
			}
			now := model.Now()
			t.RevokedAt = &now
			return tx.Put("api_tokens", &t)
		})
	}
	raw, t, err := svc.Auth.CreateToken(ctx, owner.ID, "本机 MCP（"+c.hostname()+"）", true, nil, nil)
	if err != nil {
		return "", err
	}
	if _, err := c.ws.update(it.ID, func(x *wsItem) error { x.MCPTokenID = t.ID; return nil }); err != nil {
		return "", err
	}
	return raw, nil
}

// mcp.status {ws} → {enabled, port, url?, snippets?}（不含令牌）
func (c *Core) mMCPStatus(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, v, err := c.mcpVault(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	return c.mcpInfo(it, v.Info.VaultID, ""), nil
}

// mcp.set {ws, enabled} → {enabled, port, url, token?, snippets}：第一次开启时发令牌并返回明文（只显示这一次）。
func (c *Core) mMCPSet(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS      string `json:"ws"`
		Enabled bool   `json:"enabled"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, v, err := c.mcpVault(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	if !in.Enabled {
		c.setMCP(it.ID, false)
		it, _ = c.ws.get(it.ID)
		return c.mcpInfo(it, v.Info.VaultID, ""), nil
	}
	if _, err := c.mcp.ensure(); err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	token := ""
	if it.MCPTokenID == "" {
		if token, err = c.newMCPToken(ctx, it, v); err != nil {
			return nil, err
		}
	}
	it, err = c.ws.update(it.ID, func(x *wsItem) error { x.MCP = true; return nil })
	if err != nil {
		return nil, err
	}
	return c.mcpInfo(it, v.Info.VaultID, token), nil
}

// mcp.reset_token {ws} → {token, snippets}：撤销旧令牌、发新令牌。
func (c *Core) mMCPResetToken(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, v, err := c.mcpVault(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	token, err := c.newMCPToken(ctx, it, v)
	if err != nil {
		return nil, err
	}
	it, _ = c.ws.get(it.ID)
	return c.mcpInfo(it, v.Info.VaultID, token), nil
}
