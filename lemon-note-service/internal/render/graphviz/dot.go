package graphviz

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/layout"
)

// 分层图（实节点加长边的虚拟点）估计超过这个规模时 dot 改用 fastLayered：layout 包的交叉最小化与坐标分配
// 大约按规模的三次方增长，800 左右约 0.5 秒。
const dotFastLimit = 800

// layoutDot 是 dot 引擎：layout 包的分层布局，子图框、rank 约束、连线文字放在线旁。
func (r *renderer) layoutDot() {
	if len(r.nodes)+len(r.edges) > 2*dotFastLimit || r.layeredSize() > dotFastLimit {
		r.fastMode = true
		r.fastLayered()
		return
	}
	nodeID := func(gn *gnode) string { return "n" + strconv.Itoa(gn.idx) }
	clID := map[*gcluster]string{}
	for i, c := range r.clusters {
		clID[c] = "c" + strconv.Itoa(i)
	}
	g := &layout.Graph{Dir: r.rankdir, EdgeSep: 10, ClusterPad: 8}
	g.NodeSep = float64(math.Max(0.02, num(r.root["nodesep"], 0.25)) * inch)
	rs := strings.TrimSpace(strings.Replace(plainValue(r.root["ranksep"]), "equally", "", 1))
	g.RankSep = float64(math.Max(0.02, num(rs, 0.5)) * inch)
	horiz := r.rankdir == "LR" || r.rankdir == "RL"
	for _, c := range r.clusters {
		// layout 包把子图标题放在框的上边：labelloc=b 也画在上边
		c.labelLoc = 't'
		lc := layout.Cluster{ID: clID[c]}
		if c.parent != nil {
			lc.Parent = clID[c.parent]
		}
		if c.label != nil {
			lc.LabelW, lc.LabelH = c.label.w+16, c.label.h+4
		}
		g.Clusters = append(g.Clusters, lc)
	}
	for _, gn := range r.nodes {
		ln := layout.Node{ID: nodeID(gn), W: gn.w, H: gn.h}
		if gn.cluster != nil {
			ln.Cluster = clID[gn.cluster]
		}
		// xlabel 放在左上角外侧：给节点留出位置
		if gn.xlabel != nil {
			ln.W += float64(2 * gn.xlabel.w)
			ln.H += float64(2 * gn.xlabel.h)
		}
		g.Nodes = append(g.Nodes, ln)
	}
	rc := &layout.RankConstraints{Free: make([]bool, len(r.edges))}
	for i, ge := range r.edges {
		le := layout.Edge{From: nodeID(ge.t), To: nodeID(ge.h), MinLen: max(1, ge.minlen), Weight: ge.weight}
		if ge.weight == 0 {
			le.Weight = 0.01
		}
		if ge.label != nil {
			// 文字放在连线一侧：层内方向留两倍宽
			if horiz {
				le.LabelW, le.LabelH = ge.label.w+4, float64(2*ge.label.h)+8
			} else {
				le.LabelW, le.LabelH = float64(2*ge.label.w)+8, ge.label.h+4
			}
		}
		rc.Free[i] = !ge.constraint
		g.Edges = append(g.Edges, le)
	}
	// rank 约束：非根子图写了 rank=
	for _, s := range r.g.subs {
		kind := strings.ToLower(plainValue(s.attr["rank"]))
		if kind == "" || len(s.members) == 0 {
			continue
		}
		// 根图的 rank 对 dot 无意义，子图从根图继承来的同样不算
		if rv, ok := r.root["rank"]; ok && rv == s.attr["rank"] {
			continue
		}
		var ids []string
		for _, n := range s.members {
			ids = append(ids, nodeID(r.byName[n.name]))
		}
		switch kind {
		case "same":
			rc.Same = append(rc.Same, ids)
		case "min":
			rc.Min = append(rc.Min, ids...)
		case "source":
			rc.Source = append(rc.Source, ids...)
		case "max":
			rc.Max = append(rc.Max, ids...)
		case "sink":
			rc.Sink = append(rc.Sink, ids...)
		}
	}
	res := layout.LayoutRanked(g, rc)
	for _, gn := range r.nodes {
		rc, ok := res.Nodes[nodeID(gn)]
		if !ok {
			continue
		}
		gn.x, gn.y = rc.CX(), rc.CY()
	}
	for _, c := range r.clusters {
		if rc, ok := res.Clusters[clID[c]]; ok {
			c.x, c.y, c.w, c.h = rc.X, rc.Y, rc.W, rc.H
		}
	}
	curved := r.splines == "spline" || r.splines == "curved" || r.splines == "compound"
	for i, ge := range r.edges {
		route := res.Edges[i]
		if len(route.Points) < 2 {
			ge.pts = []pt{{ge.t.x, ge.t.y}, {ge.h.x, ge.h.y}}
		} else {
			ge.pts = append([]pt(nil), route.Points...)
		}
		ge.loop = route.Loop
		ge.curved = curved || route.Loop
		switch r.splines {
		case "line":
			if !ge.loop {
				ge.pts = []pt{ge.pts[0], ge.pts[len(ge.pts)-1]}
			}
		case "ortho":
			if !ge.loop {
				ge.pts = orthogonalize(ge.pts, horiz)
				ge.ortho = true
			}
		}
		if route.HasLabel && ge.label != nil {
			ge.labelPos, ge.hasLabelPos = route.Label, true
		}
		if route.Loop && ge.label != nil {
			ge.labelPos, ge.hasLabelPos = loopLabelPos(ge), true
		}
	}
	r.bendFlat()
}

// orthogonalize 把折线改成横平竖直：每段先沿层间方向走到中间，再横向，再继续。
func orthogonalize(p []pt, horiz bool) []pt {
	if len(p) < 2 {
		return p
	}
	// 先去掉中间点，只按起止点走三段
	a, b := p[0], p[len(p)-1]
	if math.Abs(a[0]-b[0]) < 0.5 || math.Abs(a[1]-b[1]) < 0.5 {
		return []pt{a, b}
	}
	if horiz {
		mx := (a[0] + b[0]) / 2
		return []pt{a, {mx, a[1]}, {mx, b[1]}, b}
	}
	my := (a[1] + b[1]) / 2
	return []pt{a, {a[0], my}, {b[0], my}, b}
}

// bendFlat 同层连线如果穿过别的节点，或几条连线重合（重边），把它们弯开。
func (r *renderer) bendFlat() {
	type key struct{ a, b int }
	groups := map[key][]*gedge{}
	var order []key
	for _, ge := range r.edges {
		if ge.loop || len(ge.pts) != 2 {
			continue
		}
		a, b := ge.t.idx, ge.h.idx
		if a > b {
			a, b = b, a
		}
		k := key{a, b}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], ge)
	}
	for _, k := range order {
		es := groups[k]
		for i, ge := range es {
			a, b := ge.pts[0], ge.pts[1]
			off := float64(i) - float64(len(es)-1)/2
			blocked := r.segmentHitsNode(a, b, ge.t, ge.h)
			if off == 0 && !blocked {
				continue
			}
			l := fmath.Hypot(b[0]-a[0], b[1]-a[1])
			if l < 1e-6 {
				continue
			}
			// 法向统一按 a→b（编号小的到大的）取，避免方向相反的两条弯到同一侧
			na, nb := a, b
			if ge.t.idx > ge.h.idx {
				na, nb = b, a
			}
			nx, ny := -(nb[1]-na[1])/l, (nb[0]-na[0])/l
			amt := float64(off * 30)
			if blocked {
				// 绕开中间的节点：往上（或往左）弯，距离按挡路节点的尺寸
				h := r.blockDepth(a, b, ge.t, ge.h)
				if ny > 0 || (ny == 0 && nx > 0) {
					nx, ny = -nx, -ny
				}
				amt = h + 18 + float64(math.Abs(off)*30)
			}
			m := pt{(a[0]+b[0])/2 + float64(nx*amt), (a[1]+b[1])/2 + float64(ny*amt)}
			ge.pts = []pt{a, m, b}
			ge.curved = true
			if ge.hasLabelPos {
				ge.labelPos = pt{(a[0]+b[0])/2 + float64(float64(nx*amt)*0.75), (a[1]+b[1])/2 + float64(float64(ny*amt)*0.75)}
			}
		}
	}
}

func (r *renderer) segmentHitsNode(a, b pt, skip1, skip2 *gnode) bool {
	return r.blockDepth(a, b, skip1, skip2) > 0
}

// blockDepth 线段 ab 穿过的节点（不含两端）在法向上的最大半高；没有返回 0。
func (r *renderer) blockDepth(a, b pt, skip1, skip2 *gnode) float64 {
	depth := 0.0
	if len(r.nodes) > 400 {
		return 0
	}
	for _, gn := range r.nodes {
		if gn == skip1 || gn == skip2 || gn.st.invis {
			continue
		}
		if segRect(a, b, gn.x-gn.w/2-2, gn.y-gn.h/2-2, gn.w+4, gn.h+4) {
			depth = math.Max(depth, math.Max(gn.h, gn.w)/2)
		}
	}
	return depth
}

// segRect 线段是否与矩形相交（Liang–Barsky）。
func segRect(a, b pt, x, y, w, h float64) bool {
	t0, t1 := 0.0, 1.0
	dx, dy := b[0]-a[0], b[1]-a[1]
	clip := func(p, q float64) bool {
		if p == 0 {
			return q >= 0
		}
		t := q / p
		if p < 0 {
			if t > t1 {
				return false
			}
			if t > t0 {
				t0 = t
			}
		} else {
			if t < t0 {
				return false
			}
			if t < t1 {
				t1 = t
			}
		}
		return true
	}
	return clip(-dx, a[0]-x) && clip(dx, x+w-a[0]) && clip(-dy, a[1]-y) && clip(dy, y+h-a[1])
}

// layeredSize 粗估分层图的规模：实节点数加上长边要插的虚拟点数（按深度优先去环后的最长路分层估算，偏大）。
func (r *renderer) layeredSize() int {
	n := len(r.nodes)
	out := make([][]int, n)
	for _, ge := range r.edges {
		if ge.t != ge.h && ge.constraint {
			out[ge.t.idx] = append(out[ge.t.idx], ge.h.idx)
		}
	}
	// 去环：深度优先，回边丢掉
	state := make([]uint8, n)
	type frame struct{ v, i int }
	var keep [][2]int
	for s := 0; s < n; s++ {
		if state[s] != 0 {
			continue
		}
		state[s] = 1
		stack := []frame{{s, 0}}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if f.i < len(out[f.v]) {
				w := out[f.v][f.i]
				f.i++
				switch state[w] {
				case 0:
					state[w] = 1
					keep = append(keep, [2]int{f.v, w})
					stack = append(stack, frame{w, 0})
				case 2:
					keep = append(keep, [2]int{f.v, w})
				}
				continue
			}
			state[f.v] = 2
			stack = stack[:len(stack)-1]
		}
	}
	indeg := make([]int, n)
	adj := make([][]int, n)
	for _, e := range keep {
		indeg[e[1]]++
		adj[e[0]] = append(adj[e[0]], e[1])
	}
	rank := make([]int, n)
	q := []int{}
	for v := 0; v < n; v++ {
		if indeg[v] == 0 {
			q = append(q, v)
		}
	}
	for k := 0; k < len(q); k++ {
		u := q[k]
		for _, w := range adj[u] {
			rank[w] = max(rank[w], rank[u]+1)
			if indeg[w]--; indeg[w] == 0 {
				q = append(q, w)
			}
		}
	}
	total := n
	for _, ge := range r.edges {
		d := rank[ge.t.idx] - rank[ge.h.idx]
		if d < 0 {
			d = -d
		}
		if d > 1 {
			total += d - 1
		}
	}
	return total
}

// loopLabelPos 自环文字放在环的外侧：从节点中心朝环的中点方向，越过环最远处再留 4。
func loopLabelPos(ge *gedge) pt {
	gn := ge.t
	n := len(ge.pts)
	var mx, my float64
	for _, p := range ge.pts[1 : n-1] {
		mx += p[0]
		my += p[1]
	}
	mx /= float64(n - 2)
	my /= float64(n - 2)
	ux, uy := unit(pt{gn.x, gn.y}, pt{mx, my})
	far := 0.0
	for _, p := range ge.pts {
		far = math.Max(far, float64((p[0]-gn.x)*ux)+float64((p[1]-gn.y)*uy))
	}
	ext := float64(math.Abs(ux)*ge.label.w)/2 + float64(math.Abs(uy)*ge.label.h)/2
	return pt{gn.x + float64(ux*(far+4+ext)), gn.y + float64(uy*(far+4+ext))}
}
