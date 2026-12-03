package linkindex

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/catalog"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/web"
	"github.com/go-chi/chi/v5"
)

// 接口（desktop.md §13.2、§12.9）：
//
//	GET /api/links/{page}             反向链接、出链、未链接提及
//	GET /api/tags?space=              标签树与计数
//	GET /api/tags/{tag}/pages?space=  带某标签（含子标签）的页面；标签里有 / 时用 ?tag=
//	GET /api/graph?space=&under=&page=&depth=&show_tags=&show_attachments=&show_unresolved=&show_orphans=&tags=&pinned=&w=&h=
//	POST /api/graph?同上 带 {"pinned": {id: [x, y]}}
func (ix *Index) Mount(ws *web.Server, r chi.Router) {
	r.Get("/api/links/{page}", ws.H(func(w http.ResponseWriter, r *http.Request) error { return ix.handleLinks(ws, w, r) }))
	r.Get("/api/tags", ws.H(func(w http.ResponseWriter, r *http.Request) error { return ix.handleTags(ws, w, r) }))
	r.Get("/api/tags/pages", ws.H(func(w http.ResponseWriter, r *http.Request) error { return ix.handleTagPages(ws, w, r) }))
	r.Get("/api/tags/{tag}/pages", ws.H(func(w http.ResponseWriter, r *http.Request) error { return ix.handleTagPages(ws, w, r) }))
	r.Get("/api/graph", ws.H(func(w http.ResponseWriter, r *http.Request) error { return ix.handleGraph(ws, w, r) }))
	r.Post("/api/graph", ws.H(func(w http.ResponseWriter, r *http.Request) error { return ix.handleGraph(ws, w, r) }))
}

// settle 等后台索引追上（最多 2 秒），让刚写入的内容马上能查到。
func (ix *Index) settle() {
	done := make(chan struct{})
	go func() { ix.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

type edgeRow struct {
	SrcPage  string `db:"src_page"`
	SrcBlock string `db:"src_block"`
	Space    string `db:"space_id"`
	Kind     string `db:"kind"`
	Target   string `db:"target"`
	Snippet  string `db:"snippet"`
}

// PageRef 是页面的简要信息。
type PageRef struct {
	Page  string `json:"page"`
	Title string `json:"title"`
	Icon  string `json:"icon,omitempty"`
	Path  string `json:"path"`
}

func (ix *Index) ref(id string) (PageRef, bool) {
	pm, ok := ix.cat.Page(id)
	if !ok {
		return PageRef{}, false
	}
	var parts []string
	for _, a := range ix.cat.Ancestors(id) {
		parts = append(parts, a.Title)
	}
	parts = append(parts, pm.Title)
	return PageRef{Page: id, Title: pm.Title, Icon: pm.Icon, Path: strings.Join(parts, " / ")}, true
}

func readable(ws *web.Server, r *http.Request, id string) bool {
	pm, ok := ws.Cat.Page(id)
	return ok && pm.TrashedAt == 0 && ws.PageRole(r, id) != model.RoleNone
}

// Links 是一个页面的链接情况。
type Links struct {
	Backlinks []LinkGroup     `json:"backlinks"`
	Outgoing  []Outgoing      `json:"outgoing"`
	Unlinked  []UnlinkedMatch `json:"unlinked"`
	Tags      []string        `json:"tags"`
}

// LinkGroup 是来自同一页面的反向链接。
type LinkGroup struct {
	PageRef
	Blocks []BlockSnippet `json:"blocks"`
}

// BlockSnippet 是块的摘要。
type BlockSnippet struct {
	ID      string `json:"id"`
	Snippet string `json:"snippet"`
}

// Outgoing 是一条出链。
type Outgoing struct {
	Kind   string `json:"kind"` // page | unresolved | file
	Target string `json:"target"`
	Title  string `json:"title,omitempty"`
	Path   string `json:"path,omitempty"`
	Count  int    `json:"count"`
}

// UnlinkedMatch 是未链接提及：正文里出现了页面标题或别名，但没有链接。
type UnlinkedMatch struct {
	PageRef
	Block   string `json:"block"`
	Snippet string `json:"snippet"`
	Text    string `json:"text"` // 匹配到的标题或别名
}

func (ix *Index) handleLinks(ws *web.Server, w http.ResponseWriter, r *http.Request) error {
	id := chi.URLParam(r, "page")
	if _, err := ws.NeedPage(r, id, model.RoleViewer); err != nil {
		return err
	}
	ix.settle()
	out, err := ix.Links(r.Context(), id, func(p string) bool { return readable(ws, r, p) })
	if err != nil {
		return err
	}
	return web.OK(w, out)
}

// Links 查一个页面的反向链接、出链、标签与未链接提及；canRead 过滤看不到的页面。
func (ix *Index) Links(ctx context.Context, id string, canRead func(string) bool) (*Links, error) {
	pm, _ := ix.cat.Page(id)
	out := &Links{Backlinks: []LinkGroup{}, Outgoing: []Outgoing{}, Unlinked: []UnlinkedMatch{}, Tags: []string{}}
	names := []string{pm.Title}
	var aliasRows []string
	_ = ix.st.Select(ctx, &aliasRows, "SELECT target FROM link_edges WHERE src_page = ? AND kind = ?", id, KindAlias)
	names = append(names, aliasRows...)
	// 反向链接：指向本页面的链接，加上文字等于标题或别名的未解析链接
	var rows []edgeRow
	if err := ix.st.Select(ctx, &rows, "SELECT src_page, src_block, space_id, kind, target, snippet FROM link_edges WHERE kind = ? AND target = ? AND src_page <> ?", KindPage, id, id); err != nil {
		return nil, err
	}
	for _, n := range names {
		if strings.TrimSpace(n) == "" {
			continue
		}
		var un []edgeRow
		_ = ix.st.Select(ctx, &un, "SELECT src_page, src_block, space_id, kind, target, snippet FROM link_edges WHERE kind = ? AND lower(target) = ? AND src_page <> ?", KindUnresolved, strings.ToLower(n), id)
		rows = append(rows, un...)
	}
	groups := map[string]*LinkGroup{}
	var order []string
	linked := map[string]bool{}
	for _, e := range rows {
		linked[e.SrcBlock] = true
		if !canRead(e.SrcPage) {
			continue
		}
		g := groups[e.SrcPage]
		if g == nil {
			ref, ok := ix.ref(e.SrcPage)
			if !ok {
				continue
			}
			g = &LinkGroup{PageRef: ref}
			groups[e.SrcPage] = g
			order = append(order, e.SrcPage)
		}
		if !strings.HasPrefix(e.SrcBlock, "props:") {
			g.Blocks = append(g.Blocks, BlockSnippet{ID: e.SrcBlock, Snippet: e.Snippet})
		}
	}
	for _, p := range order {
		out.Backlinks = append(out.Backlinks, *groups[p])
	}
	sort.SliceStable(out.Backlinks, func(i, j int) bool { return out.Backlinks[i].Title < out.Backlinks[j].Title })
	// 出链
	var outs []edgeRow
	if err := ix.st.Select(ctx, &outs, "SELECT src_page, src_block, space_id, kind, target, snippet FROM link_edges WHERE src_page = ?", id); err != nil {
		return nil, err
	}
	byKey := map[string]*Outgoing{}
	var keys []string
	for _, e := range outs {
		switch e.Kind {
		case KindTag:
			if !contains(out.Tags, e.Target) {
				out.Tags = append(out.Tags, e.Target)
			}
			continue
		case KindAlias:
			continue
		case KindPage:
			if e.Target == id || !canRead(e.Target) {
				continue
			}
		}
		k := e.Kind + ":" + e.Target
		if o := byKey[k]; o != nil {
			o.Count++
			continue
		}
		o := &Outgoing{Kind: e.Kind, Target: e.Target, Count: 1}
		if e.Kind == KindPage {
			if ref, ok := ix.ref(e.Target); ok {
				o.Title, o.Path = ref.Title, ref.Path
			}
		}
		if e.Kind == KindFile {
			var name string
			_ = ix.st.QueryRow(ctx, "SELECT name FROM files WHERE id = ?", e.Target).Scan(&name)
			o.Title = name
		}
		byKey[k] = o
		keys = append(keys, k)
	}
	for _, k := range keys {
		out.Outgoing = append(out.Outgoing, *byKey[k])
	}
	sort.Strings(out.Tags)
	// 未链接提及
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if len([]rune(n)) < 2 {
			continue
		}
		type brow struct {
			ID     string `db:"id"`
			PageID string `db:"page_id"`
			Data   string `db:"data"`
		}
		var bs []brow
		if err := ix.st.Select(ctx, &bs, "SELECT id, page_id, data FROM blocks WHERE data LIKE ? AND page_id <> ? LIMIT 500", "%"+likeEscape(n)+"%", id); err != nil {
			return nil, err
		}
		for _, b := range bs {
			if linked[b.ID] || seen[b.ID] || !canRead(b.PageID) {
				continue
			}
			sn := snippetOf(b.Data)
			var node lnmd.Node
			_ = json.Unmarshal([]byte(b.Data), &node)
			if !strings.Contains(strings.ToLower(lnmd.PlainText(node)), strings.ToLower(n)) {
				continue
			}
			ref, ok := ix.ref(b.PageID)
			if !ok {
				continue
			}
			seen[b.ID] = true
			out.Unlinked = append(out.Unlinked, UnlinkedMatch{PageRef: ref, Block: b.ID, Snippet: sn, Text: n})
			if len(out.Unlinked) >= 200 {
				break
			}
		}
	}
	return out, nil
}

func likeEscape(s string) string {
	r := strings.NewReplacer("%", "", "_", "")
	return r.Replace(s)
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// ---------- 标签 ----------

// TagNode 是标签树的节点。
type TagNode struct {
	Tag      string     `json:"tag"`  // 完整路径（a/b）
	Name     string     `json:"name"` // 最后一段
	Count    int        `json:"count"`
	Children []*TagNode `json:"children,omitempty"`
}

func spaceFilter(ws *web.Server, r *http.Request) (string, error) {
	sp := r.URL.Query().Get("space")
	if sp == "" {
		return "", nil
	}
	if ws.SpaceRole(r, sp) == model.RoleNone {
		return "", web.NotFound("空间")
	}
	return sp, nil
}

func (ix *Index) tagEdges(ctx context.Context, space string) ([]edgeRow, error) {
	q := "SELECT src_page, src_block, space_id, kind, target, snippet FROM link_edges WHERE kind = ?"
	args := []any{KindTag}
	if space != "" {
		q += " AND space_id = ?"
		args = append(args, space)
	}
	var rows []edgeRow
	err := ix.st.Select(ctx, &rows, q, args...)
	return rows, err
}

func (ix *Index) handleTags(ws *web.Server, w http.ResponseWriter, r *http.Request) error {
	space, err := spaceFilter(ws, r)
	if err != nil {
		return err
	}
	ix.settle()
	rows, err := ix.tagEdges(r.Context(), space)
	if err != nil {
		return err
	}
	pagesOf := map[string]map[string]bool{} // 标签（含祖先路径）→ 页面
	ok := map[string]bool{}
	for _, e := range rows {
		if v, seen := ok[e.SrcPage]; seen && !v {
			continue
		} else if !seen {
			ok[e.SrcPage] = readable(ws, r, e.SrcPage)
			if !ok[e.SrcPage] {
				continue
			}
		}
		parts := strings.Split(e.Target, "/")
		for i := range parts {
			p := strings.Join(parts[:i+1], "/")
			if pagesOf[p] == nil {
				pagesOf[p] = map[string]bool{}
			}
			pagesOf[p][e.SrcPage] = true
		}
	}
	return web.OK(w, map[string]any{"tags": BuildTagTree(pagesOf)})
}

// BuildTagTree 把「标签路径 → 页面集合」组成树（按名字排序）。
func BuildTagTree(pagesOf map[string]map[string]bool) []*TagNode {
	nodes := map[string]*TagNode{}
	var keys []string
	for k := range pagesOf {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var roots []*TagNode
	for _, k := range keys {
		name := k
		parent := ""
		if i := strings.LastIndex(k, "/"); i >= 0 {
			name, parent = k[i+1:], k[:i]
		}
		n := &TagNode{Tag: k, Name: name, Count: len(pagesOf[k])}
		nodes[k] = n
		if p := nodes[parent]; parent != "" && p != nil {
			p.Children = append(p.Children, n)
		} else {
			roots = append(roots, n)
		}
	}
	if roots == nil {
		roots = []*TagNode{}
	}
	return roots
}

func (ix *Index) handleTagPages(ws *web.Server, w http.ResponseWriter, r *http.Request) error {
	tag := r.URL.Query().Get("tag")
	if tag == "" {
		raw := chi.URLParam(r, "tag")
		if u, err := url.PathUnescape(raw); err == nil {
			raw = u
		}
		tag = raw
	}
	tag = NormalizeTag(tag)
	if tag == "" {
		return web.Bad("缺少标签")
	}
	space, err := spaceFilter(ws, r)
	if err != nil {
		return err
	}
	ix.settle()
	q := "SELECT src_page, src_block, space_id, kind, target, snippet FROM link_edges WHERE kind = ? AND (target = ? OR target LIKE ?)"
	args := []any{KindTag, tag, likeEscape(tag) + "/%"}
	if space != "" {
		q += " AND space_id = ?"
		args = append(args, space)
	}
	var rows []edgeRow
	if err := ix.st.Select(r.Context(), &rows, q, args...); err != nil {
		return err
	}
	type item struct {
		PageRef
		Tags      []string       `json:"tags"`
		Blocks    []BlockSnippet `json:"blocks"`
		UpdatedAt int64          `json:"updated_at"`
	}
	by := map[string]*item{}
	var order []string
	for _, e := range rows {
		if !readable(ws, r, e.SrcPage) {
			continue
		}
		it := by[e.SrcPage]
		if it == nil {
			ref, ok := ix.ref(e.SrcPage)
			if !ok {
				continue
			}
			pm, _ := ix.cat.Page(e.SrcPage)
			it = &item{PageRef: ref, Tags: []string{}, Blocks: []BlockSnippet{}, UpdatedAt: pm.UpdatedAt}
			by[e.SrcPage] = it
			order = append(order, e.SrcPage)
		}
		if !contains(it.Tags, e.Target) {
			it.Tags = append(it.Tags, e.Target)
		}
		if !strings.HasPrefix(e.SrcBlock, "props:") {
			it.Blocks = append(it.Blocks, BlockSnippet{ID: e.SrcBlock, Snippet: e.Snippet})
		}
	}
	out := make([]item, 0, len(order))
	for _, p := range order {
		out = append(out, *by[p])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return web.OK(w, map[string]any{"tag": tag, "pages": out})
}

// ---------- 图谱 ----------

// GraphNode 是图谱节点（坐标由布局函数给出）。
type GraphNode struct {
	ID    string  `json:"id"`
	Title string  `json:"title"`
	Kind  string  `json:"kind"` // page | tag | file | unresolved
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	R     float64 `json:"r"`
	Color string  `json:"color,omitempty"`
	Links int     `json:"links"`
}

// GraphEdge 是一条边。
type GraphEdge struct {
	A string `json:"a"`
	B string `json:"b"`
}

// Graph 是图谱数据。
type Graph struct {
	Nodes    []GraphNode `json:"nodes"`
	Edges    []GraphEdge `json:"edges"`
	Bounds   [4]float64  `json:"bounds"` // minX, minY, maxX, maxY
	LaidOut  bool        `json:"laid_out"`
	Truncate bool        `json:"truncated,omitempty"`
}

// GraphOptions 是图谱筛选条件（§12.9）。
type GraphOptions struct {
	Space           string
	Under           string // 只看某页面下（含它自己与子孙），对应「文件夹」筛选
	Page            string // 局部图谱的中心页面
	Depth           int
	Tags            []string
	ShowOrphans     bool
	ShowAttachments bool
	ShowTags        bool
	ShowUnresolved  bool
	Width, Height   float64
	Pinned          map[string][2]float64
}

// Layout 是图谱布局函数（力导向，由公共引擎 internal/render 提供；注入之前返回未布局的节点）。
// TODO(模块 D)：render 的图谱布局可用后在其包初始化里设置 linkindex.Layout，网页版与核心用同一个布局结果。
var Layout func(g *Graph, o GraphOptions)

// BuildGraph 从索引组装图谱数据。canRead 过滤页面。
func (ix *Index) BuildGraph(ctx context.Context, o GraphOptions, canRead func(string) bool) (*Graph, error) {
	q := "SELECT src_page, src_block, space_id, kind, target, snippet FROM link_edges"
	var args []any
	if o.Space != "" {
		q += " WHERE space_id = ?"
		args = append(args, o.Space)
	}
	var rows []edgeRow
	if err := ix.st.Select(ctx, &rows, q, args...); err != nil {
		return nil, err
	}
	nodes := map[string]*GraphNode{}
	edges := map[[2]string]bool{}
	pageOK := map[string]bool{}
	okPage := func(id string) bool {
		if v, ok := pageOK[id]; ok {
			return v
		}
		pm, ok := ix.cat.Page(id)
		v := ok && pm.TrashedAt == 0 && canRead(id) && (o.Under == "" || ix.cat.IsDescendant(id, o.Under))
		pageOK[id] = v
		return v
	}
	addPage := func(id string) bool {
		if !okPage(id) {
			return false
		}
		if nodes[id] == nil {
			pm, _ := ix.cat.Page(id)
			nodes[id] = &GraphNode{ID: id, Title: pm.Title, Kind: "page"}
		}
		return true
	}
	tagFilter := map[string]bool{}
	for _, t := range o.Tags {
		if nt := NormalizeTag(t); nt != "" {
			tagFilter[nt] = true
		}
	}
	pageTags := map[string][]string{}
	for _, e := range rows {
		if e.Kind == KindTag {
			pageTags[e.SrcPage] = append(pageTags[e.SrcPage], e.Target)
		}
	}
	hasTag := func(p string) bool {
		if len(tagFilter) == 0 {
			return true
		}
		for _, t := range pageTags[p] {
			for f := range tagFilter {
				if t == f || strings.HasPrefix(t, f+"/") {
					return true
				}
			}
		}
		return false
	}
	link := func(a, b string) {
		if a == b {
			return
		}
		k := [2]string{a, b}
		if a > b {
			k = [2]string{b, a}
		}
		edges[k] = true
	}
	if o.Space != "" || o.Page == "" {
		for _, pm := range ix.allPages(o.Space) {
			if pm.DatabaseID == "" && hasTag(pm.ID) {
				addPage(pm.ID)
			}
		}
	}
	for _, e := range rows {
		if !okPage(e.SrcPage) || !hasTag(e.SrcPage) {
			continue
		}
		switch e.Kind {
		case KindPage:
			if addPage(e.SrcPage) && hasTag(e.Target) && addPage(e.Target) {
				link(e.SrcPage, e.Target)
			}
		case KindTag:
			if o.ShowTags && addPage(e.SrcPage) {
				id := "tag:" + e.Target
				if nodes[id] == nil {
					nodes[id] = &GraphNode{ID: id, Title: "#" + e.Target, Kind: "tag"}
				}
				link(e.SrcPage, id)
			}
		case KindFile:
			if o.ShowAttachments && addPage(e.SrcPage) {
				id := "file:" + e.Target
				if nodes[id] == nil {
					var name string
					_ = ix.st.QueryRow(ctx, "SELECT name FROM files WHERE id = ?", e.Target).Scan(&name)
					nodes[id] = &GraphNode{ID: id, Title: name, Kind: "file"}
				}
				link(e.SrcPage, id)
			}
		case KindUnresolved:
			if o.ShowUnresolved && addPage(e.SrcPage) {
				id := "unresolved:" + e.Target
				if nodes[id] == nil {
					nodes[id] = &GraphNode{ID: id, Title: e.Target, Kind: "unresolved"}
				}
				link(e.SrcPage, id)
			}
		}
	}
	// 局部图谱：从中心页面按边走 depth 步
	if o.Page != "" {
		depth := o.Depth
		if depth <= 0 {
			depth = 1
		}
		adj := map[string][]string{}
		for k := range edges {
			adj[k[0]] = append(adj[k[0]], k[1])
			adj[k[1]] = append(adj[k[1]], k[0])
		}
		keep := map[string]bool{o.Page: true}
		frontier := []string{o.Page}
		for d := 0; d < depth; d++ {
			var next []string
			for _, n := range frontier {
				for _, m := range adj[n] {
					if !keep[m] {
						keep[m] = true
						next = append(next, m)
					}
				}
			}
			frontier = next
		}
		addPage(o.Page)
		for id := range nodes {
			if !keep[id] {
				delete(nodes, id)
			}
		}
		for k := range edges {
			if !keep[k[0]] || !keep[k[1]] {
				delete(edges, k)
			}
		}
	}
	g := &Graph{Nodes: []GraphNode{}, Edges: []GraphEdge{}}
	deg := map[string]int{}
	for k := range edges {
		deg[k[0]]++
		deg[k[1]]++
	}
	for id, n := range nodes {
		if !o.ShowOrphans && deg[id] == 0 && id != o.Page {
			continue
		}
		n.Links = deg[id]
		n.R = 4 + 2*sqrt(float64(deg[id]))
		g.Nodes = append(g.Nodes, *n)
	}
	sort.Slice(g.Nodes, func(i, j int) bool { return g.Nodes[i].ID < g.Nodes[j].ID })
	present := map[string]bool{}
	for _, n := range g.Nodes {
		present[n.ID] = true
	}
	for k := range edges {
		if present[k[0]] && present[k[1]] {
			g.Edges = append(g.Edges, GraphEdge{A: k[0], B: k[1]})
		}
	}
	sort.Slice(g.Edges, func(i, j int) bool {
		if g.Edges[i].A != g.Edges[j].A {
			return g.Edges[i].A < g.Edges[j].A
		}
		return g.Edges[i].B < g.Edges[j].B
	})
	if Layout != nil {
		Layout(g, o)
		g.LaidOut = true
	} else {
		// 没有布局函数时至少把用户拖过的节点放在原位
		for i := range g.Nodes {
			if p, ok := o.Pinned[g.Nodes[i].ID]; ok {
				g.Nodes[i].X, g.Nodes[i].Y = p[0], p[1]
			}
		}
	}
	return g, nil
}

func sqrt(x float64) float64 {
	if x <= 0 {
		return 0
	}
	z := x
	for i := 0; i < 20; i++ {
		z = (z + x/z) / 2
	}
	return z
}

func (ix *Index) allPages(space string) []catalog.PageMeta {
	if space != "" {
		return ix.cat.SpacePages(space)
	}
	var out []catalog.PageMeta
	seen := map[string]bool{}
	var rows []string
	_ = ix.st.Select(context.Background(), &rows, "SELECT DISTINCT space_id FROM pages")
	for _, sp := range rows {
		if !seen[sp] {
			seen[sp] = true
			out = append(out, ix.cat.SpacePages(sp)...)
		}
	}
	return out
}

func boolQ(r *http.Request, k string, def bool) bool {
	v := r.URL.Query().Get(k)
	if v == "" {
		return def
	}
	return v == "1" || v == "true"
}

func (ix *Index) handleGraph(ws *web.Server, w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	space, err := spaceFilter(ws, r)
	if err != nil {
		return err
	}
	o := GraphOptions{Space: space, Page: q.Get("page"), ShowOrphans: boolQ(r, "show_orphans", true), ShowAttachments: boolQ(r, "show_attachments", false),
		ShowTags: boolQ(r, "show_tags", false), ShowUnresolved: boolQ(r, "show_unresolved", false)}
	o.Depth, _ = strconv.Atoi(q.Get("depth"))
	o.Width, _ = strconv.ParseFloat(q.Get("w"), 64)
	o.Height, _ = strconv.ParseFloat(q.Get("h"), 64)
	if t := q.Get("tags"); t != "" {
		o.Tags = strings.Split(t, ",")
	}
	if u := q.Get("under"); u != "" {
		if _, err := ws.NeedPage(r, u, model.RoleViewer); err != nil {
			return err
		}
		o.Under = u
	}
	// pinned：{节点 id: [x, y]}，拖动过的节点固定在这个位置重新布局（§12.9）；GET 用查询参数，节点多时用 POST 体
	if pj := q.Get("pinned"); pj != "" {
		if err := json.Unmarshal([]byte(pj), &o.Pinned); err != nil {
			return web.Bad("pinned 格式不对")
		}
	}
	if r.Method == http.MethodPost {
		var body struct {
			Pinned map[string][2]float64 `json:"pinned"`
		}
		if err := web.ReadJSONLimit(r, &body, 4<<20); err == nil && body.Pinned != nil {
			o.Pinned = body.Pinned
		}
	}
	if o.Page != "" {
		if _, err := ws.NeedPage(r, o.Page, model.RoleViewer); err != nil {
			return err
		}
		o.ShowOrphans = true
	}
	ix.settle()
	g, err := ix.BuildGraph(r.Context(), o, func(p string) bool { return readable(ws, r, p) })
	if err != nil {
		return err
	}
	return web.OK(w, g)
}
