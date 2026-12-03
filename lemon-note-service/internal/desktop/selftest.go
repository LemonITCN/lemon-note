package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// SelfTest（docs/desktop.md §17）：在临时目录里起一个核心，经真实的 NDJSON 管道把 RPC 方法冒烟一遍：
// 握手、文案、图标、颜色、设置、命令表、新建仓库、经 api 建页读页、仓库设置、公共引擎的绘制、关闭。任何一步失败返回错误。
func SelfTest(ctx context.Context, log io.Writer, methods map[string]Handler) error {
	tmp, err := os.MkdirTemp("", "lemon-note-selftest-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := Run(ctx, Options{DataDir: filepath.Join(tmp, "data"), In: inR, Out: outW, Stderr: io.Discard, Methods: methods})
		_ = outW.Close()
		done <- err
	}()
	st := &selftester{w: inW, r: bufio.NewReaderSize(outR, 1<<20), log: log}
	err = st.run(filepath.Join(tmp, "vault"))
	_ = inW.Close()
	select {
	case e := <-done:
		if err == nil {
			err = e
		}
	case <-time.After(60 * time.Second):
		if err == nil {
			err = errors.New("核心 60 秒内没有退出")
		}
	}
	if err != nil {
		fmt.Fprintln(log, "自测失败：", err)
		return err
	}
	fmt.Fprintln(log, "自测通过")
	return nil
}

type selftester struct {
	w    io.Writer
	r    *bufio.Reader
	next int64
	log  io.Writer
}

func (s *selftester) call(m string, p any) (json.RawMessage, error) {
	s.next++
	id := s.next
	b, _ := json.Marshal(map[string]any{"id": id, "m": m, "p": p})
	if _, err := s.w.Write(append(b, '\n')); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		line, err := s.r.ReadBytes('\n')
		if err != nil {
			return nil, err
		}
		var msg struct {
			ID int64           `json:"id"`
			R  json.RawMessage `json:"r"`
			E  *Error          `json:"e"`
			Ev string          `json:"ev"`
		}
		if json.Unmarshal(line, &msg) != nil || msg.Ev != "" || msg.ID != id {
			continue
		}
		if msg.E != nil {
			return nil, fmt.Errorf("%s：%s %s", m, msg.E.Code, msg.E.Message)
		}
		fmt.Fprintf(s.log, "  %-24s 通过\n", m)
		return msg.R, nil
	}
	return nil, fmt.Errorf("%s 超时", m)
}

func (s *selftester) run(vaultDir string) error {
	steps := []struct {
		m string
		p any
	}{
		{"core.hello", map[string]any{"ui": "", "lang": "zh-CN", "theme": "light"}},
		{"core.strings", map[string]any{"lang": "en"}},
		{"core.icons", map[string]any{}},
		{"core.palette", map[string]any{"theme": "dark", "accent": "blue"}},
		{"core.settings.get", nil},
		{"cmd.list", nil},
		{"qr.encode", map[string]any{"text": "lemon-note"}},
		{"md.parse", map[string]any{"text": "# 标题\n\n正文 **粗体**"}},
	}
	for _, st := range steps {
		if _, err := s.call(st.m, st.p); err != nil {
			return err
		}
	}
	r, err := s.call("ws.open_vault", map[string]any{"path": vaultDir, "create": true})
	if err != nil {
		return err
	}
	var ov struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	_ = json.Unmarshal(r, &ov)
	ws := ov.WS.ID
	if _, err := s.call("ws.list", nil); err != nil {
		return err
	}
	r, err = s.call("api", map[string]any{"ws": ws, "method": "GET", "path": "/api/spaces"})
	if err != nil {
		return err
	}
	var spaces struct {
		Body struct {
			Spaces []struct {
				Space struct {
					ID string `json:"id"`
				} `json:"space"`
			} `json:"spaces"`
		} `json:"body"`
	}
	_ = json.Unmarshal(r, &spaces)
	if len(spaces.Body.Spaces) == 0 {
		return errors.New("仓库里没有空间")
	}
	r, err = s.call("api", map[string]any{"ws": ws, "method": "POST", "path": "/api/pages", "body": map[string]any{"space_id": spaces.Body.Spaces[0].Space.ID, "title": "自测页面"}})
	if err != nil {
		return err
	}
	var pg struct {
		Body struct {
			Page struct {
				ID string `json:"id"`
			} `json:"page"`
		} `json:"body"`
	}
	_ = json.Unmarshal(r, &pg)
	if pg.Body.Page.ID == "" {
		return errors.New("新建页面没有返回 id")
	}
	if _, err := s.call("api", map[string]any{"ws": ws, "method": "GET", "path": "/api/pages/" + pg.Body.Page.ID}); err != nil {
		return err
	}
	for _, m := range []string{"vault.settings.get", "vault.files", "sync.status", "mcp.status"} {
		if _, err := s.call(m, map[string]any{"ws": ws}); err != nil {
			return err
		}
	}
	if _, err := s.call("graph.get", map[string]any{"ws": ws, "scope": "all", "size": map[string]any{"w": 800, "h": 600}}); err != nil {
		return err
	}
	more := []struct {
		m string
		p any
	}{
		{"edit.slash_items", map[string]any{"lang": "zh-CN"}},
		{"render.mermaid", map[string]any{"code": "graph TD\n  A[自测] --> B[通过]"}},
		{"render.graphviz", map[string]any{"code": "digraph { 自测 -> 通过 }"}},
		{"render.math", map[string]any{"latex": `x = \frac{-b \pm \sqrt{b^2-4ac}}{2a}`, "display": true}},
		{"render.mindmap", map[string]any{"root": map[string]any{"id": "r", "text": "自测", "children": []any{map[string]any{"id": "a", "text": "分支"}}}}},
		{"render.icon_bitmap", map[string]any{"name": "lucide:rocket", "size": 16, "scale": 2}},
		{"code.tokens", map[string]any{"lang": "go", "text": "package main\nfunc main() {}"}},
		{"api", map[string]any{"ws": ws, "path": "/api/search", "query": map[string]any{"q": "自测", "mode": "titles"}}},
		{"vault.conflicts", map[string]any{"ws": ws}},
		{"vault.recovery", map[string]any{"ws": ws}},
		{"vault.secret.get", map[string]any{"ws": ws}},
		{"task.list", nil},
		{"core.trim_memory", nil},
		{"sync.flush_all", nil},
		{"ws.activate", map[string]any{"ws": ws}},
		{"core.logs", map[string]any{"tail": 10}},
	}
	for _, st := range more {
		if _, err := s.call(st.m, st.p); err != nil {
			return err
		}
	}
	return nil
}
