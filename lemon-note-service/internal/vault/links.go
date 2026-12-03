package vault

import (
	"net/url"
	"path"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
)

// 链接与路径的双向转换（§6.3）。

// linkCtx 是一次渲染 / 解析用到的仓库视图：页面与附件的路径、标题、别名、标题块。
type linkCtx struct {
	v        *Vault
	settings Settings
	from     string // 当前文件所在文件夹（相对写法用）
	recs     []fileRec
	stems    map[string][]fileRec // 小写名字 → 页面类记录（最短写法判断唯一性）
	names    map[string][]fileRec // 小写文件名 → 附件与散落文件
	aliases  map[string]string    // 小写别名 → 页面 id
	titles   func(id string) (string, bool)
	heading  func(pageID, blockID string) (string, bool) // 块 id → 标题文字
	headings func(pageID, text string) (string, bool)    // 标题文字 → 块 id
	fileSHA  func(fileID string) (string, bool)          // 附件 id → sha256
	fileByID func(sha string) (string, bool)             // sha256 → 附件 id（读回时）
	missed   bool                                        // 有标题锚点没找到（读回时同一轮再试一次）
}

func (v *Vault) newLinkCtx(from string) *linkCtx {
	lc := &linkCtx{v: v, settings: v.Settings(), from: from, stems: map[string][]fileRec{}, names: map[string][]fileRec{}, aliases: map[string]string{}}
	lc.recs = v.ix.all()
	for _, r := range lc.recs {
		switch r.Kind {
		case kindPage, kindNote, kindFolder, kindDatabase:
			k := lowerKey(pageStem(r))
			lc.stems[k] = append(lc.stems[k], r)
		case kindAttach, kindLoose:
			k := lowerKey(path.Base(r.Path))
			lc.names[k] = append(lc.names[k], r)
		}
	}
	lc.titles = v.pageTitle
	lc.heading = v.headingText
	lc.headings = v.headingBlock
	lc.fileSHA = v.fileSHA
	lc.fileByID = v.fileIDBySHA
	for a, id := range v.aliasMap() {
		lc.aliases[a] = id
	}
	return lc
}

// withFrom 同一个视图换当前文件夹。
func (lc *linkCtx) withFrom(from string) *linkCtx {
	c := *lc
	c.from = from
	return &c
}

// ---------- 渲染：实现 lnmd.VaultLinks ----------

func (lc *linkCtx) Wiki() bool { return lc.settings.LinkStyle == "wikilink" }

// linkPath 按 link_path 设置写一个仓库内路径（unique 表示按名字就能唯一确定）。
func (lc *linkCtx) linkPath(full, name string, unique bool) string {
	switch lc.settings.LinkPath {
	case "absolute":
		return "/" + full
	case "relative":
		return relPath(lc.from, full)
	}
	if unique {
		return name
	}
	return full
}

func (lc *linkCtx) PageTarget(id, block string) (string, bool) {
	r, ok := lc.v.ix.ofPage(id)
	if !ok {
		return "", false
	}
	var full string
	switch r.Kind {
	case kindPage, kindNote:
		full = strings.TrimSuffix(r.Path, path.Ext(r.Path))
	case kindFolder, kindDatabase:
		full = pageDir(r)
	default:
		return "", false
	}
	name := path.Base(full)
	unique := len(lc.stems[lowerKey(pageStem(r))]) <= 1
	t := lc.linkPath(full, name, unique)
	if !lc.Wiki() && (r.Kind == kindPage || r.Kind == kindNote) {
		t += ".md"
	}
	if block != "" {
		if h, ok := lc.heading(id, block); ok {
			t += "#" + strings.ReplaceAll(h, "#", " ")
		}
	}
	return t, true
}

func (lc *linkCtx) FileTarget(fileID string) (string, bool) {
	sha, ok := lc.fileSHA(fileID)
	if !ok {
		return "", false
	}
	r, ok := lc.v.ix.bySha(sha)
	if !ok {
		return "", false
	}
	name := path.Base(r.Path)
	unique := len(lc.names[lowerKey(name)]) <= 1
	if !lc.Wiki() && lc.settings.LinkPath == "shortest" {
		// Markdown 写法的附件按相对路径写（别的编辑器才能显示图片）
		return relPath(lc.from, r.Path), true
	}
	return lc.linkPath(r.Path, name, unique), true
}

// relPath from 文件夹到 to 的相对路径。
func relPath(from, to string) string {
	if from == "" || from == "." {
		return to
	}
	fs := strings.Split(from, "/")
	ts := strings.Split(to, "/")
	i := 0
	for i < len(fs) && i < len(ts)-1 && strings.EqualFold(fs[i], ts[i]) {
		i++
	}
	var parts []string
	for j := i; j < len(fs); j++ {
		parts = append(parts, "..")
	}
	parts = append(parts, ts[i:]...)
	return strings.Join(parts, "/")
}

// ---------- 读回：目标 → id ----------

// resolved 是一个链接目标的解析结果。
type resolved struct {
	kind  string // page | database | folder | file | unresolved
	id    string // 页面 id 或附件 id
	block string // 标题锚点对应的块 id
	path  string // 仓库内路径
}

// resolve 解析文件里的链接目标（不含显示文字）：精确路径 → 相对当前文件 → 最短文件名（同名取路径最短）→ 别名。
// 外部链接（带协议）与空目标返回 ok=false。
func (lc *linkCtx) resolve(target string, wiki bool) (resolved, bool) {
	t := strings.TrimSpace(target)
	if t == "" || strings.Contains(t, "://") || strings.HasPrefix(strings.ToLower(t), "mailto:") || strings.HasPrefix(t, "lemon:") {
		return resolved{}, false
	}
	if !wiki {
		if u, err := url.PathUnescape(t); err == nil {
			t = u
		}
	}
	t = strings.ReplaceAll(t, "\\", "/")
	anchor := ""
	if i := strings.IndexByte(t, '#'); i >= 0 {
		t, anchor = t[:i], t[i+1:]
	}
	t = strings.TrimPrefix(t, "./")
	if t == "" {
		return resolved{}, false
	}
	var cands []string
	abs := strings.HasPrefix(t, "/")
	clean := strings.TrimPrefix(path.Clean("/"+t), "/")
	cands = append(cands, clean)
	if !abs && lc.from != "" {
		cands = append(cands, strings.TrimPrefix(path.Clean("/"+lc.from+"/"+t), "/"))
	}
	if !abs && lc.from == "" {
		cands = append(cands, strings.TrimPrefix(path.Clean("/"+t), "/"))
	}
	for _, c := range cands {
		if r, ok := lc.lookupExact(c); ok {
			return lc.finish(r, anchor), true
		}
	}
	if !abs {
		base := path.Base(clean)
		if r, ok := lc.lookupName(base); ok {
			return lc.finish(r, anchor), true
		}
		if id, ok := lc.aliases[lowerKey(strings.TrimSuffix(base, ".md"))]; ok {
			return lc.finish(resolved{kind: "page", id: id}, anchor), true
		}
	}
	// 解析不到：像仓库内的笔记或附件路径就记为未解析链接，否则原样保留
	if wiki || isMarkdown(clean) || path.Ext(clean) == "" || lc.looksLocal(clean) {
		return resolved{kind: "unresolved"}, true
	}
	return resolved{}, false
}

func (lc *linkCtx) looksLocal(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp", ".pdf", ".mp4", ".mov", ".mp3", ".wav", ".m4a", ".zip", ".docx", ".xlsx", ".pptx", ".canvas", ".base":
		return true
	}
	return false
}

func (lc *linkCtx) lookupExact(p string) (resolved, bool) {
	try := []string{p}
	if !isMarkdown(p) {
		try = append(try, p+".md")
	}
	for _, q := range try {
		if r, ok := lc.v.ix.get(q); ok {
			return recResolved(lc, r), true
		}
	}
	// 文件夹（文件夹页、数据库、inside 写法的页面）
	for _, r := range lc.recs {
		if r.Kind != kindAttach && r.Kind != kindLoose && r.Kind != kindConflict && strings.EqualFold(pageDir(r), strings.TrimSuffix(p, ".md")) {
			return recResolved(lc, r), true
		}
	}
	return resolved{}, false
}

func recResolved(lc *linkCtx, r fileRec) resolved {
	switch r.Kind {
	case kindPage, kindNote:
		return resolved{kind: "page", id: r.PageID, path: r.Path}
	case kindFolder:
		return resolved{kind: "page", id: r.PageID, path: r.Path}
	case kindDatabase:
		return resolved{kind: "database", id: r.PageID, path: r.Path}
	case kindAttach, kindLoose:
		if id, ok := lc.fileByID(r.SHA256); ok {
			return resolved{kind: "file", id: id, path: r.Path}
		}
		return resolved{kind: "unresolved", path: r.Path}
	}
	return resolved{kind: "unresolved"}
}

// lookupName 按名字找（同名多个时取路径最短的）。
func (lc *linkCtx) lookupName(name string) (resolved, bool) {
	k := lowerKey(name)
	var best *fileRec
	pick := func(list []fileRec) {
		for i := range list {
			r := list[i]
			if best == nil || len(r.Path) < len(best.Path) || (len(r.Path) == len(best.Path) && r.Path < best.Path) {
				best = &r
			}
		}
	}
	if isMarkdown(name) {
		pick(lc.stems[strings.TrimSuffix(k, path.Ext(k))])
	} else {
		pick(lc.stems[k])
		if best == nil {
			pick(lc.names[k])
		}
	}
	if best == nil {
		return resolved{}, false
	}
	return recResolved(lc, *best), true
}

func (lc *linkCtx) finish(r resolved, anchor string) resolved {
	if anchor != "" && r.kind == "page" {
		if bid, ok := lc.headings(r.id, strings.TrimPrefix(anchor, "^")); ok {
			r.block = bid
		} else {
			lc.missed = true
		}
	}
	return r
}

// href 引擎里的地址。
func (r resolved) href(raw string) string {
	switch r.kind {
	case "page", "database":
		h := lnmd.HrefPage + r.id
		if r.block != "" {
			h += "#" + r.block
		}
		return h
	case "file":
		return lnmd.HrefFile + r.id
	}
	return lnmd.HrefUnresolved + url.PathEscape(raw)
}

// ---------- 读回：节点转换 ----------

// convertNodes 把仓库写法解析出的节点换成引擎节点：双链、嵌入、路径链接、{block=link}、附件路径。
func (lc *linkCtx) convertNodes(ns []lnmd.Node) []lnmd.Node {
	var out []lnmd.Node
	for _, n := range ns {
		out = append(out, lc.convertBlock(n)...)
	}
	return out
}

func (lc *linkCtx) convertBlock(n lnmd.Node) []lnmd.Node {
	switch n.Type {
	case "paragraph":
		return lc.convertParagraph(n)
	case "image", "fileBlock", "video", "audio":
		lc.convertSrc(&n)
		return []lnmd.Node{n}
	}
	if len(n.Content) > 0 {
		var kids []lnmd.Node
		for _, c := range n.Content {
			if isInline(c.Type) {
				kids = append(kids, lc.convertInline([]lnmd.Node{c})...)
				continue
			}
			kids = append(kids, lc.convertBlock(c)...)
		}
		n.Content = kids
	}
	return []lnmd.Node{n}
}

func isInline(t string) bool {
	switch t {
	case "text", "mention", "mathInline", "hardBreak", lnmd.TypeWikilink:
		return true
	}
	return false
}

// convertSrc 图片、附件块的 src 从仓库路径换成 lemon://file/<id>。
func (lc *linkCtx) convertSrc(n *lnmd.Node) {
	src, _ := n.Attrs["src"].(string)
	if src == "" || strings.HasPrefix(src, "lemon://") {
		return
	}
	r, ok := lc.resolve(src, false)
	if !ok {
		return
	}
	switch r.kind {
	case "file":
		n.Attrs["src"] = lnmd.HrefFile + r.id
	case "unresolved":
		n.Attrs["src"] = r.href(src)
	}
}

func attrString(n lnmd.Node, k string) string {
	if n.Attrs == nil {
		return ""
	}
	s, _ := n.Attrs[k].(string)
	return s
}

func (lc *linkCtx) convertParagraph(n lnmd.Node) []lnmd.Node {
	blockAttr := attrString(n, "block")
	width, height := n.Attrs["width"], n.Attrs["height"]
	if n.Attrs != nil {
		delete(n.Attrs, "block")
		delete(n.Attrs, "width")
		delete(n.Attrs, "height")
		if len(n.Attrs) == 0 {
			n.Attrs = nil
		}
	}
	// 页面链接块：段落只有一个双链或 Markdown 链接，带 {block=link}
	if blockAttr == "link" {
		if id, ok := lc.soleLinkTarget(n.Content); ok {
			return []lnmd.Node{{Type: "linkToPage", Attrs: map[string]any{"pageId": id}}}
		}
	}
	// 嵌入（![[…]]）各自成块，前后的文字留在段落里
	var out []lnmd.Node
	var cur []lnmd.Node
	flush := func() {
		if len(cur) == 0 {
			return
		}
		blank := true
		for _, c := range cur {
			if !(c.Type == "text" && strings.TrimSpace(c.Text) == "") && c.Type != "hardBreak" {
				blank = false
			}
		}
		if !blank {
			p := n
			p.Content = lc.convertInline(cur)
			out = append(out, p)
		}
		cur = nil
	}
	embeds := 0
	for _, c := range n.Content {
		if c.Type == lnmd.TypeWikilink && attrBool(c, "embed") {
			if b, ok := lc.embedBlock(c, width, height, attrString(n, "textAlign")); ok {
				flush()
				out = append(out, b)
				embeds++
				continue
			}
		}
		cur = append(cur, c)
	}
	if embeds == 0 {
		n.Content = lc.convertInline(n.Content)
		if len(n.Content) == 0 && len(out) == 0 {
			return []lnmd.Node{n}
		}
		return []lnmd.Node{n}
	}
	flush()
	return out
}

func attrBool(n lnmd.Node, k string) bool {
	b, _ := n.Attrs[k].(bool)
	return b
}

// soleLinkTarget 段落是否只有一个指向页面的链接（双链或 Markdown 链接），返回页面 id。
func (lc *linkCtx) soleLinkTarget(items []lnmd.Node) (string, bool) {
	var real []lnmd.Node
	for _, it := range items {
		if it.Type == "text" && strings.TrimSpace(it.Text) == "" {
			continue
		}
		real = append(real, it)
	}
	conv := lc.convertInline(real)
	if len(conv) != 1 {
		return "", false
	}
	it := conv[0]
	if it.Type == "mention" && attrString(it, "kind") == "page" {
		return attrString(it, "id"), true
	}
	if it.Type == "text" && len(it.Marks) == 1 && it.Marks[0].Type == "link" {
		h, _ := it.Marks[0].Attrs["href"].(string)
		if rest, ok := strings.CutPrefix(h, lnmd.HrefPage); ok && !strings.Contains(rest, "#") {
			return rest, true
		}
	}
	return "", false
}

// embedBlock 把 ![[…]] 换成块：图片、音视频、附件、内嵌数据库、页面链接块（嵌入笔记，§7.8）。
func (lc *linkCtx) embedBlock(w lnmd.Node, width, height any, align string) (lnmd.Node, bool) {
	target := attrString(w, "target")
	alias := attrString(w, "alias")
	r, ok := lc.resolve(target, true)
	if !ok {
		return lnmd.Node{}, false
	}
	switch r.kind {
	case "page":
		return lnmd.Node{Type: "linkToPage", Attrs: map[string]any{"pageId": r.id}}, true
	case "database":
		return lnmd.Node{Type: "childDatabase", Attrs: map[string]any{"pageId": r.id}}, true
	case "file", "unresolved":
		src := r.href(target)
		ext := strings.ToLower(path.Ext(strings.SplitN(target, "#", 2)[0]))
		switch {
		case isImageExt(ext) || r.kind == "unresolved" && !isMarkdown(target) && ext != "":
			img := lnmd.Node{Type: "image", Attrs: map[string]any{"src": src}}
			if alias != "" {
				if n, err := parseSize(alias); err == nil {
					img.Attrs["width"] = n
				} else {
					img.Attrs["alt"] = alias
				}
			}
			if width != nil {
				img.Attrs["width"] = width
			}
			if height != nil {
				img.Attrs["height"] = height
			}
			if align != "" {
				img.Attrs["align"] = align
			}
			return img, true
		case r.kind == "unresolved":
			return lnmd.Node{}, false
		case isVideoExt(ext):
			return lnmd.Node{Type: "video", Attrs: map[string]any{"src": src}}, true
		case isAudioExt(ext):
			return lnmd.Node{Type: "audio", Attrs: map[string]any{"src": src}}, true
		default:
			return lnmd.Node{Type: "fileBlock", Attrs: map[string]any{"src": src, "name": path.Base(r.path)}}, true
		}
	}
	return lnmd.Node{}, false
}

func parseSize(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, 'x'); i > 0 {
		s = s[:i]
	}
	var f float64
	var n int
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, errNotNumber
		}
		n = n*10 + int(c-'0')
	}
	if s == "" {
		return 0, errNotNumber
	}
	f = float64(n)
	return f, nil
}

type notNumber struct{}

func (notNumber) Error() string { return "不是数字" }

var errNotNumber = notNumber{}

func isImageExt(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp", ".avif", ".heic", ".tif", ".tiff", ".ico":
		return true
	}
	return false
}

func isVideoExt(ext string) bool {
	switch ext {
	case ".mp4", ".mov", ".webm", ".mkv", ".m4v", ".ogv", ".avi":
		return true
	}
	return false
}

func isAudioExt(ext string) bool {
	switch ext {
	case ".mp3", ".wav", ".m4a", ".ogg", ".flac", ".aac", ".opus", ".3gp":
		return true
	}
	return false
}

// convertInline 行内：双链 → 提及或链接；Markdown 链接的路径 → 站内地址。
func (lc *linkCtx) convertInline(items []lnmd.Node) []lnmd.Node {
	out := make([]lnmd.Node, 0, len(items))
	for _, it := range items {
		switch it.Type {
		case lnmd.TypeWikilink:
			out = append(out, lc.wikiInline(it)...)
		case "text":
			it.Marks = lc.convertMarks(it.Marks)
			// Markdown 写法下，链接文字等于页面标题且没有别的格式的页面链接读回成提及
			if len(it.Marks) == 1 && it.Marks[0].Type == "link" && !lc.Wiki() {
				h, _ := it.Marks[0].Attrs["href"].(string)
				if id, ok := strings.CutPrefix(h, lnmd.HrefPage); ok && !strings.Contains(id, "#") {
					if t, ok := lc.titles(id); ok && t == it.Text {
						out = append(out, lnmd.Node{Type: "mention", Attrs: map[string]any{"kind": "page", "id": id}})
						continue
					}
				}
			}
			out = append(out, it)
		default:
			it.Marks = lc.convertMarks(it.Marks)
			out = append(out, it)
		}
	}
	return out
}

func (lc *linkCtx) convertMarks(ms []lnmd.Mark) []lnmd.Mark {
	for i, m := range ms {
		if m.Type != "link" {
			continue
		}
		h, _ := m.Attrs["href"].(string)
		if r, ok := lc.resolve(h, false); ok {
			attrs := map[string]any{}
			for k, v := range m.Attrs {
				attrs[k] = v
			}
			attrs["href"] = r.href(h)
			ms[i] = lnmd.Mark{Type: "link", Attrs: attrs}
		}
	}
	return ms
}

// wikiInline 行内双链：页面（显示文字为空或等于标题）→ 提及；带显示文字、锚点 → 链接；附件 → 链接；解析不到 → 未解析链接。
func (lc *linkCtx) wikiInline(w lnmd.Node) []lnmd.Node {
	target := attrString(w, "target")
	alias := attrString(w, "alias")
	marks := w.Marks
	r, ok := lc.resolve(target, true)
	if !ok {
		return []lnmd.Node{{Type: "text", Text: w.Text, Marks: marks}}
	}
	text := alias
	if text == "" {
		text = target
	}
	if attrBool(w, "embed") {
		// 行内嵌入（与文字混在一行、又不能成块）：当作链接
		text = "!" + text
	}
	switch r.kind {
	case "page", "database":
		title, _ := lc.titles(r.id)
		if r.block == "" && !attrBool(w, "embed") && (alias == "" || alias == title) && len(marks) == 0 {
			return []lnmd.Node{{Type: "mention", Attrs: map[string]any{"kind": "page", "id": r.id}}}
		}
		if alias == "" {
			text = title
			if r.block != "" {
				if h, ok := lc.heading(r.id, r.block); ok {
					text = title + " > " + h
				}
			}
		}
	}
	link := lnmd.Mark{Type: "link", Attrs: map[string]any{"href": r.href(target)}}
	return []lnmd.Node{{Type: "text", Text: text, Marks: append(append([]lnmd.Mark(nil), marks...), link)}}
}

// relinkUnresolved 把节点（含子节点、文字标记）里的 lemon://unresolved/ 按当前文件索引重新解析；
// 嵌入的图片占位解析成附件后按扩展名换成视频、音频或文件块。
func (lc *linkCtx) relinkUnresolved(n *lnmd.Node) {
	if src, ok := n.Attrs["src"].(string); ok {
		if raw, ok := strings.CutPrefix(src, lnmd.HrefUnresolved); ok {
			if t, err := url.PathUnescape(raw); err == nil {
				if r, ok := lc.resolve(t, true); ok && r.kind != "unresolved" {
					n.Attrs["src"] = r.href(t)
					if n.Type == "image" && r.kind == "file" {
						ext := strings.ToLower(path.Ext(t))
						switch {
						case isImageExt(ext):
						case isVideoExt(ext):
							n.Type = "video"
						case isAudioExt(ext):
							n.Type = "audio"
						default:
							n.Type = "fileBlock"
							n.Attrs["name"] = path.Base(r.path)
						}
					}
				}
			}
		}
	}
	for i := range n.Marks {
		if href, ok := n.Marks[i].Attrs["href"].(string); ok {
			if raw, ok := strings.CutPrefix(href, lnmd.HrefUnresolved); ok {
				if t, err := url.PathUnescape(raw); err == nil {
					if r, ok := lc.resolve(t, true); ok && r.kind != "unresolved" {
						n.Marks[i].Attrs["href"] = r.href(t)
					}
				}
			}
		}
	}
	for i := range n.Content {
		lc.relinkUnresolved(&n.Content[i])
	}
}
