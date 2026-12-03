package desktop_test

import (
	"runtime/pprof"

	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/desktop/rpctest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 大量变更 + 附件的托管（第四轮验收问题）：生成一个 Obsidian 库（几千条变更、数百个附件、几百 MB），转换成仓库后托管到测试服务器，
// 外箱多于一批时要连续推到清空、附件全部上传、进度一直前进，并在合理时间内完成。go test -short 时跳过。
func TestHostLargeVault(t *testing.T) {
	if testing.Short() {
		t.Skip("-short：跳过大仓库托管")
	}
	notes, files, fileSize := 600, 300, 1<<20
	if os.Getenv("LEMON_NOTE_BIG_HOST_SMALL") != "" {
		notes, files, fileSize = 200, 40, 64<<10
	}
	srv := newTestServer(t)
	c, dir := startCore(t)
	src := filepath.Join(dir, "源库")
	if err := os.MkdirAll(filepath.Join(src, ".obsidian"), 0o755); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, fileSize)
	for i := 0; i < files; i++ {
		_, _ = rand.Read(buf)
		if err := os.WriteFile(filepath.Join(src, fmt.Sprintf("附件%03d.bin", i)), buf, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 一个超过服务器上限的附件（下面把上限设成 2 MB）：应转进「未能同步」，不挡其余内容
	big := make([]byte, 3<<20)
	_, _ = rand.Read(big)
	if err := os.WriteFile(filepath.Join(src, "超大附件.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	sys := srv.svc.Settings.System(context.Background())
	sys.MaxUploadMB = 2
	if err := srv.svc.Settings.SaveSystem(context.Background(), srv.user.ID, sys); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < notes; i++ {
		var b strings.Builder
		fmt.Fprintf(&b, "# 笔记 %d\n\n", i)
		for j := 0; j < 8; j++ {
			fmt.Fprintf(&b, "第 %d 段，链接 [[笔记%d]]。\n\n", j, (i+j+1)%notes)
		}
		if i < files {
			fmt.Fprintf(&b, "![[附件%03d.bin]]\n", i)
		}
		if i == 0 {
			b.WriteString("![[超大附件.bin]]\n")
		}
		if err := os.WriteFile(filepath.Join(src, fmt.Sprintf("笔记%d.md", i)), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	waitTask := func(task string) json.RawMessage {
		t.Helper()
		ev, err := c.WaitEvent(ctx, "ws.task", 0, func(p json.RawMessage) bool {
			var x struct{ Task, Status string }
			_ = json.Unmarshal(p, &x)
			return x.Task == task && (x.Status == "done" || x.Status == "failed")
		})
		if err != nil {
			t.Fatal(err)
		}
		return ev.P
	}
	start := time.Now()
	var r struct {
		Task string `json:"task"`
	}
	dst := filepath.Join(dir, "仓库")
	call(t, c, "import.obsidian_to_vault", map[string]any{"source_path": src, "target_path": dst}, &r)
	if p := waitTask(r.Task); !strings.Contains(string(p), `"done"`) {
		t.Fatalf("导入失败：%s", p)
	}
	t.Logf("导入：%s", time.Since(start).Round(time.Millisecond))
	var list struct {
		Workspaces []struct{ ID, Kind, Path string } `json:"workspaces"`
	}
	call(t, c, "ws.list", nil, &list)
	vws := ""
	for _, w := range list.Workspaces {
		if w.Kind == "vault" {
			vws = w.ID
		}
	}
	el, total, peak := hostAndWatch(t, c, srv, vws, 60*time.Second)
	var nFiles, nPages int
	var bytes int64
	_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*), coalesce(sum(size),0) FROM files WHERE deleted_at IS NULL").Scan(&nFiles, &bytes)
	_ = srv.svc.Inst.Store.QueryRow(context.Background(), "SELECT count(*) FROM pages").Scan(&nPages)
	t.Logf("托管：%s，变更 %d 条，服务器页面 %d、附件 %d 个 %.1f MB，测试进程堆峰值 %.0f MB", el.Round(time.Millisecond), total, nPages, nFiles,
		float64(bytes)/(1<<20), float64(peak)/(1<<20))
	var iss struct {
		Issues []struct{ Code string } `json:"issues"`
	}
	call(t, c, "sync.issues", map[string]any{"ws": vws}, &iss)
	tooLarge := 0
	for _, x := range iss.Issues {
		if x.Code == "too_large" {
			tooLarge++
		}
	}
	if tooLarge != 1 {
		t.Fatalf("超过上限的附件应有一条「未能同步」：%+v", iss)
	}
	if nFiles < files || nPages < notes {
		t.Fatalf("服务器上内容不全：页面 %d / %d，附件 %d / %d", nPages, notes, nFiles, files)
	}
}

// hostAndWatch 把仓库托管到测试服务器（新空间），盯着进度：stall 内不前进就失败（并打出全部协程的调用栈）。
// 返回托管用时、变更总条数与测试进程堆峰值。
func hostAndWatch(t *testing.T, c *rpctest.Client, srv *testServer, vws string, stall time.Duration) (time.Duration, int, uint64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	var add struct {
		WS struct {
			ID string `json:"id"`
		} `json:"ws"`
	}
	call(t, c, "ws.add_server", map[string]any{"url": srv.url, "cache_mode": "ondemand"}, &add)
	call(t, c, "server.login", map[string]any{"ws": add.WS.ID, "username": "alice", "password": "Alice-Pass-2026!x"}, nil)
	var hr struct {
		Task string `json:"task"`
	}
	seq := c.LastSeq()
	start := time.Now()
	call(t, c, "ws.host", map[string]any{"ws": vws, "server_ws": add.WS.ID, "target": map[string]any{"kind": "new_space", "name": "大库"}}, &hr)
	// 进度：记下最大的 done 与总数，卡住超过 60 秒不前进就失败
	type prog struct{ Done, Total int }
	var last prog
	lastMove := time.Now()
	var peak uint64
	finished := false
	for !finished {
		if ctx.Err() != nil {
			t.Fatalf("等托管超时（进度 %d / %d）", last.Done, last.Total)
		}
		time.Sleep(200 * time.Millisecond)
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		peak = max(peak, ms.HeapInuse)
		for _, ev := range c.EventsAfter(seq) {
			seq = ev.Seq
			switch ev.Name {
			case "ws.task":
				var x struct {
					Task, Status string
					Progress     prog
				}
				_ = json.Unmarshal(ev.P, &x)
				if x.Task != hr.Task {
					continue
				}
				if x.Progress.Done > last.Done || x.Progress.Total != last.Total {
					last, lastMove = x.Progress, time.Now()
				}
				if x.Status == "failed" {
					t.Fatalf("托管失败：%s", ev.P)
				}
				if x.Status == "done" {
					finished = true
				}
			case "sync.state":
				var st struct{ Error string }
				_ = json.Unmarshal(ev.P, &st)
				if st.Error != "" {
					t.Logf("同步状态：%s", ev.P)
				}
			}
		}
		if !finished && time.Since(lastMove) > stall {
			_ = pprof.Lookup("goroutine").WriteTo(os.Stderr, 2)
			t.Fatalf("托管进度 %s 没有前进：%d / %d", stall, last.Done, last.Total)
		}
	}
	return time.Since(start), last.Total, peak
}
