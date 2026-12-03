package mermaid

import (
	"fmt"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"hash/fnv"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// git 图（gitGraph）：commit（id、msg、tag、type NORMAL/REVERSE/HIGHLIGHT）、branch（order）、checkout / switch、
// merge（id、tag、type）、cherry-pick（id、parent、tag）；方向 LR（默认）/ TB / BT。
// 排版同 mermaid：提交按出现顺序每步 50，分支一条泳道（间距 90，order 小的在前），各分支一种颜色；
// 分出与合并的连线是带圆角的直角折线（宽 8），提交号斜 45° 写在提交下方，标签画在上方。

type gCommit struct {
	id       string
	branch   string
	seq      int
	kind     string // NORMAL REVERSE HIGHLIGHT MERGE CHERRY
	custom   string // merge / cherry-pick 时 type: 指定的外观
	tags     []string
	parents  []string
	customID bool
	no       int
	a, c     float64 // 沿提交方向、沿泳道方向的坐标
}

type gBranch struct {
	name  string
	order float64
	head  string
	idx   int // 声明顺序
	lane  int
}

type gitGraph struct {
	dir      string
	commits  []*gCommit
	byID     map[string]*gCommit
	branches []*gBranch
	byName   map[string]*gBranch
	cur      string
}

// gitAttrs 解析 key: value 形式的属性（值可加引号），返回剩下的非属性部分。
func gitAttrs(s string) (map[string]string, string) {
	attrs := map[string]string{}
	var rest []string
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		// 读一个词
		j := i
		if s[j] == '"' {
			k := strings.IndexByte(s[j+1:], '"')
			if k < 0 {
				rest = append(rest, s[j:])
				break
			}
			rest = append(rest, s[j+1:j+1+k])
			i = j + k + 2
			continue
		}
		for j < len(s) && s[j] != ' ' && s[j] != '\t' && s[j] != ':' {
			j++
		}
		word := s[i:j]
		k := j
		for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
			k++
		}
		if k < len(s) && s[k] == ':' {
			k++
			for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
				k++
			}
			val := ""
			if k < len(s) && s[k] == '"' {
				e := strings.IndexByte(s[k+1:], '"')
				if e < 0 {
					val = s[k+1:]
					k = len(s)
				} else {
					val = s[k+1 : k+1+e]
					k = k + e + 2
				}
			} else {
				e := k
				for e < len(s) && s[e] != ' ' && s[e] != '\t' {
					e++
				}
				val = s[k:e]
				k = e
			}
			key := strings.ToLower(word)
			if key == "tag" {
				attrs["tag"] += "\x00" + val
			} else {
				attrs[key] = val
			}
			i = k
			continue
		}
		rest = append(rest, word)
		i = j
	}
	return attrs, strings.Join(rest, " ")
}

func (g *gitGraph) newID(seq int) string {
	h := fnv.New32a()
	fmt.Fprintf(h, "%d-%s", seq, g.cur)
	return fmt.Sprintf("%d-%07x", seq, h.Sum32()&0xfffffff)
}

func (g *gitGraph) add(cm *gCommit, no int) *Error {
	if cm.id == "" {
		cm.id = g.newID(len(g.commits))
	} else {
		cm.customID = true
	}
	if _, dup := g.byID[cm.id]; dup {
		return &Error{Line: no, Message: "提交 ID 重复：" + cm.id}
	}
	cm.seq = len(g.commits)
	cm.branch = g.cur
	cm.no = no
	g.commits = append(g.commits, cm)
	g.byID[cm.id] = cm
	g.byName[g.cur].head = cm.id
	return nil
}

func tagsOf(attrs map[string]string) []string {
	v, ok := attrs["tag"]
	if !ok {
		return nil
	}
	var out []string
	for _, t := range strings.Split(v, "\x00") {
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func renderGitGraph(c *ctx, lines []srcLine) (*scene.Scene, *Error) {
	g := &gitGraph{dir: "LR", byID: map[string]*gCommit{}, byName: map[string]*gBranch{}, cur: "main"}
	head := strings.TrimSpace(lines[0].s[len("gitGraph"):])
	head = strings.TrimSpace(strings.TrimSuffix(head, ":"))
	switch strings.ToUpper(head) {
	case "", "LR":
	case "TB", "TD":
		g.dir = "TB"
	case "BT":
		g.dir = "BT"
	default:
		return nil, &Error{Line: lines[0].no, Message: "git 图的方向只能是 LR、TB、BT：" + head}
	}
	mainB := &gBranch{name: "main", order: 0}
	g.branches = append(g.branches, mainB)
	g.byName["main"] = mainB
	for _, l := range lines[1:] {
		s := strings.TrimSuffix(l.s, ";")
		word := strings.ToLower(firstWord(s))
		rest := strings.TrimSpace(s[len(firstWord(s)):])
		attrs, arg := gitAttrs(rest)
		switch word {
		case "commit":
			cm := &gCommit{id: attrs["id"], kind: "NORMAL", tags: tagsOf(attrs)}
			if t, ok := attrs["type"]; ok {
				switch strings.ToUpper(t) {
				case "NORMAL", "REVERSE", "HIGHLIGHT":
					cm.kind = strings.ToUpper(t)
				default:
					return nil, &Error{Line: l.no, Message: "提交类型只能是 NORMAL、REVERSE、HIGHLIGHT：" + t}
				}
			}
			if h := g.byName[g.cur].head; h != "" {
				cm.parents = []string{h}
			}
			if err := g.add(cm, l.no); err != nil {
				return nil, err
			}
		case "branch":
			name := strings.TrimSpace(arg)
			if name == "" {
				return nil, &Error{Line: l.no, Message: "branch 缺少分支名"}
			}
			if _, ok := g.byName[name]; ok {
				return nil, &Error{Line: l.no, Message: "分支 " + name + " 已经存在"}
			}
			br := &gBranch{name: name, head: g.byName[g.cur].head, idx: len(g.branches), order: math.NaN()}
			if o, ok := attrs["order"]; ok {
				v, err := strconv.ParseFloat(o, 64)
				if err != nil {
					return nil, &Error{Line: l.no, Message: "order 应是数字：" + o}
				}
				br.order = v
			}
			g.branches = append(g.branches, br)
			g.byName[name] = br
			g.cur = name
		case "checkout", "switch":
			name := strings.TrimSpace(arg)
			if _, ok := g.byName[name]; !ok {
				return nil, &Error{Line: l.no, Message: "分支 " + name + " 不存在（先用 branch 创建）"}
			}
			g.cur = name
		case "merge":
			name := strings.TrimSpace(arg)
			src, ok := g.byName[name]
			switch {
			case name == "":
				return nil, &Error{Line: l.no, Message: "merge 缺少分支名"}
			case !ok:
				return nil, &Error{Line: l.no, Message: "要合并的分支 " + name + " 不存在"}
			case name == g.cur:
				return nil, &Error{Line: l.no, Message: "不能把分支合并到它自己"}
			case g.byName[g.cur].head == "":
				return nil, &Error{Line: l.no, Message: "当前分支 " + g.cur + " 还没有提交，不能合并"}
			case src.head == "":
				return nil, &Error{Line: l.no, Message: "分支 " + name + " 还没有提交，不能合并"}
			case src.head == g.byName[g.cur].head:
				return nil, &Error{Line: l.no, Message: "分支 " + name + " 已经合并过，没有新提交"}
			}
			cm := &gCommit{id: attrs["id"], kind: "MERGE", tags: tagsOf(attrs), parents: []string{g.byName[g.cur].head, src.head}}
			if t, ok := attrs["type"]; ok {
				switch strings.ToUpper(t) {
				case "NORMAL", "REVERSE", "HIGHLIGHT":
					cm.custom = strings.ToUpper(t)
				default:
					return nil, &Error{Line: l.no, Message: "提交类型只能是 NORMAL、REVERSE、HIGHLIGHT：" + t}
				}
			}
			if err := g.add(cm, l.no); err != nil {
				return nil, err
			}
		case "cherry-pick":
			id := attrs["id"]
			src, ok := g.byID[id]
			switch {
			case id == "":
				return nil, &Error{Line: l.no, Message: "cherry-pick 缺少 id"}
			case !ok:
				return nil, &Error{Line: l.no, Message: "找不到要拣选的提交 " + id}
			case src.branch == g.cur:
				return nil, &Error{Line: l.no, Message: "不能拣选当前分支上的提交"}
			case src.kind == "MERGE" && attrs["parent"] == "":
				return nil, &Error{Line: l.no, Message: "拣选合并提交要用 parent 指定父提交"}
			case g.byName[g.cur].head == "":
				return nil, &Error{Line: l.no, Message: "当前分支 " + g.cur + " 还没有提交，不能拣选"}
			}
			tags := tagsOf(attrs)
			if _, given := attrs["tag"]; !given {
				t := "cherry-pick:" + id
				if p := attrs["parent"]; p != "" {
					t += "|parent:" + p
				}
				tags = []string{t}
			}
			cm := &gCommit{kind: "CHERRY", tags: tags, parents: []string{g.byName[g.cur].head, id}}
			if err := g.add(cm, l.no); err != nil {
				return nil, err
			}
		case "acctitle", "accdescr", "title":
			if word == "title" && c.title == "" {
				c.title = cleanLabel(rest)
			}
		default:
			return nil, &Error{Line: l.no, Message: "无法识别：" + s}
		}
	}
	if len(g.commits) == 0 {
		return nil, &Error{Line: lines[0].no, Message: "git 图里没有提交"}
	}
	return g.render(c), nil
}

const (
	gitStep = 50.0 // 相邻提交的距离
	gitLane = 90.0 // 相邻分支的距离
)

func (g *gitGraph) render(c *ctx) *scene.Scene {
	th := c.th
	pl := c.p
	m := th.M
	// 分支顺序：没写 order 的按声明顺序排成 0.i，写了的按数值（同 mermaid）
	bs := append([]*gBranch(nil), g.branches...)
	key := func(b *gBranch) float64 {
		if math.IsNaN(b.order) {
			return float64(b.idx) / fmath.Pow(10, float64(len(strconv.Itoa(b.idx))))
		}
		return b.order
	}
	sort.SliceStable(bs, func(i, j int) bool { return key(bs[i]) < key(bs[j]) })
	colorOf := map[string]int{}
	for i, b := range bs {
		b.lane = i
		colorOf[b.name] = i
	}
	horiz := g.dir == "LR"
	fb := scene.Font{Size: 14}
	fl := scene.Font{Size: 10}
	// 分支名框的尺寸
	labelW, labelH := 0.0, m.LineH(14)+6
	for _, b := range bs {
		labelW = math.Max(labelW, m.Width(b.name, fb)+18)
	}
	// 坐标：a 沿提交方向，c 沿泳道方向
	for _, cm := range g.commits {
		cm.a = 10 + float64(float64(cm.seq)*gitStep)
		cm.c = float64(float64(g.byName[cm.branch].lane) * gitLane)
	}
	maxA := 10 + float64(float64(len(g.commits)-1)*gitStep) + 20
	// 换到屏幕坐标（再整体平移）
	xy := func(a, c float64) pt {
		switch g.dir {
		case "TB":
			return pt{c, a}
		case "BT":
			return pt{c, maxA - a}
		}
		return pt{a, c}
	}
	b := scene.New(0, 0, "")
	// 泳道与分支名
	for _, br := range bs {
		col := pick(pl.Git, br.lane)
		tc := pick(pl.GitText, br.lane)
		cc := float64(float64(br.lane) * gitLane)
		p0, p1 := xy(-10, cc), xy(maxA, cc)
		b.Add(&scene.Line{X1: p0[0], Y1: p0[1], X2: p1[0], Y2: p1[1], Stroke: th.Diagram.Line, SW: 1, Dash: []float64{2, 2}})
		tw := m.Width(br.name, fb)
		var rx, ry float64
		switch g.dir {
		case "LR":
			rx, ry = -20-tw-18, cc-labelH/2
		case "TB":
			rx, ry = cc-(tw+18)/2, -20-labelH
		default:
			rx, ry = cc-(tw+18)/2, maxA+20
		}
		b.Add(&scene.Rect{X: rx, Y: ry, W: tw + 18, H: labelH, R: 4, Fill: col, Stroke: col})
		b.Add(text(rx+(tw+18)/2, ry+labelH/2, br.name, 14, tc, "middle", "middle", false))
	}
	// 连线
	for _, cm := range g.commits {
		for pi, pid := range cm.parents {
			par := g.byID[pid]
			if par == nil {
				continue
			}
			ci := colorOf[cm.branch]
			mergeIn := (cm.kind == "MERGE" || cm.kind == "CHERRY") && pi > 0
			if mergeIn {
				ci = colorOf[par.branch]
			}
			col := pick(pl.Git, ci)
			var ptsAC []pt // (a, c)
			const r = 20.0
			switch {
			case par.c == cm.c:
				ptsAC = []pt{{par.a, par.c}, {cm.a, cm.c}}
			case mergeIn:
				// 先沿来源泳道走，再拐进目标提交
				ptsAC = []pt{{par.a, par.c}, {cm.a, par.c}, {cm.a, cm.c}}
			default:
				// 先离开父提交的泳道，再沿新泳道走到提交
				ptsAC = []pt{{par.a, par.c}, {par.a, cm.c}, {cm.a, cm.c}}
			}
			var scr []pt
			for _, q := range ptsAC {
				scr = append(scr, xy(q[0], q[1]))
			}
			b.Add(&scene.Path{D: roundedPolyline(scr, r), Stroke: col, SW: 8, Cap: "round", Join: "round"})
		}
	}
	// 提交圆点
	type lbl struct {
		cm *gCommit
		p  pt
	}
	var labels []lbl
	for _, cm := range g.commits {
		p := xy(cm.a, cm.c)
		ci := colorOf[cm.branch]
		col := pick(pl.Git, ci)
		kind := cm.kind
		if cm.custom != "" {
			kind = cm.custom
			if cm.kind == "MERGE" && cm.custom == "NORMAL" {
				kind = "MERGE"
			}
		}
		rows := []scene.TipRow{{Color: col, Label: "分支", Value: cm.branch}}
		if len(cm.tags) > 0 {
			rows = append(rows, scene.TipRow{Label: "标签", Value: strings.Join(cm.tags, "、")})
		}
		tip := b.AddTip(scene.Tip{Title: cm.id, Rows: rows})
		dark := scene.Mix(col, "#000000", 0.35)
		switch kind {
		case "HIGHLIGHT":
			b.Add(&scene.Rect{Base: scene.Base{Tip: tip}, X: p[0] - 10, Y: p[1] - 10, W: 20, H: 20, Fill: dark, Stroke: dark})
			b.Add(&scene.Rect{X: p[0] - 6, Y: p[1] - 6, W: 12, H: 12, Fill: col, Stroke: col})
		case "CHERRY":
			b.Add(&scene.Circle{Base: scene.Base{Tip: tip}, CX: p[0], CY: p[1], R: 10, Fill: col, Stroke: col})
			fg := "#ffffff"
			if th.Dark {
				fg = "#000000"
			}
			b.Add(&scene.Circle{CX: p[0] - 3, CY: p[1] + 2, R: 2.75, Fill: fg})
			b.Add(&scene.Circle{CX: p[0] + 3, CY: p[1] + 2, R: 2.75, Fill: fg})
			b.Add(&scene.Line{X1: p[0] + 3, Y1: p[1] + 1, X2: p[0], Y2: p[1] - 5, Stroke: fg, SW: 1})
			b.Add(&scene.Line{X1: p[0] - 3, Y1: p[1] + 1, X2: p[0], Y2: p[1] - 5, Stroke: fg, SW: 1})
		default:
			b.Add(&scene.Circle{Base: scene.Base{Tip: tip}, CX: p[0], CY: p[1], R: 10, Fill: col, Stroke: col, SW: 1})
			if kind == "MERGE" {
				b.Add(&scene.Circle{CX: p[0], CY: p[1], R: 6, Fill: th.Bg, Stroke: col, SW: 1})
			}
			if kind == "REVERSE" {
				d := scene.P().M(p[0]-5, p[1]-5).L(p[0]+5, p[1]+5).M(p[0]-5, p[1]+5).L(p[0]+5, p[1]-5).D
				b.Add(&scene.Path{D: d, Stroke: dark, SW: 3, Cap: "round"})
			}
		}
		labels = append(labels, lbl{cm, p})
	}
	// 提交号与标签；LR 时标签横向放不下就往上叠一层，避免压到相邻提交的标签
	occ := map[int][][2]float64{}
	free := func(level int, a, e float64) bool {
		for _, sp := range occ[level] {
			if sp[1] > a-4 && sp[0] < e+4 {
				return false
			}
		}
		return true
	}
	for _, l := range labels {
		cm, p := l.cm, l.p
		if cm.kind != "CHERRY" && (cm.kind != "MERGE" || cm.customID) {
			tw := m.Width(cm.id, fl)
			if horiz {
				// 斜 45° 挂在提交左下方
				ex, ey := p[0]+2, p[1]+16
				b.Add(&scene.Path{D: rotRect(ex-tw-3, ey-6.5, tw+6, 13, ex, ey, -45), Fill: scene.Alpha(pl.CommitLabelBg, 0.7)})
				b.Add(&scene.Text{X: ex, Y: ey, S: cm.id, Size: 10, Color: pl.CommitText, Anchor: "end", Baseline: "middle", Rot: -45})
			} else {
				x := p[0] - 16
				b.Add(&scene.Rect{X: x - tw - 3, Y: p[1] - 7.5, W: tw + 6, H: 15, Fill: scene.Alpha(pl.CommitLabelBg, 0.7)})
				b.Add(&scene.Text{X: x, Y: p[1], S: cm.id, Size: 10, Color: pl.CommitText, Anchor: "end", Baseline: "middle"})
			}
		}
		level := 0
		for k, tag := range cm.tags {
			if !horiz {
				drawGitTag(b, c, tag, p, k, horiz, pl)
				continue
			}
			tw := m.Width(tag, fl)
			a, e := p[0]-tw/2-12, p[0]+tw/2+4
			for !free(level, a, e) {
				level++
			}
			occ[level] = append(occ[level], [2]float64{a, e})
			drawGitTag(b, c, tag, p, level, horiz, pl)
			level++
		}
	}
	// 包围盒：遍历所有元素的大致范围
	x0, y0, x1, y1 := bounds(b.Items, m)
	g2 := &scene.Group{Items: b.Items, TX: -x0, TY: -y0}
	return c.finish([]scene.Item{g2}, x1-x0, y1-y0, b.Tips)
}

// drawGitTag 在提交上方（LR）或右侧（TB/BT）画第 k 个标签：带孔的箭头形底板加文字。
func drawGitTag(b *scene.Scene, c *ctx, tag string, p pt, k int, horiz bool, pl *palette) {
	m := c.th.M
	tw := m.Width(tag, scene.Font{Size: 10})
	h := m.LineH(10)
	if horiz {
		cy := p[1] - 22 - float64(float64(k)*20)
		x0, x1 := p[0]-tw/2-4, p[0]+tw/2+4
		poly := []pt{{x0 - 8, cy}, {x0, cy - h/2 - 2}, {x1, cy - h/2 - 2}, {x1, cy + h/2 + 2}, {x0, cy + h/2 + 2}}
		b.Add(&scene.Path{D: scene.P().Poly(poly, true).D, Fill: pl.TagFill, Stroke: pl.TagStroke, SW: 1, Join: "round"})
		b.Add(&scene.Circle{CX: x0 - 3, CY: cy, R: 1.5, Fill: pl.TagTx})
		b.Add(&scene.Text{X: p[0], Y: cy, S: tag, Size: 10, Color: pl.TagTx, Anchor: "middle", Baseline: "middle"})
		return
	}
	cy := p[1] + float64(float64(k)*20)
	x0 := p[0] + 22
	poly := []pt{{x0 - 8, cy}, {x0, cy - h/2 - 2}, {x0 + tw + 8, cy - h/2 - 2}, {x0 + tw + 8, cy + h/2 + 2}, {x0, cy + h/2 + 2}}
	b.Add(&scene.Path{D: scene.P().Poly(poly, true).D, Fill: pl.TagFill, Stroke: pl.TagStroke, SW: 1, Join: "round"})
	b.Add(&scene.Circle{CX: x0 - 3, CY: cy, R: 1.5, Fill: pl.TagTx})
	b.Add(&scene.Text{X: x0 + 4, Y: cy, S: tag, Size: 10, Color: pl.TagTx, Baseline: "middle"})
}

// roundedPolyline 直角折线，拐角处用半径 r 的圆弧过渡。
func roundedPolyline(p []pt, r float64) []scene.Seg {
	b := scene.P().M(p[0][0], p[0][1])
	for i := 1; i < len(p)-1; i++ {
		a, c, e := p[i-1], p[i], p[i+1]
		l1 := fmath.Hypot(c[0]-a[0], c[1]-a[1])
		l2 := fmath.Hypot(e[0]-c[0], e[1]-c[1])
		rr := math.Min(r, math.Min(l1, l2)/2)
		if rr < 0.5 {
			b.L(c[0], c[1])
			continue
		}
		u1x, u1y := (c[0]-a[0])/l1, (c[1]-a[1])/l1
		u2x, u2y := (e[0]-c[0])/l2, (e[1]-c[1])/l2
		s := pt{c[0] - float64(u1x*rr), c[1] - float64(u1y*rr)}
		t := pt{c[0] + float64(u2x*rr), c[1] + float64(u2y*rr)}
		k := float64(0.5523 * rr)
		b.L(s[0], s[1]).C(s[0]+float64(u1x*k), s[1]+float64(u1y*k), t[0]-float64(u2x*k), t[1]-float64(u2y*k), t[0], t[1])
	}
	last := p[len(p)-1]
	b.L(last[0], last[1])
	return b.D
}

// rotRect 把矩形 (x, y, w, h) 绕 (cx, cy) 旋转 deg 度（顺时针为正）后的闭合路径。
func rotRect(x, y, w, h, cx, cy, deg float64) []scene.Seg {
	a := float64(deg*math.Pi) / 180
	cs, sn := fmath.Cos(a), fmath.Sin(a)
	rot := func(px, py float64) pt {
		dx, dy := px-cx, py-cy
		return pt{cx + float64(dx*cs) - float64(dy*sn), cy + float64(dx*sn) + float64(dy*cs)}
	}
	return scene.P().Poly([]pt{rot(x, y), rot(x+w, y), rot(x+w, y+h), rot(x, y+h)}, true).D
}

// bounds 估算一组元素的包围盒（文字按度量估算，旋转的文字按旋转后的框）。
func bounds(items []scene.Item, m *scene.Metrics) (float64, float64, float64, float64) {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	add := func(ax, ay, bx, by float64) {
		x0, y0 = math.Min(x0, ax), math.Min(y0, ay)
		x1, y1 = math.Max(x1, bx), math.Max(y1, by)
	}
	scene.Walk(items, func(it scene.Item) bool {
		switch v := it.(type) {
		case *scene.Rect:
			hw := v.SW / 2
			add(v.X-hw, v.Y-hw, v.X+v.W+hw, v.Y+v.H+hw)
		case *scene.Circle:
			r := v.R + v.SW/2
			add(v.CX-r, v.CY-r, v.CX+r, v.CY+r)
		case *scene.Line:
			hw := math.Max(v.SW, 1) / 2
			add(math.Min(v.X1, v.X2)-hw, math.Min(v.Y1, v.Y2)-hw, math.Max(v.X1, v.X2)+hw, math.Max(v.Y1, v.Y2)+hw)
		case *scene.Path:
			if ax, ay, bx, by, ok := scene.Bounds(v.D); ok {
				hw := math.Max(v.SW, 1) / 2
				add(ax-hw, ay-hw, bx+hw, by+hw)
			}
		case *scene.Text:
			tx, ty, tw, tht := m.TextBox(v)
			if v.Rot != 0 {
				a := float64(v.Rot*math.Pi) / 180
				cs, sn := fmath.Cos(a), fmath.Sin(a)
				for _, q := range []pt{{tx, ty}, {tx + tw, ty}, {tx, ty + tht}, {tx + tw, ty + tht}} {
					dx, dy := q[0]-v.X, q[1]-v.Y
					px, py := v.X+float64(dx*cs)-float64(dy*sn), v.Y+float64(dx*sn)+float64(dy*cs)
					add(px, py, px, py)
				}
			} else {
				add(tx, ty, tx+tw, ty+tht)
			}
		}
		return true
	})
	if math.IsInf(x0, 0) {
		return 0, 0, 0, 0
	}
	return x0, y0, x1, y1
}
