package vault

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/app"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
	"github.com/fsnotify/fsnotify"
)

// vaultState 是 Vault 里投影与读回共用的状态（放在 Vault 上，见 engine.go）。
type vaultState struct {
	svc     *app.Services
	ix      *index
	fsMu    sync.Mutex // 投影与读回互斥（同一时间只有一方动文件）
	missMu  sync.Mutex
	missing map[string]time.Time // 页面 id → 第一次发现文件消失的时间
	// anchorRetry 读回时标题锚点没找到的页面（同一轮最后再写一遍）
	anchorRetry map[string]bool
	// 打开时的对账不在前台算大文件的 sha256（§7.1「大仓库第一次打开」）：
	// deferHash 为真时 readOtherFile 只在预算内现算，其余先按「文件名 + 大小」对上已有附件临时登记、或留给后台；
	// hashBudget 剩余的现算字节数；deferredNew 留给后台的新文件个数（后台登记后要重读引用它们的页面）。
	deferHash   bool
	hashBudget  int64
	deferredAny bool
	deferredNew int
	bgCancel    context.CancelFunc
	bgDone      chan struct{}
}

// beforeBackground 测试用：后台核对开始前调用。
var beforeBackground func()

// initialHashBudget 打开仓库时前台最多现算这么多字节的 sha256，其余放到后台。
var initialHashBudget int64 = 64 << 20

// attach 服务组装好之后、开始处理请求之前：建索引、订阅提交。
func (v *Vault) attach(s *app.Services) error {
	v.svc = s
	v.ix = newIndex(s.Inst.Store)
	v.missing = map[string]time.Time{}
	v.anchorRetry = map[string]bool{}
	if err := v.ix.load(context.Background()); err != nil {
		return err
	}
	s.Inst.Store.Subscribe(v.proj.onCommit)
	return nil
}

// start 打开后：全量对账读回磁盘上的变化，把引擎里有、文件里没有的页面写出，然后开始监视。
//
// 以后再打开只重算 mtime / 大小变了的文件（vault_files 记录对得上就跳过）。第一次打开（或本机缓存丢了、换了机器）时
// 文件都没有记录：Markdown 与文件夹照常读回，其他文件的 sha256 只在 initialHashBudget 内现算，
// 其余在后台算完再登记，不挡 ws.open_vault 返回。
func (v *Vault) start(ctx context.Context) error {
	v.fsMu.Lock()
	v.deferHash, v.hashBudget, v.deferredAny, v.deferredNew = true, initialHashBudget, false, 0
	v.fsMu.Unlock()
	_, _, err := v.Reconcile(ctx)
	v.fsMu.Lock()
	v.deferHash = false
	deferred, newFiles := v.deferredAny, v.deferredNew
	v.fsMu.Unlock()
	if err != nil {
		v.log.Warn("打开仓库时对账失败", "err", err)
	}
	v.ensureProjected(ctx)
	v.ProjectDailyTemplates(ctx) // 日记 / 模板设置：引擎为准，投影到 vault.json（老仓库先迁进引擎）
	v.rd = newReader(v)
	v.rd.start(!v.opts.NoWatch)
	if deferred {
		bg, cancel := context.WithCancel(context.Background())
		v.bgCancel, v.bgDone = cancel, make(chan struct{})
		go v.finishHashing(bg, newFiles > 0)
	}
	return nil
}

// finishHashing 后台把打开时没算的 sha256 算完：再对账一遍（临时登记的会核对、没登记的会登记）；
// 有新登记的文件时，正文里还留着「未解析链接」的页面重读一遍，让 ![[大文件]] 之类的引用接上。
func (v *Vault) finishHashing(ctx context.Context, rereadLinks bool) {
	defer close(v.bgDone)
	if beforeBackground != nil {
		beforeBackground()
	}
	start := time.Now()
	if _, _, err := v.Reconcile(ctx); err != nil {
		if ctx.Err() == nil {
			v.log.Warn("后台核对文件失败", "err", err)
		}
		return
	}
	if rereadLinks && ctx.Err() == nil {
		var pageIDs []string
		_ = v.svc.Inst.Store.Select(ctx, &pageIDs, "SELECT DISTINCT page_id FROM blocks WHERE data LIKE ?", "%"+lnmd.HrefUnresolved+"%")
		n := 0
		for _, id := range pageIDs {
			if r, ok := v.ix.ofPage(id); ok && (r.Kind == kindPage || r.Kind == kindNote) {
				r.MtimeNS, r.SHA256 = 0, "" // 下次对账重读、重新解析
				v.ix.put(ctx, r)
				n++
			}
		}
		if n > 0 {
			_, _, _ = v.Reconcile(ctx)
		}
	}
	v.log.Info("后台核对文件完成", "ms", time.Since(start).Milliseconds())
}

// WaitBackground 等后台核对结束（测试用）。
func (v *Vault) WaitBackground() {
	if v.bgDone != nil {
		<-v.bgDone
	}
}

// ensureProjected 引擎里的页面没有文件记录（新建仓库后的第一次、缓存目录丢了）：标记写出。
func (v *Vault) ensureProjected(ctx context.Context) {
	var ids []string
	var dbIDs []string
	for _, m := range v.scopePages() {
		if m.TrashedAt != 0 {
			continue
		}
		if _, ok := v.ix.ofPage(m.ID); !ok {
			ids = append(ids, m.ID)
			if m.Kind == "database" {
				dbIDs = append(dbIDs, m.ID)
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	v.proj.mu.Lock()
	for _, id := range ids {
		v.proj.dirty[id] = true
	}
	for _, id := range dbIDs {
		v.proj.dbDirty[id] = true
	}
	v.proj.mu.Unlock()
	v.proj.flush(ctx)
}

// settingsChanged 仓库设置变了：链接写法、换行、文件夹笔记等影响全部文件的设置要整体重写。
func (v *Vault) settingsChanged(old, cur Settings) {
	if old.LinkStyle != cur.LinkStyle || old.LinkPath != cur.LinkPath || old.LineEnding != cur.LineEnding || old.FolderNote != cur.FolderNote {
		v.proj.markAll()
	}
	if strings.Join(old.Excluded, "\x00") != strings.Join(cur.Excluded, "\x00") && v.rd != nil {
		v.rd.kick(100 * time.Millisecond)
	}
}

// PagePath 页面文件（文件夹页是文件夹）的仓库内相对路径。
func (v *Vault) PagePath(id string) (string, bool) {
	if v.ix == nil {
		return "", false
	}
	r, ok := v.ix.ofPage(id)
	if !ok {
		return "", false
	}
	return r.Path, true
}

// headingText 块 id → 标题文字（[[路径#标题]]）。
func (v *Vault) headingText(pageID, blockID string) (string, bool) {
	var data string
	if err := v.svc.Inst.Store.QueryRow(context.Background(), "SELECT data FROM blocks WHERE id = ? AND page_id = ?", blockID, pageID).Scan(&data); err != nil {
		return "", false
	}
	var n lnmd.Node
	if json.Unmarshal([]byte(data), &n) != nil {
		return "", false
	}
	t := strings.TrimSpace(lnmd.PlainText(n))
	return t, t != ""
}

// headingBlock 标题文字 → 块 id（先找标题块，没有再找任何文字相同的块）。
func (v *Vault) headingBlock(pageID, text string) (string, bool) {
	bs, err := v.svc.Pages.Blocks(context.Background(), pageID)
	if err != nil {
		return "", false
	}
	text = strings.TrimSpace(text)
	var fallback string
	for _, b := range bs {
		var n lnmd.Node
		if json.Unmarshal([]byte(b.Data), &n) != nil {
			continue
		}
		t := strings.TrimSpace(lnmd.PlainText(n))
		if !strings.EqualFold(t, text) {
			continue
		}
		if b.Type == "heading" {
			return b.ID, true
		}
		if fallback == "" {
			fallback = b.ID
		}
	}
	return fallback, fallback != ""
}

// fileSHA 附件 id → sha256。
func (v *Vault) fileSHA(id string) (string, bool) {
	var sha string
	if err := v.svc.Inst.Store.QueryRow(context.Background(), "SELECT sha256 FROM files WHERE id = ?", id).Scan(&sha); err != nil {
		return "", false
	}
	return sha, true
}

// fileIDBySHA sha256 → 附件 id（同一内容有多条时取最早的、没删除的）。
func (v *Vault) fileIDBySHA(sha string) (string, bool) {
	var id string
	err := v.svc.Inst.Store.QueryRow(context.Background(),
		"SELECT id FROM files WHERE sha256 = ? ORDER BY CASE WHEN deleted_at IS NULL THEN 0 ELSE 1 END, created_at LIMIT 1", sha).Scan(&id)
	return id, err == nil
}

// aliasMap 页面属性 aliases → 页面 id（链接解析用）。
func (v *Vault) aliasMap() map[string]string {
	out := map[string]string{}
	var rows []struct {
		ID    string `db:"id"`
		Props string `db:"props"`
	}
	_ = v.svc.Inst.Store.Select(context.Background(), &rows, "SELECT id, props FROM pages WHERE trashed_at IS NULL AND props LIKE ?", "%aliases%")
	for _, r := range rows {
		var m map[string]struct {
			Value any `json:"value"`
		}
		if json.Unmarshal([]byte(r.Props), &m) != nil {
			continue
		}
		for _, a := range asList(m["aliases"].Value) {
			if s, ok := a.(string); ok && s != "" {
				out[lowerKey(s)] = r.ID
			}
		}
	}
	return out
}

type hasher struct{ h hash.Hash }

func newHasher() *hasher                      { return &hasher{h: sha256.New()} }
func (h *hasher) Write(p []byte) (int, error) { return h.h.Write(p) }
func (h *hasher) hex() string                 { return hex.EncodeToString(h.h.Sum(nil)) }

// ---------- 文件监视 ----------

// reader 监视文件变化（Linux / Windows 用 fsnotify；macOS 的 fsnotify 走 kqueue，每个文件占一个句柄，
// 大仓库会耗尽句柄，所以 macOS 改为每 2 秒按 mtime + size 轮询），事件合并 500 ms 后对账；另外每 10 分钟全量对账一次。
type reader struct {
	v      *Vault
	w      *fsnotify.Watcher
	stopCh chan struct{}
	wg     sync.WaitGroup
	kickCh chan time.Duration
}

func newReader(v *Vault) *reader {
	return &reader{v: v, stopCh: make(chan struct{}), kickCh: make(chan time.Duration, 8)}
}

// pollInterval macOS 轮询间隔。
var pollInterval = 2 * time.Second

func (r *reader) start(watch bool) {
	if watch && runtime.GOOS != "darwin" {
		if w, err := fsnotify.NewWatcher(); err == nil {
			r.w = w
			r.addTree()
		} else {
			r.v.log.Warn("文件监视启动失败，改为轮询", "err", err)
		}
	}
	r.wg.Add(1)
	go r.loop(watch)
}

// addTree 给仓库里的每个文件夹加监视（新建的文件夹在事件里补加）。
func (r *reader) addTree() {
	ents, err := r.v.scan()
	if err != nil {
		return
	}
	_ = r.w.Add(r.v.Root)
	for rel, e := range ents {
		if e.isDir {
			_ = r.w.Add(r.v.abs(rel))
		}
	}
}

func (r *reader) kick(after time.Duration) {
	select {
	case r.kickCh <- after:
	default:
	}
}

func (r *reader) loop(watch bool) {
	defer r.wg.Done()
	full := time.NewTicker(10 * time.Minute)
	defer full.Stop()
	var poll <-chan time.Time
	if watch && r.w == nil {
		t := time.NewTicker(pollInterval)
		defer t.Stop()
		poll = t.C
	}
	var events <-chan fsnotify.Event
	var errs <-chan error
	if r.w != nil {
		events, errs = r.w.Events, r.w.Errors
	}
	var debounce *time.Timer
	var fire <-chan time.Time
	schedule := func(d time.Duration) {
		if debounce == nil {
			debounce = time.NewTimer(d)
		} else {
			if !debounce.Stop() {
				select {
				case <-debounce.C:
				default:
				}
			}
			debounce.Reset(d)
		}
		fire = debounce.C
	}
	for {
		select {
		case <-r.stopCh:
			if debounce != nil {
				debounce.Stop()
			}
			return
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if r.ignored(ev.Name) {
				continue
			}
			if ev.Op&fsnotify.Create != 0 && r.w != nil {
				_ = r.w.Add(ev.Name) // 新建的文件夹（是文件时 Add 失败也无妨）
			}
			schedule(500 * time.Millisecond)
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			r.v.log.Warn("文件监视出错，做一次全量对账", "err", err)
			schedule(time.Second)
		case d := <-r.kickCh:
			schedule(d)
		case <-poll:
			r.run()
		case <-full.C:
			r.run()
			r.v.pruneAutoVersions(context.Background())
		case <-fire:
			fire = nil
			r.run()
		}
	}
}

// ignored 我们自己写的临时文件与 .lemon 里的变化不触发对账。
func (r *reader) ignored(name string) bool {
	rel := strings.TrimPrefix(strings.TrimPrefix(name, r.v.Root), string([]rune{'/'}))
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = strings.TrimPrefix(rel, "/")
	if rel == MetaDir || strings.HasPrefix(rel, MetaDir+"/") {
		return true
	}
	base := rel
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		base = rel[i+1:]
	}
	return fixedIgnored(base)
}

func (r *reader) run() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if _, _, err := r.v.Reconcile(ctx); err != nil {
		r.v.log.Warn("对账失败", "err", err)
	}
}

func (r *reader) stop() {
	select {
	case <-r.stopCh:
		return
	default:
	}
	close(r.stopCh)
	if r.w != nil {
		_ = r.w.Close()
	}
	r.wg.Wait()
}
