package graphviz

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
)

// fdp：Fruchterman–Reingold 力导向，带子图框。子图自底向上排：先排子图内部（子图里的节点与下一层子图），
// 排好后整体当成一个大节点参与上一层的排版。初值用 Pivot MDS（结果确定），斥力按网格只算近邻（大图也快）。

type fdpItem struct {
	node    *gnode    // 节点
	cl      *gcluster // 或子图
	w, h    float64
	x, y    float64
	members []*gnode // 子图里的全部节点（相对子图中心的位置在 rel 里）
	rel     [][2]float64
	pinned  bool
}

func (r *renderer) layoutFdp() {
	// 每个子图（与根）直接包含的节点与子图
	kids := map[*gcluster][]*gcluster{}
	direct := map[*gcluster][]*gnode{}
	for _, c := range r.clusters {
		kids[c.parent] = append(kids[c.parent], c)
	}
	for _, gn := range r.nodes {
		direct[gn.cluster] = append(direct[gn.cluster], gn)
	}
	// 节点 → 各层的祖先子图
	var place func(c *gcluster) *fdpItem
	place = func(c *gcluster) *fdpItem {
		var items []*fdpItem
		owner := map[*gnode]int{} // 节点属于本层的哪一项
		for _, gn := range direct[c] {
			w, h := gn.w, gn.h
			if gn.xlabel != nil {
				w += float64(2 * gn.xlabel.w)
				h += float64(2 * gn.xlabel.h)
			}
			owner[gn] = len(items)
			items = append(items, &fdpItem{node: gn, w: w, h: h, members: []*gnode{gn}, rel: [][2]float64{{0, 0}}, pinned: gn.pinned})
		}
		for _, k := range kids[c] {
			it := place(k)
			for _, m := range it.members {
				owner[m] = len(items)
			}
			items = append(items, it)
		}
		// 本层的连线
		type ek struct{ a, b int }
		seen := map[ek]bool{}
		var es []fdpEdge
		for _, ge := range r.edges {
			a, ok1 := owner[ge.t]
			b, ok2 := owner[ge.h]
			if !ok1 || !ok2 || a == b {
				continue
			}
			k := ek{min(a, b), max(a, b)}
			if seen[k] {
				continue
			}
			seen[k] = true
			l := ge.length
			if ge.label != nil {
				l += math.Max(ge.label.w, ge.label.h)
			}
			es = append(es, fdpEdge{k.a, k.b, l})
		}
		r.frLayout(items, es)
		// 合成：本层的包围盒
		self := &fdpItem{cl: c}
		box := newBBox()
		for _, it := range items {
			box.add(it.x-it.w/2, it.y-it.h/2, it.x+it.w/2, it.y+it.h/2)
		}
		if box.empty() {
			box = bbox{-27, -18, 27, 18}
		}
		padTop, padS := 8.0, 8.0
		if c != nil && c.label != nil {
			padTop += c.label.h + 4
			if need := c.label.w + 16 - (box.x1 - box.x0 + float64(2*padS)); need > 0 {
				box.x0 -= need / 2
				box.x1 += need / 2
			}
		}
		if c == nil {
			padTop, padS = 0, 0
		}
		cx := (box.x0 + box.x1) / 2
		cy := (box.y0 - padTop + box.y1 + padS) / 2
		self.w = box.x1 - box.x0 + float64(2*padS)
		self.h = box.y1 - box.y0 + padTop + padS
		for _, it := range items {
			for k, m := range it.members {
				self.members = append(self.members, m)
				self.rel = append(self.rel, [2]float64{it.x + it.rel[k][0] - cx, it.y + it.rel[k][1] - cy})
			}
			if it.cl != nil {
				// 子图框相对本层中心
				it.cl.x, it.cl.y = it.x-it.w/2-cx, it.y-it.h/2-cy
				it.cl.w, it.cl.h = it.w, it.h
				r.shiftClusterKids(it.cl, kids, it.x-cx, it.y-cy)
			}
		}
		return self
	}
	root := place(nil)
	for k, m := range root.members {
		m.x, m.y = root.rel[k][0], root.rel[k][1]
	}
	r.straightEdges()
}

// shiftClusterKids 子图里更深的子图框原本相对子图中心，这里加上子图中心的偏移，最终都相对根。
func (r *renderer) shiftClusterKids(c *gcluster, kids map[*gcluster][]*gcluster, dx, dy float64) {
	for _, k := range kids[c] {
		k.x += dx
		k.y += dy
		r.shiftClusterKids(k, kids, dx, dy)
	}
}

type fdpEdge struct {
	a, b int
	l    float64
}

// frLayout 对一层的项目做力导向排版，结果写回 items 的 x、y（中心在原点附近）。
func (r *renderer) frLayout(items []*fdpItem, es []fdpEdge) {
	n := len(items)
	if n == 0 {
		return
	}
	if n == 1 {
		items[0].x, items[0].y = 0, 0
		return
	}
	// 不连通的部分各自排，再按行拼放（同 Graphviz 的 pack）
	if comps := itemComponents(n, es); len(comps) > 1 {
		r.frComponents(items, es, comps)
		return
	}
	K := float64(num(r.root["K"], 0.3) * inch)
	if K <= 0 {
		K = 0.3 * inch
	}
	avg := 0.0
	for _, it := range items {
		avg += fmath.Hypot(it.w, it.h) / 2
	}
	avg /= float64(n)
	// 理想间隙（两项外接圆之间的距离）：K 加一点留白；k 是中心距的典型值
	kg := K + 16
	k := kg + float64(2*avg)
	rad := make([]float64, n)
	maxRad := 0.0
	for i, it := range items {
		rad[i] = fmath.Hypot(it.w, it.h) / 2
		maxRad = math.Max(maxRad, rad[i])
	}
	// 初值：按本层图的最短路做 Pivot MDS（不连通的部分各自错开）
	adj := make([][]wadj, n)
	for _, e := range es {
		l := math.Max(kg, e.l) + rad[e.a] + rad[e.b]
		adj[e.a] = append(adj[e.a], wadj{e.b, l})
		adj[e.b] = append(adj[e.b], wadj{e.a, l})
	}
	local := make(map[int]int, n)
	for i := 0; i < n; i++ {
		local[i] = i
	}
	xs := make([]float64, n)
	ys := make([]float64, n)
	if n <= 1500 {
		D := make([][]float64, n)
		for i := 0; i < n; i++ {
			D[i] = dijkstra(adj, i, local, n)
		}
		// 不连通的点之间按图直径加一点算
		diam := 0.0
		for i := range D {
			for j := range D[i] {
				if !math.IsInf(D[i][j], 0) {
					diam = math.Max(diam, D[i][j])
				}
			}
		}
		for i := range D {
			for j := range D[i] {
				if math.IsInf(D[i][j], 0) {
					D[i][j] = diam + k
				}
			}
		}
		xs, ys = pivotMDS(D)
		fitScale(D, xs, ys)
	} else {
		// 太大时用确定的螺旋初值
		for i := 0; i < n; i++ {
			a := float64(float64(i) * 2.399963)
			rr := float64(k * math.Sqrt(float64(i)+0.5))
			xs[i], ys[i] = float64(rr*fmath.Cos(a)), float64(rr*fmath.Sin(a))
		}
	}
	for i, it := range items {
		if it.node != nil && it.node.hasPos {
			xs[i], ys[i] = it.node.pinX, it.node.pinY
		}
	}
	// 迭代：温度从 k 线性降到 0
	iters := 300
	if n > 300 {
		iters = 120
	}
	if n > 1000 {
		iters = 60
	}
	dx := make([]float64, n)
	dy := make([]float64, n)
	cell := float64(2 * (kg + float64(2*maxRad)))
	for it := 0; it < iters; it++ {
		temp := float64(float64(k*(1-float64(it)/float64(iters))) * 0.8)
		for i := range dx {
			dx[i], dy[i] = 0, 0
		}
		// 斥力：网格近邻（n 小时全算）
		repulse := func(i, j int) {
			ddx, ddy := xs[i]-xs[j], ys[i]-ys[j]
			d := fmath.Hypot(ddx, ddy)
			if d < 1e-6 {
				a := float64(float64(i*31+j*17) * 0.618)
				ddx, ddy, d = float64(fmath.Cos(a)*0.01), float64(fmath.Sin(a)*0.01), 0.01
			}
			// 按外接圆之间的间隙算
			eff := math.Max(d-rad[i]-rad[j], float64(0.1*kg))
			f := float64(kg*kg) / eff
			dx[i] += float64(ddx / d * f)
			dy[i] += float64(ddy / d * f)
			dx[j] -= float64(ddx / d * f)
			dy[j] -= float64(ddy / d * f)
		}
		if n <= 200 {
			for i := 0; i < n; i++ {
				for j := i + 1; j < n; j++ {
					repulse(i, j)
				}
			}
		} else {
			grid := map[[2]int][]int{}
			for i := 0; i < n; i++ {
				c := [2]int{int(math.Floor(xs[i] / cell)), int(math.Floor(ys[i] / cell))}
				grid[c] = append(grid[c], i)
			}
			for i := 0; i < n; i++ {
				c := [2]int{int(math.Floor(xs[i] / cell)), int(math.Floor(ys[i] / cell))}
				for gx := -1; gx <= 1; gx++ {
					for gy := -1; gy <= 1; gy++ {
						for _, j := range grid[[2]int{c[0] + gx, c[1] + gy}] {
							if j > i {
								repulse(i, j)
							}
						}
					}
				}
			}
		}
		// 引力
		for _, e := range es {
			ddx, ddy := xs[e.a]-xs[e.b], ys[e.a]-ys[e.b]
			d := fmath.Hypot(ddx, ddy)
			if d < 1e-6 {
				continue
			}
			eff := math.Max(d-rad[e.a]-rad[e.b], 0)
			f := float64(eff*eff) / kg
			dx[e.a] -= float64(ddx / d * f)
			dy[e.a] -= float64(ddy / d * f)
			dx[e.b] += float64(ddx / d * f)
			dy[e.b] += float64(ddy / d * f)
		}
		for i := 0; i < n; i++ {
			if items[i].pinned {
				continue
			}
			d := fmath.Hypot(dx[i], dy[i])
			if d < 1e-9 {
				continue
			}
			s := math.Min(d, temp) / d
			xs[i] += float64(dx[i] * s)
			ys[i] += float64(dy[i] * s)
		}
	}
	ws := make([]float64, n)
	hs := make([]float64, n)
	fixed := make([]bool, n)
	for i, it := range items {
		ws[i], hs[i] = it.w, it.h
		fixed[i] = it.pinned
	}
	removeOverlaps(xs, ys, ws, hs, fixed, 8, 300)
	// 居中
	var mx, my float64
	for i := range xs {
		mx += xs[i]
		my += ys[i]
	}
	mx /= float64(n)
	my /= float64(n)
	for i, it := range items {
		it.x, it.y = xs[i]-mx, ys[i]-my
	}
}

func itemComponents(n int, es []fdpEdge) [][]int {
	adj := make([][]int, n)
	for _, e := range es {
		adj[e.a] = append(adj[e.a], e.b)
		adj[e.b] = append(adj[e.b], e.a)
	}
	return componentsOf(adj)
}

// frComponents 分量各自排版后按行拼放，结果仍以原点为中心。
func (r *renderer) frComponents(items []*fdpItem, es []fdpEdge, comps [][]int) {
	type cbox struct{ x0, y0, x1, y1 float64 }
	boxes := make([]cbox, len(comps))
	area, maxW := 0.0, 0.0
	for ci, comp := range comps {
		local := map[int]int{}
		sub := make([]*fdpItem, len(comp))
		for k, v := range comp {
			local[v] = k
			sub[k] = items[v]
		}
		var ses []fdpEdge
		for _, e := range es {
			a, ok1 := local[e.a]
			b, ok2 := local[e.b]
			if ok1 && ok2 {
				ses = append(ses, fdpEdge{a, b, e.l})
			}
		}
		r.frLayout(sub, ses)
		b := cbox{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		for _, it := range sub {
			b.x0, b.y0 = math.Min(b.x0, it.x-it.w/2), math.Min(b.y0, it.y-it.h/2)
			b.x1, b.y1 = math.Max(b.x1, it.x+it.w/2), math.Max(b.y1, it.y+it.h/2)
		}
		boxes[ci] = b
		area += float64((b.x1 - b.x0 + 18) * (b.y1 - b.y0 + 18))
		maxW = math.Max(maxW, b.x1-b.x0)
	}
	rowW := math.Max(maxW, float64(math.Sqrt(area)*1.4))
	const gap = 18.0
	x, y, rowH := 0.0, 0.0, 0.0
	for ci, comp := range comps {
		b := boxes[ci]
		w, h := b.x1-b.x0, b.y1-b.y0
		if x > 0 && x+w > rowW {
			x = 0
			y += rowH + gap
			rowH = 0
		}
		for _, v := range comp {
			items[v].x += x - b.x0
			items[v].y += y - b.y0
		}
		x += w + gap
		rowH = math.Max(rowH, h)
	}
	// 居中
	bb := newBBox()
	for _, it := range items {
		bb.add(it.x-it.w/2, it.y-it.h/2, it.x+it.w/2, it.y+it.h/2)
	}
	cx, cy := (bb.x0+bb.x1)/2, (bb.y0+bb.y1)/2
	for _, it := range items {
		it.x -= cx
		it.y -= cy
	}
}
