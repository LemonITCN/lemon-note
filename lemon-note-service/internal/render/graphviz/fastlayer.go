package graphviz

import (
	"math"
	"sort"
	"strings"
)

// fastLayered 是大图（上千节点）用的简化分层布局，时间接近线性：
// 深度优先去环 → 最长路分层（rank=same 合并、constraint=false 不参与）→ 长边插虚拟点 →
// 重心法排序（上下各 4 遍）→ 每层按邻居均值做保序回归定横坐标。子图只画成员的包围框（不保证不与别的节点相交）。
func (r *renderer) fastLayered() {
	n := len(r.nodes)
	horiz := r.rankdir == "LR" || r.rankdir == "RL"
	nodesep := float64(math.Max(0.02, num(r.root["nodesep"], 0.25)) * inch)
	rs := strings.TrimSpace(strings.Replace(plainValue(r.root["ranksep"]), "equally", "", 1))
	ranksep := float64(math.Max(0.02, num(rs, 0.5)) * inch)
	// 内部方向的宽（层内）与高（层间）
	iw := make([]float64, n)
	ih := make([]float64, n)
	for i, gn := range r.nodes {
		w, h := gn.w, gn.h
		if horiz {
			w, h = h, w
		}
		iw[i], ih[i] = w, h
	}
	// 同层合并
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	for _, s := range r.g.subs {
		if strings.ToLower(plainValue(s.attr["rank"])) != "same" || len(s.members) < 2 {
			continue
		}
		a := r.byName[s.members[0].name].idx
		for _, m := range s.members[1:] {
			b := r.byName[m.name].idx
			ra, rb := find(a), find(b)
			if ra != rb {
				parent[rb] = ra
			}
		}
	}
	// 分层用的边（代表点之间）
	type fe struct{ u, v, minlen int }
	out := make([][]fe, n)
	for _, ge := range r.edges {
		if !ge.constraint {
			continue
		}
		u, v := find(ge.t.idx), find(ge.h.idx)
		if u == v {
			continue
		}
		out[u] = append(out[u], fe{u, v, max(1, ge.minlen)})
	}
	// 去环：迭代深度优先，回边反向
	state := make([]uint8, n)
	var es []fe
	type frame struct{ v, i int }
	for s := 0; s < n; s++ {
		if find(s) != s || state[s] != 0 {
			continue
		}
		state[s] = 1
		stack := []frame{{s, 0}}
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			if f.i < len(out[f.v]) {
				e := out[f.v][f.i]
				f.i++
				switch state[e.v] {
				case 1:
					es = append(es, fe{e.v, e.u, e.minlen})
				case 0:
					es = append(es, e)
					state[e.v] = 1
					stack = append(stack, frame{e.v, 0})
				default:
					es = append(es, e)
				}
				continue
			}
			state[f.v] = 2
			stack = stack[:len(stack)-1]
		}
	}
	// 最长路分层
	indeg := make([]int, n)
	adjOut := make([][]fe, n)
	for _, e := range es {
		indeg[e.v]++
		adjOut[e.u] = append(adjOut[e.u], e)
	}
	rank := make([]int, n)
	queue := []int{}
	for v := 0; v < n; v++ {
		if find(v) == v && indeg[v] == 0 {
			queue = append(queue, v)
		}
	}
	for k := 0; k < len(queue); k++ {
		u := queue[k]
		for _, e := range adjOut[u] {
			rank[e.v] = max(rank[e.v], rank[u]+e.minlen)
			indeg[e.v]--
			if indeg[e.v] == 0 {
				queue = append(queue, e.v)
			}
		}
	}
	// 没有入边的点往下拉到紧贴后继（让源点不都堆在第一层）
	for k := len(queue) - 1; k >= 0; k-- {
		u := queue[k]
		if len(adjOut[u]) == 0 {
			continue
		}
		hasIn := false
		for _, e := range es {
			if e.v == u {
				hasIn = true
				break
			}
		}
		if hasIn {
			continue
		}
		m := math.MaxInt
		for _, e := range adjOut[u] {
			m = min(m, rank[e.v]-e.minlen)
		}
		if m > rank[u] {
			rank[u] = m
		}
	}
	for v := 0; v < n; v++ {
		rank[v] = rank[find(v)]
	}
	maxR := 0
	for _, x := range rank {
		maxR = max(maxR, x)
	}
	// 分层图：实节点 0..n-1，之后是虚拟点
	type lnode struct {
		rank int
		w, h float64
	}
	ln := make([]lnode, n)
	for v := 0; v < n; v++ {
		ln[v] = lnode{rank[v], iw[v], ih[v]}
	}
	up := make([][]int, n)   // 上一层的邻居
	down := make([][]int, n) // 下一层的邻居
	chains := make([][]int, len(r.edges))
	addLink := func(a, b int) {
		down[a] = append(down[a], b)
		up[b] = append(up[b], a)
	}
	for i, ge := range r.edges {
		a, b := ge.t.idx, ge.h.idx
		if a == b {
			continue
		}
		rev := false
		if rank[a] > rank[b] {
			a, b = b, a
			rev = true
		}
		chain := []int{a}
		prev := a
		for k := rank[a] + 1; k < rank[b]; k++ {
			ln = append(ln, lnode{k, 2, 0})
			up = append(up, nil)
			down = append(down, nil)
			d := len(ln) - 1
			addLink(prev, d)
			chain = append(chain, d)
			prev = d
		}
		if rank[a] != rank[b] {
			addLink(prev, b)
		}
		chain = append(chain, b)
		if rev {
			for x, y := 0, len(chain)-1; x < y; x, y = x+1, y-1 {
				chain[x], chain[y] = chain[y], chain[x]
			}
		}
		chains[i] = chain
	}
	total := len(ln)
	layers := make([][]int, maxR+1)
	// 初始顺序：按 BFS（从各层第一个出现的点开始）
	seen := make([]bool, total)
	var bfs []int
	for v := 0; v < total; v++ {
		if seen[v] {
			continue
		}
		seen[v] = true
		q := []int{v}
		for k := 0; k < len(q); k++ {
			x := q[k]
			bfs = append(bfs, x)
			for _, y := range down[x] {
				if !seen[y] {
					seen[y] = true
					q = append(q, y)
				}
			}
			for _, y := range up[x] {
				if !seen[y] {
					seen[y] = true
					q = append(q, y)
				}
			}
		}
	}
	for _, v := range bfs {
		layers[ln[v].rank] = append(layers[ln[v].rank], v)
	}
	pos := make([]float64, total)
	setPos := func() {
		for _, l := range layers {
			for i, v := range l {
				pos[v] = float64(i)
			}
		}
	}
	setPos()
	bary := make([]float64, total)
	for sweep := 0; sweep < 8; sweep++ {
		downward := sweep%2 == 0
		for k := 0; k <= maxR; k++ {
			r0 := k
			if !downward {
				r0 = maxR - k
			}
			l := layers[r0]
			for _, v := range l {
				nb := up[v]
				if !downward {
					nb = down[v]
				}
				if len(nb) == 0 {
					bary[v] = pos[v]
					continue
				}
				s := 0.0
				for _, w := range nb {
					s += pos[w]
				}
				bary[v] = s / float64(len(nb))
			}
			sort.SliceStable(l, func(a, b int) bool { return bary[l[a]] < bary[l[b]] })
			for i, v := range l {
				pos[v] = float64(i)
			}
		}
	}
	// 横坐标：先紧排，再按邻居均值做保序回归
	x := make([]float64, total)
	for _, l := range layers {
		xx := 0.0
		for i, v := range l {
			if i > 0 {
				xx += (ln[l[i-1]].w+ln[v].w)/2 + nodesep
			}
			x[v] = xx
		}
	}
	gapOf := func(a, b int) float64 { return (ln[a].w+ln[b].w)/2 + nodesep }
	for it := 0; it < 6; it++ {
		downward := it%2 == 0
		for k := 0; k <= maxR; k++ {
			r0 := k
			if !downward {
				r0 = maxR - k
			}
			l := layers[r0]
			if len(l) == 0 {
				continue
			}
			want := make([]float64, len(l))
			for i, v := range l {
				nb := append(append([]int(nil), up[v]...), down[v]...)
				if len(nb) == 0 {
					want[i] = x[v]
					continue
				}
				s := 0.0
				for _, w := range nb {
					s += x[w]
				}
				want[i] = s / float64(len(nb))
			}
			// 保序回归：y_i = x_i - c_i，c_i 为前缀最小间距和；要求 y 不减
			c := make([]float64, len(l))
			for i := 1; i < len(l); i++ {
				c[i] = c[i-1] + gapOf(l[i-1], l[i])
			}
			type block struct {
				sum   float64
				cnt   int
				start int
			}
			var st []block
			for i := range l {
				st = append(st, block{want[i] - c[i], 1, i})
				for len(st) > 1 {
					a, b := st[len(st)-2], st[len(st)-1]
					if a.sum/float64(a.cnt) <= b.sum/float64(b.cnt) {
						break
					}
					st = st[:len(st)-2]
					st = append(st, block{a.sum + b.sum, a.cnt + b.cnt, a.start})
				}
			}
			for bi, b := range st {
				end := len(l)
				if bi+1 < len(st) {
					end = st[bi+1].start
				}
				m := b.sum / float64(b.cnt)
				for i := b.start; i < end; i++ {
					x[l[i]] = m + c[i]
				}
			}
		}
	}
	// 纵坐标
	ys := make([]float64, maxR+1)
	hmax := make([]float64, maxR+1)
	for v := 0; v < total; v++ {
		hmax[ln[v].rank] = math.Max(hmax[ln[v].rank], ln[v].h)
	}
	yy := 0.0
	for k := 0; k <= maxR; k++ {
		if k > 0 {
			yy += hmax[k-1]/2 + ranksep + hmax[k]/2
		}
		ys[k] = yy
	}
	// 变换到屏幕方向
	ext := ys[maxR]
	tp := func(px, py float64) pt {
		switch r.rankdir {
		case "BT":
			return pt{px, ext - py}
		case "LR":
			return pt{py, px}
		case "RL":
			return pt{ext - py, px}
		}
		return pt{px, py}
	}
	for v := 0; v < n; v++ {
		p := tp(x[v], ys[rank[v]])
		r.nodes[v].x, r.nodes[v].y = p[0], p[1]
	}
	loops := map[int]int{}
	curved := r.splines == "spline" || r.splines == "curved"
	for i, ge := range r.edges {
		ge.hasLabelPos = false
		if ge.t == ge.h {
			k := loops[ge.t.idx]
			loops[ge.t.idx]++
			r.loopRoute(ge, k)
			continue
		}
		var pts []pt
		for _, v := range chains[i] {
			pts = append(pts, tp(x[v], ys[ln[v].rank]))
		}
		ge.pts = pts
		ge.curved = curved && len(pts) > 2
		if r.splines == "line" {
			ge.pts = []pt{pts[0], pts[len(pts)-1]}
		}
		if r.splines == "ortho" {
			ge.pts = orthogonalize(pts, horiz)
		}
	}
	r.spreadMulti()
	r.clusterBoxes()
}

// clusterBoxes 按成员节点的包围盒给子图定框（内层先算，外层包住内层），留 8 的边距与标题高度。
func (r *renderer) clusterBoxes() {
	order := append([]*gcluster(nil), r.clusters...)
	sort.SliceStable(order, func(a, b int) bool { return order[a].depth > order[b].depth })
	boxes := map[*gcluster]*bbox{}
	for _, c := range order {
		b := newBBox()
		boxes[c] = &b
	}
	for _, gn := range r.nodes {
		for c := gn.cluster; c != nil; c = c.parent {
			boxes[c].add(gn.x-gn.w/2, gn.y-gn.h/2, gn.x+gn.w/2, gn.y+gn.h/2)
		}
	}
	for _, c := range order {
		b := boxes[c]
		if b.empty() {
			continue
		}
		top, bot := 8.0, 8.0
		if c.label != nil {
			if c.labelLoc == 'b' {
				bot += c.label.h + 4
			} else {
				top += c.label.h + 4
			}
		}
		c.x, c.y = b.x0-8, b.y0-top
		c.w, c.h = b.x1-b.x0+16, b.y1-b.y0+top+bot
		if c.label != nil && c.w < c.label.w+16 {
			c.x -= (c.label.w + 16 - c.w) / 2
			c.w = c.label.w + 16
		}
		if c.parent != nil {
			boxes[c.parent].add(c.x, c.y, c.x+c.w, c.y+c.h)
		}
	}
}
