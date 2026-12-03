package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/version"
)

// 服务器数据源的连接（docs/desktop.md §8.1）：登录流程照 Lemi §6（账号口令 + 两步验证，会话 Cookie + CSRF），
// 登录成功后换一个设备令牌（POST /api/auth/device-token），之后一律用 Bearer 设备令牌访问接口与同步；
// 会话随即注销。证书首次使用信任：系统不信任时回 tls_untrusted，用户确认后 server.trust 固定指纹。

// remote 是一个服务器工作区的 HTTP 入口。
type remote struct {
	c      *Core
	ws     string
	origin string // scheme://host[:port]
	host   string
	tr     *http.Transport
	client *http.Client

	mu         sync.Mutex
	jar        *cookiejar.Jar // 只在登录流程里用
	csrf       string
	stage      string // "" | totp | totp_setup
	deviceName string // 登录时界面给的设备名
	online     bool
	lastErr    string
}

// normalizeServerURL 服务器地址只能是 http(s)://主机[:端口]（可带路径前缀以外的都不行）；默认端口去掉。
func normalizeServerURL(raw string) (origin, host string, err error) {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, perr := url.Parse(raw)
	if perr != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", "", badRequest("服务器地址应为 https://主机[:端口]（不带路径）")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", badRequest("服务器地址只支持 http:// 与 https://")
	}
	host = strings.ToLower(u.Hostname())
	port := u.Port()
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n <= 0 || n > 65535 {
			return "", "", badRequest("端口不正确")
		}
	}
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	hp := host
	if strings.Contains(host, ":") {
		hp = "[" + host + "]"
	}
	if port != "" {
		hp += ":" + port
	}
	return scheme + "://" + hp, host, nil
}

// insecureHost 明文 HTTP 且不是本机或内网地址（界面据此显示警告）。
func insecureHost(origin, host string) bool {
	if !strings.HasPrefix(origin, "http://") {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return !(a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast())
	}
	return !strings.HasSuffix(host, ".local") && !strings.HasSuffix(host, ".lan")
}

func newRemote(c *Core, ws, rawURL string) (*remote, error) {
	origin, host, err := normalizeServerURL(rawURL)
	if err != nil {
		return nil, err
	}
	r := &remote{c: c, ws: ws, origin: origin, host: host}
	r.tr = &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       tlsConfig(host, func() string { return c.secrets.get("pin", origin) }),
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   8,
		ForceAttemptHTTP2:     true,
	}
	r.client = &http.Client{Transport: r.tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return r, nil
}

// remoteFor 取（或建）工作区的服务器连接。
func (c *Core) remoteFor(it wsItem) (*remote, error) {
	c.srvMu.Lock()
	defer c.srvMu.Unlock()
	if r := c.remotes[it.ID]; r != nil {
		return r, nil
	}
	r, err := newRemote(c, it.ID, it.URL)
	if err != nil {
		return nil, err
	}
	c.remotes[it.ID] = r
	return r, nil
}

func (r *remote) stop() { r.tr.CloseIdleConnections() }

func (r *remote) userAgent() string {
	c := r.c
	c.envMu.Lock()
	ui, uv, ov := c.ui, c.uiVersion, c.osVersion
	c.envMu.Unlock()
	if ui == "" {
		ui = "core"
	}
	s := "LemonNote/" + version.Version + " (" + ui
	if uv != "" {
		s += " " + uv
	}
	if ov != "" {
		s += "; " + ov
	}
	return s + ")"
}

// token 当前设备令牌（空表示没登录）。
func (r *remote) token() string { return r.c.secrets.get("token", r.ws) }

// do 发一个请求：有设备令牌就带 Bearer；登录流程里带会话 Cookie、CSRF 与 Origin。状态码原样返回（调用方关闭正文）。
func (r *remote) do(ctx context.Context, method, path string, query url.Values, body io.Reader, ctype string, hdr map[string]string, session bool) (*http.Response, error) {
	u, err := apiURL(r.origin, path, query)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, badRequest("请求不正确：%v", err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	req.Header.Set("User-Agent", r.userAgent())
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	client := r.client
	if session {
		r.mu.Lock()
		jar, csrf := r.jar, r.csrf
		r.mu.Unlock()
		if jar != nil {
			client = &http.Client{Transport: r.tr, Jar: jar, CheckRedirect: r.client.CheckRedirect}
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		req.Header.Set("Origin", r.origin)
	} else if tok := r.token(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := client.Do(req)
	if err != nil {
		var tu *TLSUntrustedError
		if errors.As(err, &tu) {
			return nil, tu.rpcError()
		}
		if ctx.Err() != nil {
			return nil, toRPCError(ctx.Err())
		}
		r.setOnline(false, err.Error())
		return nil, Errf(CodeServerOffline, "连不上服务器：%s", shortNetErr(err))
	}
	r.setOnline(true, "")
	if resp.StatusCode == 401 && !session {
		// 设备令牌失效（被撤销或过期）：界面提示重新登录，外箱保留
		r.c.emitServerState(r.ws, srvAuthRequired, "")
	}
	return resp, nil
}

func shortNetErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return err.Error()
}

func (r *remote) setOnline(on bool, msg string) {
	r.mu.Lock()
	changed := r.online != on
	r.online, r.lastErr = on, msg
	r.mu.Unlock()
	if changed {
		st := srvConnected
		if !on {
			st = srvOffline
		}
		r.c.emitServerState(r.ws, st, msg)
	}
}

// json 发 JSON 请求并解析响应；状态 ≥ 400 转成错误。
func (r *remote) json(ctx context.Context, method, path string, in, out any, session bool) error {
	var body io.Reader
	ct := ""
	if method != "GET" {
		if in == nil {
			in = struct{}{}
		}
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, ct = bytes.NewReader(b), "application/json"
	}
	resp, err := r.do(ctx, method, path, nil, body, ct, nil, session)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return toRPCError(err)
	}
	if resp.StatusCode >= 400 {
		e := httpErrorOf(resp.StatusCode, data)
		if !session && resp.StatusCode == 401 {
			return &Error{Code: CodeAuthRequired, Message: e.Message, Status: 401, Extra: map[string]any{"server_code": e.Code}}
		}
		return e
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// 服务器连接状态（照 Lemi：connected / connecting / offline / auth_required / error）。
const (
	srvConnected    = "connected"
	srvConnecting   = "connecting"
	srvOffline      = "offline"
	srvAuthRequired = "auth_required"
)

// serverView 是 ws.list 的 Workspace.server 与 server.state 事件的内容（§4.2）：
// {seq, state, stage, user: {id, username, display_name} | null, username, error}。
// stage 是登录流程走到哪一步："" 表示不在登录流程里，totp / totp_setup 表示等两步验证。
type serverView struct {
	Seq      int64          `json:"seq"`
	State    string         `json:"state"`
	Stage    string         `json:"stage"`
	User     map[string]any `json:"user"`
	Username string         `json:"username"`
	Error    string         `json:"error"`
}

var serverSeq atomic.Int64

func (c *Core) serverViewOf(it wsItem, state, msg string) serverView {
	v := serverView{Seq: serverSeq.Add(1), State: state, Username: it.Username, Error: msg}
	c.srvMu.Lock()
	r := c.remotes[it.ID]
	c.srvMu.Unlock()
	if r != nil {
		r.mu.Lock()
		v.Stage = r.stage
		if state == "" {
			switch {
			case r.online:
				state = srvConnected
			case r.lastErr != "":
				state, v.Error = srvOffline, r.lastErr
			}
		}
		r.mu.Unlock()
	}
	if c.secrets.get("token", it.ID) == "" {
		state = srvAuthRequired
	} else if it.UserID != "" {
		v.User = map[string]any{"id": it.UserID, "username": it.Username, "display_name": it.DisplayName}
	}
	if state == "" {
		state = srvConnecting
		if st, _ := c.engineState(it.ID); st == engClosed {
			state = srvOffline // 引擎没开、还没连过：当离线显示，打开时再连
		}
	}
	v.State = state
	return v
}

func (c *Core) emitServerState(ws, state, msg string) {
	it, ok := c.ws.get(ws)
	if !ok {
		c.emit("server.state", map[string]any{"ws": ws, "state": state, "error": msg})
		return
	}
	v := c.serverViewOf(it, state, msg)
	c.emit("server.state", map[string]any{"ws": ws, "seq": v.Seq, "state": v.State, "stage": v.Stage, "user": v.User,
		"username": v.Username, "error": v.Error})
}

// ---------- 方法 ----------

// probeServer 检查地址上是不是 Lemon Note 服务器：GET /api/bootstrap。
func (r *remote) probe(ctx context.Context) (map[string]any, error) {
	var boot map[string]any
	if err := r.json(ctx, "GET", "/api/bootstrap", nil, &boot, true); err != nil {
		return nil, err
	}
	if _, ok := boot["version"]; !ok {
		return nil, badRequest("这个地址不是 Lemon Note 服务器")
	}
	if boot["mode"] == "setup" {
		return nil, badRequest("这台服务器还没有完成首次设置，请先在浏览器里设置")
	}
	return boot, nil
}

// ws.add_server {url, cache_mode: full|ondemand, folder?, cache_limit_mb?, name?} → {ws, needs_login: true, server: {site_name, version}, insecure}
func (c *Core) mWSAddServer(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		URL          string `json:"url"`
		CacheMode    string `json:"cache_mode"`
		Folder       string `json:"folder"`
		CacheLimitMB *int64 `json:"cache_limit_mb"`
		Name         string `json:"name"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	origin, host, err := normalizeServerURL(in.URL)
	if err != nil {
		return nil, err
	}
	if in.CacheMode == "" {
		in.CacheMode = "ondemand"
	}
	if in.CacheMode != "full" && in.CacheMode != "ondemand" {
		return nil, badRequest("cache_mode 只能是 full 或 ondemand")
	}
	if c.isMobile() {
		in.Folder = "" // 移动端的完整副本不投影成文件（§19.1）
	} else if in.CacheMode == "full" && strings.TrimSpace(in.Folder) == "" {
		return nil, badRequest("完整副本模式需要选择一个本机文件夹")
	}
	probe, err := newRemote(c, "", origin)
	if err != nil {
		return nil, err
	}
	defer probe.stop()
	boot, err := probe.probe(ctx)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		if s, _ := boot["site_name"].(string); s != "" {
			name = s
		} else {
			name = host
		}
	}
	it, err := c.ws.add(wsItem{Kind: wsServer, Name: name, URL: origin, CacheMode: in.CacheMode, Folder: strings.TrimSpace(in.Folder), CacheLimitMB: in.CacheLimitMB})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ws": c.wsView(ctx, it), "needs_login": true, "insecure": insecureHost(origin, host),
		"server": map[string]any{"site_name": boot["site_name"], "version": boot["version"], "allow_registration": boot["allow_registration"]}}, nil
}

// server.trust {url | ws, fingerprint} → {}：用户确认后固定证书指纹（§4.1 tls_untrusted）。
func (c *Core) mServerTrust(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS          string `json:"ws"`
		URL         string `json:"url"`
		Fingerprint string `json:"fingerprint"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	raw := in.URL
	if in.WS != "" {
		it, ok := c.ws.get(in.WS)
		if !ok {
			return nil, Errf(CodeWSUnknown, "没有这个工作区")
		}
		raw = it.URL
	}
	origin, _, err := normalizeServerURL(raw)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(in.Fingerprint, "SHA256:") {
		return nil, badRequest("fingerprint 应为 SHA256:… 形式")
	}
	if err := c.secrets.set("pin", origin, in.Fingerprint); err != nil {
		return nil, err
	}
	c.srvMu.Lock()
	for _, r := range c.remotes {
		if r.origin == origin {
			r.tr.CloseIdleConnections()
		}
	}
	c.srvMu.Unlock()
	return map[string]any{}, nil
}

func (c *Core) serverItem(ws string) (wsItem, *remote, error) {
	it, ok := c.ws.get(ws)
	if !ok || it.Kind != wsServer {
		return wsItem{}, nil, Errf(CodeWSUnknown, "没有这个服务器工作区")
	}
	r, err := c.remoteFor(it)
	return it, r, err
}

// server.login {ws, username, password} → {stage: "done"|"totp"|"totp_setup", user?}
func (c *Core) mServerLogin(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS         string `json:"ws"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		DeviceName string `json:"device_name"` // 设备令牌名称里的设备名（移动端传「某某的 iPhone」）
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, r, err := c.serverItem(in.WS)
	if err != nil {
		return nil, err
	}
	jar, _ := cookiejar.New(nil)
	r.mu.Lock()
	r.jar, r.csrf, r.stage, r.deviceName = jar, "", "", strings.TrimSpace(in.DeviceName)
	r.mu.Unlock()
	if _, err := r.probe(ctx); err != nil {
		return nil, err
	}
	var out struct {
		User             json.RawMessage `json:"user"`
		CSRF             string          `json:"csrf"`
		MFARequired      bool            `json:"mfa_required"`
		MFASetupRequired bool            `json:"mfa_setup_required"`
	}
	if err := r.json(ctx, "POST", "/api/auth/login", map[string]string{"username": in.Username, "password": in.Password}, &out, true); err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.csrf = out.CSRF
	r.mu.Unlock()
	if _, err := c.ws.update(it.ID, func(x *wsItem) error { x.Username = strings.TrimSpace(in.Username); return nil }); err != nil {
		return nil, err
	}
	switch {
	case out.MFARequired:
		r.setStage("totp")
		return map[string]any{"stage": "totp"}, nil
	case out.MFASetupRequired:
		r.setStage("totp_setup")
		return map[string]any{"stage": "totp_setup"}, nil
	}
	return c.finishLogin(ctx, it, r)
}

func (r *remote) setStage(s string) {
	r.mu.Lock()
	r.stage = s
	r.mu.Unlock()
}

// server.mfa {ws, code} → {stage, user?}：两步验证码或恢复码。
func (c *Core) mServerMFA(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS   string `json:"ws"`
		Code string `json:"code"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, r, err := c.serverItem(in.WS)
	if err != nil {
		return nil, err
	}
	var out struct {
		CSRF             string `json:"csrf"`
		MFASetupRequired bool   `json:"mfa_setup_required"`
	}
	if err := r.json(ctx, "POST", "/api/auth/mfa", map[string]string{"code": strings.TrimSpace(in.Code)}, &out, true); err != nil {
		return nil, err
	}
	if out.CSRF != "" {
		r.mu.Lock()
		r.csrf = out.CSRF
		r.mu.Unlock()
	}
	if out.MFASetupRequired {
		r.setStage("totp_setup")
		return map[string]any{"stage": "totp_setup"}, nil
	}
	return c.finishLogin(ctx, it, r)
}

// server.totp_setup {ws} → {secret, otpauth, qr}：管理员要求所有账号启用两步验证时，登录流程里先绑定。
func (c *Core) mServerTOTPSetup(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	_, r, err := c.serverItem(in.WS)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := r.json(ctx, "POST", "/api/me/totp/setup", nil, &out, true); err != nil {
		return nil, err
	}
	for _, k := range []string{"otpauth", "url", "uri", "otpauth_url"} {
		if s, ok := out[k].(string); ok && s != "" {
			if q, err := makeQR(s); err == nil {
				out["qr"] = q
			}
			break
		}
	}
	return out, nil
}

// server.totp_confirm {ws, code, ...} → {stage, recovery_codes?}：确认绑定后完成登录。
func (c *Core) mServerTOTPConfirm(ctx context.Context, p json.RawMessage) (any, error) {
	var in map[string]any
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	ws, _ := in["ws"].(string)
	delete(in, "ws")
	it, r, err := c.serverItem(ws)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := r.json(ctx, "POST", "/api/me/totp/enable", in, &out, true); err != nil {
		return nil, err
	}
	res, err := c.finishLogin(ctx, it, r)
	if err != nil {
		return nil, err
	}
	if m, ok := res.(map[string]any); ok {
		m["recovery_codes"] = out["recovery_codes"]
	}
	return res, nil
}

// finishLogin 会话已通过：换设备令牌、记下用户、注销会话、启动副本引擎与同步。
func (c *Core) finishLogin(ctx context.Context, it wsItem, r *remote) (any, error) {
	host := c.hostname()
	r.mu.Lock()
	if r.deviceName != "" {
		host = r.deviceName
	}
	r.mu.Unlock()
	name := host + " 上的 Lemon Note"
	if c.effectiveLang() == "en" {
		name = "Lemon Note on " + host
	}
	var tok struct {
		Token string `json:"token"`
		ID    string `json:"id"`
		User  struct {
			ID          string `json:"id"`
			Username    string `json:"username"`
			DisplayName string `json:"display_name"`
		} `json:"user"`
	}
	if err := r.json(ctx, "POST", "/api/auth/device-token", map[string]string{"name": name}, &tok, true); err != nil {
		return nil, err
	}
	if tok.Token == "" {
		return nil, Errf(CodeVersionUnsupported, "服务器不支持设备令牌，请升级服务器")
	}
	// 换了账号：旧副本不能再用
	if it.UserID != "" && it.UserID != tok.User.ID {
		c.closeEngine(it.ID, "account_changed")
		c.dropReplica(it)
	}
	if err := c.secrets.set("token", it.ID, tok.Token); err != nil {
		return nil, err
	}
	_ = c.secrets.set("device", it.ID, tok.ID)
	_ = r.json(ctx, "POST", "/api/auth/logout", nil, nil, true)
	r.mu.Lock()
	r.jar, r.csrf, r.stage = nil, "", ""
	r.mu.Unlock()
	it, err := c.ws.update(it.ID, func(x *wsItem) error {
		x.UserID = tok.User.ID
		if tok.User.Username != "" {
			x.Username = tok.User.Username
		}
		x.DisplayName = tok.User.DisplayName
		return nil
	})
	if err != nil {
		return nil, err
	}
	c.emitServerState(it.ID, srvConnected, "")
	// 引擎在后台打开（完整副本第一次要下载全部内容）
	go func() {
		if _, err := c.openReplicaEngine(context.Background(), it); err != nil {
			c.log.Warn("打开副本引擎失败", "ws", it.ID, "err", err)
		}
	}()
	return map[string]any{"stage": "done", "user": tok.User, "ws": c.wsView(ctx, it)}, nil
}

// server.logout {ws} → {}：撤销设备令牌（尽力）、删掉本机令牌；副本与外箱保留，重新登录后继续。
func (c *Core) mServerLogout(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, r, err := c.serverItem(in.WS)
	if err != nil {
		return nil, err
	}
	if id := c.secrets.get("device", it.ID); id != "" {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		_ = r.json(cctx, "DELETE", "/api/me/devices/"+url.PathEscape(id), nil, nil, false)
		cancel()
	}
	c.stopSyncer(it.ID)
	_ = c.secrets.set("token", it.ID, "")
	_ = c.secrets.set("device", it.ID, "")
	c.emitServerState(it.ID, srvAuthRequired, "")
	return map[string]any{}, nil
}

// server.me {ws} → 服务器上的当前用户（GET /api/auth/me）。
func (c *Core) mServerMe(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	_, r, err := c.serverItem(in.WS)
	if err != nil {
		return nil, err
	}
	if r.token() == "" {
		return nil, Errf(CodeAuthRequired, "需要登录")
	}
	var out map[string]any
	if err := r.json(ctx, "GET", "/api/auth/me", nil, &out, false); err != nil {
		return nil, err
	}
	return out, nil
}

// server.spaces {ws} → GET /api/spaces（托管时选目标空间、添加服务器后列出空间）。
func (c *Core) mServerSpaces(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	_, r, err := c.serverItem(in.WS)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := r.json(ctx, "GET", "/api/spaces", nil, &out, false); err != nil {
		return nil, err
	}
	return out, nil
}

// server.reconnect {ws} → {}：立即重连并同步。
func (c *Core) mServerReconnect(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, _, err := c.serverItem(in.WS)
	if err != nil {
		return nil, err
	}
	if s := c.syncerOf(it.ID); s != nil {
		s.Resume()
		go func() { _ = s.SyncNow(context.Background()) }()
		return map[string]any{}, nil
	}
	if _, err := c.openReplicaEngine(ctx, it); err != nil {
		return nil, err
	}
	return map[string]any{}, nil
}

// server.change_password {ws, old, new} → {stage: "done"}：修改服务器账号的口令。
// 服务器只允许会话修改口令：登录流程里直接用当前会话；已经换成设备令牌时先用旧口令登录一次（要两步验证时回 stage = totp，
// 界面走 server.mfa 后再调一次本方法）。
func (c *Core) mServerChangePassword(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS  string `json:"ws"`
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	it, r, err := c.serverItem(in.WS)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	hasSession := r.jar != nil && r.stage == ""
	r.mu.Unlock()
	if !hasSession {
		jar, _ := cookiejar.New(nil)
		r.mu.Lock()
		r.jar, r.csrf = jar, ""
		r.mu.Unlock()
		var out struct {
			CSRF        string `json:"csrf"`
			MFARequired bool   `json:"mfa_required"`
		}
		if err := r.json(ctx, "POST", "/api/auth/login", map[string]string{"username": it.Username, "password": in.Old}, &out, true); err != nil {
			return nil, err
		}
		r.mu.Lock()
		r.csrf = out.CSRF
		r.mu.Unlock()
		if out.MFARequired {
			r.setStage("totp")
			return map[string]any{"stage": "totp"}, nil
		}
	}
	if err := r.json(ctx, "POST", "/api/me/password", map[string]string{"old_password": in.Old, "new_password": in.New}, nil, true); err != nil {
		return nil, err
	}
	// 只为改口令建的会话用完就注销（登录流程中的会话由 finishLogin 注销）
	if !hasSession && r.token() != "" {
		_ = r.json(ctx, "POST", "/api/auth/logout", nil, nil, true)
		r.mu.Lock()
		r.jar, r.csrf = nil, ""
		r.mu.Unlock()
	}
	return map[string]any{"stage": "done"}, nil
}
