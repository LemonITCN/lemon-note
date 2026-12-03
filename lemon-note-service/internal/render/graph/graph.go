// Package graph 是图谱布局（docs/desktop.md §12.9）：力导向（d3-force 的口径：连线弹簧 + Barnes–Hut 多体斥力 +
// 向心力 + 碰撞），纯函数、结果确定（同样的输入得到同样的坐标）。服务端 /api/graph（linkindex.Layout）、核心 graph.get 与
// render.graph 都用这一份。
//
// 节点超过 CoarsenAbove（2000）时先粗化：按边做匹配把相邻节点两两合并，直到规模降到阈值以下，先排粗图，再逐级展开、
// 子节点放在父节点附近少量迭代细化。固定节点（pinned）在整个过程中不动，其余节点围绕它们排。
package graph

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"sort"
)

// Node 是要布局的节点。R 是显示半径（碰撞用，0 = 按连接数算）。
type Node struct {
	ID string  `json:"id"`
	R  float64 `json:"r,omitempty"`
}

// Edge 是一条无向边（A、B 为节点 id）。
type Edge struct {
	A string `json:"a"`
	B string `json:"b"`
}

// Options 是布局参数，零值即默认。
type Options struct {
	Pinned     map[string][2]float64 `json:"pinned,omitempty"`     // 固定节点的位置（界面拖动后带回来）
	Prev       map[string][2]float64 `json:"prev,omitempty"`       // 上一次的位置（增量重排时作为初值，结果更稳定）
	Iterations int                   `json:"iterations,omitempty"` // 迭代次数，默认 300
	LinkDist   float64               `json:"link_distance,omitempty"`
	Charge     float64               `json:"charge,omitempty"` // 斥力强度（正数），默认 120
	Gravity    float64               `json:"gravity,omitempty"`
}

// Result 是布局结果：与输入节点一一对应的坐标与半径，外框 [minX, minY, maxX, maxY]（含半径）。
type Result struct {
	X, Y   []float64
	R      []float64
	Bounds [4]float64
}

// CoarsenAbove 是开始粗化的节点数。
const CoarsenAbove = 2000

const (
	defLinkDist = 40.0
	defCharge   = 120.0
	defGravity  = 0.06
	defIters    = 300
	thetaBH     = 0.9
)

// Radius 是按连接数给的显示半径（与 linkindex 的口径一致：4 + 2√度数）。
func Radius(degree int) float64 { return 4 + float64(2*math.Sqrt(float64(degree))) }

// Layout 布局。边里引用了不存在的节点时忽略那条边；自环与重复边忽略。
func Layout(nodes []Node, edges []Edge, o Options) Result {
	n := len(nodes)
	res := Result{X: make([]float64, n), Y: make([]float64, n), R: make([]float64, n)}
	if n == 0 {
		return res
	}
	idx := make(map[string]int, n)
	for i, nd := range nodes {
		if _, dup := idx[nd.ID]; !dup {
			idx[nd.ID] = i
		}
	}
	seen := map[[2]int]bool{}
	var es [][2]int
	for _, e := range edges {
		a, ok1 := idx[e.A]
		b, ok2 := idx[e.B]
		if !ok1 || !ok2 || a == b {
			continue
		}
		if a > b {
			a, b = b, a
		}
		k := [2]int{a, b}
		if seen[k] {
			continue
		}
		seen[k] = true
		es = append(es, k)
	}
	sort.Slice(es, func(i, j int) bool {
		if es[i][0] != es[j][0] {
			return es[i][0] < es[j][0]
		}
		return es[i][1] < es[j][1]
	})
	deg := make([]int, n)
	for _, e := range es {
		deg[e[0]]++
		deg[e[1]]++
	}
	for i, nd := range nodes {
		res.R[i] = nd.R
		if res.R[i] <= 0 {
			res.R[i] = Radius(deg[i])
		}
	}
	p := params{link: o.LinkDist, charge: o.Charge, gravity: o.Gravity, iters: o.Iterations}
	if p.link <= 0 {
		p.link = defLinkDist
	}
	if p.charge <= 0 {
		p.charge = defCharge
	}
	if p.gravity <= 0 {
		p.gravity = defGravity
	}
	if p.iters <= 0 {
		p.iters = defIters
	}
	p.iters = min(p.iters, 2000)

	g := &level{n: n, edges: es, r: res.R, weight: ones(n)}
	g.fixed = make([]bool, n)
	g.x, g.y = make([]float64, n), make([]float64, n)
	for i, nd := range nodes {
		if q, ok := o.Pinned[nd.ID]; ok && finite(q[0]) && finite(q[1]) {
			g.fixed[i] = true
			g.x[i], g.y[i] = q[0], q[1]
		}
	}
	init := make([]bool, n)
	for i, nd := range nodes {
		if g.fixed[i] {
			init[i] = true
			continue
		}
		if q, ok := o.Prev[nd.ID]; ok && finite(q[0]) && finite(q[1]) {
			g.x[i], g.y[i] = q[0], q[1]
			init[i] = true
		}
	}
	solve(g, init, p)
	copy(res.X, g.x)
	copy(res.Y, g.y)
	res.Bounds = bounds(res.X, res.Y, res.R)
	return res
}

type params struct {
	link, charge, gravity float64
	iters                 int
}

// level 是一层图（原图或粗化后的图）。
type level struct {
	n      int
	edges  [][2]int
	r      []float64
	weight []float64 // 粗化后合并的节点数（斥力按它加权）
	fixed  []bool
	x, y   []float64
}

func ones(n int) []float64 {
	w := make([]float64, n)
	for i := range w {
		w[i] = 1
	}
	return w
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// solve 给 g 排位置：init[i] 为真的节点已有初值。规模大时先粗化。
func solve(g *level, init []bool, p params) {
	if g.n > CoarsenAbove {
		c, parent := coarsen(g)
		if c.n < g.n*9/10 { // 粗化有效才走多级
			cinit := make([]bool, c.n)
			// 粗节点的初值：子节点里有初值的取平均
			sx, sy, cnt := make([]float64, c.n), make([]float64, c.n), make([]float64, c.n)
			for i := 0; i < g.n; i++ {
				if init[i] {
					pi := parent[i]
					sx[pi] += g.x[i]
					sy[pi] += g.y[i]
					cnt[pi]++
				}
			}
			for i := 0; i < c.n; i++ {
				if cnt[i] > 0 {
					c.x[i], c.y[i] = sx[i]/cnt[i], sy[i]/cnt[i]
					cinit[i] = true
				}
			}
			solve(c, cinit, p)
			// 展开：没有初值的子节点放在父节点附近（确定性的小偏移）
			for i := 0; i < g.n; i++ {
				if init[i] {
					continue
				}
				pi := parent[i]
				a := float64(float64(i) * 2.399963229728653) // 黄金角
				g.x[i] = c.x[pi] + float64(fmath.Cos(a)*g.r[i])
				g.y[i] = c.y[pi] + float64(fmath.Sin(a)*g.r[i])
			}
			q := p
			q.iters = max(40, p.iters/4)
			simulate(g, q, 0.3, false)
			return
		}
	}
	// 没有初值的节点按叶序螺旋排开（d3-force 的初值做法），以已有初值节点的重心为中心
	var cx, cy, k float64
	for i := 0; i < g.n; i++ {
		if init[i] {
			cx += g.x[i]
			cy += g.y[i]
			k++
		}
	}
	if k > 0 {
		cx /= k
		cy /= k
	}
	// 新节点有已就位的邻居时放在邻居旁边（增量重排）
	if k > 0 {
		for _, e := range g.edges {
			for _, ab := range [2][2]int{{e[0], e[1]}, {e[1], e[0]}} {
				a, b := ab[0], ab[1]
				if !init[a] && init[b] {
					ang := float64(float64(a) * 2.399963229728653)
					g.x[a] = g.x[b] + float64(fmath.Cos(ang)*(g.r[a]+g.r[b]+defLinkDist/2))
					g.y[a] = g.y[b] + float64(fmath.Sin(ang)*(g.r[a]+g.r[b]+defLinkDist/2))
					init[a] = true
				}
			}
		}
	}
	j := 0
	for i := 0; i < g.n; i++ {
		if init[i] {
			continue
		}
		rad := float64(10 * math.Sqrt(0.5+float64(j)))
		a := float64(float64(float64(j)*math.Pi) * (3 - math.Sqrt(5)))
		g.x[i] = cx + float64(rad*fmath.Cos(a))
		g.y[i] = cy + float64(rad*fmath.Sin(a))
		j++
	}
	alpha := 1.0
	if k > 0 && j == 0 {
		alpha = 0.1 // 全部有初值（增量重排）：小步调整，不再整体平移
	}
	simulate(g, p, alpha, k == 0)
}

// coarsen 按边做匹配（先配度数小的，优先连度数小的邻居），返回粗图与每个节点的父节点。固定节点不参与合并。
func coarsen(g *level) (*level, []int) {
	adj := make([][]int, g.n)
	for _, e := range g.edges {
		adj[e[0]] = append(adj[e[0]], e[1])
		adj[e[1]] = append(adj[e[1]], e[0])
	}
	order := make([]int, g.n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return len(adj[order[a]]) < len(adj[order[b]]) })
	parent := make([]int, g.n)
	for i := range parent {
		parent[i] = -1
	}
	c := &level{}
	for _, v := range order {
		if parent[v] >= 0 {
			continue
		}
		best := -1
		if !g.fixed[v] {
			for _, u := range adj[v] {
				if parent[u] < 0 && !g.fixed[u] && (best < 0 || len(adj[u]) < len(adj[best]) || len(adj[u]) == len(adj[best]) && u < best) {
					best = u
				}
			}
		}
		id := c.n
		c.n++
		parent[v] = id
		w := g.weight[v]
		r := g.r[v]
		x, y, fixed := g.x[v], g.y[v], g.fixed[v]
		if best >= 0 {
			parent[best] = id
			w += g.weight[best]
			r = math.Sqrt(float64(r*r) + float64(g.r[best]*g.r[best]))
		}
		c.weight = append(c.weight, w)
		c.r = append(c.r, r)
		c.x = append(c.x, x)
		c.y = append(c.y, y)
		c.fixed = append(c.fixed, fixed)
	}
	seen := map[[2]int]bool{}
	for _, e := range g.edges {
		a, b := parent[e[0]], parent[e[1]]
		if a == b {
			continue
		}
		if a > b {
			a, b = b, a
		}
		k := [2]int{a, b}
		if !seen[k] {
			seen[k] = true
			c.edges = append(c.edges, k)
		}
	}
	sort.Slice(c.edges, func(i, j int) bool {
		if c.edges[i][0] != c.edges[j][0] {
			return c.edges[i][0] < c.edges[j][0]
		}
		return c.edges[i][1] < c.edges[j][1]
	})
	return c, parent
}

// simulate 跑 d3-force 式的迭代：速度衰减 0.6，alpha 从 alpha0 按指数衰减到 0.001。
func simulate(g *level, p params, alpha0 float64, recenter bool) {
	n := g.n
	if n == 0 {
		return
	}
	vx, vy := make([]float64, n), make([]float64, n)
	count := make([]float64, n)
	for _, e := range g.edges {
		count[e[0]]++
		count[e[1]]++
	}
	// 连线强度与偏置同 d3：strength = 1 / min(度数)，bias = 度数(a) / (度数(a) + 度数(b))
	strength := make([]float64, len(g.edges))
	bias := make([]float64, len(g.edges))
	dist := make([]float64, len(g.edges))
	for i, e := range g.edges {
		strength[i] = 1 / math.Min(count[e[0]], count[e[1]])
		bias[i] = count[e[0]] / (count[e[0]] + count[e[1]])
		dist[i] = p.link + float64(float64((g.r[e[0]]+g.r[e[1]])*0.5)*(math.Sqrt(g.weight[e[0]])+math.Sqrt(g.weight[e[1]])))/2
	}
	anyFixed := false
	var fx, fy float64
	nf := 0.0
	for i := 0; i < n; i++ {
		if g.fixed[i] {
			anyFixed = true
			fx += g.x[i]
			fy += g.y[i]
			nf++
		}
	}
	if nf > 0 {
		fx /= nf
		fy /= nf
	}
	alphaMin := 0.001
	decay := 1 - fmath.Pow(alphaMin, 1/float64(p.iters))
	alpha := alpha0
	rnd := uint32(1)
	jiggle := func() float64 { // 确定性的极小扰动（重合点分开用）
		rnd = rnd*1664525 + 1013904223
		return float64((float64(rnd)/4294967296 - 0.5) * 1e-6)
	}
	qt := &quadTree{}
	for it := 0; it < p.iters && alpha >= alphaMin; it++ {
		alpha += float64((0 - alpha) * decay)
		// 连线
		for i, e := range g.edges {
			a, b := e[0], e[1]
			dx := g.x[b] + vx[b] - g.x[a] - vx[a]
			dy := g.y[b] + vy[b] - g.y[a] - vy[a]
			if dx == 0 {
				dx = jiggle()
			}
			if dy == 0 {
				dy = jiggle()
			}
			l := math.Sqrt(float64(dx*dx) + float64(dy*dy))
			l = float64(float64((l-dist[i])/l*alpha) * strength[i])
			dx *= l
			dy *= l
			if !g.fixed[b] {
				vx[b] -= float64(dx * bias[i])
				vy[b] -= float64(dy * bias[i])
			}
			if !g.fixed[a] {
				vx[a] += float64(dx * (1 - bias[i]))
				vy[a] += float64(dy * (1 - bias[i]))
			}
		}
		// 多体斥力（Barnes–Hut）
		qt.build(g.x, g.y, g.weight)
		for i := 0; i < n; i++ {
			if g.fixed[i] {
				continue
			}
			ax, ay := qt.force(i, g.x[i], g.y[i], float64(p.charge*alpha), jiggle)
			vx[i] += ax
			vy[i] += ay
		}
		// 向心力：拉向原点（有固定节点时拉向固定节点的重心）
		cx, cy := 0.0, 0.0
		if anyFixed {
			cx, cy = fx, fy
		}
		for i := 0; i < n; i++ {
			if g.fixed[i] {
				continue
			}
			vx[i] += float64(float64((cx-g.x[i])*p.gravity) * alpha)
			vy[i] += float64(float64((cy-g.y[i])*p.gravity) * alpha)
		}
		// 位置更新
		for i := 0; i < n; i++ {
			if g.fixed[i] {
				vx[i], vy[i] = 0, 0
				continue
			}
			vx[i] *= 0.6
			vy[i] *= 0.6
			g.x[i] += vx[i]
			g.y[i] += vy[i]
		}
		collide(g, 0.7)
	}
	if recenter && !anyFixed {
		// 全新布局（没有固定节点与初值）时把重心移到原点
		var mx, my float64
		for i := 0; i < n; i++ {
			mx += g.x[i]
			my += g.y[i]
		}
		mx /= float64(n)
		my /= float64(n)
		for i := 0; i < n; i++ {
			g.x[i] -= mx
			g.y[i] -= my
		}
	}
}

// collide 把重叠的节点推开（网格哈希只比较相邻格）。
func collide(g *level, strength float64) {
	n := g.n
	maxR := 0.0
	for _, r := range g.r {
		maxR = math.Max(maxR, r)
	}
	cell := float64(2*maxR) + 4
	if cell <= 0 {
		return
	}
	type key struct{ x, y int }
	grid := make(map[key][]int, n)
	for i := 0; i < n; i++ {
		k := key{int(math.Floor(g.x[i] / cell)), int(math.Floor(g.y[i] / cell))}
		grid[k] = append(grid[k], i)
	}
	for i := 0; i < n; i++ {
		kx, ky := int(math.Floor(g.x[i]/cell)), int(math.Floor(g.y[i]/cell))
		for dx := -1; dx <= 1; dx++ {
			for dy := -1; dy <= 1; dy++ {
				for _, j := range grid[key{kx + dx, ky + dy}] {
					if j <= i {
						continue
					}
					rr := g.r[i] + g.r[j] + 2
					ddx, ddy := g.x[j]-g.x[i], g.y[j]-g.y[i]
					d2 := float64(ddx*ddx) + float64(ddy*ddy)
					if d2 >= float64(rr*rr) {
						continue
					}
					d := math.Sqrt(d2)
					if d == 0 {
						ddx, d = float64(1e-3*float64(j-i)), float64(1e-3*float64(j-i))
					}
					push := float64(float64((rr-d)/d*strength) * 0.5)
					ox, oy := float64(ddx*push), float64(ddy*push)
					switch {
					case g.fixed[i] && g.fixed[j]:
					case g.fixed[i]:
						g.x[j] += float64(2 * ox)
						g.y[j] += float64(2 * oy)
					case g.fixed[j]:
						g.x[i] -= float64(2 * ox)
						g.y[i] -= float64(2 * oy)
					default:
						g.x[j] += ox
						g.y[j] += oy
						g.x[i] -= ox
						g.y[i] -= oy
					}
				}
			}
		}
	}
}

func bounds(x, y, r []float64) [4]float64 {
	if len(x) == 0 {
		return [4]float64{}
	}
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for i := range x {
		b[0] = math.Min(b[0], x[i]-r[i])
		b[1] = math.Min(b[1], y[i]-r[i])
		b[2] = math.Max(b[2], x[i]+r[i])
		b[3] = math.Max(b[3], y[i]+r[i])
	}
	return b
}
