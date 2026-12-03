package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/importer"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/vault"
)

// 后台任务（docs/desktop.md §4.2 ws.task）：导入、托管、迁移等。进度与结束都推 ws.task 事件；task.list 列出、task.cancel 取消。

type task struct {
	ID       string `json:"task"`
	WS       string `json:"ws"`
	Kind     string `json:"kind"`   // import | obsidian_to_vault | host
	Status   string `json:"status"` // running | done | failed | canceled
	Progress any    `json:"progress,omitempty"`
	Report   any    `json:"report,omitempty"`
	Error    *Error `json:"error,omitempty"`
	Started  int64  `json:"started_at"`
	cancel   func()
	ended    time.Time
}

type taskList struct {
	c  *Core
	mu sync.Mutex
	m  map[string]*task
}

func newTaskList(c *Core) *taskList { return &taskList{c: c, m: map[string]*task{}} }

func (t *taskList) add(ws, kind string, cancel func()) *task {
	t.mu.Lock()
	defer t.mu.Unlock()
	tk := &task{ID: kind + ":" + ids.New(), WS: ws, Kind: kind, Status: "running", Started: time.Now().UnixMilli(), cancel: cancel}
	t.m[tk.ID] = tk
	// 结束超过 1 小时的任务不再列出
	for id, x := range t.m {
		if !x.ended.IsZero() && time.Since(x.ended) > time.Hour {
			delete(t.m, id)
		}
	}
	return tk
}

// update 改任务并推 ws.task。
func (t *taskList) update(tk *task, fn func(tk *task)) {
	t.mu.Lock()
	fn(tk)
	if tk.Status != "running" && tk.ended.IsZero() {
		tk.ended = time.Now()
	}
	cp := *tk
	t.mu.Unlock()
	t.c.emit("ws.task", cp)
}

func (t *taskList) busy(ws string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, x := range t.m {
		if x.WS == ws && x.Status == "running" {
			return true
		}
	}
	return false
}

func (t *taskList) cancelAll() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, x := range t.m {
		if x.Status == "running" && x.cancel != nil {
			x.cancel()
		}
	}
}

// task.list {ws?} → {tasks}
func (c *Core) mTaskList(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS string `json:"ws"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	c.tasks.mu.Lock()
	defer c.tasks.mu.Unlock()
	out := []task{}
	for _, x := range c.tasks.m {
		if in.WS == "" || x.WS == in.WS {
			out = append(out, *x)
		}
	}
	return map[string]any{"tasks": out}, nil
}

// task.cancel {task} → {canceled}
func (c *Core) mTaskCancel(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Task string `json:"task"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	c.tasks.mu.Lock()
	x := c.tasks.m[in.Task]
	c.tasks.mu.Unlock()
	if x == nil || x.Status != "running" || x.cancel == nil {
		return map[string]any{"canceled": false}, nil
	}
	x.cancel()
	return map[string]any{"canceled": true}, nil
}

// ---------- 导入（§7.8） ----------

// import.start {ws, kind: obsidian|notion_zip|markdown|csv, source_path, parent_id?, space_id?} → {task}
//
// 把本机的 Obsidian 库、Notion 导出包、Markdown 文件夹、CSV 导入到工作区的某个页面下（或空间根），走引擎现有的导入任务，
// 本地路径直接读，不经上传。云端工作区导入到副本引擎（之后同步上去）。
func (c *Core) mImportStart(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		WS         string `json:"ws"`
		Kind       string `json:"kind"`
		SourcePath string `json:"source_path"`
		ParentID   string `json:"parent_id"`
		SpaceID    string `json:"space_id"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if !importer.ValidFileKind(in.Kind) {
		return nil, badRequest("kind 只能是 obsidian、notion_zip、markdown、csv")
	}
	if !filepath.IsAbs(in.SourcePath) {
		return nil, badRequest("source_path 必须是绝对路径")
	}
	s, _, err := c.engineFor(ctx, in.WS)
	if err != nil {
		return nil, err
	}
	svc := s.a.Services()
	owner := s.a.Owner()
	spaceID := in.SpaceID
	if in.ParentID != "" {
		m, ok := svc.Cat.Page(in.ParentID)
		if !ok {
			return nil, Errf("not_found", "目标页面不存在")
		}
		spaceID = m.SpaceID
	}
	if spaceID == "" {
		if s.v != nil {
			spaceID = s.v.Info.SpaceID
			if rm := s.v.Settings().Remote; rm != nil {
				spaceID = rm.SpaceID
			}
		} else if sp := svc.Cat.VisibleSpaces(owner.ID); len(sp) > 0 {
			spaceID = sp[0].ID
		}
	}
	tk := c.tasks.add(in.WS, "import", nil)
	jv, err := svc.Importer.StartLocal(context.Background(), owner.ID, in.Kind, importer.Target{SpaceID: spaceID, ParentID: in.ParentID}, in.SourcePath,
		importer.LocalOptions{OnDone: func(v importer.JobView) { c.finishImportTask(tk, v) }})
	if err != nil {
		c.tasks.update(tk, func(t *task) { t.Status, t.Error = "failed", toRPCError(err) })
		return nil, toRPCError(err)
	}
	c.followImport(tk, svc.Importer, owner.ID, jv.ID)
	return map[string]any{"task": tk.ID, "job": jv.ID}, nil
}

// followImport 每 500 ms 把导入进度推成 ws.task。
func (c *Core) followImport(tk *task, imp *importer.Service, user, job string) {
	c.tasks.mu.Lock()
	stop := make(chan struct{})
	tk.cancel = func() { close(stop) }
	c.tasks.mu.Unlock()
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-c.stop:
				return
			case <-t.C:
			}
			v, err := imp.Get(context.Background(), user, job)
			if err != nil || v.Status == importer.StatusDone || v.Status == importer.StatusFailed {
				return
			}
			c.tasks.update(tk, func(x *task) { x.Progress = v.Progress })
		}
	}()
}

func (c *Core) finishImportTask(tk *task, v importer.JobView) {
	c.tasks.update(tk, func(x *task) {
		x.Progress, x.Report = v.Progress, v.Report
		if v.Status == importer.StatusDone {
			x.Status = "done"
		} else {
			x.Status = "failed"
			msg := "导入失败"
			if v.Report != nil && v.Report.Error != "" {
				msg = v.Report.Error
			}
			x.Error = Errf("import_failed", "%s", msg)
		}
	})
}

// import.obsidian_to_vault {source_path, target_path, open?: true} → {task}
//
// 把 Obsidian 库转换成一个新的本地仓库（§7.8）：源文件夹只读不改；新仓库默认在源文件夹旁边「<名字>（柠檬笔记）」。
// 内容建进新仓库的引擎（双链、嵌入、附件、属性、标签、Canvas 转白板、.base 转数据库、散落文件按原位置），投影器写出文件；
// 完成后自动 ws.open_vault（open: false 时不打开）。报告在 ws.task 的 report 里，与服务端导入报告同结构。
func (c *Core) mImportObsidianToVault(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		SourcePath string `json:"source_path"`
		TargetPath string `json:"target_path"`
		Open       *bool  `json:"open"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	src := filepath.Clean(strings.TrimSpace(in.SourcePath))
	if !filepath.IsAbs(src) {
		return nil, badRequest("source_path 必须是绝对路径")
	}
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		return nil, Errf(CodeVaultInvalid, "源文件夹不存在：%s", src)
	}
	dst := strings.TrimSpace(in.TargetPath)
	if dst == "" {
		name := filepath.Base(src) + "（柠檬笔记）"
		if c.effectiveLang() == "en" {
			name = filepath.Base(src) + " (Lemon Note)"
		}
		dst = filepath.Join(filepath.Dir(src), name)
	}
	dst = filepath.Clean(dst)
	if !filepath.IsAbs(dst) {
		return nil, badRequest("target_path 必须是绝对路径")
	}
	if rel, err := filepath.Rel(src, dst); err == nil && !strings.HasPrefix(rel, "..") {
		return nil, badRequest("新仓库不能放在源文件夹里面")
	}
	if ents, err := os.ReadDir(dst); err == nil && len(ents) > 0 {
		return nil, Errf(CodeVaultInvalid, "目标文件夹不是空的：%s", dst)
	}
	open := in.Open == nil || *in.Open
	ictx, cancel := context.WithCancel(context.Background())
	tk := c.tasks.add("", "obsidian_to_vault", cancel)
	go func() {
		defer cancel()
		rep, err := c.convertObsidian(ictx, tk, src, dst)
		if err != nil {
			c.tasks.update(tk, func(x *task) { x.Status, x.Error, x.Report = "failed", toRPCError(err), rep })
			return
		}
		res := map[string]any{"target_path": dst}
		if open {
			r, err := c.mWSOpenVault(context.Background(), mustJSON(map[string]any{"path": dst}))
			if err == nil {
				res["ws"] = r.(map[string]any)["ws"]
			}
		}
		c.tasks.update(tk, func(x *task) { x.Status, x.Report, x.Progress = "done", rep, res })
	}()
	return map[string]any{"task": tk.ID, "target_path": dst}, nil
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// convertObsidian 打开新仓库（不监视文件），跑导入，写完文件后关掉。
func (c *Core) convertObsidian(ctx context.Context, tk *task, src, dst string) (*importer.Report, error) {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return nil, Errf(CodeIOError, "%v", err)
	}
	v, err := vault.Open(ctx, vault.Options{Root: dst, CacheRoot: c.cacheDir, NoWatch: true, Locale: c.effectiveLang(), Log: c.log, BareAsFolder: true})
	if err != nil {
		return nil, vaultOpenError(err)
	}
	defer v.Close(context.Background())
	svc := v.Services()
	done := make(chan importer.JobView, 1)
	jv, err := svc.Importer.StartLocal(ctx, v.Info.OwnerID, importer.KindObsidian, importer.Target{SpaceID: v.Info.SpaceID}, src,
		importer.LocalOptions{KeepPaths: true, Flatten: true, OnDone: func(j importer.JobView) { done <- j }})
	if err != nil {
		return nil, toRPCError(err)
	}
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	var final importer.JobView
loop:
	for {
		select {
		case final = <-done:
			break loop
		case <-ctx.Done():
			svc.Importer.Stop()
			return nil, Errf(CodeCanceled, "已取消")
		case <-t.C:
			if cur, err := svc.Importer.Get(context.Background(), v.Info.OwnerID, jv.ID); err == nil {
				c.tasks.update(tk, func(x *task) { x.Progress = cur.Progress })
			}
		}
	}
	if final.Status != importer.StatusDone {
		msg := "导入失败"
		if final.Report != nil && final.Report.Error != "" {
			msg = final.Report.Error
		}
		return final.Report, Errf("import_failed", "%s", msg)
	}
	c.tasks.update(tk, func(x *task) { x.Progress = map[string]any{"phase": "writing"} })
	if err := v.Flush(context.Background()); err != nil {
		return final.Report, Errf(CodeIOError, "写出仓库文件失败：%v", err)
	}
	if final.Report == nil {
		return nil, errors.New("导入没有报告")
	}
	return final.Report, nil
}
