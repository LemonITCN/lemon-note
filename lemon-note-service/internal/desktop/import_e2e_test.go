package desktop_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestObsidianToVault(t *testing.T) {
	c, dir := startCore(t)
	src := filepath.Join(dir, "Obsidian 库")
	writeFiles(t, src, map[string]string{
		".obsidian/app.json": "{}",
		"首页.md":              "---\ntags: [a]\ncssclasses: [x]\n---\n见 [[项目/计划]] 与 ![[图/示意.png]]\n\n> [!note]+ 可折叠\n> 内容\n",
		"项目/计划.md":           "# 计划\n\n回到 [[首页]]，不存在的 [[没有这篇]]\n",
		"项目/项目.md":           "文件夹笔记正文\n",
		"图/示意.png":           "\x89PNG\r\n\x1a\nxxxxxxxx",
		"资料/合同.pdf":          "%PDF-1.4 test",
		"资料/备份.zip":          "PK\x05\x06" + strings.Repeat("\x00", 18),
		"任务/任务.base":         "filters:\n  and:\n    - note[\"base\"] == link(\"任务.base\")\nproperties:\n  file.name:\n    displayName: 名字\nviews:\n  - type: table\n    name: 表\n    order:\n      - file.name\n      - 状态\n",
		"任务/写代码.md":          "---\nbase: \"[[任务.base]]\"\n状态: 进行中\n---\n正文\n",
	})
	// 打开 Obsidian 库应提示走导入
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := c.Call(ctx, "ws.open_vault", map[string]any{"path": src}); err == nil || !strings.Contains(err.Error(), "obsidian_vault") {
		t.Fatalf("打开 Obsidian 库应回 obsidian_vault：%v", err)
	}
	var r struct {
		Task       string `json:"task"`
		TargetPath string `json:"target_path"`
	}
	call(t, c, "import.obsidian_to_vault", map[string]any{"source_path": src}, &r)
	ev, err := c.WaitEvent(ctx, "ws.task", 0, func(p json.RawMessage) bool {
		var x struct{ Task, Status string }
		_ = json.Unmarshal(p, &x)
		return x.Task == r.Task && (x.Status == "done" || x.Status == "failed")
	})
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Status string `json:"status"`
		Error  any    `json:"error"`
		Report struct {
			Pages, Databases, Rows, Files int
			Warnings                      []struct{ Code string } `json:"warnings"`
		} `json:"report"`
	}
	_ = json.Unmarshal(ev.P, &res)
	if res.Status != "done" {
		t.Fatalf("转换失败：%s", ev.P)
	}
	dst := r.TargetPath
	if !strings.HasSuffix(dst, "Obsidian 库（柠檬笔记）") {
		t.Fatalf("默认目标位置不对：%s", dst)
	}
	for _, f := range []string{"首页.md", "项目.md", "项目/计划.md", "图/示意.png", "资料/合同.pdf", "资料/备份.zip", "任务/_database.json", "任务/写代码.md"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(f))); err != nil {
			t.Errorf("新仓库里应有 %s：%v", f, err)
		}
	}
	home, _ := os.ReadFile(filepath.Join(dst, "首页.md"))
	for _, want := range []string{"tags: [a]", "[[计划]]", "![[示意.png]]", "<callout"} {
		if !strings.Contains(string(home), want) {
			t.Errorf("首页.md 里应有 %q：\n%s", want, home)
		}
	}
	if strings.Contains(string(home), "cssclasses") {
		t.Errorf("cssclasses 应丢弃：\n%s", home)
	}
	plan, _ := os.ReadFile(filepath.Join(dst, "项目", "计划.md"))
	if !strings.Contains(string(plan), "[[没有这篇]]") {
		t.Errorf("未解析链接应原样写回：\n%s", plan)
	}
	// 源文件夹不动
	if _, err := os.Stat(filepath.Join(src, ".lemon")); err == nil {
		t.Fatal("源文件夹不应被改动")
	}
	if res.Report.Databases != 1 || res.Report.Rows != 1 {
		t.Fatalf("报告不对：%s", ev.P)
	}
}
