package desktop_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop/rpctest"
)

func startCore(t *testing.T) (*rpctest.Client, string) {
	t.Helper()
	dir := t.TempDir()
	c, _ := rpctest.StartCore(t, desktop.Options{DataDir: filepath.Join(dir, "data"), Methods: desktop.BuiltinEngineMethods()})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := c.Call(ctx, "core.hello", map[string]any{"ui": "macos", "lang": "zh-CN", "theme": "light"}); err != nil {
		t.Fatal(err)
	}
	return c, dir
}

func call(t *testing.T, c *rpctest.Client, m string, p any, out any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := c.CallInto(ctx, m, p, out); err != nil {
		t.Fatalf("%s：%v", m, err)
	}
}

func TestMinimalCoreVaultAPI(t *testing.T) {
	c, dir := startCore(t)
	var ov struct {
		WS struct {
			ID    string `json:"id"`
			State string `json:"state"`
			Kind  string `json:"kind"`
		} `json:"ws"`
	}
	call(t, c, "ws.open_vault", map[string]any{"path": filepath.Join(dir, "笔记"), "create": true}, &ov)
	if ov.WS.ID == "" || ov.WS.State != "ready" || ov.WS.Kind != "vault" {
		t.Fatalf("ws.open_vault 返回不对：%+v", ov)
	}
	var spaces struct {
		Status int `json:"status"`
		Body   struct {
			Spaces []struct {
				Space struct {
					ID string `json:"id"`
				} `json:"space"`
			} `json:"spaces"`
		} `json:"body"`
	}
	call(t, c, "api", map[string]any{"ws": ov.WS.ID, "path": "/api/spaces"}, &spaces)
	if len(spaces.Body.Spaces) != 1 {
		t.Fatalf("应有一个空间：%+v", spaces)
	}
	var pg struct {
		Body struct {
			Page struct {
				ID string `json:"id"`
			} `json:"page"`
		} `json:"body"`
	}
	call(t, c, "api", map[string]any{"ws": ov.WS.ID, "method": "POST", "path": "/api/pages", "body": map[string]any{"space_id": spaces.Body.Spaces[0].Space.ID, "title": "第一页"}}, &pg)
	var got struct {
		Body struct {
			Page struct {
				Title string `json:"title"`
			} `json:"page"`
		} `json:"body"`
	}
	call(t, c, "api", map[string]any{"ws": ov.WS.ID, "path": "/api/pages/" + pg.Body.Page.ID}, &got)
	if got.Body.Page.Title != "第一页" {
		t.Fatalf("读回的标题不对：%+v", got)
	}
	var list struct {
		Workspaces []json.RawMessage `json:"workspaces"`
		Active     string            `json:"active"`
	}
	call(t, c, "ws.list", nil, &list)
	if len(list.Workspaces) != 1 || list.Active != ov.WS.ID {
		t.Fatalf("ws.list 不对：%+v", list)
	}
	// 未知工作区
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := c.Call(ctx, "api", map[string]any{"ws": "nope", "path": "/api/spaces"})
	if e, ok := err.(*rpctest.Error); !ok || e.Code != "ws_unknown" {
		t.Fatalf("应回 ws_unknown：%v", err)
	}
}
