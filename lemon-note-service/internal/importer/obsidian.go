package importer

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/dbs"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/files"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/fracidx"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/store"
)

// Obsidian 库的补充转换（docs/desktop.md §7.8，服务端网页导入同样生效）：
//   - 属性区（YAML front matter）→ 页面属性（§13.1），cssclasses 丢弃，cover → 页面封面；
//   - `> [!type]` 标注框（含 + / - 折叠）、`==高亮==`、单独成段的 `%%注释%%` → 页面讨论；
//   - `.base`（Obsidian Bases）→ 数据库与视图；
//   - 指向库外或不存在的链接 → 普通链接 / 未解析链接，写进报告；
//   - 非笔记文件（压缩包、Office、PDF 等）原样导入为散落文件（§6.6）。

// fmItem 是属性区的一项（保持原顺序）。
type fmItem struct {
	key string
	val any
}

// splitFrontmatterYAML 拆出并解析开头的属性区。YAML 写坏了时整段当正文保留。
func splitFrontmatterYAML(s string) ([]fmItem, string) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return nil, s
	}
	lines := strings.Split(s, "\n")
	end := -1
	for i := 1; i < len(lines); i++ {
		if t := strings.TrimRight(lines[i], " \t"); t == "---" || t == "..." {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, s
	}
	body := strings.Join(lines[end+1:], "\n")
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &root); err != nil || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		if err != nil {
			return nil, s
		}
		return nil, body
	}
	m := root.Content[0]
	var out []fmItem
	for i := 0; i+1 < len(m.Content); i += 2 {
		var v any
		if err := m.Content[i+1].Decode(&v); err != nil {
			continue
		}
		out = append(out, fmItem{key: m.Content[i].Value, val: normYAMLValue(v)})
	}
	return out, body
}

func normYAMLValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = normYAMLValue(e)
		}
		return x
	case []any:
		for i, e := range x {
			x[i] = normYAMLValue(e)
		}
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case uint64:
		return float64(x)
	case time.Time:
		if x.Hour() == 0 && x.Minute() == 0 && x.Second() == 0 {
			return x.Format("2006-01-02")
		}
		return x.Format(time.RFC3339)
	case float64, bool, string, nil:
		return x
	}
	return fmt.Sprint(v)
}

// droppedProps 导入时丢弃的「记账字段」（§7.8）：只对 Obsidian 的样式有意义，或是迁移工具留下的来源记录，
// 对页面内容没有意义（cssclasses；obsidian-importer 从 Notion 迁移时写的 notion-id 等）。键不分大小写，下划线与减号等价。
var droppedProps = map[string]bool{
	"cssclasses": true, "cssclass": true,
	"notion-id": true, "notion-url": true, "notion-uuid": true, "notion-created": true, "notion-last-edited": true,
	"evernote-guid": true, "evernote-id": true, "bear-id": true, "roam-uid": true, "logseq-id": true,
}

// isDroppedProp 是不是导入记账字段。
func isDroppedProp(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	return droppedProps[k] || droppedProps[strings.ReplaceAll(k, "_", "-")]
}

var fmDateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
var fmDateTimeRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}`)

// propType 页面属性类型（与 internal/vault 读回时的推断一致）。
func propType(key string, v any) string {
	switch strings.ToLower(key) {
	case "tags", "tag":
		return "tags"
	case "aliases", "alias":
		return "aliases"
	}
	switch x := v.(type) {
	case bool:
		return "checkbox"
	case float64:
		return "number"
	case []any:
		return "list"
	case string:
		if fmDateRe.MatchString(x) {
			return "date"
		}
		if fmDateTimeRe.MatchString(x) {
			return "datetime"
		}
	}
	return "text"
}

// applyFrontmatter 属性区 → 页面属性；cover / banner → 封面；icon → 图标。
func (pl *vaultPlan) applyFrontmatter(n *pnode, fm []fmItem, file string) {
	for _, it := range fm {
		k := strings.TrimSpace(it.key)
		lk := strings.ToLower(k)
		switch {
		case k == "":
			continue
		case isDroppedProp(lk):
			pl.b.warn("prop_dropped", file, k, "属性「"+k+"」是样式或迁移工具留下的记账字段，已丢弃")
			continue
		case lk == "cover" || lk == "banner":
			if c := pl.coverRef(n, it.val, file); c != "" {
				n.cover = c
				continue
			}
		case lk == "icon":
			if s, ok := it.val.(string); ok && s != "" && !strings.Contains(s, "[[") {
				n.icon = s
				continue
			}
		}
		if n.pageProps == nil {
			n.pageProps = map[string]any{}
		}
		key := k
		switch lk {
		case "tag":
			key = "tags"
		case "alias":
			key = "aliases"
		}
		val := it.val
		if key == "tags" || key == "aliases" {
			val = asList(val)
			if key == "tags" {
				for i, t := range val.([]any) {
					if s, ok := t.(string); ok {
						val.([]any)[i] = strings.TrimPrefix(s, "#")
					}
				}
			}
		}
		n.pageProps[key] = map[string]any{"type": propType(key, val), "value": val}
	}
}

// applyRowCover 数据库行只取封面（属性值由数据库结构决定）。
func (pl *vaultPlan) applyRowCover(n *pnode, fm []fmItem, file string) {
	for _, it := range fm {
		if lk := strings.ToLower(it.key); lk == "cover" || lk == "banner" {
			if c := pl.coverRef(n, it.val, file); c != "" {
				n.cover = c
			}
		}
	}
}

func asList(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case nil:
		return []any{}
	case string:
		var out []any
		for _, s := range strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == ' ' }) {
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return []any{v}
}

// coverRef 封面：库里的图片（[[路径]] 或路径）上传成附件；网址原样。
func (pl *vaultPlan) coverRef(n *pnode, v any, file string) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimSuffix(s, "]]"), "[[")
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return s
	}
	if i := strings.IndexByte(s, '|'); i >= 0 {
		s = s[:i]
	}
	f := pl.resolveFile(s, file)
	if f == nil {
		pl.b.warn("file_missing", file, s, "封面图片在库里找不到，没有设置封面")
		return ""
	}
	m, err := pl.b.uploadVFS(pl.v, f, n.id)
	if err != nil || m == nil {
		return ""
	}
	return "lemon://file/" + m.ID
}

// coverMarker 包住 obsidian-importer 写的封面标注框（[!notion-cover]），页面已有封面时整段去掉。
const coverMarker = "\x00notion-cover\x00"

func dropCoverCallout(md string) string {
	for {
		i := strings.Index(md, coverMarker)
		if i < 0 {
			return md
		}
		j := strings.Index(md[i+len(coverMarker):], coverMarker)
		if j < 0 {
			return strings.ReplaceAll(md, coverMarker, "")
		}
		md = md[:i] + md[i+len(coverMarker)+j+len(coverMarker):]
	}
}

// standaloneComment 从第 i 行开始的 %%…%% 是否独占一段（结束的 %% 在行尾，后面是空行或文件结束）。
// 返回注释文字与段落最后一行的下标。
func standaloneComment(lines []string, i int) (string, int, bool) {
	var buf []string
	first := strings.TrimSpace(lines[i])
	rest := strings.TrimPrefix(first, "%%")
	for k := i; k < len(lines); k++ {
		cur := rest
		if k > i {
			cur = strings.TrimSpace(lines[k])
		}
		if j := strings.Index(cur, "%%"); j >= 0 {
			if strings.TrimSpace(cur[j+2:]) != "" {
				return "", 0, false
			}
			buf = append(buf, cur[:j])
			if k+1 < len(lines) && strings.TrimSpace(lines[k+1]) != "" {
				return "", 0, false
			}
			return strings.TrimSpace(strings.Join(buf, "\n")), k, true
		}
		buf = append(buf, cur)
	}
	return "", 0, false
}

// putComments 单独成段的注释写成页面讨论（不挂在块上的评论线程）。
func (b *builder) putComments(tx *store.Tx, n *pnode) error {
	for _, c := range n.comments {
		if len([]rune(c)) > 10000 {
			c = string([]rune(c)[:10000])
		}
		now := model.Now()
		th := model.CommentThread{ID: ids.New(), PageID: n.id, CreatedAt: now, CreatedBy: b.actor}
		if err := tx.Put("comment_threads", th); err != nil {
			return err
		}
		cm := model.Comment{ID: ids.New(), ThreadID: th.ID, PageID: n.id, Body: c, CreatedAt: now, CreatedBy: b.actor, UpdatedAt: now}
		if err := tx.Put("comments", cm); err != nil {
			return err
		}
	}
	if len(n.comments) > 0 {
		b.warn("comment_to_discussion", n.src, strconv.Itoa(len(n.comments)), "单独成段的 %%注释%% 已改成页面讨论")
	}
	return nil
}

func escapeLinkDest(s string) string {
	if strings.ContainsAny(s, " ()<>") {
		return "<" + strings.NewReplacer("<", "%3C", ">", "%3E").Replace(s) + ">"
	}
	return s
}

// ---------- 散落文件 ----------

// importLoose 没被笔记引用的非笔记文件原样导入为散落文件（files.loose = 1，所属页面是所在文件夹对应的页面）。
func (pl *vaultPlan) importLoose(roots []*pnode) error {
	var list []string
	for p, f := range pl.v.files {
		k := pageKind(p)
		if hiddenPath(p) || (k != "" && !(k == "csv" && pl.obsidian)) || strings.EqualFold(path.Ext(p), ".base") {
			continue
		}
		if _, ok := pl.b.uploaded["vfs:"+p]; ok {
			continue
		}
		_ = f
		list = append(list, p)
	}
	sort.Strings(list)
	n := 0
	for _, p := range list {
		if err := pl.b.ctx.Err(); err != nil {
			return err
		}
		f := pl.v.get(p)
		owner := pl.ownerPage(path.Dir(p))
		if owner == "" && !pl.b.keepPaths && pl.b.parentID == "" {
			// 导入到空间根、文件又在库的根目录：没有可挂的页面，作为附件挂在第一个顶层页面下
			if len(roots) > 0 && roots[0].created {
				owner = roots[0].id
			}
		}
		if owner == "" {
			owner = pl.b.parentID
		}
		if f.size > pl.b.maxFile {
			pl.b.warn("file_too_large", p, fmt.Sprintf("%d MB", pl.b.maxFile>>20), fmt.Sprintf("文件超过大小上限（%d MB），没有导入", pl.b.maxFile>>20))
			continue
		}
		rc, err := pl.v.open(f)
		if err != nil {
			pl.b.warn("file_failed", p, "", "文件读取失败，已跳过")
			continue
		}
		hint := files.Hint{SpaceID: pl.b.spaceID, PageID: owner, Name: path.Base(p), Loose: true}
		if pl.b.keepPaths {
			hint.Path = p
		}
		m, err := pl.b.s.files.SaveHint(pl.b.ctx, pl.b.actor, hint, rc, pl.b.maxFile)
		rc.Close()
		if err != nil {
			if fatal(err) {
				return err
			}
			pl.b.warn("file_failed", p, "", "文件保存失败，已跳过")
			continue
		}
		pl.b.uploaded["vfs:"+p] = m
		n++
		pl.b.step(p)
	}
	if n > 0 {
		pl.b.j.mu.Lock()
		pl.b.j.report.Files += n
		pl.b.j.mu.Unlock()
		pl.b.warn("loose_files", "", strconv.Itoa(n), fmt.Sprintf("有 %d 个没有被笔记引用的文件（压缩包、文档等）按原位置导入为散落文件", n))
	}
	return nil
}

// ownerPage 文件夹对应的已建页面 id（往上找最近的）。
func (pl *vaultPlan) ownerPage(d string) string {
	for {
		if d == "" {
			d = "."
		}
		if n := pl.dirs[d]; n != nil && n.created {
			return n.id
		}
		if d == "." {
			return ""
		}
		d = path.Dir(d)
	}
}

// ---------- Obsidian Bases ----------

// viewSpec 是 .base 转来的视图。
type viewSpec struct {
	name    string
	typ     string
	visible []string // 属性名（按顺序显示）
}

type baseFile struct {
	Filters    any `yaml:"filters"`
	Properties map[string]struct {
		DisplayName string `yaml:"displayName"`
	} `yaml:"properties"`
	Views []struct {
		Type  string   `yaml:"type"`
		Name  string   `yaml:"name"`
		Order []string `yaml:"order"`
	} `yaml:"views"`
}

var (
	baseLinkRe   = regexp.MustCompile(`^note(?:\["([^"]+)"\]|\.([\p{L}\p{N}_-]+))\s*==\s*link\("([^"]+)"\)$`)
	baseFolderRe = regexp.MustCompile(`^file\.inFolder\("([^"]*)"\)$`)
	baseTagRe    = regexp.MustCompile(`^file\.hasTag\("([^"]*)"\)$`)
	baseFolderEq = regexp.MustCompile(`^file\.folder\s*==\s*"([^"]*)"$`)
)

// noteInfo 是参与 .base 筛选的一篇笔记。
type noteInfo struct {
	path string
	node *pnode
	fm   []fmItem
}

func (ni *noteInfo) prop(key string) (any, bool) {
	for _, it := range ni.fm {
		if it.key == key {
			return it.val, true
		}
	}
	return nil, false
}

// planBases 把库里的 .base 文件变成数据库：筛选条件识别出哪些笔记是行（行从原位置移到数据库下），
// properties 的 displayName 是属性名，views 转成视图（table / cards → 表格 / 画廊）。
func (pl *vaultPlan) planBases(ctx context.Context, root *pnode) {
	var bases []string
	for p := range pl.v.files {
		if !hiddenPath(p) && strings.EqualFold(path.Ext(p), ".base") {
			bases = append(bases, p)
		}
	}
	if len(bases) == 0 {
		return
	}
	sort.Strings(bases)
	var notes []*noteInfo
	for p, n := range pl.byPath {
		if pageKind(p) != "md" || n.kind != nPage {
			continue
		}
		f := pl.v.get(p)
		raw, err := pl.v.readText(f)
		if err != nil {
			continue
		}
		fm, _ := splitFrontmatterYAML(string(raw))
		notes = append(notes, &noteInfo{path: p, node: n, fm: fm})
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].path < notes[j].path })
	for _, bp := range bases {
		if ctx.Err() != nil {
			return
		}
		pl.planBase(bp, notes)
	}
}

func (pl *vaultPlan) planBase(bp string, notes []*noteInfo) {
	raw, err := pl.v.readText(pl.v.get(bp))
	if err != nil {
		pl.b.warn("base_failed", bp, "", "Base 文件读取失败，没有导入")
		return
	}
	var bf baseFile
	if err := yaml.Unmarshal(raw, &bf); err != nil {
		pl.b.warn("base_failed", bp, "", "Base 文件格式不对，没有导入")
		return
	}
	stem := stripExt(path.Base(bp))
	dir := path.Dir(bp)
	match, unknown := pl.baseFilter(bf.Filters, path.Base(bp), bp)
	for _, u := range unknown {
		pl.b.warn("base_filter_unsupported", bp, u, "Base 的这个筛选条件无法识别，已忽略（行可能多于原视图）")
	}
	var rows []*noteInfo
	for _, ni := range notes {
		if ni.node.kind == nPage && ni.node != pl.dirs[dir] && match(ni) {
			rows = append(rows, ni)
		}
	}
	if match == nil {
		// 没有任何能识别的条件：同一文件夹里的笔记是行
		rows = nil
		for _, ni := range notes {
			if path.Dir(ni.path) == dir && ni.node.kind == nPage {
				rows = append(rows, ni)
			}
		}
	}
	// 数据库节点：X/X.base 且文件夹 X 没有自己的笔记时，文件夹本身就是数据库；否则在文件夹里新建
	var db *pnode
	if dn := pl.dirs[dir]; dn != nil && dir != "." && strings.EqualFold(path.Base(dir), stem) && dn.prepare == nil {
		db = dn
	} else {
		db = newNode(nDB, stem, bp)
		pl.dir(dir).add(db)
	}
	db.kind, db.title, db.src = nDB, stem, bp
	// 属性：properties 里列出的（按 displayName 命名）+ 行里出现的其他属性
	titleName := "名称"
	if !pl.b.zh {
		titleName = "Name"
	}
	var keys []string
	display := map[string]string{}
	for k, p := range bf.Properties {
		key := strings.TrimPrefix(k, "note.")
		if key == "file.name" {
			if p.DisplayName != "" {
				titleName = p.DisplayName
			}
			continue
		}
		if strings.HasPrefix(key, "file.") || strings.HasPrefix(key, "formula.") {
			pl.b.warn("base_property_unsupported", bp, k, "Base 的文件属性或公式没有对应的数据库属性，已忽略")
			continue
		}
		display[key] = p.DisplayName
	}
	seen := map[string]bool{}
	for _, v := range bf.Views {
		for _, o := range v.Order {
			key := strings.TrimPrefix(o, "note.")
			if _, ok := display[key]; ok && !seen[key] {
				seen[key] = true
				keys = append(keys, key)
			}
		}
	}
	var rest []string
	for k := range display {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	for _, ni := range rows {
		for _, it := range ni.fm {
			if _, ok := display[it.key]; !ok && !isDroppedProp(it.key) && !isMembershipKey(it, path.Base(bp)) && !seen[it.key] {
				display[it.key] = ""
				rest = append(rest, it.key)
			}
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	header := []string{titleName}
	for _, k := range keys {
		name := display[k]
		if name == "" {
			name = k
		}
		header = append(header, name)
	}
	t := &csvTable{header: header}
	byTitle := map[string][]*pnode{}
	for _, ni := range rows {
		row := []string{ni.node.title}
		for _, k := range keys {
			v, _ := ni.prop(k)
			row = append(row, cellText(v))
		}
		t.rows = append(t.rows, row)
		// 行从原位置移到数据库下
		if p := ni.node.parent; p != nil {
			for i, c := range p.children {
				if c == ni.node {
					p.children = append(p.children[:i], p.children[i+1:]...)
					break
				}
			}
		}
		ni.node.baseRow = true
		ni.node.kind = nRow
		db.add(ni.node)
		k := normTitle(ni.node.title)
		byTitle[k] = append(byTitle[k], ni.node)
	}
	// 文件夹本身变成数据库时，里面不是行的子页面挪到上级
	if db.parent != nil {
		var keep []*pnode
		for _, c := range db.children {
			if c.kind == nRow {
				keep = append(keep, c)
			} else {
				db.parent.add(c)
			}
		}
		db.children = keep
	}
	csvPlan(pl.b, pl.v, db, t, inferOpts{}, func(title string) *pnode {
		k := normTitle(title)
		if l := byTitle[k]; len(l) > 0 {
			byTitle[k] = l[1:]
			return l[0]
		}
		return nil
	})
	for _, v := range bf.Views {
		vs := viewSpec{name: v.Name, typ: "table"}
		switch v.Type {
		case "table":
		case "cards":
			vs.typ = "gallery"
		case "list":
			vs.typ = "list"
		default:
			pl.b.warn("base_view_unsupported", bp, v.Type, "Base 视图类型「"+v.Type+"」没有对应的视图，按表格导入")
		}
		for _, o := range v.Order {
			key := strings.TrimPrefix(o, "note.")
			if key == "file.name" {
				continue
			}
			name := display[key]
			if name == "" {
				name = key
			}
			vs.visible = append(vs.visible, name)
		}
		db.views = append(db.views, vs)
	}
	pl.byPath[bp] = db
	pl.b.warn("base_converted", bp, strconv.Itoa(len(rows)), fmt.Sprintf("Base「%s」已转换成数据库（%d 行）", stem, len(rows)))
}

// isMembershipKey 行里表示「属于这个 Base」的属性（例如 base: "[[X.base]]"），不进数据库结构。
func isMembershipKey(it fmItem, baseName string) bool {
	s, ok := it.val.(string)
	return ok && strings.Contains(s, baseName)
}

func cellText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case []any:
		var parts []string
		for _, e := range x {
			parts = append(parts, strings.ReplaceAll(cellText(e), ",", "，"))
		}
		return strings.Join(parts, ", ")
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// baseFilter 把 filters 转成判断函数；不认识的条件返回在 unknown 里（不参与判断）。match 为 nil 表示一个条件都不认识。
func (pl *vaultPlan) baseFilter(f any, baseName, bp string) (func(*noteInfo) bool, []string) {
	var unknown []string
	var build func(x any) func(*noteInfo) bool
	build = func(x any) func(*noteInfo) bool {
		switch v := x.(type) {
		case string:
			return pl.baseExpr(strings.TrimSpace(v), &unknown)
		case map[string]any:
			for op, sub := range v {
				list, _ := sub.([]any)
				var fs []func(*noteInfo) bool
				for _, s := range list {
					if fn := build(s); fn != nil {
						fs = append(fs, fn)
					}
				}
				if len(fs) == 0 {
					return nil
				}
				switch op {
				case "and":
					return func(n *noteInfo) bool {
						for _, fn := range fs {
							if !fn(n) {
								return false
							}
						}
						return true
					}
				case "or":
					return func(n *noteInfo) bool {
						for _, fn := range fs {
							if fn(n) {
								return true
							}
						}
						return false
					}
				case "not":
					return func(n *noteInfo) bool {
						for _, fn := range fs {
							if fn(n) {
								return false
							}
						}
						return true
					}
				}
				unknown = append(unknown, op)
				return nil
			}
		}
		return nil
	}
	return build(f), unknown
}

// baseExpr 识别单个条件：note["x"] == link("Y") / note.x == link("Y") / file.inFolder("d") / file.folder == "d" / file.hasTag("t")。
func (pl *vaultPlan) baseExpr(e string, unknown *[]string) func(*noteInfo) bool {
	if m := baseLinkRe.FindStringSubmatch(e); m != nil {
		key := m[1] + m[2]
		target := strings.ToLower(stripExt(path.Base(m[3])))
		return func(n *noteInfo) bool {
			v, ok := n.prop(key)
			if !ok {
				return false
			}
			vals, isList := v.([]any)
			if !isList {
				vals = []any{v}
			}
			for _, x := range vals {
				s, _ := x.(string)
				s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(s), "[["), "]]")
				if i := strings.IndexByte(s, '|'); i >= 0 {
					s = s[:i]
				}
				if strings.ToLower(stripExt(path.Base(s))) == target {
					return true
				}
			}
			return false
		}
	}
	if m := baseFolderRe.FindStringSubmatch(e); m != nil {
		d := strings.Trim(m[1], "/")
		return func(n *noteInfo) bool { return d == "" || path.Dir(n.path) == d || strings.HasPrefix(n.path, d+"/") }
	}
	if m := baseFolderEq.FindStringSubmatch(e); m != nil {
		d := strings.Trim(m[1], "/")
		return func(n *noteInfo) bool { return path.Dir(n.path) == d }
	}
	if m := baseTagRe.FindStringSubmatch(e); m != nil {
		tag := strings.ToLower(strings.TrimPrefix(m[1], "#"))
		return func(n *noteInfo) bool {
			for _, k := range []string{"tags", "tag"} {
				if v, ok := n.prop(k); ok {
					for _, x := range asList(v) {
						if s, _ := x.(string); strings.ToLower(strings.TrimPrefix(s, "#")) == tag {
							return true
						}
					}
				}
			}
			return false
		}
	}
	*unknown = append(*unknown, e)
	return nil
}

// applyViews .base 的视图替换建库时的默认视图（第一个视图改名改配置，其余新增）。
func (b *builder) applyViews(tx *store.Tx, n *pnode) error {
	if len(n.views) == 0 || n.schema == nil {
		return nil
	}
	var cur []model.DBView
	if err := tx.Select(&cur, "SELECT * FROM db_views WHERE database_id = ?", n.id); err != nil {
		return err
	}
	byName := map[string]string{}
	for _, p := range n.schema.Properties {
		byName[p.Name] = p.ID
	}
	last := ""
	for i, vs := range n.views {
		cfg := dbs.ViewConfig{}
		for _, name := range vs.visible {
			if id, ok := byName[name]; ok {
				cfg.Visible = append(cfg.Visible, id)
			}
		}
		cb, _ := json.Marshal(cfg)
		name := vs.name
		if name == "" {
			name = vs.typ
		}
		now := model.Now()
		if i == 0 && len(cur) > 0 {
			v := cur[0]
			v.Name, v.Type, v.Config, v.UpdatedAt = name, vs.typ, string(cb), now
			last = v.Position
			if err := tx.Put("db_views", v); err != nil {
				return err
			}
			continue
		}
		pos, err := fracidx.Between(last, "")
		if err != nil {
			return err
		}
		last = pos
		if err := tx.Put("db_views", model.DBView{ID: ids.New(), DatabaseID: n.id, Name: name, Type: vs.typ, Position: pos, Config: string(cb),
			CreatedBy: b.actor, CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
	}
	return nil
}
