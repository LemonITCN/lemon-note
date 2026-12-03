package desktop_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalMCP(t *testing.T) {
	c, dir := startCore(t)
	var ov struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.open_vault", map[string]any{"path": filepath.Join(dir, "库"), "create": true}, &ov)
	var on struct {
		Enabled  bool              `json:"enabled"`
		URL      string            `json:"url"`
		Token    string            `json:"token"`
		Snippets map[string]string `json:"snippets"`
	}
	call(t, c, "mcp.set", map[string]any{"ws": ov.WS.ID, "enabled": true}, &on)
	if !on.Enabled || on.Token == "" || !strings.HasPrefix(on.URL, "http://127.0.0.1:") || !strings.Contains(on.Snippets["claude_code"], on.Token) {
		t.Fatalf("mcp.set 返回不对：%+v", on)
	}
	init := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	do := func(hdr map[string]string) (int, string) {
		req, _ := http.NewRequest("POST", on.URL, bytes.NewReader(init))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for k, v := range hdr {
			if k == "Host" {
				req.Host = v
				continue
			}
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := do(map[string]string{"Authorization": "Bearer " + on.Token}); code != 200 || !strings.Contains(body, "serverInfo") {
		t.Fatalf("带令牌应能初始化：%d %s", code, body)
	}
	if code, _ := do(nil); code != 401 {
		t.Fatalf("没有令牌应 401：%d", code)
	}
	if code, _ := do(map[string]string{"Authorization": "Bearer " + on.Token, "Origin": "https://evil.example"}); code != 403 {
		t.Fatalf("浏览器请求应被拒：%d", code)
	}
	if code, _ := do(map[string]string{"Authorization": "Bearer " + on.Token, "Host": "evil.example:47310"}); code != 403 {
		t.Fatalf("Host 不对应被拒：%d", code)
	}
	var reset struct {
		Token string `json:"token"`
	}
	call(t, c, "mcp.reset_token", map[string]any{"ws": ov.WS.ID}, &reset)
	if code, _ := do(map[string]string{"Authorization": "Bearer " + on.Token}); code != 401 {
		t.Fatalf("重置后旧令牌应失效：%d", code)
	}
	var st json.RawMessage
	call(t, c, "mcp.status", map[string]any{"ws": ov.WS.ID}, &st)
	if strings.Contains(string(st), reset.Token) {
		t.Fatal("mcp.status 不应返回令牌")
	}
	call(t, c, "mcp.set", map[string]any{"ws": ov.WS.ID, "enabled": false}, nil)
}
