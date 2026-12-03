package desktop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop/rpctest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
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

// TestRealVaultReopen 用转换好的仓库（LEMON_NOTE_REAL_OUT/仓库）量打开时间：
// 本机缓存是空的（相当于换了台机器）时 ws.open_vault 不等大文件的 sha256；缓存在时再打开只看 mtime / 大小。
// 只输出统计，不输出笔记内容。
func TestRealVaultReopen(t *testing.T) {
	out := os.Getenv("LEMON_NOTE_REAL_OUT")
	if out == "" || os.Getenv("LEMON_NOTE_REAL_REOPEN") == "" {
		t.Skip("没有设置 LEMON_NOTE_REAL_OUT / LEMON_NOTE_REAL_REOPEN")
	}
	dst := filepath.Join(out, "仓库")
	mtimes := func() map[string]int64 {
		m := map[string]int64{}
		_ = filepath.WalkDir(dst, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				if d != nil && d.IsDir() && d.Name() == ".lemon" {
					return filepath.SkipDir
				}
				return nil
			}
			if info, e := d.Info(); e == nil {
				m[p] = info.ModTime().UnixNano()
			}
			return nil
		})
		return m
	}
	before := mtimes()
	data := filepath.Join(t.TempDir(), "data")
	open := func(label string) {
		c, wait := rpctest.StartCore(t, desktop.Options{DataDir: data, Methods: desktop.EngineMethods()})
		call(t, c, "core.hello", map[string]any{"ui": "macos", "lang": "zh-CN"}, nil)
		start := time.Now()
		call(t, c, "ws.open_vault", map[string]any{"path": dst}, nil)
		t.Logf("%s：ws.open_vault 用时 %s", label, time.Since(start).Round(time.Millisecond))
		start = time.Now()
		_ = wait()
		t.Logf("%s：关闭（含后台核对收尾）用时 %s", label, time.Since(start).Round(time.Millisecond))
	}
	open("第一次（本机缓存为空）")
	open("第二次（缓存在）")
	changed := 0
	after := mtimes()
	for p, m := range before {
		if after[p] != m {
			changed++
		}
	}
	t.Logf("仓库文件 %d 个，被改写 %d 个", len(before), changed)
}

// TestRealVaultHost 把真实库（只读）转换到 LEMON_NOTE_REAL_OUT 下的新仓库，再托管到本测试自己起的服务器，量用时与内存。
// 只输出统计。LEMON_NOTE_REAL_HOST=1 时才跑。
func TestRealVaultHost(t *testing.T) {
	src, out := os.Getenv("LEMON_NOTE_REAL_VAULT"), os.Getenv("LEMON_NOTE_REAL_OUT")
	if src == "" || out == "" || os.Getenv("LEMON_NOTE_REAL_HOST") == "" {
		t.Skip("没有设置 LEMON_NOTE_REAL_VAULT / LEMON_NOTE_REAL_OUT / LEMON_NOTE_REAL_HOST")
	}
	srv := newTestServer(t)
	if mb, _ := strconv.Atoi(os.Getenv("LEMON_NOTE_REAL_MAX_UPLOAD_MB")); mb > 0 {
		// 服务器默认附件上限 200 MB：调大后量全部内容的上传
		sys := srv.svc.Settings.System(context.Background())
		sys.MaxUploadMB = mb
		if err := srv.svc.Settings.SaveSystem(context.Background(), srv.user.ID, sys); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := startCore(t)
	dst := filepath.Join(out, "托管仓库")
	_ = os.RemoveAll(dst)
	var r struct {
		Task string `json:"task"`
	}
	start := time.Now()
	call(t, c, "import.obsidian_to_vault", map[string]any{"source_path": src, "target_path": dst}, &r)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if _, err := c.WaitEvent(ctx, "ws.task", 0, func(p json.RawMessage) bool {
		var x struct{ Task, Status string }
		_ = json.Unmarshal(p, &x)
		return x.Task == r.Task && (x.Status == "done" || x.Status == "failed")
	}); err != nil {
		t.Fatal(err)
	}
	t.Logf("导入：%s", time.Since(start).Round(time.Second))
	var list struct {
		Workspaces []struct{ ID, Kind string } `json:"workspaces"`
	}
	call(t, c, "ws.list", nil, &list)
	vws := ""
	for _, w := range list.Workspaces {
		if w.Kind == "vault" {
			vws = w.ID
		}
	}
	el, total, peak := hostAndWatch(t, c, srv, vws, 3*time.Minute)
	var nFiles int
	var bytes int64
	_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*), coalesce(sum(size),0) FROM files WHERE deleted_at IS NULL").Scan(&nFiles, &bytes)
	t.Logf("托管：%s，变更 %d 条，服务器附件 %d 个 %.1f MB，测试进程堆峰值 %.0f MB", el.Round(time.Second), total, nFiles, float64(bytes)/(1<<20), float64(peak)/(1<<20))
}
