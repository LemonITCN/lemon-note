// Package mindmap 是思维导图的布局、渲染与编辑（docs/desktop.md §12.8）。
//
// 数据就是块数据 {root: {id, text, children, style?, note?, collapsed?}, layout, theme}（spec §8.2）。四种布局与网页版
// simple-mind-map 一一对应：logical = logicalStructure（逻辑结构图，向右展开）、mind = mindMap（思维导图，左右分布）、
// org = organizationStructure（组织结构图，向下展开）、tree = catalogOrganization（目录组织图）。尺寸、间距、配色取
// simple-mind-map 的 default 主题（深色取网页版 MindmapView.vue 覆盖的那组颜色），连线是带圆角的折线（lineStyle straight）。
//
// 节点 style 里的 simple-mind-map 字段生效：fillColor、color、borderColor、borderWidth、borderRadius、borderDasharray、
// fontSize、fontWeight、fontStyle、textDecoration、lineColor、lineWidth、lineDasharray。
//
// 没有 id 的节点按位置给出路径 id（"p:0/1/2"，从根数第几个孩子），mindmap.edit 也认这种写法；编辑后所有节点都补上真 id。
package mindmap

import (
	"encoding/json"
	"fmt"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/icons"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// Request 是 render.mindmap 的参数。Layout 为空时取数据里的 layout。
type Request struct {
	Data      json.RawMessage `json:"data"`
	Layout    string          `json:"layout"`
	Selected  []string        `json:"-"`
	Collapsed []string        `json:"collapsed"`
}

// NodeBox 是节点的位置（场景坐标），界面按它做命中与原生文本框改字。
type NodeBox struct {
	ID       string      `json:"id"`
	X        float64     `json:"x"`
	Y        float64     `json:"y"`
	W        float64     `json:"w"`
	H        float64     `json:"h"`
	TextRect [4]float64  `json:"editable_text_rect"`
	Depth    int         `json:"depth"`
	Parent   string      `json:"parent,omitempty"`
	Toggle   *[4]float64 `json:"toggle,omitempty"` // 展开 / 折叠按钮（有孩子时）
	Kids     int         `json:"children"`
	Side     int         `json:"side,omitempty"` // 思维导图布局里在根的左侧为 -1、右侧为 1
}

// Link 是一条父子连线。
type Link struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Result 是 render.mindmap 的返回。
type Result struct {
	Scene  *scene.Scene `json:"scene"`
	Nodes  []NodeBox    `json:"nodes"`
	Links  []Link       `json:"links"`
	Layout string       `json:"layout"`
}

// node 是排版用的节点。
type node struct {
	id       string
	text     string
	note     string
	style    map[string]any
	kids     []*node
	parent   *node
	depth    int
	folded   bool
	lines    []string
	w, h     float64
	x, y     float64 // 左上角
	side     int
	areaH    float64 // 子树占的高（logical / mind）
	areaW    float64 // 子树占的宽（org）
	fontSize float64
	bold     bool
}

// NormLayout 把各种写法的布局名归一成 logical / mind / org / tree。
func NormLayout(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "mind", "mindmap", "mind_map":
		return "mind"
	case "org", "organization", "organizationstructure", "organization_structure":
		return "org"
	case "tree", "catalog", "catalogorganization", "catalog_organization", "directory":
		return "tree"
	}
	return "logical"
}

// SMMLayout 是布局名对应的 simple-mind-map 名字（写回块数据用，网页版认这个）。
func SMMLayout(l string) string {
	switch NormLayout(l) {
	case "mind":
		return "mindMap"
	case "org":
		return "organizationStructure"
	case "tree":
		return "catalogOrganization"
	}
	return "logicalStructure"
}

// 主题（simple-mind-map default 主题与网页版深色覆盖）。
type palette struct {
	line                               string
	rootFill, rootText, rootBorder     string
	secondFill, secondText, secondLine string
	nodeText                           string
	btnFill, btnText                   string
}

func paletteOf(th *theme.Theme) palette {
	if th.Dark {
		return palette{line: "#6b8f88", rootFill: "#3f7a70", rootText: "#ffffff", secondFill: "#2a2d31", secondText: "#e6e6e6",
			secondLine: "#5c8a82", nodeText: "#d4d6d9", btnFill: "#2a2d31", btnText: "#d4d6d9"}
	}
	return palette{line: "#549688", rootFill: "#549688", rootText: "#ffffff", secondFill: "#ffffff", secondText: "#565656",
		secondLine: "#549688", nodeText: "#6a6d6c", btnFill: "#ffffff", btnText: "#549688"}
}

const (
	padX       = 15.0
	padY       = 5.0
	lineHRatio = 1.5   // 文字行高（倍数）
	wrapW      = 500.0 // 自动折行宽度（simple-mind-map textAutoWrapWidth）
	radius     = 5.0
	btnR       = 9.0
	hoverPad   = 2.0
)

func marginX(layer int) float64 {
	if layer == 1 {
		return 100 + 2*hoverPad
	}
	return 50 + 2*hoverPad
}

func marginY(layer int) float64 {
	if layer == 1 {
		return 40 + 2*hoverPad
	}
	return 0 + 2*hoverPad
}

// decode 把块数据解析成树（没有 id 的给路径 id）；数据不对时返回只有一个空根的树。
func decode(raw json.RawMessage) (*node, string) {
	var d struct {
		Root   map[string]any `json:"root"`
		Layout string         `json:"layout"`
	}
	_ = json.Unmarshal(raw, &d)
	if d.Root == nil {
		d.Root = map[string]any{"text": ""}
	}
	var build func(m map[string]any, parent *node, path string, depth int) *node
	count := 0
	build = func(m map[string]any, parent *node, path string, depth int) *node {
		count++
		n := &node{parent: parent, depth: depth}
		n.id, _ = m["id"].(string)
		if n.id == "" {
			n.id = path
		}
		n.text = scalar(m["text"])
		n.note = scalar(m["note"])
		n.style, _ = m["style"].(map[string]any)
		n.folded, _ = m["collapsed"].(bool)
		if depth > 200 || count > 20000 {
			return n
		}
		kids, _ := m["children"].([]any)
		for i, k := range kids {
			km, ok := k.(map[string]any)
			if !ok {
				continue
			}
			n.kids = append(n.kids, build(km, n, childPath(path, i), depth+1))
		}
		return n
	}
	return build(d.Root, nil, "p:", 0), d.Layout
}

func childPath(path string, i int) string {
	if path == "p:" {
		return "p:" + strconv.Itoa(i)
	}
	return path + "/" + strconv.Itoa(i)
}

func scalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

func styleStr(n *node, k string) string {
	if n.style == nil {
		return ""
	}
	s, _ := n.style[k].(string)
	return strings.TrimSpace(s)
}

func styleNum(n *node, k string) (float64, bool) {
	if n.style == nil {
		return 0, false
	}
	switch v := n.style[k].(type) {
	case float64:
		return v, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), "px"), 64)
		return f, err == nil
	}
	return 0, false
}

// color 解析样式里的颜色（CSS 写法），不认识返回 fallback。transparent 返回空串（不画）。
func color(s, fallback string) string {
	if s == "" {
		return fallback
	}
	if strings.EqualFold(s, "transparent") || strings.EqualFold(s, "none") {
		return ""
	}
	if c, ok := scene.ParseColor(s); ok {
		return c.Hex()
	}
	return fallback
}

func dash(s string) []float64 {
	if s == "" || s == "none" {
		return nil
	}
	var out []float64
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		if f, err := strconv.ParseFloat(p, 64); err == nil && f >= 0 {
			out = append(out, f)
		}
	}
	return out
}

// Render 布局并渲染。
func Render(req Request, th *theme.Theme) *Result {
	if th == nil {
		th = theme.Get("light", nil)
	}
	root, dataLayout := decode(req.Data)
	layout := NormLayout(req.Layout)
	if strings.TrimSpace(req.Layout) == "" {
		layout = NormLayout(dataLayout)
	}
	fold := map[string]bool{}
	for _, id := range req.Collapsed {
		fold[id] = true
	}
	sel := map[string]bool{}
	for _, id := range req.Selected {
		sel[id] = true
	}
	pal := paletteOf(th)
	m := th.M
	// 量尺寸
	var measure func(n *node)
	measure = func(n *node) {
		if fold[n.id] {
			n.folded = true
		}
		n.fontSize = 14
		if n.depth <= 1 {
			n.fontSize = 16
		}
		if v, ok := styleNum(n, "fontSize"); ok && v >= 6 && v <= 200 {
			n.fontSize = v
		}
		n.bold = n.depth == 0
		if fw := styleStr(n, "fontWeight"); fw != "" {
			v, err := strconv.Atoi(fw)
			n.bold = fw == "bold" || fw == "bolder" || err == nil && v >= 600
		}
		f := scene.Font{Size: n.fontSize, Bold: n.bold}
		text := n.text
		if strings.TrimSpace(text) == "" {
			text = " "
		}
		n.lines = m.Wrap(text, f, wrapW)
		tw := 0.0
		for _, l := range n.lines {
			tw = math.Max(tw, m.Width(l, f))
		}
		if n.note != "" {
			tw += 4 + n.fontSize
		}
		n.w = math.Ceil(tw + 2*padX)
		n.h = math.Ceil(float64(float64(float64(len(n.lines))*n.fontSize)*lineHRatio) + 2*padY)
		if !n.folded {
			for _, k := range n.kids {
				measure(k)
			}
		}
	}
	measure(root)
	switch layout {
	case "mind":
		layoutMind(root)
	case "org":
		layoutOrg(root)
	case "tree":
		layoutTree(root)
	default:
		layoutLogical(root, 1)
	}
	// 归一化：外框加边距
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	walk(root, func(n *node) {
		x0, y0 = math.Min(x0, n.x), math.Min(y0, n.y)
		x1, y1 = math.Max(x1, n.x+n.w), math.Max(y1, n.y+n.h)
		if len(n.kids) > 0 { // 展开按钮也要放得下
			bx, by := togglePos(n, layout)
			x0, y0 = math.Min(x0, bx-btnR), math.Min(y0, by-btnR)
			x1, y1 = math.Max(x1, bx+btnR), math.Max(y1, by+btnR)
		}
	})
	const pad = 20.0
	walk(root, func(n *node) { n.x += pad - x0; n.y += pad - y0 })
	sc := scene.New(x1-x0+2*pad, y1-y0+2*pad, "")
	res := &Result{Scene: sc, Layout: layout}
	// 连线在下
	lines := &scene.Group{Base: scene.Base{ID: "__links"}}
	walk(root, func(n *node) {
		if n.folded {
			return
		}
		for _, k := range n.kids {
			lines.Items = append(lines.Items, link(n, k, layout, pal))
			res.Links = append(res.Links, Link{From: n.id, To: k.id})
		}
	})
	sc.Add(lines)
	walk(root, func(n *node) {
		drawNode(sc, n, layout, pal, th, sel[n.id], res)
	})
	return res
}

func walk(n *node, fn func(*node)) {
	fn(n)
	if n.folded {
		return
	}
	for _, k := range n.kids {
		walk(k, fn)
	}
}

func visibleKids(n *node) []*node {
	if n.folded {
		return nil
	}
	return n.kids
}

// ---------- 布局 ----------

// layoutLogical：向右（dir=1）或向左（dir=-1）展开；子树按高度竖排，父节点对着孩子整体的中间。
func layoutLogical(root *node, dir int) {
	var area func(n *node) float64
	area = func(n *node) float64 {
		kids := visibleKids(n)
		if len(kids) == 0 {
			n.areaH = n.h
			return n.areaH
		}
		my := marginY(n.depth + 1)
		sum := 0.0
		for _, k := range kids {
			sum += area(k)
		}
		sum += float64(my * float64(len(kids)-1))
		n.areaH = math.Max(n.h, sum)
		return n.areaH
	}
	area(root)
	var place func(n *node, top float64)
	place = func(n *node, top float64) {
		// n.x 已定；n 在自己子树区域里竖直居中
		n.y = top + (n.areaH-n.h)/2
		kids := visibleKids(n)
		if len(kids) == 0 {
			return
		}
		my := marginY(n.depth + 1)
		sum := -my
		for _, k := range kids {
			sum += k.areaH + my
		}
		t := top + (n.areaH-sum)/2
		for _, k := range kids {
			k.side = dir
			if dir > 0 {
				k.x = n.x + n.w + marginX(k.depth)
			} else {
				k.x = n.x - marginX(k.depth) - k.w
			}
			place(k, t)
			t += k.areaH + my
		}
	}
	place(root, 0)
}

// layoutMind：根的孩子前一半放右边、后一半放左边（同 simple-mind-map），两边各自按逻辑结构排，再上下对齐根。
func layoutMind(root *node) {
	kids := visibleKids(root)
	n := len(kids)
	if n == 0 {
		layoutLogical(root, 1)
		return
	}
	half := (n + 1) / 2
	right := &node{id: root.id, w: root.w, h: root.h, depth: 0, kids: kids[:half]}
	left := &node{id: root.id, w: root.w, h: root.h, depth: 0, kids: kids[half:]}
	for _, k := range right.kids {
		k.parent = right
	}
	layoutLogical(right, 1)
	cyR := right.y + right.h/2
	var cyL float64
	if len(left.kids) > 0 {
		for _, k := range left.kids {
			k.parent = left
		}
		layoutLogical(left, -1)
		cyL = left.y + left.h/2
		shiftSub(left.kids, 0, cyR-cyL)
	}
	for _, k := range kids {
		k.parent = root
	}
	root.x, root.y = 0, right.y
}

func shiftSub(ns []*node, dx, dy float64) {
	for _, n := range ns {
		n.x += dx
		n.y += dy
		shiftSub(visibleKids(n), dx, dy)
	}
}

// layoutOrg：向下展开；子树按宽度横排（同层间距取 marginY，层间距取 marginX，同 simple-mind-map 的组织结构图）。
func layoutOrg(root *node) {
	var area func(n *node) float64
	area = func(n *node) float64 {
		kids := visibleKids(n)
		if len(kids) == 0 {
			n.areaW = n.w
			return n.areaW
		}
		gap := orgGap(n.depth + 1)
		sum := 0.0
		for _, k := range kids {
			sum += area(k)
		}
		sum += float64(gap * float64(len(kids)-1))
		n.areaW = math.Max(n.w, sum)
		return n.areaW
	}
	area(root)
	var place func(n *node, left float64)
	place = func(n *node, left float64) {
		n.x = left + (n.areaW-n.w)/2
		kids := visibleKids(n)
		if len(kids) == 0 {
			return
		}
		gap := orgGap(n.depth + 1)
		sum := -gap
		for _, k := range kids {
			sum += k.areaW + gap
		}
		l := left + (n.areaW-sum)/2
		// 同一层的孩子顶端对齐
		for _, k := range kids {
			k.y = n.y + n.h + marginX(k.depth)
			place(k, l)
			l += k.areaW + gap
		}
	}
	root.y = 0
	place(root, 0)
}

// orgGap 是组织结构图同层相邻子树的间距（simple-mind-map 取 marginY；深层只有 4 太挤，至少 16）。
func orgGap(layer int) float64 { return math.Max(marginY(layer), 16) }

// layoutTree：目录组织图。根在上，二级节点横排在根下方，更深的节点在所属二级节点下方竖排、按层缩进半个父节点宽。
func layoutTree(root *node) {
	kids := visibleKids(root)
	root.x, root.y = 0, 0
	if len(kids) == 0 {
		return
	}
	var colW func(n *node) float64
	colW = func(n *node) float64 {
		w := n.w
		for _, k := range visibleKids(n) {
			w = math.Max(w, float64(n.w*0.5)+colW(k))
		}
		return w
	}
	gap := marginX(1)
	total := -gap
	widths := make([]float64, len(kids))
	for i, k := range kids {
		widths[i] = colW(k)
		total += widths[i] + gap
	}
	left := root.w/2 - total/2
	for i, k := range kids {
		k.x = left
		k.y = root.h + marginX(1)
		var place func(n *node) float64 // 返回子树底端
		place = func(n *node) float64 {
			bottom := n.y + n.h
			t := n.y + n.h + treeGap(n.depth+1)
			for _, c := range visibleKids(n) {
				c.x = n.x + float64(n.w*0.5)
				c.y = t
				b := place(c)
				t = b + treeGap(c.depth)
				bottom = b
			}
			return bottom
		}
		place(k)
		left += widths[i] + gap
	}
}

func treeGap(layer int) float64 { return math.Max(marginY(layer), 8) }

// ---------- 绘制 ----------

func lineStyle(n *node, k *node, pal palette) (string, float64, []float64) {
	c := pal.line
	w := 1.0
	var d []float64
	// 连线样式取孩子（simple-mind-map 的线属于子节点）
	if s := styleStr(k, "lineColor"); s != "" {
		c = color(s, c)
	}
	if v, ok := styleNum(k, "lineWidth"); ok && v > 0 && v < 20 {
		w = v
	}
	d = dash(styleStr(k, "lineDasharray"))
	return c, w, d
}

// link 画父子连线：折线带 5 像素圆角。
func link(n, k *node, layout string, pal palette) scene.Item {
	c, w, d := lineStyle(n, k, pal)
	var pts [][2]float64
	switch {
	case layout == "org" || layout == "tree" && n.depth == 0:
		x1, y1 := n.x+n.w/2, n.y+n.h
		x2, y2 := k.x+k.w/2, k.y
		ym := y1 + float64((y2-y1)*0.5)
		pts = [][2]float64{{x1, y1}, {x1, ym}, {x2, ym}, {x2, y2}}
	case layout == "tree":
		x1, y1 := n.x+float64(n.w*0.25), n.y+n.h
		x2, y2 := k.x, k.y+k.h/2
		pts = [][2]float64{{x1, y1}, {x1, y2}, {x2, y2}}
	default:
		dir := float64(k.side)
		if dir == 0 {
			dir = 1
		}
		x1, y1 := n.x+n.w, n.y+n.h/2
		x2 := k.x
		if dir < 0 {
			x1, x2 = n.x, k.x+k.w
		}
		y2 := k.y + k.h/2
		s1 := float64(float64(marginX(k.depth)*0.6) * dir)
		pts = [][2]float64{{x1, y1}, {x1 + s1, y1}, {x1 + s1, y2}, {x2, y2}}
	}
	p := roundedPolyline(pts, radius)
	return &scene.Path{D: p, Stroke: c, SW: w, Dash: d, Join: "round", Cap: "round"}
}

// roundedPolyline 把折线的拐角改成半径 r 的圆角（二次曲线）。
func roundedPolyline(pts [][2]float64, r float64) []scene.Seg {
	b := scene.P()
	// 去掉重复点
	var q [][2]float64
	for _, p := range pts {
		if len(q) == 0 || fmath.Hypot(p[0]-q[len(q)-1][0], p[1]-q[len(q)-1][1]) > 0.01 {
			q = append(q, p)
		}
	}
	if len(q) == 0 {
		return nil
	}
	b.M(q[0][0], q[0][1])
	for i := 1; i < len(q)-1; i++ {
		a, c, e := q[i-1], q[i], q[i+1]
		l1 := fmath.Hypot(c[0]-a[0], c[1]-a[1])
		l2 := fmath.Hypot(e[0]-c[0], e[1]-c[1])
		rr := math.Min(r, math.Min(l1, l2)/2)
		if rr <= 0.01 {
			b.L(c[0], c[1])
			continue
		}
		p1 := [2]float64{c[0] - float64((c[0]-a[0])/l1*rr), c[1] - float64((c[1]-a[1])/l1*rr)}
		p2 := [2]float64{c[0] + float64((e[0]-c[0])/l2*rr), c[1] + float64((e[1]-c[1])/l2*rr)}
		b.L(p1[0], p1[1]).Q(c[0], c[1], p2[0], p2[1])
	}
	b.L(q[len(q)-1][0], q[len(q)-1][1])
	return b.D
}

// togglePos 是展开 / 折叠按钮的圆心（在连线出口处）。
func togglePos(n *node, layout string) (float64, float64) {
	switch {
	case layout == "org" || layout == "tree" && n.depth == 0:
		return n.x + n.w/2, n.y + n.h + btnR + 2
	case layout == "tree":
		return n.x + float64(n.w*0.25), n.y + n.h + btnR + 2
	}
	if n.side < 0 {
		return n.x - btnR - 2, n.y + n.h/2
	}
	return n.x + n.w + btnR + 2, n.y + n.h/2
}

func drawNode(sc *scene.Scene, n *node, layout string, pal palette, th *theme.Theme, selected bool, res *Result) {
	var fill, textC, border string
	bw := 0.0
	switch n.depth {
	case 0:
		fill, textC, border = pal.rootFill, pal.rootText, ""
	case 1:
		fill, textC, border, bw = pal.secondFill, pal.secondText, pal.secondLine, 1
	default:
		fill, textC = "", pal.nodeText
	}
	if s := styleStr(n, "fillColor"); s != "" {
		fill = color(s, fill)
	}
	if s := styleStr(n, "color"); s != "" {
		textC = color(s, textC)
	}
	if s := styleStr(n, "borderColor"); s != "" {
		border = color(s, border)
		if bw == 0 && border != "" {
			bw = 1
		}
	}
	if v, ok := styleNum(n, "borderWidth"); ok && v >= 0 && v < 20 {
		bw = v
	}
	r := radius
	if v, ok := styleNum(n, "borderRadius"); ok && v >= 0 && v < 100 {
		r = v
	}
	g := &scene.Group{Base: scene.Base{ID: n.id}}
	tip := (*int)(nil)
	if n.note != "" {
		tip = sc.AddTip(scene.Tip{Title: n.note})
	}
	box := &scene.Rect{X: n.x, Y: n.y, W: n.w, H: n.h, R: r, Fill: fill}
	if border != "" && bw > 0 {
		box.Stroke, box.SW, box.Dash = border, bw, dash(styleStr(n, "borderDasharray"))
	}
	if fill == "" && box.Stroke == "" {
		box.Fill = "#00000000" // 透明底也要能命中
	}
	g.Items = append(g.Items, box)
	if selected {
		g.Items = append(g.Items, &scene.Rect{X: n.x - 3, Y: n.y - 3, W: n.w + 6, H: n.h + 6, R: r + 2, Stroke: th.Accent, SW: 2})
	}
	lh := float64(n.fontSize * lineHRatio)
	ty := n.y + padY
	deco := ""
	switch styleStr(n, "textDecoration") {
	case "underline":
		deco = "underline"
	case "line-through":
		deco = "line-through"
	}
	weight := 400
	if n.bold {
		weight = 700
	}
	txt := strings.Join(n.lines, "\n")
	g.Items = append(g.Items, &scene.Text{X: n.x + padX, Y: ty, S: txt, Size: n.fontSize, Color: textC, Weight: weight, Baseline: "top",
		LH: lh, Italic: styleStr(n, "fontStyle") == "italic", Deco: deco})
	textW := n.w - 2*padX
	if n.note != "" {
		textW -= 4 + n.fontSize
		g.Items = append(g.Items, icons.Draw("comment", n.x+n.w-padX-n.fontSize, n.y+(n.h-n.fontSize)/2, n.fontSize, textC)...)
	}
	g.Tip = tip
	sc.Add(g)
	nb := NodeBox{ID: n.id, X: n.x, Y: n.y, W: n.w, H: n.h, TextRect: [4]float64{n.x + padX, ty, textW, float64(float64(len(n.lines)) * lh)},
		Depth: n.depth, Kids: len(n.kids), Side: n.side}
	if n.parent != nil {
		nb.Parent = n.parent.id
	}
	if len(n.kids) > 0 {
		cx, cy := togglePos(n, layout)
		t := [4]float64{cx - btnR, cy - btnR, 2 * btnR, 2 * btnR}
		nb.Toggle = &t
		act := sc.AddAct(scene.Act{"kind": "toggle_node", "id": n.id})
		bg := &scene.Group{Base: scene.Base{ID: n.id + "#toggle", Act: act}}
		if n.folded {
			// 折叠：实心圆里写孩子个数
			bg.Items = append(bg.Items, &scene.Circle{CX: cx, CY: cy, R: btnR, Fill: pal.btnFill, Stroke: pal.line, SW: 1})
			cnt := strconv.Itoa(countAll(n) - 1)
			if len(cnt) > 3 {
				cnt = "99+"
			}
			bg.Items = append(bg.Items, &scene.Text{X: cx, Y: cy, S: cnt, Size: 10, Color: pal.btnText, Anchor: "middle", Baseline: "middle"})
			sc.Add(bg)
		}
		// 展开时按钮只在悬停时显示（界面按 toggle 框自己画），场景里不画
	}
	res.Nodes = append(res.Nodes, nb)
}

func countAll(n *node) int {
	c := 1
	for _, k := range n.kids {
		c += countAll(k)
	}
	return c
}

// String 用于调试。
func (n *node) String() string {
	return fmt.Sprintf("%s(%.0f,%.0f %.0fx%.0f)", n.text, n.x, n.y, n.w, n.h)
}
