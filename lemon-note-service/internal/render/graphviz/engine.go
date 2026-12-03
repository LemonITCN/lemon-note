package graphviz

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"sort"
)

// 非 dot 引擎共用的工具：连通分量、分量拼放、直线连线、自环、去重叠。

// adjacency 返回无向邻接表（去掉自环，重边保留一份）。
func (r *renderer) adjacency() [][]int {
	n := len(r.nodes)
	adj := make([][]int, n)
	seen := map[[2]int]bool{}
	for _, ge := range r.edges {
		a, b := ge.t.idx, ge.h.idx
		if a == b {
			continue
		}
		k := [2]int{min(a, b), max(a, b)}
		if seen[k] {
			continue
		}
		seen[k] = true
		adj[a] = append(adj[a], b)
		adj[b] = append(adj[b], a)
	}
	return adj
}

// componentsOf 按节点下标顺序给出连通分量（每个分量内按 BFS 顺序）。
func componentsOf(adj [][]int) [][]int {
	n := len(adj)
	seen := make([]bool, n)
	var out [][]int
	for s := 0; s < n; s++ {
		if seen[s] {
			continue
		}
		seen[s] = true
		comp := []int{s}
		for k := 0; k < len(comp); k++ {
			for _, w := range adj[comp[k]] {
				if !seen[w] {
					seen[w] = true
					comp = append(comp, w)
				}
			}
		}
		out = append(out, comp)
	}
	return out
}

// radius 是节点的外接半径（按包围盒对角线的一半）。
func (gn *gnode) radius() float64 { return fmath.Hypot(gn.w, gn.h) / 2 }

// packComponents 把已经各自排好的分量按行拼放：大的在前，行宽约为总面积开方的 1.4 倍。
// pos 是各节点的位置（会被平移），comps 是分量。
func (r *renderer) packComponents(comps [][]int) {
	if len(comps) <= 1 {
		return
	}
	type cb struct {
		idx            int
		x0, y0, x1, y1 float64
	}
	boxes := make([]cb, len(comps))
	area := 0.0
	maxW := 0.0
	for i, c := range comps {
		b := cb{idx: i, x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1)}
		for _, v := range c {
			gn := r.nodes[v]
			b.x0 = math.Min(b.x0, gn.x-gn.w/2)
			b.y0 = math.Min(b.y0, gn.y-gn.h/2)
			b.x1 = math.Max(b.x1, gn.x+gn.w/2)
			b.y1 = math.Max(b.y1, gn.y+gn.h/2)
		}
		boxes[i] = b
		area += float64((b.x1 - b.x0 + 18) * (b.y1 - b.y0 + 18))
		maxW = math.Max(maxW, b.x1-b.x0)
	}
	order := make([]int, len(comps))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ba, bb := boxes[order[a]], boxes[order[b]]
		return float64((ba.x1-ba.x0)*(ba.y1-ba.y0)) > float64((bb.x1-bb.x0)*(bb.y1-bb.y0))+1e-9
	})
	rowW := math.Max(maxW, float64(math.Sqrt(area)*1.4))
	const gap = 18.0
	x, y, rowH := 0.0, 0.0, 0.0
	for _, i := range order {
		b := boxes[i]
		w, h := b.x1-b.x0, b.y1-b.y0
		if x > 0 && x+w > rowW {
			x = 0
			y += rowH + gap
			rowH = 0
		}
		dx, dy := x-b.x0, y-b.y0
		for _, v := range comps[i] {
			r.nodes[v].x += dx
			r.nodes[v].y += dy
		}
		x += w + gap
		rowH = math.Max(rowH, h)
	}
}

// straightEdges 给非 dot 引擎的连线定走向：中心连直线（splines=curved 时弯成弧），自环画在节点右侧，重边弯开。
func (r *renderer) straightEdges() {
	curved := r.splines == "curved"
	loops := map[int]int{}
	for _, ge := range r.edges {
		ge.curved = false
		ge.hasLabelPos = false
		if ge.t == ge.h {
			k := loops[ge.t.idx]
			loops[ge.t.idx]++
			r.loopRoute(ge, k)
			continue
		}
		a, b := pt{ge.t.x, ge.t.y}, pt{ge.h.x, ge.h.y}
		ge.pts = []pt{a, b}
		if curved {
			l := fmath.Hypot(b[0]-a[0], b[1]-a[1])
			if l > 1e-6 {
				nx, ny := -(b[1]-a[1])/l, (b[0]-a[0])/l
				m := pt{(a[0]+b[0])/2 + float64(float64(nx*l)*0.18), (a[1]+b[1])/2 + float64(float64(ny*l)*0.18)}
				ge.pts = []pt{a, m, b}
				ge.curved = true
			}
		}
	}
	r.spreadMulti()
}

// loopRoute 自环：在右、上、左、下四个方向里选离别的连线最远的一侧（同样远时优先右侧，同 Graphviz），
// 从节点边框出发绕一圈回来。
func (r *renderer) loopRoute(ge *gedge, k int) {
	gn := ge.t
	dirs := [][2]float64{{1, 0}, {0, -1}, {-1, 0}, {0, 1}}
	best, bestScore := 0, -1.0
	for i, d := range dirs {
		score := math.Pi
		for _, o := range r.edges {
			var other *gnode
			switch {
			case o.t == o.h:
				continue
			case o.t == gn:
				other = o.h
			case o.h == gn:
				other = o.t
			default:
				continue
			}
			ox, oy := other.x-gn.x, other.y-gn.y
			if ox == 0 && oy == 0 {
				continue
			}
			a := math.Abs(fmath.Atan2(float64(d[0]*oy)-float64(d[1]*ox), float64(d[0]*ox)+float64(d[1]*oy)))
			score = math.Min(score, a)
		}
		if score > bestScore+1e-6 {
			best, bestScore = i, score
		}
	}
	u := dirs[best]
	v := [2]float64{-u[1], u[0]}
	d := 22 + float64(14*float64(k))
	half := float64(math.Abs(u[0])*gn.h)/2 + float64(math.Abs(u[1])*gn.w)/2 // 垂直于出射方向的半宽
	hh := math.Min(half/2, 12)
	e := gn.g.boundaryPoint(0, 0, u[0], u[1])
	ext := fmath.Hypot(e[0], e[1])
	at := func(along, side float64) pt {
		return pt{gn.x + float64(u[0]*along) + float64(v[0]*side), gn.y + float64(u[1]*along) + float64(v[1]*side)}
	}
	a := gn.g.boundaryPoint(gn.x, gn.y, float64(u[0]*ext)-float64(v[0]*hh), float64(u[1]*ext)-float64(v[1]*hh))
	b := gn.g.boundaryPoint(gn.x, gn.y, float64(u[0]*ext)+float64(v[0]*hh), float64(u[1]*ext)+float64(v[1]*hh))
	ge.pts = []pt{a, at(ext+d, -hh-6), at(ext+d, hh+6), b}
	ge.loop = true
	ge.curved = true
	if ge.label != nil {
		lh := float64(math.Abs(u[0])*ge.label.w)/2 + float64(math.Abs(u[1])*ge.label.h)/2
		ge.labelPos = at(ext+d+4+lh, 0)
		ge.hasLabelPos = true
	}
}

// spreadMulti 同一对节点之间的多条连线弯成不同的弧。
func (r *renderer) spreadMulti() {
	type key struct{ a, b int }
	groups := map[key][]*gedge{}
	var order []key
	for _, ge := range r.edges {
		if ge.loop || len(ge.pts) < 2 {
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
		if len(es) < 2 {
			continue
		}
		for i, ge := range es {
			a, b := ge.pts[0], ge.pts[len(ge.pts)-1]
			na, nb := a, b
			if ge.t.idx > ge.h.idx {
				na, nb = b, a
			}
			l := fmath.Hypot(nb[0]-na[0], nb[1]-na[1])
			if l < 1e-6 {
				continue
			}
			nx, ny := -(nb[1]-na[1])/l, (nb[0]-na[0])/l
			off := float64((float64(i) - float64(len(es)-1)/2) * 24)
			if r.splines == "curved" {
				off += float64(l * 0.18)
			}
			m := pt{(a[0]+b[0])/2 + float64(nx*off), (a[1]+b[1])/2 + float64(ny*off)}
			ge.pts = []pt{a, m, b}
			ge.curved = off != 0
		}
	}
}

// removeOverlaps 把重叠的节点推开（节点之间至少留 gap）。按 x 排序后扫描近邻，迭代到没有重叠或次数用完。
// fixed 为真的节点不动。
func removeOverlaps(xs, ys, ws, hs []float64, fixed []bool, gap float64, maxIter int) {
	n := len(xs)
	if n < 2 {
		return
	}
	idx := make([]int, n)
	for iter := 0; iter < maxIter; iter++ {
		for i := range idx {
			idx[i] = i
		}
		sort.Slice(idx, func(a, b int) bool {
			ia, ib := idx[a], idx[b]
			la, lb := xs[ia]-ws[ia]/2, xs[ib]-ws[ib]/2
			if la != lb {
				return la < lb
			}
			return ia < ib
		})
		moved := false
		for a := 0; a < n; a++ {
			i := idx[a]
			ri := xs[i] + ws[i]/2 + gap
			for b := a + 1; b < n; b++ {
				j := idx[b]
				if xs[j]-ws[j]/2 > ri {
					break
				}
				ox := (ws[i]+ws[j])/2 + gap - math.Abs(xs[i]-xs[j])
				oy := (hs[i]+hs[j])/2 + gap - math.Abs(ys[i]-ys[j])
				if ox <= 0.01 || oy <= 0.01 {
					continue
				}
				moved = true
				// 沿重叠小的方向推开
				fi, fj := 0.5, 0.5
				if fixed != nil && fixed[i] {
					fi, fj = 0, 1
				}
				if fixed != nil && fixed[j] {
					if fi == 0 {
						continue
					}
					fi, fj = 1, 0
				}
				if ox < oy {
					s := 1.0
					if xs[j] < xs[i] || (xs[j] == xs[i] && j < i) {
						s = -1
					}
					xs[i] -= float64(float64(s*ox) * fi)
					xs[j] += float64(float64(s*ox) * fj)
				} else {
					s := 1.0
					if ys[j] < ys[i] || (ys[j] == ys[i] && j < i) {
						s = -1
					}
					ys[i] -= float64(float64(s*oy) * fi)
					ys[j] += float64(float64(s*oy) * fj)
				}
			}
		}
		if !moved {
			return
		}
	}
}

// overlapNodes 对节点集合去重叠。
func (r *renderer) overlapNodes(ids []int, gap float64) {
	if len(ids) < 2 {
		return
	}
	xs := make([]float64, len(ids))
	ys := make([]float64, len(ids))
	ws := make([]float64, len(ids))
	hs := make([]float64, len(ids))
	fixed := make([]bool, len(ids))
	for k, v := range ids {
		gn := r.nodes[v]
		xs[k], ys[k], ws[k], hs[k] = gn.x, gn.y, gn.w, gn.h
		if gn.xlabel != nil {
			ws[k] += float64(2 * gn.xlabel.w)
			hs[k] += float64(2 * gn.xlabel.h)
		}
		fixed[k] = gn.pinned
	}
	removeOverlaps(xs, ys, ws, hs, fixed, gap, 200)
	for k, v := range ids {
		r.nodes[v].x, r.nodes[v].y = xs[k], ys[k]
	}
}

// principalAxis 把一组点旋转到主轴水平（宽大于高），结果确定。
func principalAxis(xs, ys []float64) {
	n := len(xs)
	if n < 2 {
		return
	}
	var mx, my float64
	for i := range xs {
		mx += xs[i]
		my += ys[i]
	}
	mx /= float64(n)
	my /= float64(n)
	var sxx, syy, sxy float64
	for i := range xs {
		dx, dy := xs[i]-mx, ys[i]-my
		sxx += float64(dx * dx)
		syy += float64(dy * dy)
		sxy += float64(dx * dy)
	}
	ang := float64(0.5 * fmath.Atan2(float64(2*sxy), sxx-syy))
	c, s := fmath.Cos(-ang), fmath.Sin(-ang)
	for i := range xs {
		dx, dy := xs[i]-mx, ys[i]-my
		xs[i] = float64(dx*c) - float64(dy*s)
		ys[i] = float64(dx*s) + float64(dy*c)
	}
	// 统一朝向：第一个点放在左半边
	if xs[0] > 0 {
		for i := range xs {
			xs[i], ys[i] = -xs[i], -ys[i]
		}
	}
}
