package desktop_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 公共引擎（模块 D）接进核心：core.icons / core.palette 只有一份（render 包）、render.* 可用且结果进磁盘缓存 render/、
// graph.get 带布局与按类型的节点颜色。
func TestRenderWiring(t *testing.T) {
	c, dir := startCore(t)
	var ic struct {
		Icons     map[string]json.RawMessage `json:"icons"`
		FileKinds map[string]string          `json:"file_kinds"`
	}
	call(t, c, "core.icons", nil, &ic)
	if len(ic.Icons) < 400 || ic.Icons["lucide:rocket"] == nil || ic.Icons["file:pdf"] == nil || ic.FileKinds["pdf"] != "file:pdf" {
		t.Fatalf("core.icons 应含网页版图标、Lucide 与文件类型图标：%d", len(ic.Icons))
	}
	var pal map[string]any
	call(t, c, "core.palette", map[string]any{"theme": "dark", "accent": "lemon"}, &pal)
	if pal["bg"] != "#191919" || pal["accent"] == nil || pal["shadow-pop"] == nil {
		t.Fatalf("core.palette 不对：%v %v", pal["bg"], pal["accent"])
	}
	call(t, c, "core.set_theme", map[string]any{"theme": "dark"}, nil)
	var mm struct {
		Scene json.RawMessage `json:"scene"`
		Error json.RawMessage `json:"error"`
	}
	params := map[string]any{"code": "graph TD\n  A[开始] --> B[结束]"}
	call(t, c, "render.mermaid", params, &mm)
	if len(mm.Scene) == 0 || (len(mm.Error) > 0 && string(mm.Error) != "null") {
		t.Fatalf("render.mermaid 应出场景：%s", mm.Error)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "data", "cache", "render", "*", "*.json"))
	if len(files) == 0 {
		t.Fatal("绘制结果应进磁盘缓存 render/")
	}
	var again struct {
		Scene json.RawMessage `json:"scene"`
	}
	call(t, c, "render.mermaid", params, &again)
	if string(again.Scene) != string(mm.Scene) {
		t.Fatal("命中磁盘缓存的结果应与第一次相同")
	}
	// 图谱：本地仓库两个互相链接的页面
	var ov struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.open_vault", map[string]any{"path": filepath.Join(dir, "库"), "create": true}, &ov)
	if err := os.WriteFile(filepath.Join(dir, "库", "甲.md"), []byte("链到 [[乙]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "库", "乙.md"), []byte("链回 [[甲]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var g struct {
		Nodes []struct {
			Title, Kind, Color string
			X, Y               float64
		} `json:"nodes"`
		LaidOut bool `json:"laid_out"`
	}
	for i := 0; i < 100; i++ {
		call(t, c, "graph.get", map[string]any{"ws": ov.WS.ID, "scope": "all"}, &g)
		n := 0
		for _, x := range g.Nodes {
			if x.Title == "甲" || x.Title == "乙" {
				n++
			}
		}
		if n == 2 {
			break
		}
		waitShort()
	}
	if !g.LaidOut || len(g.Nodes) < 2 {
		t.Fatalf("graph.get 应带布局：%+v", g)
	}
	for _, x := range g.Nodes {
		if !strings.HasPrefix(x.Color, "#") {
			t.Fatalf("节点应按类型带颜色：%+v", x)
		}
	}
}

func waitShort() { time.Sleep(100 * time.Millisecond) }
