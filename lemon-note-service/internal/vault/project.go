package vault

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/datadir"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/dbs"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// 投影：引擎 → 文件（§7.2）。每次提交后把受影响的页面标记为脏，合并 300 ms 写出：
// 先排好位置（新建、改名、移动用 rename），再渲染内容，与磁盘比较，不同才原子写。

// originReader 是读回器写引擎时的连接标记：投影器不再把这些改动写回文件。
const originReader = "vault-reader"

// projectDelay 脏页面合并写出的等待时间。
var projectDelay = 300 * time.Millisecond

type projector struct {
	v       *Vault
	mu      sync.Mutex
	dirty   map[string]bool // 页面 id
	dbDirty map[string]bool // 数据库 id（_database.json）
	all     bool            // 全量重写（设置变了）
	timer   *time.Timer
	stopped bool
	running sync.WaitGroup
	busy    sync.Mutex // 一次只跑一个 flush
	// lastErr 最近一次写出失败（界面在仓库状态里显示）
	lastErr error
	// settingsDirty 日记 / 模板设置变了（投影回 vault.json）
	settingsDirty atomic.Bool
}

func newProjector(v *Vault) *projector {
	return &projector{v: v, dirty: map[string]bool{}, dbDirty: map[string]bool{}}
}

// onCommit 收到提交（同步回调，只做标记）。
func (p *projector) onCommit(c store.Commit) {
	if c.Origin == originReader {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return
	}
	marked := false
	for _, op := range c.Ops {
		switch op.T {
		case "pages":
			p.dirty[op.ID] = true
			if db, _ := op.Row["database_id"].(string); db != "" {
				p.dbDirty[db] = true // 行顺序在 _database.json 里
			}
			marked = true
		case "blocks":
			if pid, _ := op.Row["page_id"].(string); pid != "" {
				p.dirty[pid] = true
				marked = true
			}
		case "databases":
			p.dbDirty[op.ID] = true
			p.dirty[op.ID] = true // 行的属性值写法跟着结构变
			marked = true
		case "db_views":
			if db, _ := op.Row["database_id"].(string); db != "" {
				p.dbDirty[db] = true
				marked = true
			}
		case "settings":
			if strings.HasSuffix(op.ID, ":daily") || strings.HasSuffix(op.ID, ":templates") {
				p.settingsDirty.Store(true)
				marked = true
			}
		}
	}
	if marked {
		p.scheduleLocked(projectDelay)
	}
}

func (p *projector) markAll() {
	p.mu.Lock()
	p.all = true
	p.scheduleLocked(projectDelay)
	p.mu.Unlock()
}

func (p *projector) markPages(ids ...string) {
	p.mu.Lock()
	for _, id := range ids {
		p.dirty[id] = true
	}
	p.scheduleLocked(projectDelay)
	p.mu.Unlock()
}

func (p *projector) scheduleLocked(d time.Duration) {
	if p.stopped || p.timer != nil {
		return
	}
	p.running.Add(1)
	p.timer = time.AfterFunc(d, func() {
		defer p.running.Done()
		p.mu.Lock()
		p.timer = nil
		p.mu.Unlock()
		p.flush(context.Background())
	})
}

// pending 是否有还没写出的改动（读回时判断冲突）。
func (p *projector) pending(pageID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.all || p.dirty[pageID]
}

// stop 停止并把剩下的改动写完。
func (p *projector) stop() {
	p.mu.Lock()
	p.stopped = true
	if p.timer != nil && p.timer.Stop() {
		p.timer = nil
		p.running.Done()
	}
	p.mu.Unlock()
	p.running.Wait()
	p.flush(context.Background())
}

// Flush 立即写出所有脏页面（测试、退出、托管前用）。
func (v *Vault) Flush(ctx context.Context) error {
	v.proj.flush(ctx)
	return v.proj.lastErr
}

func (p *projector) take() (map[string]bool, map[string]bool, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, db, all := p.dirty, p.dbDirty, p.all
	p.dirty, p.dbDirty, p.all = map[string]bool{}, map[string]bool{}, false
	return d, db, all
}

func (p *projector) flush(ctx context.Context) {
	p.busy.Lock()
	defer p.busy.Unlock()
	dirty, dbDirty, all := p.take()
	v := p.v
	if v.svc == nil {
		return
	}
	if p.settingsDirty.Swap(false) || len(dirty) > 0 {
		// 日记 / 模板设置变了，或页面改名移动了：重算 vault.json 里的路径（在放开 fsMu 之后做）
		defer v.ProjectDailyTemplates(ctx)
	}
	if !all && len(dirty) == 0 && len(dbDirty) == 0 {
		return
	}
	v.fsMu.Lock()
	defer v.fsMu.Unlock()
	if all {
		for _, m := range v.scopePages() {
			dirty[m.ID] = true
			if m.Kind == model.KindDatabase {
				dbDirty[m.ID] = true
			}
		}
	}
	err := v.project(ctx, dirty, dbDirty)
	p.lastErr = err
	if err != nil {
		v.log.Warn("写出仓库文件失败", "err", err)
	}
}

// ---------- 位置 ----------

// pageRow 读页面行（含回收站里的）。
func (v *Vault) pageRow(ctx context.Context, id string) (*model.Page, error) {
	var p model.Page
	if err := v.svc.Inst.Store.Get(ctx, &p, "SELECT * FROM pages WHERE id = ?", id); err != nil {
		return nil, err
	}
	return &p, nil
}

// project 排位置、渲染内容。
func (v *Vault) project(ctx context.Context, dirty, dbDirty map[string]bool) error {
	var firstErr error
	note := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	// 1. 回收站与已删除的页面：处理文件
	var live []*model.Page
	for id := range dirty {
		p, err := v.pageRow(ctx, id)
		inScope := false
		if err == nil {
			_, inScope = v.scopeOf(p)
		}
		if err != nil || p.TrashedAt != nil || !inScope {
			note(v.removePageFiles(ctx, id))
			continue
		}
		live = append(live, p)
	}
	for id := range dbDirty {
		if !dirty[id] {
			if p, err := v.pageRow(ctx, id); err == nil && p.TrashedAt == nil {
				live = append(live, p)
			}
		}
	}
	// 2. 位置：祖先先排
	sort.Slice(live, func(i, j int) bool {
		di, dj := len(v.svc.Cat.Ancestors(live[i].ID)), len(v.svc.Cat.Ancestors(live[j].ID))
		if di != dj {
			return di < dj
		}
		return live[i].ID < live[j].ID
	})
	moved := map[string]bool{}
	placed := map[string]bool{}
	var kept []*model.Page
	for _, p := range live {
		// 文件在磁盘上不见了（被外部移动或删除，读回还没处理）：先不动它，让读回先认领新位置，避免在旧位置再写一份
		if r, ok := v.ix.ofPage(p.ID); ok && r.Kind != kindFolder {
			if _, err := os.Lstat(v.abs(r.Path)); errors.Is(err, fs.ErrNotExist) {
				if v.rd != nil {
					v.rd.kick(100 * time.Millisecond)
				}
				continue
			}
		}
		kept = append(kept, p)
	}
	live = kept
	for _, p := range live {
		ch, err := v.place(ctx, p, placed)
		note(err)
		if ch {
			moved[p.ID] = true
		}
	}
	// 3. 改名 / 移动后：引用它的页面重写链接；同名情况变了的页面也要重写
	render := map[string]bool{}
	for _, p := range live {
		render[p.ID] = true
	}
	if len(moved) > 0 && v.Settings().UpdateLinksOnRename {
		for _, id := range v.linkersOf(ctx, moved) {
			render[id] = true
		}
	}
	// 4. 渲染内容
	lc := v.newLinkCtx("")
	ids := make([]string, 0, len(render))
	for id := range render {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		p, err := v.pageRow(ctx, id)
		if err != nil || p.TrashedAt != nil {
			continue
		}
		if p.Kind == model.KindDatabase {
			if dbDirty[id] || dirty[id] || moved[id] {
				note(v.writeDatabase(ctx, p, lc))
			}
			continue
		}
		note(v.writePage(ctx, p, lc))
		if dirty[id] {
			v.maybeAutoVersion(ctx, id)
		}
	}
	return firstErr
}

// linkersOf 引用这些页面的页面（正文里出现页面 id；改名、移动后要重写它们的链接）。
func (v *Vault) linkersOf(ctx context.Context, ids map[string]bool) []string {
	seen := map[string]bool{}
	var out []string
	for id := range ids {
		var pids []string
		_ = v.svc.Inst.Store.Select(ctx, &pids, "SELECT DISTINCT page_id FROM blocks WHERE data LIKE ?", "%"+id+"%")
		var rows []string
		_ = v.svc.Inst.Store.Select(ctx, &rows, "SELECT id FROM pages WHERE props LIKE ? AND trashed_at IS NULL", "%"+id+"%")
		for _, p := range append(pids, rows...) {
			if !seen[p] && !ids[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
		// 子孙的路径也变了，引用子孙的页面同样要重写
		for _, d := range v.svc.Cat.Descendants(id) {
			var more []string
			_ = v.svc.Inst.Store.Select(ctx, &more, "SELECT DISTINCT page_id FROM blocks WHERE data LIKE ?", "%"+d+"%")
			for _, p := range more {
				if !seen[p] {
					seen[p] = true
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// dirOfParent 页面的上级在仓库里的文件夹（必要时先给上级排位置）。
func (v *Vault) dirOfParent(ctx context.Context, p *model.Page, placed map[string]bool) (string, error) {
	pid := model.Deref(p.ParentID)
	sc, ok := v.scopeOf(p)
	if !ok {
		return "", fmt.Errorf("页面 %s 不在投影范围里", p.ID)
	}
	if pid == "" || pid == sc.RootPageID {
		return sc.Dir, nil
	}
	r, ok := v.ix.ofPage(pid)
	if !ok || !placed[pid] {
		parent, err := v.pageRow(ctx, pid)
		if err != nil {
			return "", err
		}
		if !ok || parent.TrashedAt == nil {
			if _, err := v.place(ctx, parent, placed); err != nil {
				return "", err
			}
		}
		r, ok = v.ix.ofPage(pid)
		if !ok {
			return "", fmt.Errorf("上级页面 %s 没有位置", pid)
		}
	}
	return pageDir(r), nil
}

// hasChildren 页面有没有不在回收站里的子页面。
func (v *Vault) hasChildren(id string) bool {
	m, _ := v.svc.Cat.Page(id)
	for _, c := range v.svc.Cat.Children(m.SpaceID, id) {
		if c.TrashedAt == 0 {
			return true
		}
	}
	return false
}

// place 确定页面的文件位置；位置变了就改名 / 移动文件。返回是否移动过。
func (v *Vault) place(ctx context.Context, p *model.Page, placed map[string]bool) (bool, error) {
	if placed[p.ID] {
		return false, nil
	}
	placed[p.ID] = true
	parentDir, err := v.dirOfParent(ctx, p, placed)
	if err != nil {
		return false, err
	}
	s := v.Settings()
	old, had := v.ix.ofPage(p.ID)
	kind := kindPage
	switch {
	case p.Kind == model.KindDatabase:
		kind = kindDatabase
	case had && old.Kind == kindFolder && v.isBare(ctx, p):
		kind = kindFolder
	case had && old.Kind == kindNote:
		kind = kindNote
	case s.FolderNote == "inside" && v.hasChildren(p.ID):
		kind = kindNote
	case !had && v.opts.BareAsFolder && v.hasChildren(p.ID) && v.isBare(ctx, p):
		// 转换导入时：新页面只有子页面、没有自己的内容（库里的文件夹）写成文件夹页，不另建空的 .md（§6.1）。
		// 平时在界面里新建的页面一律写 .md（lemon-id 要落在文件里，缓存丢了也认得回来）
		kind = kindFolder
	}
	untitled := v.untitled()
	want := SafeName(p.Title, untitled)
	stem := ""
	if had && parentDirOf(old) == parentDir {
		cur := pageStem(old)
		if (cur == want || stripDup(cur) == want) && !v.nameTaken(parentDir, cur, p.ID) {
			stem = cur
		}
	}
	if stem == "" {
		stem = v.freeName(parentDir, want, p.ID)
	}
	dir := path.Join(parentDir, stem)
	if parentDir == "" {
		dir = stem
	}
	var newPath string
	switch kind {
	case kindPage:
		newPath = dir + ".md"
	case kindNote:
		newPath = dir + "/" + stem + ".md"
	case kindFolder:
		newPath = dir
	case kindDatabase:
		newPath = dir + "/" + dbFileName
	}
	if had && old.Path == newPath && old.Kind == kind {
		return false, nil
	}
	if had {
		if err := v.movePage(ctx, old, kind, newPath); err != nil {
			return false, err
		}
		return true, nil
	}
	// 新位置：先占住记录，内容随后写
	if kind == kindFolder || kind == kindDatabase {
		if err := os.MkdirAll(v.abs(dir), 0o755); err != nil {
			return false, err
		}
	}
	v.ix.put(ctx, fileRec{Path: newPath, PageID: p.ID, Kind: kind})
	return false, nil
}

// isBare 页面是不是「文件夹页」：没有正文、图标、封面、属性。
func (v *Vault) isBare(ctx context.Context, p *model.Page) bool {
	if p.Icon != "" || p.Cover != "" || (p.Props != "" && p.Props != "{}") {
		return false
	}
	var n int
	_ = v.svc.Inst.Store.QueryRow(ctx, "SELECT count(*) FROM blocks WHERE page_id = ? AND type <> 'childPage'", p.ID).Scan(&n)
	return n == 0
}

func (v *Vault) untitled() string {
	if v.opts.Locale == "en" {
		return "Untitled"
	}
	return "未命名"
}

// nameTaken 文件夹里的名字（不分大小写）是否被别的页面或磁盘上别的文件占用。
func (v *Vault) nameTaken(parentDir, stem, self string) bool {
	for _, cand := range []string{path.Join(parentDir, stem+".md"), path.Join(parentDir, stem)} {
		if parentDir == "" {
			cand = strings.TrimPrefix(cand, "/")
		}
		if r, ok := v.ix.get(cand); ok {
			if r.PageID != self {
				return true
			}
			continue
		}
		// 子孙的记录在这个文件夹下面，也说明名字被占
		if v.dirOwner(cand) != "" && v.dirOwner(cand) != self {
			return true
		}
		if _, err := os.Lstat(v.abs(cand)); err == nil {
			// 磁盘上有、索引里没有：可能是自己的子页面文件夹（sibling 写法 X/），也可能是还没读回的外部文件
			if strings.HasSuffix(cand, ".md") {
				return true
			}
			if v.dirOwner(cand) == "" && !v.dirIsOwnedBy(cand, self) {
				return true
			}
		}
	}
	return false
}

// dirOwner 文件夹 d 是哪个页面的子页面文件夹（按索引）。
func (v *Vault) dirOwner(d string) string {
	ld := lowerKey(d)
	for _, r := range v.ix.all() {
		switch r.Kind {
		case kindPage, kindNote, kindFolder, kindDatabase:
			if lowerKey(pageDir(r)) == ld {
				return r.PageID
			}
		}
	}
	return ""
}

// dirIsOwnedBy 磁盘上的文件夹 d 里的记录是否都属于 self 的子孙（sibling 写法里 X/ 是 X 的子页面文件夹）。
func (v *Vault) dirIsOwnedBy(d, self string) bool {
	ld := lowerKey(d) + "/"
	found := false
	for _, r := range v.ix.all() {
		if strings.HasPrefix(lowerKey(r.Path), ld) {
			found = true
			if r.PageID == self {
				continue
			}
			if r.Kind == kindAttach || r.Kind == kindLoose || r.Kind == kindConflict {
				continue
			}
			if !v.svc.Cat.IsDescendant(r.PageID, self) {
				return false
			}
		}
	}
	return found
}

// freeName 在文件夹里找一个没被占用的名字：want、want (2)、want (3) …
func (v *Vault) freeName(parentDir, want, self string) string {
	if !v.nameTaken(parentDir, want, self) {
		return want
	}
	for i := 2; ; i++ {
		c := fmt.Sprintf("%s (%d)", want, i)
		if !v.nameTaken(parentDir, c, self) {
			return c
		}
	}
}

func (v *Vault) abs(rel string) string { return filepath.Join(v.Root, filepath.FromSlash(rel)) }

// movePage 把页面从旧位置挪到新位置（文件与子页面文件夹一起），并改索引。
func (v *Vault) movePage(ctx context.Context, old fileRec, kind, newPath string) error {
	oldDir, newDir := pageDir(old), ""
	switch kind {
	case kindPage:
		newDir = strings.TrimSuffix(newPath, ".md")
	case kindNote, kindDatabase:
		newDir = path.Dir(newPath)
	case kindFolder:
		newDir = newPath
	}
	switch old.Kind {
	case kindPage:
		// X.md 与（可能有的）X/
		if old.Path != newPath {
			if err := renameFile(v.abs(old.Path), v.abs(newPath)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			v.ix.rename(ctx, old.Path, newPath)
		}
		if !strings.EqualFold(oldDir, newDir) || oldDir != newDir {
			if st, err := os.Stat(v.abs(oldDir)); err == nil && st.IsDir() {
				if err := renameFile(v.abs(oldDir), v.abs(newDir)); err != nil {
					return err
				}
			}
			v.ix.rename(ctx, oldDir, newDir)
		}
	case kindNote, kindFolder, kindDatabase:
		if oldDir != newDir {
			if err := renameFile(v.abs(oldDir), v.abs(newDir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			v.ix.rename(ctx, oldDir, newDir)
		}
		// 文件夹里的页面文件改名（Y/X.md → Y/Y.md）
		cur := newDir + old.Path[len(oldDir):]
		if old.Kind == kindFolder {
			cur = newDir
		}
		if cur != newPath {
			if old.Kind != kindFolder && kind != kindFolder {
				if err := renameFile(v.abs(cur), v.abs(newPath)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			v.ix.remove(ctx, cur)
		}
	}
	// 类型变化（文件夹页有了内容、inside 写法加了子页面）
	if old.Kind == kindPage && kind == kindNote {
		// X.md → X/X.md：上面已把 X.md 改到 newPath（X/X.md），X/ 不动
	}
	if r, ok := v.ix.get(newPath); !ok || r.PageID != old.PageID || r.Kind != kind {
		v.ix.put(ctx, fileRec{Path: newPath, PageID: old.PageID, Kind: kind})
	}
	if kind != kindFolder {
		// 旧的文件夹页记录（路径是文件夹）不再代表页面
		if r, ok := v.ix.get(newDir); ok && r.Kind == kindFolder && r.PageID == old.PageID {
			v.ix.remove(ctx, newDir)
		}
	}
	return nil
}

// renameFile 改名；目标文件夹不存在时先建；跨卷时复制后删除。
func renameFile(from, to string) error {
	if from == to {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	if strings.EqualFold(from, to) {
		// 只改大小写：不区分大小写的文件系统上要经过临时名
		tmp := to + ".~rename"
		if err := os.Rename(from, tmp); err != nil {
			return err
		}
		return os.Rename(tmp, to)
	}
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("目标已存在：%s", to)
	}
	err := os.Rename(from, to)
	if err != nil && isCrossDevice(err) {
		if err := copyTree(from, to); err != nil {
			return err
		}
		return os.RemoveAll(from)
	}
	return err
}

func isCrossDevice(err error) bool {
	var le *os.LinkError
	return errors.As(err, &le) && strings.Contains(strings.ToLower(le.Err.Error()), "cross-device")
}

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return datadir.WriteFileAtomic(dst, b, 0o644)
	})
}

// removePageFiles 页面进了回收站或被删除：按 delete_to 处理它的文件（子孙的文件在它的文件夹里一起走）。
func (v *Vault) removePageFiles(ctx context.Context, id string) error {
	r, ok := v.ix.ofPage(id)
	if !ok {
		return nil
	}
	var targets []string
	switch r.Kind {
	case kindPage:
		targets = []string{r.Path, pageDir(r)}
	default:
		targets = []string{pageDir(r)}
	}
	var firstErr error
	for _, t := range targets {
		a := v.abs(t)
		if _, err := os.Lstat(a); err != nil {
			continue
		}
		if err := v.deleteFile(a); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	// 索引：页面与它文件夹下的全部记录
	v.ix.remove(ctx, r.Path)
	dir := lowerKey(pageDir(r)) + "/"
	for _, x := range v.ix.all() {
		if strings.HasPrefix(lowerKey(x.Path), dir) {
			v.ix.remove(ctx, x.Path)
		}
	}
	return firstErr
}

// deleteFile 按 delete_to 删除：系统回收站 / 仓库 .trash / 直接删除。
func (v *Vault) deleteFile(abs string) error {
	switch v.Settings().DeleteTo {
	case "permanent":
		return os.RemoveAll(abs)
	case "vault_trash":
		rel, _ := filepath.Rel(v.Root, abs)
		dst := filepath.Join(v.Root, ".trash", rel)
		dst = uniquePath(dst)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.Rename(abs, dst)
	}
	if err := MoveToTrash(abs); err != nil {
		v.log.Warn("移到系统回收站失败，改放仓库 .trash", "path", abs, "err", err)
		rel, _ := filepath.Rel(v.Root, abs)
		dst := uniquePath(filepath.Join(v.Root, ".trash", rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.Rename(abs, dst)
	}
	return nil
}

// uniquePath 路径被占用时加「 (2)」「 (3)」。
func uniquePath(p string) string {
	if _, err := os.Lstat(p); err != nil {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 2; ; i++ {
		c := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if _, err := os.Lstat(c); err != nil {
			return c
		}
	}
}

// ---------- 内容 ----------

// writeIfChanged 与磁盘内容不同才原子写；返回新的记录。
func (v *Vault) writeIfChanged(ctx context.Context, rel string, content []byte, rec fileRec) error {
	a := v.abs(rel)
	if old, err := os.ReadFile(a); err == nil && bytes.Equal(old, content) {
		st, _ := os.Stat(a)
		rec.SHA256, rec.Size = shaHex(content), int64(len(content))
		if st != nil {
			rec.MtimeNS = st.ModTime().UnixNano()
		}
		if cur, ok := v.ix.get(rel); !ok || cur.SHA256 != rec.SHA256 || cur.MtimeNS != rec.MtimeNS || cur.PageID != rec.PageID || cur.Kind != rec.Kind {
			v.ix.put(ctx, rec)
		}
		return nil
	}
	if err := datadir.WriteFileAtomic(a, content, 0o644); err != nil {
		return err
	}
	st, err := os.Stat(a)
	if err != nil {
		return err
	}
	rec.SHA256, rec.Size, rec.MtimeNS, rec.WrittenAt = shaHex(content), int64(len(content)), st.ModTime().UnixNano(), time.Now().UnixMilli()
	v.ix.put(ctx, rec)
	return nil
}

func shaHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// lineEnding 按设置把 \n 换成 \r\n。
func (v *Vault) lineEnding(s string) []byte {
	if v.Settings().LineEnding == "crlf" {
		s = strings.ReplaceAll(s, "\n", "\r\n")
	}
	return []byte(s)
}

// writePage 渲染并写出一个页面文件（文件夹页只确保文件夹存在）。
func (v *Vault) writePage(ctx context.Context, p *model.Page, lc *linkCtx) error {
	r, ok := v.ix.ofPage(p.ID)
	if !ok {
		return nil
	}
	if r.Kind == kindFolder {
		return os.MkdirAll(v.abs(r.Path), 0o755)
	}
	if r.Kind != kindPage && r.Kind != kindNote {
		return nil
	}
	base, err := v.blockDataMap(ctx, p.ID)
	if err != nil {
		return err
	}
	content, err := v.renderPage(ctx, p, lc.withFrom(dirOf(r.Path)), pageStem(r))
	if err != nil {
		return err
	}
	if err := v.writeIfChanged(ctx, r.Path, v.lineEnding(content), fileRec{Path: r.Path, PageID: p.ID, Kind: r.Kind}); err != nil {
		return err
	}
	// 记下这一版文件对应的块内容：之后读回外部改动时用它作三方合并的基准
	v.saveBase(ctx, p.ID, base)
	return nil
}

func dirOf(rel string) string {
	d := path.Dir(rel)
	if d == "." {
		return ""
	}
	return d
}

// renderPage 页面文件的完整内容：front matter + 正文。
func (v *Vault) renderPage(ctx context.Context, p *model.Page, lc *linkCtx, stem string) (string, error) {
	fm := v.frontMatter(ctx, p, lc, stem)
	body, err := v.renderBody(ctx, p.ID, lc)
	if err != nil {
		return "", err
	}
	out := renderFrontMatter(fm)
	if body != "" {
		if out != "" {
			out += "\n"
		}
		out += body + "\n"
	}
	return out, nil
}

// renderBody 正文：顶层块（子页面块不写，§6.3）按仓库写法渲染。
func (v *Vault) renderBody(ctx context.Context, pageID string, lc *linkCtx) (string, error) {
	nodes, err := v.bodyNodes(ctx, pageID)
	if err != nil {
		return "", err
	}
	var keep []lnmd.Node
	for _, n := range nodes {
		if n.Type == "childPage" {
			continue
		}
		keep = append(keep, n)
	}
	o := v.renderOpts(lc)
	return strings.TrimRight(lnmd.Render(keep, o), "\n"), nil
}

func (v *Vault) renderOpts(lc *linkCtx) lnmd.RenderOptions {
	return lnmd.RenderOptions{
		PageTitle: v.pageTitle,
		UserName: func(id string) (string, bool) {
			if u, ok := v.svc.Cat.User(id); ok {
				return u.DisplayName, true
			}
			return "", false
		},
		Vault: lc,
	}
}

// bodyNodes 页面的全部顶层块（按位置）。
func (v *Vault) bodyNodes(ctx context.Context, pageID string) ([]lnmd.Node, error) {
	bs, err := v.svc.Pages.Blocks(ctx, pageID)
	if err != nil {
		return nil, err
	}
	out := make([]lnmd.Node, 0, len(bs))
	for _, b := range bs {
		var n lnmd.Node
		if err := json.Unmarshal([]byte(b.Data), &n); err != nil {
			continue
		}
		if n.Attrs == nil {
			n.Attrs = map[string]any{}
		}
		n.Attrs["id"] = b.ID
		out = append(out, n)
	}
	return out, nil
}

// pageTitle 页面标题（渲染提及用）。
func (v *Vault) pageTitle(id string) (string, bool) {
	if m, ok := v.svc.Cat.Page(id); ok {
		return m.Title, true
	}
	return "", false
}

// frontMatter 页面文件的 front matter（§6.2）。
func (v *Vault) frontMatter(ctx context.Context, p *model.Page, lc *linkCtx, stem string) []fmEntry {
	fm := []fmEntry{{"lemon-id", p.ID}}
	if p.Title != stem && !(p.Title == "" && stem == v.untitled()) {
		fm = append(fm, fmEntry{"title", p.Title})
	}
	if isRow(p) {
		fm = append(fm, v.rowProps(ctx, p, lc)...)
	} else {
		fm = append(fm, pageProps(p.Props)...)
	}
	if p.Icon != "" {
		fm = append(fm, fmEntry{"icon", v.iconOut(p.Icon, lc)})
	}
	if p.Cover != "" {
		fm = append(fm, fmEntry{"cover", v.fileRefOut(p.Cover, lc)})
	}
	f := p.GetFlags()
	if f.FullWidth {
		fm = append(fm, fmEntry{"full-width", true})
	}
	if f.SmallText {
		fm = append(fm, fmEntry{"small-text", true})
	}
	if f.Font != "" && f.Font != "default" {
		fm = append(fm, fmEntry{"font", f.Font})
	}
	if f.Locked {
		fm = append(fm, fmEntry{"locked", true})
	}
	if p.IsTemplate {
		fm = append(fm, fmEntry{"template", true})
	}
	fm = append(fm, fmEntry{"created", fmtTime(p.CreatedAt)}, fmEntry{"updated", fmtTime(p.UpdatedAt)})
	return fm
}

func fmtTime(ms int64) string {
	return time.UnixMilli(ms).Format(time.RFC3339)
}

// iconOut 图标：emoji 原样、lucide:<名> 原样、附件换成 file:<路径>。
func (v *Vault) iconOut(icon string, lc *linkCtx) string {
	if id, ok := strings.CutPrefix(icon, lnmd.HrefFile); ok {
		if t, ok := lc.FileTarget(id); ok {
			return "file:" + t
		}
	}
	return icon
}

// fileRefOut 封面等：附件换成路径，其余原样。
func (v *Vault) fileRefOut(ref string, lc *linkCtx) string {
	if id, ok := strings.CutPrefix(ref, lnmd.HrefFile); ok {
		if t, ok := lc.FileTarget(id); ok {
			return t
		}
	}
	return ref
}

// reservedFM front matter 里的固定字段（§6.2），其余键都是页面属性。
var reservedFM = map[string]bool{"lemon-id": true, "title": true, "icon": true, "cover": true, "full-width": true, "small-text": true,
	"font": true, "locked": true, "created": true, "updated": true, "template": true}

// pageProps 普通页面的属性（§13.1 pages.props：{键: {type, value}}），tags、aliases 排在最前。
func pageProps(raw string) []fmEntry {
	if raw == "" || raw == "{}" {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	var keys []string
	for k := range m {
		if !reservedFM[k] {
			keys = append(keys, k)
		}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		ri, rj := propRank(keys[i]), propRank(keys[j])
		if ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	var out []fmEntry
	for _, k := range keys {
		var pv struct {
			Type  string `json:"type"`
			Value any    `json:"value"`
		}
		if json.Unmarshal(m[k], &pv) != nil || (pv.Type == "" && pv.Value == nil) {
			var any0 any
			_ = json.Unmarshal(m[k], &any0)
			out = append(out, fmEntry{k, any0})
			continue
		}
		out = append(out, fmEntry{k, pv.Value})
	}
	return out
}

func propRank(k string) int {
	switch k {
	case "aliases":
		return 0
	case "tags":
		return 1
	}
	return 2
}

// rowProps 数据库行的属性值（§6.4.2，键 = 属性名）。
func (v *Vault) rowProps(ctx context.Context, p *model.Page, lc *linkCtx) []fmEntry {
	info, err := v.svc.DBs.Info(ctx, model.Deref(p.DatabaseID))
	if err != nil || info.Schema == nil {
		return nil
	}
	var vals map[string]any
	_ = json.Unmarshal([]byte(p.Props), &vals)
	var out []fmEntry
	for _, prop := range info.Schema.Properties {
		if prop.Type == dbs.TTitle || dbs.Computed(prop.Type) || reservedFM[prop.Name] {
			continue
		}
		val, ok := vals[prop.ID]
		if !ok || val == nil {
			continue
		}
		if x := v.propOut(&prop, val, lc); x != nil {
			out = append(out, fmEntry{prop.Name, x})
		}
	}
	return out
}

// propOut 一个属性值的文件写法。
func (v *Vault) propOut(prop *dbs.Property, val any, lc *linkCtx) any {
	switch prop.Type {
	case dbs.TSelect, dbs.TStatus:
		id, _ := val.(string)
		if o := prop.Option(id); o != nil {
			return o.Name
		}
		return nil
	case dbs.TMultiSelect:
		var names []any
		for _, id := range asList(val) {
			if o := prop.Option(fmt.Sprint(id)); o != nil {
				names = append(names, o.Name)
			}
		}
		if len(names) == 0 {
			return nil
		}
		return names
	case dbs.TDate:
		m, _ := val.(map[string]any)
		start, _ := m["start"].(string)
		end, _ := m["end"].(string)
		tz, _ := m["time_zone"].(string)
		if start == "" {
			return nil
		}
		if end == "" && tz == "" {
			return start
		}
		out := map[string]any{"start": start}
		if end != "" {
			out["end"] = end
		}
		if tz != "" {
			out["time_zone"] = tz
		}
		return out
	case dbs.TPerson:
		var names []any
		for _, id := range asList(val) {
			if u, ok := v.svc.Cat.User(fmt.Sprint(id)); ok {
				names = append(names, u.Username)
			}
		}
		if len(names) == 0 {
			return nil
		}
		return names
	case dbs.TRelation:
		var links []any
		for _, id := range asList(val) {
			if t, ok := lc.PageTarget(fmt.Sprint(id), ""); ok {
				if lc.Wiki() {
					links = append(links, "[["+t+"]]")
				} else {
					links = append(links, t)
				}
			}
		}
		if len(links) == 0 {
			return nil
		}
		return links
	case dbs.TFiles:
		var out []any
		for _, e := range asList(val) {
			m, _ := e.(map[string]any)
			if id, _ := m["file_id"].(string); id != "" {
				if t, ok := lc.FileTarget(id); ok {
					out = append(out, t)
					continue
				}
			}
			if u, _ := m["url"].(string); u != "" {
				out = append(out, u)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	return val
}

func asList(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case nil:
		return nil
	}
	return []any{v}
}

// ---------- 数据库 ----------

// dbFile 是 _database.json（§6.4.2）。
type dbFile struct {
	LemonID     string          `json:"lemon-id"`
	Title       string          `json:"title"`
	Icon        string          `json:"icon,omitempty"`
	Cover       string          `json:"cover,omitempty"`
	Inline      bool            `json:"inline,omitempty"`
	Description string          `json:"description,omitempty"`
	Properties  []dbs.Property  `json:"properties"`
	Views       []dbView        `json:"views"`
	Order       []string        `json:"order"`
	Settings    json.RawMessage `json:"settings,omitempty"`
}

type dbView struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Type   string         `json:"type"`
	HostID string         `json:"host_id,omitempty"`
	Config dbs.ViewConfig `json:"config"`
}

func (v *Vault) writeDatabase(ctx context.Context, p *model.Page, lc *linkCtx) error {
	r, ok := v.ix.ofPage(p.ID)
	if !ok || r.Kind != kindDatabase {
		return nil
	}
	info, err := v.svc.DBs.Info(ctx, p.ID)
	if err != nil {
		return err
	}
	f := dbFile{LemonID: p.ID, Title: p.Title, Icon: v.iconOut(p.Icon, lc), Cover: v.fileRefOut(p.Cover, lc), Inline: p.GetFlags().Inline,
		Properties: info.Schema.Properties, Views: []dbView{}, Order: []string{}}
	if f.Properties == nil {
		f.Properties = []dbs.Property{}
	}
	for _, vw := range info.Views {
		f.Views = append(f.Views, dbView{ID: vw.ID, Name: vw.Name, Type: vw.Type, HostID: vw.HostID, Config: vw.Config})
	}
	var d model.Database
	if err := v.svc.Inst.Store.Get(ctx, &d, "SELECT * FROM databases WHERE id = ?", p.ID); err == nil && d.Settings != "" && d.Settings != "{}" {
		f.Settings = json.RawMessage(d.Settings)
		var s struct {
			Description string `json:"description"`
		}
		if json.Unmarshal([]byte(d.Settings), &s) == nil {
			f.Description = s.Description
		}
	}
	for _, c := range v.svc.Cat.Children(p.SpaceID, p.ID) {
		if c.TrashedAt == 0 {
			f.Order = append(f.Order, c.ID)
		}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return v.writeIfChanged(ctx, r.Path, v.lineEnding(string(b)+"\n"), fileRec{Path: r.Path, PageID: p.ID, Kind: kindDatabase})
}
