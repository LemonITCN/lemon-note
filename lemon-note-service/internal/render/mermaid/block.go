package mermaid

import (
	"math"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 块图（block-beta）：columns N 定列数（不写时一行排完），块的写法与流程图节点相同（id、id["文字"]、各种形状），
// 后缀 :N 占 N 列；space / space:N 是空格子；block:组名:N … end 是嵌套的组（组里可再写 columns）；
// 连线 a --> b、a -- "文字" --> b；classDef / class / style 生效。块箭头 <[…]>( ) 按矩形画。
// 排版：网格，同一组里列宽取单列块的最大宽度，行高取该行最高的块。

type bItem struct {
	kind  string // node space group
	id    string // 节点 ID（node）
	span  int
	group *bGroup

	w, h float64 // 排版后的尺寸
	x, y float64 // 左上角（相对所在组的内容区）
}

type bGroup struct {
	id      string
	label   string
	columns int // 0 = 不限（一行）
	items   []*bItem

	w, h float64
}

type blockModel struct {
	f     *flowchart // 借用流程图的节点、连线、样式解析
	root  *bGroup
	stack []*bGroup
	auto  int
}

func renderBlock(c *ctx, lines []srcLine) (*scene.Scene, *Error) {
	bm := &blockModel{f: &flowchart{dir: "TB", nodes: map[string]*fnode{}, clIdx: map[string]*fcluster{}, classDef: map[string]map[string]string{},
		linkSt: map[int]map[string]string{}}}
	bm.root = &bGroup{}
	bm.stack = []*bGroup{bm.root}
	for _, l := range lines[1:] {
		if err := bm.line(l.s, l.no); err != nil {
			return nil, err
		}
	}
	if len(bm.stack) > 1 {
		return nil, &Error{Line: lines[len(lines)-1].no, Message: "组 " + bm.stack[len(bm.stack)-1].id + " 缺少 end"}
	}
	if len(bm.root.items) == 0 {
		return nil, &Error{Line: lines[0].no, Message: "块图里没有块"}
	}
	return bm.render(c), nil
}

func (bm *blockModel) cur() *bGroup { return bm.stack[len(bm.stack)-1] }

func (bm *blockModel) line(s string, no int) *Error {
	f := bm.f
	low := strings.ToLower(s)
	switch {
	case strings.HasPrefix(low, "columns"):
		v := strings.TrimSpace(s[len("columns"):])
		if v == "auto" {
			bm.cur().columns = 0
			return nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return &Error{Line: no, Message: "columns 应是 1 到 100 的整数：" + v}
		}
		bm.cur().columns = n
		return nil
	case low == "end":
		if len(bm.stack) == 1 {
			return &Error{Line: no, Message: "多余的 end"}
		}
		bm.stack = bm.stack[:len(bm.stack)-1]
		return nil
	case strings.HasPrefix(low, "classdef "), strings.HasPrefix(low, "class "), strings.HasPrefix(low, "style "),
		strings.HasPrefix(low, "linkstyle "), strings.HasPrefix(low, "acctitle"), strings.HasPrefix(low, "accdescr"):
		return f.statement(s, no)
	}
	cur := &cursor{s: s}
	for {
		cur.ws()
		if cur.eof() {
			return nil
		}
		// space / space:N
		if strings.HasPrefix(strings.ToLower(cur.s[cur.p:]), "space") {
			after := cur.p + 5
			if after == len(cur.s) || cur.s[after] == ' ' || cur.s[after] == ':' || cur.s[after] == '\t' {
				cur.p = after
				span := bm.span(cur)
				bm.cur().items = append(bm.cur().items, &bItem{kind: "space", span: span})
				continue
			}
		}
		// block:组名:N / block
		if strings.HasPrefix(strings.ToLower(cur.s[cur.p:]), "block") {
			after := cur.p + 5
			if after == len(cur.s) || cur.s[after] == ':' || cur.s[after] == ' ' {
				cur.p = after
				g := &bGroup{}
				if cur.has(":") {
					cur.p++
					st := cur.p
					for cur.p < len(cur.s) && cur.s[cur.p] != ':' && cur.s[cur.p] != ' ' && cur.s[cur.p] != '[' && cur.s[cur.p] != '(' {
						cur.p++
					}
					g.id = cur.s[st:cur.p]
					if cur.has("[") || cur.has("(") {
						// 组的标题：block:id["标题"]
						if _, err := f.nodeRef(&cursor{s: g.id + cur.s[cur.p:]}, no); err == nil {
							n := f.nodes[g.id]
							g.label = n.label
							// 跳过标题部分
							depth := 0
							for cur.p < len(cur.s) {
								ch := cur.s[cur.p]
								cur.p++
								if ch == '[' || ch == '(' {
									depth++
								} else if ch == ']' || ch == ')' {
									depth--
									if depth == 0 {
										break
									}
								}
							}
						}
					}
				}
				if g.id == "" {
					bm.auto++
					g.id = "block" + strconv.Itoa(bm.auto)
				}
				delete(f.nodes, g.id)
				span := bm.span(cur)
				bm.cur().items = append(bm.cur().items, &bItem{kind: "group", group: g, span: span})
				bm.stack = append(bm.stack, g)
				continue
			}
		}
		id, err := f.nodeRef(cur, no)
		if err != nil {
			return err
		}
		// 块箭头 <["文字"]>(right) 的方向部分
		if cur.has("(") {
			if e := strings.IndexByte(cur.s[cur.p:], ')'); e > 0 {
				cur.p += e + 1
			}
		}
		span := bm.span(cur)
		cur.ws()
		if !bm.placed(id) {
			bm.cur().items = append(bm.cur().items, &bItem{kind: "node", id: id, span: span})
		}
		// 连线
		for {
			cur.ws()
			save := cur.p
			lk, ok := parseLink(cur)
			if !ok {
				cur.p = save
				break
			}
			cur.ws()
			if cur.has("|") {
				end := strings.IndexByte(cur.s[cur.p+1:], '|')
				if end < 0 {
					return &Error{Line: no, Message: "连线文字缺少结尾的 |"}
				}
				lk.label = cleanLabel(cur.s[cur.p+1 : cur.p+1+end])
				cur.p += end + 2
			}
			to, err := f.nodeRef(cur, no)
			if err != nil {
				return err
			}
			if !bm.placed(to) {
				// 连线的另一端也是这一行里的块（同 mermaid）
				bm.cur().items = append(bm.cur().items, &bItem{kind: "node", id: to, span: bm.span(cur)})
			}
			f.edges = append(f.edges, &fedge{from: id, to: to, flink: lk, no: no})
			id = to
		}
	}
}

// span 读 :N 列宽（没有时 1）。
func (bm *blockModel) span(cur *cursor) int {
	if !cur.has(":") || cur.has(":::") {
		return 1
	}
	st := cur.p + 1
	e := st
	for e < len(cur.s) && cur.s[e] >= '0' && cur.s[e] <= '9' {
		e++
	}
	if e == st {
		return 1
	}
	n, _ := strconv.Atoi(cur.s[st:e])
	cur.p = e
	return max(1, min(n, 100))
}

// placed 节点是否已经放进某个组（同一个块只占一个格子，后面再提到只是引用）。
func (bm *blockModel) placed(id string) bool {
	var walk func(g *bGroup) bool
	walk = func(g *bGroup) bool {
		for _, it := range g.items {
			if it.kind == "node" && it.id == id {
				return true
			}
			if it.kind == "group" && walk(it.group) {
				return true
			}
		}
		return false
	}
	return walk(bm.root)
}

const (
	blkGap   = 8.0
	blkPad   = 8.0
	blkTitle = 22.0
)

func (bm *blockModel) render(c *ctx) *scene.Scene {
	f := bm.f
	type ninfo struct {
		label string
		st    fstyled
		w, h  float64
	}
	infos := map[string]*ninfo{}
	for id, n := range f.nodes {
		st := f.nodeStyle(c, n)
		font := scene.Font{Size: st.fontSize, Bold: st.bold}
		label := c.wrapText(n.label, font, c.labelWrapW(font.Size))
		tw, tht := c.textBox(label, font)
		w, h := c.nodeSize(n.shape, tw, tht)
		infos[id] = &ninfo{label: label, st: st, w: w, h: h}
	}
	// 自底向上算尺寸
	var size func(g *bGroup)
	size = func(g *bGroup) {
		cols := g.columns
		total := 0
		for _, it := range g.items {
			total += it.span
			switch it.kind {
			case "node":
				if in := infos[it.id]; in != nil {
					it.w, it.h = in.w, in.h
				}
			case "group":
				size(it.group)
				it.w, it.h = it.group.w, it.group.h
			case "space":
				it.w, it.h = 0, 0
			}
		}
		if cols <= 0 {
			cols = max(total, 1)
		}
		// 列宽：单列块的最大宽度；跨列块按跨度摊
		colW := 40.0
		for _, it := range g.items {
			sp := min(it.span, cols)
			colW = math.Max(colW, (it.w-float64(float64(sp-1)*blkGap))/float64(sp))
		}
		// 按行排
		x, row := 0, 0
		var rowH []float64
		rowH = append(rowH, 0)
		for _, it := range g.items {
			sp := min(it.span, cols)
			if x+sp > cols {
				x = 0
				row++
				rowH = append(rowH, 0)
			}
			it.x = float64(float64(x) * (colW + blkGap))
			it.y = float64(row)
			w := float64(float64(sp)*colW) + float64(float64(sp-1)*blkGap)
			if it.kind == "node" {
				it.w = w // 块撑满所占的格子（同 mermaid）
			} else if it.kind == "group" {
				it.w = w
			}
			rowH[row] = math.Max(rowH[row], it.h)
			x += sp
		}
		ys := make([]float64, len(rowH))
		acc := 0.0
		for i, h := range rowH {
			ys[i] = acc
			acc += math.Max(h, 20) + blkGap
		}
		for _, it := range g.items {
			r := int(it.y)
			it.y = ys[r]
			if it.kind == "node" {
				it.h = math.Max(it.h, rowH[r])
			} else if it.kind == "group" {
				it.h = math.Max(it.h, rowH[r])
			}
		}
		g.w = float64(float64(cols)*colW) + float64(float64(cols-1)*blkGap)
		g.h = acc - blkGap
		if g != bm.root {
			g.w += 2 * blkPad
			g.h += 2 * blkPad
			if g.label != "" {
				g.h += blkTitle
			}
		}
	}
	size(bm.root)
	// 第二遍：组的宽度可能被格子撑大，重新给组内的块按新宽度排（简单处理：组内容按原列宽居中）
	b := scene.New(0, 0, "")
	shapes := map[string]*shape{}
	var nodesLayer []func()
	var draw func(g *bGroup, ox, oy float64)
	draw = func(g *bGroup, ox, oy float64) {
		for _, it := range g.items {
			x, y := ox+it.x, oy+it.y
			switch it.kind {
			case "group":
				gg := it.group
				b.Add(&scene.Rect{X: x, Y: y, W: it.w, H: it.h, R: 4, Fill: c.th.Diagram.ClusterFill, Stroke: c.th.Diagram.ClusterStroke, SW: 1})
				top := y + blkPad
				if gg.label != "" {
					b.Add(text(x+it.w/2, y+blkPad+blkTitle/2-2, gg.label, 13, c.th.Diagram.ClusterText, "middle", "middle", false))
					top += blkTitle
				}
				inner := gg.w - 2*blkPad
				draw(gg, x+blkPad+(it.w-2*blkPad-inner)/2, top)
			case "node":
				in := infos[it.id]
				n := f.nodes[it.id]
				if in == nil || n == nil {
					continue
				}
				w, h := it.w, it.h
				if n.shape == "circle" || n.shape == "dcircle" || n.shape == "diamond" {
					w, h = in.w, in.h
				}
				sh := &shape{kind: n.shape, cx: x + it.w/2, cy: y + it.h/2, w: w, h: h}
				shapes[it.id] = sh
				label, st := in.label, in.st
				nodesLayer = append(nodesLayer, func() {
					drawNode(b, sh, st)
					b.Add(&scene.Text{X: sh.cx, Y: sh.cy, S: label, Size: st.fontSize, Color: st.color, Anchor: "middle", Baseline: "middle", Weight: boolWeight(st.bold)})
				})
			}
		}
	}
	draw(bm.root, 0, 0)
	for _, fn := range nodesLayer {
		fn()
	}
	// 连线画在块上面（块之间常常紧挨着，画在下面会被挡住）
	d := c.th.Diagram
	for i, e := range f.edges {
		a, z := shapes[e.from], shapes[e.to]
		if a == nil || z == nil || e.from == e.to || e.line == "invis" {
			continue
		}
		pts := clipRoute([]pt{{a.cx, a.cy}, {z.cx, z.cy}}, a, z)
		if len(pts) < 2 {
			continue
		}
		stc := style{stroke: d.Line, sw: 1.6, color: d.EdgeText}
		if e.line == "dotted" {
			stc.dash = []float64{3, 3}
		} else if e.line == "thick" {
			stc.sw = 3.5
		}
		stc.apply(f.linkDef)
		stc.apply(f.linkSt[i])
		line := pts
		if e.head != "" {
			line = shortenEnd(line, headInset(e.head, stc.sw))
		}
		if e.tail != "" {
			line = shortenStart(line, headInset(e.tail, stc.sw))
		}
		b.Add(&scene.Path{D: polyline(line), Stroke: stc.stroke, SW: stc.sw, Dash: stc.dash, Cap: "round"})
		if e.head != "" {
			drawHead(b, e.head, pts[1], pts[0], stc.stroke, c.th.Bg, stc.sw)
		}
		if e.tail != "" {
			drawHead(b, e.tail, pts[0], pts[1], stc.stroke, c.th.Bg, stc.sw)
		}
		if e.label != "" {
			c.labelBox(b, (pts[0][0]+pts[1][0])/2, (pts[0][1]+pts[1][1])/2, e.label, 12, stc.color, d.EdgeLabelBg)
		}
	}
	return c.finish(b.Items, bm.root.w, bm.root.h, b.Tips)
}
