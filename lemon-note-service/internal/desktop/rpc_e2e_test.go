package desktop_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop/rpctest"
)

func startCore(t *testing.T) (*rpctest.Client, string) {
	t.Helper()
	dir := t.TempDir()
	c, _ := rpctest.StartCore(t, desktop.Options{DataDir: filepath.Join(dir, "data"), Methods: desktop.EngineMethods()})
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

func TestEditTextAndEditApply(t *testing.T) {
	c, dir := startCore(t)
	var ov struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	root := filepath.Join(dir, "库")
	call(t, c, "ws.open_vault", map[string]any{"path": root, "create": true}, &ov)
	ws := ov.WS.ID
	var spaces struct {
		Body struct {
			Spaces []struct {
				Space struct {
					ID string `json:"id"`
				} `json:"space"`
			} `json:"spaces"`
		} `json:"body"`
	}
	call(t, c, "api", map[string]any{"ws": ws, "path": "/api/spaces"}, &spaces)
	var pg struct {
		Body struct {
			Page struct {
				ID string `json:"id"`
			} `json:"page"`
		} `json:"body"`
	}
	call(t, c, "api", map[string]any{"ws": ws, "method": "POST", "path": "/api/pages", "body": map[string]any{
		"space_id": spaces.Body.Spaces[0].Space.ID, "title": "打字",
		"blocks": []any{map[string]any{"type": "paragraph", "data": map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "你好"}}}}}}}, &pg)
	var doc struct {
		Body struct {
			Blocks []struct {
				ID string `json:"id"`
			} `json:"blocks"`
		} `json:"body"`
	}
	call(t, c, "api", map[string]any{"ws": ws, "path": "/api/pages/" + pg.Body.Page.ID}, &doc)
	if len(doc.Body.Blocks) != 1 {
		t.Fatalf("应有一个块：%+v", doc)
	}
	var et struct {
		Block struct {
			Data json.RawMessage `json:"data"`
		} `json:"block"`
	}
	call(t, c, "edit.text", map[string]any{"ws": ws, "page": pg.Body.Page.ID, "block": doc.Body.Blocks[0].ID, "leaf": 0, "from": 2, "to": 2, "text": "世界"}, &et)
	if !strings.Contains(string(et.Block.Data), "你好世界") {
		t.Fatalf("edit.text 结果不对：%s", et.Block.Data)
	}
	// 文件也跟着写出
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, _ := os.ReadFile(filepath.Join(root, "打字.md"))
		if strings.Contains(string(b), "你好世界") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("文件没有更新：%s", b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// 编辑语义已接上
	var items json.RawMessage
	call(t, c, "edit.slash_items", map[string]any{"lang": "zh-CN"}, &items)
	if len(items) < 10 {
		t.Fatalf("edit.slash_items 没有结果")
	}
}

func TestAPISaveAndAgentWatchErrors(t *testing.T) {
	c, dir := startCore(t)
	var ov struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.open_vault", map[string]any{"path": filepath.Join(dir, "库"), "create": true}, &ov)
	ws := ov.WS.ID
	var spaces struct {
		Body struct {
			Spaces []struct {
				Space struct {
					ID string `json:"id"`
				} `json:"space"`
			} `json:"spaces"`
		} `json:"body"`
	}
	call(t, c, "api", map[string]any{"ws": ws, "path": "/api/spaces"}, &spaces)
	var pg struct {
		Body struct {
			Page struct {
				ID string `json:"id"`
			} `json:"page"`
		} `json:"body"`
	}
	call(t, c, "api", map[string]any{"ws": ws, "method": "POST", "path": "/api/pages", "body": map[string]any{"space_id": spaces.Body.Spaces[0].Space.ID, "title": "导出我"}}, &pg)
	out := filepath.Join(dir, "导出")
	var saved struct {
		Path string `json:"path"`
	}
	call(t, c, "api.save", map[string]any{"ws": ws, "path": "/api/pages/" + pg.Body.Page.ID + "/export", "query": map[string]any{"format": "md"}, "to": out}, &saved)
	if b, err := os.ReadFile(saved.Path); err != nil || !strings.HasPrefix(saved.Path, out) {
		t.Fatalf("api.save 没有存下来：%v %s", err, b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := c.Call(ctx, "agent.watch", map[string]any{"ws": ws, "run_id": "01aaaaaaaaaaaaaaaaaaaaaaaa"}); err == nil || !strings.Contains(err.Error(), "not_found") {
		t.Fatalf("不存在的运行应回 not_found：%v", err)
	}
	call(t, c, "agent.unwatch", map[string]any{"ws": ws, "run_id": "01aaaaaaaaaaaaaaaaaaaaaaaa"}, nil)
	call(t, c, "ws.send", map[string]any{"ws": ws, "msg": map[string]any{"type": "client_tool_result", "data": map[string]any{"call_id": "x"}}}, nil)
}
