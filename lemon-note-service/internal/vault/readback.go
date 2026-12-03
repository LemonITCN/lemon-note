package vault

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/datadir"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/dbs"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/files"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/fracidx"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/pages"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// 读回：文件 → 引擎（§7.3）。文件监视事件合并 500 ms 后、引擎打开时、每 10 分钟做一次对账：
// 比较 mtime + size，变了再算 sha256，与 vault_files 记录不同就是外部改动。

// deleteGrace 文件消失后等这么久还没有同 lemon-id 的新文件出现，才把页面移进回收站（否则视为改名 / 移动）。
var deleteGrace = 2 * time.Second

// scanEntry 是一次遍历看到的一个条目。
type scanEntry struct {
	rel   string
	isDir bool
	size  int64
	mtime int64
}

// scan 遍历仓库（跳过固定忽略与 excluded）。
func (v *Vault) scan() (map[string]scanEntry, error) {
	ex := v.Settings().Excluded
	out := map[string]scanEntry{}
	err := filepath.WalkDir(v.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == v.Root {
				return err
			}
			return nil
		}
		if p == v.Root {
			return nil
		}
		name := d.Name()
		if fixedIgnored(name) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(v.Root, p)
		rel = filepath.ToSlash(rel)
		if matchExcluded(rel, ex) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		out[rel] = scanEntry{rel: rel, isDir: d.IsDir(), size: info.Size(), mtime: info.ModTime().UnixNano()}
		return nil
	})
	return out, err
}

// changeSet 是一次对账读回的结果。
type changeSet struct {
	pages map[string]bool
	files map[string]bool
	jobs  []*bodyJob
}

func (cs *changeSet) page(id string) {
	if id != "" {
		cs.pages[id] = true
	}
}

// Reconcile 全量对账：把磁盘上的变化读回引擎。返回被读回的页面 id 与文件路径。
func (v *Vault) Reconcile(ctx context.Context) ([]string, []string, error) {
	v.fsMu.Lock()
	cs, err := v.reconcileLocked(ctx)
	v.fsMu.Unlock()
	pagesOut := make([]string, 0, len(cs.pages))
	for id := range cs.pages {
		pagesOut = append(pagesOut, id)
	}
	filesOut := make([]string, 0, len(cs.files))
	for f := range cs.files {
		filesOut = append(filesOut, f)
	}
	sort.Strings(pagesOut)
	sort.Strings(filesOut)
	if len(pagesOut)+len(filesOut) > 0 && v.opts.OnExternal != nil {
		v.opts.OnExternal(pagesOut, filesOut)
	}
	return pagesOut, filesOut, err
}

func (v *Vault) reconcileLocked(ctx context.Context) (*changeSet, error) {
	cs := &changeSet{pages: map[string]bool{}, files: map[string]bool{}}
	entries, err := v.scan()
	if err != nil {
		return cs, err
	}
	seen := map[string]bool{} // 小写路径
	for rel := range entries {
		seen[lowerKey(rel)] = true
	}
	// 1. 消失的记录先登记（改名检测要知道哪些页面「不在原处」了）
	missing := map[string]fileRec{} // 页面 id → 消失的记录
	for _, r := range v.ix.all() {
		if seen[lowerKey(r.Path)] {
			continue
		}
		switch r.Kind {
		case kindPage, kindNote, kindFolder, kindDatabase:
			missing[r.PageID] = r
		case kindAttach:
			v.ix.remove(ctx, r.Path)
			cs.files[r.Path] = true
		case kindLoose:
			v.ix.remove(ctx, r.Path)
			v.markLooseDeleted(ctx, r.SHA256, r.Path)
			cs.files[r.Path] = true
		case kindConflict:
			v.ix.remove(ctx, r.Path)
		}
	}
	// 2. 按层级处理文件夹与文件（上级先）
	rels := make([]string, 0, len(entries))
	for rel := range entries {
		rels = append(rels, rel)
	}
	sort.Slice(rels, func(i, j int) bool {
		di, dj := strings.Count(rels[i], "/"), strings.Count(rels[j], "/")
		if di != dj {
			return di < dj
		}
		// 同层：文件夹先于文件，_database.json 先于行
		if entries[rels[i]].isDir != entries[rels[j]].isDir {
			return entries[rels[i]].isDir
		}
		if bi, bj := path.Base(rels[i]) == dbFileName, path.Base(rels[j]) == dbFileName; bi != bj {
			return bi
		}
		return rels[i] < rels[j]
	})
	for _, rel := range rels {
		if ctx.Err() != nil {
			return cs, ctx.Err()
		}
		e := entries[rel]
		var err error
		switch {
		case e.isDir:
			err = v.readDir(ctx, rel, entries, missing, cs)
		case path.Base(rel) == dbFileName:
			err = v.readDatabaseFile(ctx, rel, e, missing, cs)
		case isMarkdown(rel):
			err = v.readPageFile(ctx, rel, e, entries, missing, cs)
		default:
			err = v.readOtherFile(ctx, rel, e, cs)
		}
		if err != nil {
			v.log.Warn("读回文件失败", "path", rel, "err", err)
		}
	}
	// 2b. 第二遍：页面正文与属性（这时本轮新建的页面都已有位置，链接能解析）
	for _, j := range cs.jobs {
		if err := v.runJob(ctx, j, cs); err != nil {
			v.log.Warn("读回页面失败", "path", j.rel, "err", err)
		}
	}
	// 标题锚点指向同一轮里稍后才写正文的页面：再写一遍
	if len(v.anchorRetry) > 0 {
		for _, j := range cs.jobs {
			if v.anchorRetry[j.pageID] {
				j.fresh = true // 不再存历史版本
				_ = v.runJob(ctx, j, cs)
			}
		}
	}
	v.anchorRetry = map[string]bool{}
	cs.jobs = nil
	// 3. 仍然消失的页面：超过宽限期才移进回收站
	now := time.Now()
	v.missMu.Lock()
	for id := range v.missing {
		if _, still := missing[id]; !still {
			delete(v.missing, id)
		}
	}
	var trash []fileRec
	for id, r := range missing {
		if _, ok := v.ix.ofPage(id); !ok {
			continue // 已经被认领到新位置
		}
		first, ok := v.missing[id]
		if !ok {
			v.missing[id] = now
			continue
		}
		if now.Sub(first) >= deleteGrace {
			trash = append(trash, r)
			delete(v.missing, id)
		}
	}
	pendingRetry := len(v.missing) > 0
	v.missMu.Unlock()
	for _, r := range trash {
		if err := v.trashFromDisk(ctx, r); err != nil {
			v.log.Warn("页面文件被删除，移进回收站失败", "path", r.Path, "err", err)
		}
		cs.page(r.PageID)
		cs.files[r.Path] = true
	}
	if pendingRetry && v.rd != nil {
		v.rd.kick(deleteGrace + 100*time.Millisecond)
	}
	return cs, nil
}

// write 以「读回」身份写引擎（投影器不再写回文件）。
func (v *Vault) write(ctx context.Context, fn func(tx *store.Tx) error) error {
	_, err := v.svc.Inst.Store.Write(ctx, v.actor(), func(tx *store.Tx) error {
		tx.SetOrigin(originReader)
		return fn(tx)
	})
	return err
}

// trashFromDisk 文件被外部删除：页面移进引擎回收站（不再动文件），清掉它与子孙的记录。
func (v *Vault) trashFromDisk(ctx context.Context, r fileRec) error {
	p, err := v.pageRow(ctx, r.PageID)
	if err == nil && p.TrashedAt == nil {
		if err := v.write(ctx, func(tx *store.Tx) error { return v.svc.Pages.TrashTx(tx, v.actor(), r.PageID) }); err != nil {
			return err
		}
	}
	v.ix.remove(ctx, r.Path)
	dir := lowerKey(pageDir(r)) + "/"
	for _, x := range v.ix.all() {
		if strings.HasPrefix(lowerKey(x.Path), dir) && x.Kind != kindAttach && x.Kind != kindLoose {
			if _, err := os.Lstat(v.abs(x.Path)); err != nil {
				v.ix.remove(ctx, x.Path)
			}
		}
	}
	return nil
}

// ownerOfDir 文件夹对应的页面（文件夹里的页面的上级）；空串是仓库根。
func (v *Vault) ownerOfDir(dir string) (string, bool) {
	if dir == "." {
		dir = ""
	}
	for _, sc := range v.scopes() {
		if strings.EqualFold(sc.Dir, dir) {
			return sc.RootPageID, true
		}
	}
	if dir == "" {
		return "", false
	}
	id := v.dirOwner(dir)
	return id, id != ""
}

// spaceOfDirRel 文件夹里新建页面时用的空间。
func (v *Vault) spaceOfDirRel(dir string) string {
	if sc, ok := v.scopeOfDir(dir); ok {
		return sc.SpaceID
	}
	return v.Info.SpaceID
}

// readDir 文件夹：数据库文件夹、文件夹笔记的文件夹、有同名 .md 的子页面文件夹都不单独建页；其余是文件夹页。
func (v *Vault) readDir(ctx context.Context, rel string, entries map[string]scanEntry, missing map[string]fileRec, cs *changeSet) error {
	if _, ok := v.ownerOfDir(rel); ok {
		return nil
	}
	if _, ok := entries[rel+"/"+dbFileName]; ok {
		return nil // 由 _database.json 处理
	}
	if v.isAttachmentDir(rel) {
		return nil // 附件文件夹不是页面
	}
	if _, ok := entries[rel+".md"]; ok {
		return nil // X.md 的子页面文件夹，等 X.md 读回后就有主人了
	}
	if e, ok := entries[rel+"/"+path.Base(rel)+".md"]; ok && !e.isDir {
		return nil // 文件夹笔记 X/X.md，由那个文件代表这个文件夹
	}
	parent, ok := v.ownerOfDir(dirOf(rel))
	if !ok {
		return fmt.Errorf("上级文件夹 %s 没有对应的页面", dirOf(rel))
	}
	// 被外部改名、移动的文件夹页认不出来（没有 lemon-id），旧的会按删除处理，这里新建
	title := path.Base(rel)
	var id string
	err := v.write(ctx, func(tx *store.Tx) error {
		pg, err := v.svc.Pages.CreateTx(tx, v.actor(), pages.CreateInput{SpaceID: v.spaceOfDirRel(dirOf(rel)), ParentID: parent, Title: title})
		if err != nil {
			return err
		}
		id = pg.ID
		return nil
	})
	if err != nil {
		return err
	}
	v.ix.put(ctx, fileRec{Path: rel, PageID: id, Kind: kindFolder, MtimeNS: entries[rel].mtime})
	cs.page(id)
	cs.files[rel] = true
	return nil
}

// readOtherFile 非笔记文件：已知内容（附件）记成附件，其余是散落文件（§6.6）。
func (v *Vault) readOtherFile(ctx context.Context, rel string, e scanEntry, cs *changeSet) error {
	if r, ok := v.ix.get(rel); ok && r.Size == e.size && r.MtimeNS == e.mtime {
		return nil
	}
	if strings.HasPrefix(rel, MetaDir+"/") {
		return nil
	}
	if v.deferHash && !v.hashNow(ctx, rel, e) {
		return nil
	}
	sha, size, err := hashFile(v.abs(rel))
	if err != nil {
		return err
	}
	old, had := v.ix.get(rel)
	if had && old.SHA256 == sha {
		old.MtimeNS, old.Size = e.mtime, size
		v.ix.put(ctx, old)
		return nil
	}
	dirOwner, _ := v.ownerOfDir(dirOf(rel))
	if had && old.Kind == kindAttach {
		// 外部改了附件内容：重新算 sha256，更新引用它的 files 元数据（§6.5）
		_ = v.write(ctx, func(tx *store.Tx) error {
			var fs []model.File
			if err := tx.Select(&fs, "SELECT * FROM files WHERE sha256 = ?", old.SHA256); err != nil {
				return err
			}
			for i := range fs {
				fs[i].SHA256, fs[i].Size = sha, size
				if err := tx.Put("files", &fs[i]); err != nil {
					return err
				}
			}
			return nil
		})
		v.ix.put(ctx, fileRec{Path: rel, PageID: old.PageID, Kind: kindAttach, SHA256: sha, Size: size, MtimeNS: e.mtime})
		cs.files[rel] = true
		return nil
	}
	var n int
	_ = v.svc.Inst.Store.QueryRow(ctx, "SELECT count(*) FROM files WHERE sha256 = ? AND loose = 0", sha).Scan(&n)
	if n > 0 {
		v.ix.put(ctx, fileRec{Path: rel, PageID: dirOwner, Kind: kindAttach, SHA256: sha, Size: size, MtimeNS: e.mtime})
		return nil
	}
	// 散落文件：files 行标记 loose，page_id = 所在文件夹页
	if err := v.registerLoose(ctx, rel, dirOwner, sha, size); err != nil {
		return err
	}
	v.ix.put(ctx, fileRec{Path: rel, PageID: dirOwner, Kind: kindLoose, SHA256: sha, Size: size, MtimeNS: e.mtime})
	cs.files[rel] = true
	return nil
}

// hashNow 打开仓库时的对账里决定这个文件现在算不算 sha256（见 start）：预算内现算；
// 已有记录（内容可能变了）留给后台核对；没有记录的先按「文件名 + 大小」对上已有附件临时登记（mtime 记 0，后台一定会核对），
// 对不上的留给后台登记。
func (v *Vault) hashNow(ctx context.Context, rel string, e scanEntry) bool {
	if e.size <= v.hashBudget {
		v.hashBudget -= e.size
		return true
	}
	v.deferredAny = true
	if _, had := v.ix.get(rel); had {
		return false
	}
	var f struct {
		SHA256 string `db:"sha256"`
		Loose  bool   `db:"loose"`
	}
	err := v.svc.Inst.Store.Get(ctx, &f, "SELECT sha256, loose FROM files WHERE name = ? AND size = ? AND deleted_at IS NULL ORDER BY loose LIMIT 1", path.Base(rel), e.size)
	if err == nil && f.SHA256 != "" {
		owner, _ := v.ownerOfDir(dirOf(rel))
		kind := kindAttach
		if f.Loose {
			kind = kindLoose
		}
		v.ix.put(ctx, fileRec{Path: rel, PageID: owner, Kind: kind, SHA256: f.SHA256, Size: e.size, MtimeNS: 0})
		return false
	}
	v.deferredNew++
	return false
}

// registerLoose 散落文件记一条 files 行（同一页面下同名同内容已有就复用）。
func (v *Vault) registerLoose(ctx context.Context, rel, pageID, sha string, size int64) error {
	name := path.Base(rel)
	var existing []model.File
	_ = v.svc.Inst.Store.Select(ctx, &existing, "SELECT * FROM files WHERE sha256 = ? AND loose = 1", sha)
	for _, f := range existing {
		if f.Name == name && model.Deref(f.PageID) == pageID && f.DeletedAt == nil {
			return nil
		}
	}
	head := make([]byte, 512)
	if fh, err := os.Open(v.abs(rel)); err == nil {
		n, _ := io.ReadFull(fh, head)
		head = head[:n]
		fh.Close()
	}
	f := &model.File{ID: ids.New(), SpaceID: v.spaceOfDirRel(dirOf(rel)), PageID: model.StrPtr(pageID), SHA256: sha, Size: size, Mime: files.DetectMime(name, head),
		Name: name, CreatedAt: model.Now(), CreatedBy: v.actor(), Loose: true}
	return v.write(ctx, func(tx *store.Tx) error { return tx.Put("files", f) })
}

// markLooseDeleted 散落文件被删除：files 行标记删除。
func (v *Vault) markLooseDeleted(ctx context.Context, sha, rel string) {
	name := path.Base(rel)
	_ = v.write(ctx, func(tx *store.Tx) error {
		var fs []model.File
		if err := tx.Select(&fs, "SELECT * FROM files WHERE sha256 = ? AND loose = 1 AND deleted_at IS NULL", sha); err != nil {
			return err
		}
		now := model.Now()
		for i := range fs {
			if fs[i].Name == name {
				fs[i].DeletedAt = &now
				if err := tx.Put("files", &fs[i]); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := newHasher()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return h.hex(), n, nil
}

// ---------- 页面文件 ----------

// pageFile 是解析出的页面文件。
type pageFile struct {
	id     string
	title  string // front matter 的 title（空表示用文件名）
	fm     []fmEntry
	fmOK   bool
	hasFM  bool
	body   string
	src    string
	parsed bool
}

func parsePageFile(src string) pageFile {
	pf := pageFile{src: src}
	y, body, ok := splitFrontMatter(src)
	pf.body = body
	if !ok {
		return pf
	}
	pf.hasFM = true
	entries, err := parseFrontMatter(y)
	if err != nil {
		// front matter 写坏了：当作正文的一部分，原样保留
		pf.body = src
		pf.hasFM = false
		return pf
	}
	pf.fmOK = true
	pf.fm = entries
	// 正文前的一个空行是我们写出时加的分隔
	pf.body = strings.TrimPrefix(pf.body, "\n")
	for _, e := range entries {
		switch e.Key {
		case "lemon-id":
			pf.id = strings.TrimSpace(toStr(e.Value))
		case "title":
			pf.title = toStr(e.Value)
		}
	}
	return pf
}

var idPattern = regexp.MustCompile(`^[0-9a-zA-Z]{10,40}$`)

// readPageFile 一个 .md 文件：没变跳过；变了读回；新文件新建页面（或认领消失的页面 = 改名移动）。
func (v *Vault) readPageFile(ctx context.Context, rel string, e scanEntry, entries map[string]scanEntry, missing map[string]fileRec, cs *changeSet) error {
	rec, had := v.ix.get(rel)
	if had && rec.Kind == kindConflict {
		if rec.Size == e.size && rec.MtimeNS == e.mtime {
			return nil
		}
	} else if had && rec.Size == e.size && rec.MtimeNS == e.mtime {
		return nil
	}
	raw, err := os.ReadFile(v.abs(rel))
	if err != nil {
		return err
	}
	sha := shaHex(raw)
	if had && rec.SHA256 == sha && rec.Kind != kindConflict {
		rec.MtimeNS, rec.Size = e.mtime, int64(len(raw))
		v.ix.put(ctx, rec)
		return nil
	}
	pf := parsePageFile(toLF(raw))
	dir, file := dirOf(rel), path.Base(rel)
	stem := strings.TrimSuffix(file, path.Ext(file))
	kind := kindPage
	if path.Base(dir) == stem && dir != "" {
		// X/X.md：没有同级 X.md 时是文件夹笔记
		if _, sib := entries[dir+".md"]; !sib {
			kind = kindNote
		}
	}
	parentDir := dir
	if kind == kindNote {
		parentDir = dirOf(dir)
	}
	parentID, ok := v.ownerOfDir(parentDir)
	if !ok {
		return fmt.Errorf("文件夹 %s 没有对应的页面", parentDir)
	}
	pageID := ""
	if had && rec.Kind != kindConflict {
		pageID = rec.PageID
	}
	if pf.id != "" && pageID != "" && pf.id != pageID {
		// 文件里的 lemon-id 被改成了别的：以文件为准认那个页面（如果它存在）
		if _, err := v.pageRow(ctx, pf.id); err == nil {
			pageID = pf.id
		}
	}
	if pageID == "" && pf.id != "" {
		if p, err := v.pageRow(ctx, pf.id); err == nil {
			if cur, ok := v.ix.ofPage(p.ID); ok && !strings.EqualFold(cur.Path, rel) {
				if _, gone := missing[p.ID]; !gone {
					// 同一个 lemon-id 的另一个文件还在：同步盘冲突副本（§7.3）
					v.ix.put(ctx, fileRec{Path: rel, PageID: p.ID, Kind: kindConflict, SHA256: sha, Size: int64(len(raw)), MtimeNS: e.mtime})
					cs.files[rel] = true
					v.log.Info("发现同步盘冲突副本", "path", rel, "original", cur.Path)
					return nil
				}
				// 原文件消失了：改名 / 移动
				v.ix.remove(ctx, cur.Path)
				delete(missing, p.ID)
				v.missMu.Lock()
				delete(v.missing, p.ID)
				v.missMu.Unlock()
			}
			pageID = p.ID
		}
	}
	title := pf.title
	if title == "" {
		title = stem
		if kind == kindNote {
			title = path.Base(dir)
		}
	}
	job := &bodyJob{rel: rel, kind: kind, pf: pf, title: title, parentID: parentID, raw: raw}
	if pageID != "" {
		p, err := v.pageRow(ctx, pageID)
		if err != nil {
			pageID = ""
		} else {
			// 文件名带「 (2)」而标题没写：沿用引擎里的标题
			if pf.title == "" && stripDup(title) == p.Title && title != p.Title {
				job.title = p.Title
			}
			job.pageID = pageID
			// 先占住新位置（同一轮里后面的文件按它解析链接与上级），内容在第二遍写
			v.ix.put(ctx, fileRec{Path: rel, PageID: pageID, Kind: kind, SHA256: rec.SHA256, Size: rec.Size, MtimeNS: rec.MtimeNS})
			if kind == kindNote {
				if r, ok := v.ix.get(dir); ok && r.Kind == kindFolder {
					v.ix.remove(ctx, dir)
				}
			}
			cs.jobs = append(cs.jobs, job)
			return nil
		}
	}
	// 新页面：先只建页面（标题、上级），正文与属性在第二遍写（那时同一轮新建的页面都有了，链接才解析得到）
	newID := ""
	if pf.id != "" && idPattern.MatchString(pf.id) {
		var n int
		_ = v.svc.Inst.Store.QueryRow(ctx, "SELECT count(*) FROM pages WHERE id = ?", pf.id).Scan(&n)
		if n == 0 {
			newID = strings.ToLower(pf.id)
		}
	}
	id, err := v.createFromFile(ctx, newID, job.title, parentID, v.spaceOfDirRel(parentDir), pf)
	if err != nil {
		return err
	}
	job.pageID, job.fresh = id, true
	v.ix.put(ctx, fileRec{Path: rel, PageID: id, Kind: kind})
	cs.jobs = append(cs.jobs, job)
	return nil
}

// bodyJob 是第二遍要写进引擎的页面文件。
type bodyJob struct {
	rel, kind, pageID, title, parentID string
	pf                                 pageFile
	raw                                []byte
	fresh                              bool // 这一轮新建的页面（不用存历史版本）
}

// runJob 第二遍：正文、元信息、行属性写进引擎，记下文件指纹；新页面补写 lemon-id。
func (v *Vault) runJob(ctx context.Context, j *bodyJob, cs *changeSet) error {
	p, err := v.pageRow(ctx, j.pageID)
	if err != nil {
		return err
	}
	if err := v.applyPageFile(ctx, p, j.pf, j.title, j.parentID, j.rel, !j.fresh); err != nil {
		return err
	}
	raw := j.raw
	if j.fresh && j.pf.id != j.pageID && v.Settings().AutoWriteID {
		// 补写 lemon-id（只改 front matter，不动正文字节）
		if nb, ok := withLemonID(raw, j.pageID); ok {
			if err := datadir.WriteFileAtomic(v.abs(j.rel), nb, 0o644); err == nil {
				raw = nb
			}
		}
	}
	var mt int64
	if st, err := os.Stat(v.abs(j.rel)); err == nil {
		mt = st.ModTime().UnixNano()
	}
	v.ix.put(ctx, fileRec{Path: j.rel, PageID: j.pageID, Kind: j.kind, SHA256: shaHex(raw), Size: int64(len(raw)), MtimeNS: mt})
	cs.page(j.pageID)
	cs.files[j.rel] = true
	return nil
}

// withLemonID 在 front matter 开头插入（或改写）lemon-id，正文字节不变。
func withLemonID(raw []byte, id string) ([]byte, bool) {
	s := string(raw)
	bom := ""
	if strings.HasPrefix(s, "\xEF\xBB\xBF") {
		bom, s = "\xEF\xBB\xBF", s[3:]
	}
	nl := "\n"
	if strings.Contains(s, "\r\n") {
		nl = "\r\n"
	}
	line := "lemon-id: " + id + nl
	if strings.HasPrefix(s, "---"+nl) {
		rest := s[len("---"+nl):]
		// 已有 lemon-id 行就替换
		re := regexp.MustCompile(`(?m)^lemon-id:.*\r?\n`)
		end := strings.Index(rest, nl+"---")
		if end >= 0 && re.MatchString(rest[:end+len(nl)]) {
			head := re.ReplaceAllString(rest[:end+len(nl)], line)
			return []byte(bom + "---" + nl + head + rest[end+len(nl):]), true
		}
		if strings.HasPrefix(rest, "---") || end >= 0 {
			return []byte(bom + "---" + nl + line + rest), true
		}
		return nil, false
	}
	return []byte(bom + "---" + nl + line + "---" + nl + s), true
}

// pageMetaFromFM front matter → 页面元信息（图标、封面、开关、普通页面属性；数据库行另外处理属性值）。
type pageMeta struct {
	icon, cover *string
	flags       model.PageFlags
	props       map[string]json.RawMessage // 普通页面属性
	rowProps    map[string]any             // 行属性（按名字）
	template    *bool
}

func (v *Vault) metaFromFM(pf pageFile, lc *linkCtx, cur *model.Page) pageMeta {
	m := pageMeta{flags: cur.GetFlags(), props: map[string]json.RawMessage{}, rowProps: map[string]any{}}
	// 开关以文件为准（文件里没写就是关），内嵌数据库等非文件字段保留
	m.flags.FullWidth, m.flags.SmallText, m.flags.Font, m.flags.Locked = false, false, "", false
	empty := ""
	m.icon, m.cover = &empty, &empty
	var curProps map[string]json.RawMessage
	_ = json.Unmarshal([]byte(cur.Props), &curProps)
	for _, e := range pf.fm {
		switch e.Key {
		case "lemon-id", "title", "created", "updated":
		case "icon":
			s := toStr(e.Value)
			if f, ok := strings.CutPrefix(s, "file:"); ok {
				if r, ok := lc.resolve(f, false); ok && r.kind == "file" {
					s = lnmd.HrefFile + r.id
				}
			}
			m.icon = &s
		case "cover":
			s := toStr(e.Value)
			if r, ok := lc.resolve(s, false); ok && r.kind == "file" {
				s = lnmd.HrefFile + r.id
			}
			m.cover = &s
		case "full-width":
			m.flags.FullWidth = truthy(e.Value)
		case "small-text":
			m.flags.SmallText = truthy(e.Value)
		case "font":
			m.flags.Font = toStr(e.Value)
		case "locked":
			m.flags.Locked = truthy(e.Value)
		case "template":
			b := truthy(e.Value)
			m.template = &b
		default:
			if isRow(cur) {
				m.rowProps[e.Key] = e.Value
				continue
			}
			typ := inferPropType(e.Key, e.Value)
			if old, ok := curProps[e.Key]; ok {
				var pv struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(old, &pv) == nil && pv.Type != "" && compatible(pv.Type, e.Value) {
					typ = pv.Type
				}
			}
			b, _ := json.Marshal(map[string]any{"type": typ, "value": e.Value})
			m.props[e.Key] = b
		}
	}
	if m.template == nil && cur.IsTemplate {
		f := false
		m.template = &f
	}
	return m
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "true" || s == "yes" || s == "1" || s == "on"
	case float64:
		return x != 0
	}
	return false
}

var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
var dateTimeRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}`)

// inferPropType 页面属性的类型（§13.1，同 Obsidian 的判断）。
func inferPropType(key string, val any) string {
	switch key {
	case "tags":
		return "tags"
	case "aliases":
		return "aliases"
	}
	switch x := val.(type) {
	case bool:
		return "checkbox"
	case float64:
		return "number"
	case []any:
		return "list"
	case string:
		if dateRe.MatchString(x) {
			return "date"
		}
		if dateTimeRe.MatchString(x) {
			return "datetime"
		}
	}
	return "text"
}

func compatible(typ string, val any) bool {
	switch typ {
	case "number":
		_, ok := val.(float64)
		return ok
	case "checkbox":
		_, ok := val.(bool)
		return ok
	case "list", "tags", "aliases":
		_, ok := val.([]any)
		return ok
	}
	_, ok := val.(string)
	return ok
}

// bodyBlocks 把文件正文换成引擎块：解析 → 双链换成站内地址 → 与原块对齐（块 id、评论标记无损）→ 子页面块放回原处。
func (v *Vault) bodyBlocks(ctx context.Context, pageID, body string, lc *linkCtx) ([]pages.BlockDoc, error) {
	parsed, err := lnmd.ParseWith(body, lnmd.ParseOptions{Vault: true})
	if err != nil {
		return nil, err
	}
	conv := lc.convertNodes(parsed)
	var original []lnmd.Node
	if pageID != "" {
		original, err = v.bodyNodes(ctx, pageID)
		if err != nil {
			return nil, err
		}
	}
	// 子页面块不写进文件：对齐前拿掉，对齐后放回到它原来前一个块的后面
	type anchored struct {
		after string
		node  lnmd.Node
	}
	var children []anchored
	var rest []lnmd.Node
	prev := ""
	for _, n := range original {
		if n.Type == "childPage" {
			children = append(children, anchored{after: prev, node: n})
			continue
		}
		rest = append(rest, n)
		prev = attrString(n, "id")
	}
	// 引擎里还留着的未解析链接（当时文件还没登记，例如打开仓库时留给后台的大文件）：按现在的索引再解析一次，
	// 否则对齐时渲染结果相同会沿用旧节点，链接永远接不上
	for i := range rest {
		lc.relinkUnresolved(&rest[i])
	}
	merged, err := lnmd.ReconcileParsed(rest, conv, v.renderOpts(lc))
	if err != nil {
		return nil, err
	}
	if len(children) > 0 {
		var out []lnmd.Node
		placed := map[int]bool{}
		for ci, c := range children {
			if c.after == "" {
				out = append(out, c.node)
				placed[ci] = true
			}
		}
		for _, n := range merged {
			out = append(out, n)
			id := attrString(n, "id")
			for ci, c := range children {
				if !placed[ci] && id != "" && c.after == id {
					out = append(out, c.node)
					placed[ci] = true
				}
			}
		}
		for ci, c := range children {
			if !placed[ci] {
				out = append(out, c.node)
			}
		}
		merged = out
	}
	docs := make([]pages.BlockDoc, 0, len(merged))
	for _, n := range merged {
		id := attrString(n, "id")
		if n.Attrs != nil {
			delete(n.Attrs, "id")
			if len(n.Attrs) == 0 {
				n.Attrs = nil
			}
		}
		b, err := json.Marshal(n)
		if err != nil {
			return nil, err
		}
		docs = append(docs, pages.BlockDoc{ID: id, Type: n.Type, Data: b})
	}
	return docs, nil
}

// applyPageFile 把文件内容写进已有页面：标题、上级、元信息、正文。
func (v *Vault) applyPageFile(ctx context.Context, p *model.Page, pf pageFile, title, parentID, rel string, saveVersion bool) error {
	lc := v.newLinkCtx(dirOf(rel))
	docs, err := v.bodyBlocks(ctx, p.ID, pf.body, lc)
	if err != nil {
		return err
	}
	meta := v.metaFromFM(pf, lc, p)
	conflict := saveVersion && v.proj.pending(p.ID)
	base := v.loadBase(ctx, p.ID)
	err = v.write(ctx, func(tx *store.Tx) error {
		reason := "external"
		if conflict {
			reason = "conflict"
		}
		if saveVersion {
			if _, err := v.svc.Pages.SaveVersionTx(tx, v.actor(), p.ID, reason, map[string]any{"path": rel}); err != nil {
				return err
			}
		}
		if p.TrashedAt != nil {
			// 回收站里的页面在磁盘上又出现了：恢复
			p.TrashedAt, p.TrashedBy, p.TrashRoot = nil, nil, nil
		}
		// 上级（移动）
		if model.Deref(p.ParentID) != parentID && !isRow(p) {
			p.ParentID = model.StrPtr(parentID)
			if parentID != "" {
				if pm, ok := v.svc.Cat.Page(parentID); ok && pm.Kind == model.KindDatabase {
					p.DatabaseID = model.StrPtr(parentID)
				}
			}
		}
		p.Title = title
		if meta.icon != nil {
			p.Icon = *meta.icon
		}
		if meta.cover != nil {
			p.Cover = *meta.cover
		}
		p.SetFlags(meta.flags)
		if meta.template != nil {
			p.IsTemplate = *meta.template
		}
		if !isRow(p) {
			b, _ := json.Marshal(meta.props)
			p.Props = string(b)
		}
		p.UpdatedAt, p.UpdatedBy = model.Now(), v.actor()
		if !saveVersion {
			// 新读进来的文件：修改时间沿用 front matter 的 updated
			if t := fmTime(pf, "updated"); t > 0 {
				p.UpdatedAt = t
			}
		}
		if err := tx.Put("pages", p); err != nil {
			return err
		}
		if isRow(p) {
			if err := v.applyRowProps(tx, p, meta.rowProps, lc); err != nil {
				return err
			}
		}
		if err := v.replaceWithBase(tx, p.ID, docs, base); err != nil {
			return err
		}
		if !saveVersion {
			// 写块、写属性都会把修改时间改成现在：新读进来的文件统一沿用 front matter 的 updated
			if t := fmTime(pf, "updated"); t > 0 {
				var cur model.Page
				if err := tx.Get(&cur, "SELECT * FROM pages WHERE id = ?", p.ID); err == nil && cur.UpdatedAt != t {
					cur.UpdatedAt = t
					return tx.Put("pages", &cur)
				}
			}
		}
		return nil
	})
	if lc.missed {
		v.anchorRetry[p.ID] = true
	}
	if err == nil {
		// 新的基准就是文件里的内容；三方合并后引擎里的结果与文件不同（同时到达了别人的改动）时，把合并结果写回文件
		newBase := map[string]string{}
		for _, d := range docs {
			if data, _, e := pages.NormalizeBlockData(d.ID, d.Type, d.Data); e == nil {
				newBase[d.ID] = data
			}
		}
		v.saveBase(ctx, p.ID, newBase)
		if cur, e := v.blockDataMap(ctx, p.ID); e == nil && !sameBlocks(cur, newBase) {
			v.proj.markPages(p.ID)
		}
	}
	if err == nil && conflict && v.opts.OnConflict != nil {
		v.opts.OnConflict(p.ID, rel)
	}
	return err
}

// createFromFile 新文件 → 新页面（数据库文件夹里的是新行）：只建页面，正文、属性由第二遍的 applyPageFile 写。
// 创建时间取 front matter 的 created（有的话）。
func (v *Vault) createFromFile(ctx context.Context, id, title, parentID, spaceID string, pf pageFile) (string, error) {
	var out string
	created := fmTime(pf, "created")
	err := v.write(ctx, func(tx *store.Tx) error {
		parent, _ := v.svc.Cat.Page(parentID)
		var pg *model.Page
		var err error
		if parentID != "" && parent.Kind == model.KindDatabase {
			pg, err = v.svc.DBs.CreateRowTx(tx, v.actor(), parentID, title, nil, "", nil, false)
			if err != nil {
				return err
			}
			if id != "" && id != pg.ID {
				// 行沿用文件里的 lemon-id：换掉自动生成的 id
				if err := rekeyPage(tx, pg, id); err != nil {
					return err
				}
				pg.ID = id
			}
		} else {
			pg, err = v.svc.Pages.CreateTx(tx, v.actor(), pages.CreateInput{ID: id, SpaceID: spaceID, ParentID: parentID, Title: title})
			if err != nil {
				return err
			}
		}
		if created > 0 {
			pg.CreatedAt = created
			if err := tx.Put("pages", pg); err != nil {
				return err
			}
		}
		out = pg.ID
		return nil
	})
	return out, err
}

// fmTime front matter 里的时间（RFC 3339 或 2006-01-02）→ Unix 毫秒；没有为 0。
func fmTime(pf pageFile, key string) int64 {
	for _, e := range pf.fm {
		if e.Key != key {
			continue
		}
		s := strings.TrimSpace(toStr(e.Value))
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
			if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
				return t.UnixMilli()
			}
		}
	}
	return 0
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// rekeyPage 把刚建的行换成指定 id（同一事务里，块跟着改）。
func rekeyPage(tx *store.Tx, pg *model.Page, id string) error {
	var bs []model.Block
	if err := tx.Select(&bs, "SELECT * FROM blocks WHERE page_id = ?", pg.ID); err != nil {
		return err
	}
	old := pg.ID
	np := *pg
	np.ID = id
	if err := tx.Put("pages", &np); err != nil {
		return err
	}
	for i := range bs {
		bs[i].PageID = id
		if err := tx.Put("blocks", &bs[i]); err != nil {
			return err
		}
	}
	return tx.Delete("pages", old)
}

// applyRowProps 行的属性值（front matter，键 = 属性名）按数据库结构写回；文件里没有的属性清空。
func (v *Vault) applyRowProps(tx *store.Tx, p *model.Page, vals map[string]any, lc *linkCtx) error {
	dbID := model.Deref(p.DatabaseID)
	var d model.Database
	if err := tx.Get(&d, "SELECT * FROM databases WHERE id = ?", dbID); err != nil {
		return nil
	}
	sc := dbs.ParseSchema(d.Schema)
	props := map[string]any{}
	for _, prop := range sc.Properties {
		if prop.Type == dbs.TTitle || dbs.Computed(prop.Type) {
			continue
		}
		val, ok := vals[prop.Name]
		if !ok {
			props[prop.ID] = nil
			continue
		}
		props[prop.ID] = v.propIn(&prop, val, lc)
	}
	if len(props) == 0 {
		return nil
	}
	err := v.svc.DBs.SetPropsTx(tx, v.actor(), p.ID, props)
	if err != nil {
		// 个别值不合法（例如状态没有这个选项）：逐个写，写不进去的跳过并记日志，不让整页读回失败
		for k, val := range props {
			if e := v.svc.DBs.SetPropsTx(tx, v.actor(), p.ID, map[string]any{k: val}); e != nil {
				v.log.Warn("行属性读回失败", "page", p.ID, "prop", k, "err", e)
			}
		}
	}
	return nil
}

// propIn 文件里的属性值 → SetPropsTx 能接受的输入（关联与文件属性先把路径换成 id）。
func (v *Vault) propIn(prop *dbs.Property, val any, lc *linkCtx) any {
	switch prop.Type {
	case dbs.TRelation:
		var out []any
		for _, e := range asList(val) {
			s := strings.TrimSpace(toStr(e))
			s = strings.TrimSuffix(strings.TrimPrefix(s, "[["), "]]")
			if i := strings.IndexByte(s, '|'); i >= 0 {
				s = s[:i]
			}
			if r, ok := lc.resolve(s, true); ok && (r.kind == "page" || r.kind == "database") {
				out = append(out, r.id)
			}
		}
		return out
	case dbs.TFiles:
		var out []any
		for _, e := range asList(val) {
			s := strings.TrimSpace(toStr(e))
			if strings.Contains(s, "://") {
				out = append(out, map[string]any{"url": s, "name": s})
				continue
			}
			if r, ok := lc.resolve(s, false); ok && r.kind == "file" {
				out = append(out, map[string]any{"file_id": r.id, "name": path.Base(r.path)})
			}
		}
		return out
	case dbs.TDate:
		switch x := val.(type) {
		case map[string]any:
			return x
		default:
			return toStr(x)
		}
	}
	return val
}

// ---------- 数据库 ----------

func (v *Vault) readDatabaseFile(ctx context.Context, rel string, e scanEntry, missing map[string]fileRec, cs *changeSet) error {
	rec, had := v.ix.get(rel)
	if had && rec.Size == e.size && rec.MtimeNS == e.mtime {
		return nil
	}
	raw, err := os.ReadFile(v.abs(rel))
	if err != nil {
		return err
	}
	sha := shaHex(raw)
	if had && rec.SHA256 == sha {
		rec.MtimeNS, rec.Size = e.mtime, int64(len(raw))
		v.ix.put(ctx, rec)
		return nil
	}
	var f dbFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return fmt.Errorf("%s 格式错误：%w", rel, err)
	}
	dir := dirOf(rel)
	parentID, ok := v.ownerOfDir(dirOf(dir))
	if !ok {
		return fmt.Errorf("文件夹 %s 没有对应的页面", dirOf(dir))
	}
	title := f.Title
	if title == "" {
		title = path.Base(dir)
	}
	id := ""
	if had {
		id = rec.PageID
	}
	if id == "" && f.LemonID != "" {
		if p, err := v.pageRow(ctx, f.LemonID); err == nil && p.Kind == model.KindDatabase {
			if cur, ok := v.ix.ofPage(p.ID); ok && !strings.EqualFold(cur.Path, rel) {
				if _, gone := missing[p.ID]; !gone {
					v.ix.put(ctx, fileRec{Path: rel, PageID: p.ID, Kind: kindConflict, SHA256: sha, Size: int64(len(raw)), MtimeNS: e.mtime})
					return nil
				}
				v.ix.rename(ctx, pageDir(cur), dir)
				delete(missing, p.ID)
			}
			id = p.ID
		}
	}
	lc := v.newLinkCtx(dir)
	if id == "" {
		newID := ""
		if f.LemonID != "" && idPattern.MatchString(f.LemonID) {
			var n int
			_ = v.svc.Inst.Store.QueryRow(ctx, "SELECT count(*) FROM pages WHERE id = ?", f.LemonID).Scan(&n)
			if n == 0 {
				newID = strings.ToLower(f.LemonID)
			}
		}
		err := v.write(ctx, func(tx *store.Tx) error {
			sc := &dbs.Schema{Properties: f.Properties}
			if len(sc.Properties) == 0 {
				sc = nil
			}
			pg, _, err := v.svc.DBs.CreateTx(tx, v.actor(), dbs.CreateInput{ID: newID, SpaceID: v.spaceOfDirRel(dir), ParentID: parentID, Title: title,
				Icon: f.Icon, Inline: f.Inline, Schema: sc, Zh: v.opts.Locale != "en"})
			if err != nil {
				return err
			}
			id = pg.ID
			if len(f.Views) > 0 {
				return v.applyViews(tx, id, f.Views)
			}
			return nil
		})
		if err != nil {
			return err
		}
	} else {
		p, err := v.pageRow(ctx, id)
		if err != nil {
			return err
		}
		err = v.write(ctx, func(tx *store.Tx) error {
			if p.TrashedAt != nil {
				p.TrashedAt, p.TrashedBy, p.TrashRoot = nil, nil, nil
			}
			p.Title, p.Icon = title, f.Icon
			if f.Cover != "" {
				if r, ok := lc.resolve(f.Cover, false); ok && r.kind == "file" {
					p.Cover = lnmd.HrefFile + r.id
				} else {
					p.Cover = f.Cover
				}
			} else {
				p.Cover = ""
			}
			if model.Deref(p.ParentID) != parentID {
				p.ParentID = model.StrPtr(parentID)
			}
			fl := p.GetFlags()
			fl.Inline = f.Inline
			p.SetFlags(fl)
			p.UpdatedAt, p.UpdatedBy = model.Now(), v.actor()
			if err := tx.Put("pages", p); err != nil {
				return err
			}
			if len(f.Properties) > 0 {
				if _, err := v.svc.DBs.UpdateSchemaTx(tx, v.actor(), id, &dbs.Schema{Properties: f.Properties}); err != nil {
					return err
				}
			}
			if err := v.applyViews(tx, id, f.Views); err != nil {
				return err
			}
			return v.applyOrder(tx, id, f.Order)
		})
		if err != nil {
			return err
		}
	}
	v.ix.put(ctx, fileRec{Path: rel, PageID: id, Kind: kindDatabase, SHA256: sha, Size: int64(len(raw)), MtimeNS: e.mtime})
	cs.page(id)
	cs.files[rel] = true
	return nil
}

// applyViews 视图按 id 增删改（_database.json 里没有的视图删除）。
func (v *Vault) applyViews(tx *store.Tx, dbID string, views []dbView) error {
	var cur []model.DBView
	if err := tx.Select(&cur, "SELECT * FROM db_views WHERE database_id = ?", dbID); err != nil {
		return err
	}
	byID := map[string]model.DBView{}
	for _, c := range cur {
		byID[c.ID] = c
	}
	seen := map[string]bool{}
	prev := ""
	for _, vw := range views {
		cfg, _ := json.Marshal(vw.Config)
		id := vw.ID
		if id == "" {
			id = ids.New()
		}
		seen[id] = true
		var pos string
		if c, ok := byID[id]; ok {
			pos = c.Position
			if prev != "" && pos <= prev {
				pos, _ = fracidx.Between(prev, "")
			}
			if c.Name == vw.Name && c.Type == vw.Type && c.Config == string(cfg) && c.Position == pos {
				prev = pos
				continue
			}
			c.Name, c.Type, c.Config, c.Position, c.UpdatedAt = vw.Name, vw.Type, string(cfg), pos, model.Now()
			if err := tx.Put("db_views", &c); err != nil {
				return err
			}
			prev = pos
			continue
		}
		pos, _ = fracidx.Between(prev, "")
		now := model.Now()
		nv := model.DBView{ID: id, DatabaseID: dbID, HostID: model.StrPtr(vw.HostID), Name: vw.Name, Type: vw.Type, Position: pos, Config: string(cfg),
			CreatedBy: v.actor(), CreatedAt: now, UpdatedAt: now}
		if err := tx.Put("db_views", &nv); err != nil {
			return err
		}
		prev = pos
	}
	if len(views) == 0 {
		return nil // 文件里没写视图：不删引擎里的（至少保留一个视图）
	}
	for _, c := range cur {
		if !seen[c.ID] {
			if err := tx.Delete("db_views", c.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// applyOrder 行的手动顺序按 order 排（只调整顺序不同的部分）。
func (v *Vault) applyOrder(tx *store.Tx, dbID string, order []string) error {
	if len(order) == 0 {
		return nil
	}
	dm, _ := v.svc.Cat.Page(dbID)
	cur := v.svc.Cat.Children(dm.SpaceID, dbID)
	var curIDs []string
	for _, c := range cur {
		if c.TrashedAt == 0 {
			curIDs = append(curIDs, c.ID)
		}
	}
	known := map[string]bool{}
	for _, id := range curIDs {
		known[id] = true
	}
	var want []string
	for _, id := range order {
		if known[id] {
			want = append(want, id)
		}
	}
	same := len(want) == len(curIDs)
	if same {
		for i := range want {
			if want[i] != curIDs[i] {
				same = false
				break
			}
		}
	}
	if same {
		return nil
	}
	// 按新顺序重新分配排序键（同一事务里，不依赖内存目录）
	prev := ""
	for _, id := range want {
		pos, err := fracidx.Between(prev, "")
		if err != nil {
			return err
		}
		var p model.Page
		if err := tx.Get(&p, "SELECT * FROM pages WHERE id = ?", id); err != nil {
			return err
		}
		p.Position = pos
		if err := tx.Put("pages", &p); err != nil {
			return err
		}
		prev = pos
	}
	return nil
}

// isAttachmentDir 附件文件夹（§6.5 的 attachment_folder、各处的 attachment_subfolder）不建文件夹页。
func (v *Vault) isAttachmentDir(rel string) bool {
	s := v.Settings()
	if strings.EqualFold(path.Base(rel), s.AttachmentSubfolder) {
		return true
	}
	if s.AttachmentLocation == "folder" && strings.EqualFold(rel, s.AttachmentFolder) {
		return true
	}
	return false
}
