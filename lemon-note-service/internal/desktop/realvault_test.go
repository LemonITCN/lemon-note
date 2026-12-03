package desktop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// 本机实测（docs/desktop.md §17 验收用例）：LEMON_NOTE_REAL_VAULT=<Obsidian 库> LEMON_NOTE_REAL_OUT=<空的输出文件夹> go test -run TestRealVault -v
// 只打印统计（页面数、数据库、附件、报告里各类降级的条数），不打印笔记内容。没设环境变量时跳过。
func TestRealVault(t *testing.T) {
	src, out := os.Getenv("LEMON_NOTE_REAL_VAULT"), os.Getenv("LEMON_NOTE_REAL_OUT")
	if src == "" || out == "" {
		t.Skip("没有设置 LEMON_NOTE_REAL_VAULT / LEMON_NOTE_REAL_OUT")
	}
	c, _ := startCore(t)
	dst := filepath.Join(out, "仓库")
	var r struct {
		Task string `json:"task"`
	}
	start := time.Now()
	call(t, c, "import.obsidian_to_vault", map[string]any{"source_path": src, "target_path": dst, "open": true}, &r)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	ev, err := c.WaitEvent(ctx, "ws.task", 0, func(p json.RawMessage) bool {
		var x struct{ Task, Status string }
		_ = json.Unmarshal(p, &x)
		return x.Task == r.Task && (x.Status == "done" || x.Status == "failed")
	})
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Status string          `json:"status"`
		Error  json.RawMessage `json:"error"`
		Report struct {
			Pages, Databases, Rows, Files int
			Omitted                       int `json:"omitted_warnings"`
			Warnings                      []struct{ Code, Detail string }
		} `json:"report"`
	}
	_ = json.Unmarshal(ev.P, &res)
	t.Logf("状态 %s，用时 %s", res.Status, time.Since(start).Round(time.Second))
	if res.Status != "done" {
		t.Fatalf("失败：%s", res.Error)
	}
	rp := res.Report
	t.Logf("页面 %d，数据库 %d，行 %d，附件与文件 %d，报告条数 %d（另有 %d 条未列出）", rp.Pages, rp.Databases, rp.Rows, rp.Files, len(rp.Warnings), rp.Omitted)
	counts := map[string]int{}
	for _, w := range rp.Warnings {
		counts[w.Code]++
	}
	var codes []string
	for k := range counts {
		codes = append(codes, k)
	}
	sort.Strings(codes)
	for _, k := range codes {
		t.Logf("  %-28s %d", k, counts[k])
	}
	if os.Getenv("LEMON_NOTE_REAL_DETAIL") != "" {
		for _, w := range rp.Warnings {
			if w.Code != "prop_dropped" {
				t.Logf("  [%s] %s", w.Code, w.Detail)
			}
		}
	}
	// 输出仓库的文件统计
	var md, other, dirs int
	var size int64
	_ = filepath.WalkDir(dst, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".lemon" {
				return filepath.SkipDir
			}
			dirs++
			return nil
		}
		info, _ := d.Info()
		if info != nil {
			size += info.Size()
		}
		if filepath.Ext(p) == ".md" {
			md++
		} else {
			other++
		}
		return nil
	})
	t.Log(fmt.Sprintf("新仓库：%d 个 .md、%d 个其他文件、%d 个文件夹、共 %.1f MB", md, other, dirs, float64(size)/(1<<20)))
}
