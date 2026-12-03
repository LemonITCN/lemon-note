package graphviz

import (
	"container/heap"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
)

// neato：应力优化（stress majorization，Gansner–Koren–North 2004）。理想距离是按连线长度求的最短路，
// 初始位置用 Pivot MDS（结果确定），之后按局部化 SMACOF 迭代，最后去重叠，并把主轴转成水平。
// 每个连通分量单独排，再按行拼放。

// edgeLen 是 neato / fdp 里一条连线的理想长度：len 属性（缺省 1 英寸）与两端节点半径之和取大，
// 保证相邻节点不至于叠在一起。
func (r *renderer) edgeLen(ge *gedge) float64 {
	l := math.Max(ge.length, float64((ge.t.radius()+ge.h.radius())*0.9)+18)
	// 有文字的连线再加上文字的尺寸，文字放得下
	if ge.label != nil {
		l += math.Max(ge.label.w, ge.label.h)
	}
	if ge.headLabel != nil || ge.tailLab != nil {
		l += 20
	}
	return l
}

type wadj struct {
	to int
	w  float64
}

func (r *renderer) weightedAdj() [][]wadj {
	n := len(r.nodes)
	adj := make([][]wadj, n)
	best := map[[2]int]float64{}
	var keys [][2]int
	for _, ge := range r.edges {
		a, b := ge.t.idx, ge.h.idx
		if a == b {
			continue
		}
		k := [2]int{min(a, b), max(a, b)}
		l := r.edgeLen(ge)
		if old, ok := best[k]; !ok || l < old {
			if !ok {
				keys = append(keys, k)
			}
			best[k] = l
		}
	}
	for _, k := range keys {
		l := best[k]
		adj[k[0]] = append(adj[k[0]], wadj{k[1], l})
		adj[k[1]] = append(adj[k[1]], wadj{k[0], l})
	}
	return adj
}

type pqItem struct {
	v int
	d float64
}
type pq []pqItem

func (p pq) Len() int { return len(p) }
func (p pq) Less(i, j int) bool {
	if p[i].d != p[j].d {
		return p[i].d < p[j].d
	}
	return p[i].v < p[j].v
}
func (p pq) Swap(i, j int) { p[i], p[j] = p[j], p[i] }
func (p *pq) Push(x any)   { *p = append(*p, x.(pqItem)) }
func (p *pq) Pop() any     { o := *p; x := o[len(o)-1]; *p = o[:len(o)-1]; return x }

// dijkstra 求 src 到分量内各点的最短路（local 是分量内下标映射，返回按分量内下标排列的距离）。
func dijkstra(adj [][]wadj, src int, local map[int]int, n int) []float64 {
	d := make([]float64, n)
	for i := range d {
		d[i] = math.Inf(1)
	}
	d[local[src]] = 0
	h := &pq{{src, 0}}
	for h.Len() > 0 {
		it := heap.Pop(h).(pqItem)
		if it.d > d[local[it.v]] {
			continue
		}
		for _, e := range adj[it.v] {
			nd := it.d + e.w
			if j := local[e.to]; nd < d[j] {
				d[j] = nd
				heap.Push(h, pqItem{e.to, nd})
			}
		}
	}
	return d
}

func (r *renderer) layoutNeato() {
	adj := r.weightedAdj()
	plain := make([][]int, len(adj))
	for i, es := range adj {
		for _, e := range es {
			plain[i] = append(plain[i], e.to)
		}
	}
	comps := componentsOf(plain)
	for _, comp := range comps {
		r.stressLayout(comp, adj)
	}
	r.packComponents(comps)
	r.straightEdges()
}

// stressLayout 排一个连通分量。
func (r *renderer) stressLayout(comp []int, adj [][]wadj) {
	n := len(comp)
	if n == 1 {
		gn := r.nodes[comp[0]]
		gn.x, gn.y = 0, 0
		return
	}
	local := make(map[int]int, n)
	for i, v := range comp {
		local[v] = i
	}
	// 全源最短路
	D := make([][]float64, n)
	for i, v := range comp {
		D[i] = dijkstra(adj, v, local, n)
	}
	xs, ys := pivotMDS(D)
	// 写了 pos 的节点用它做初值
	pinned := make([]bool, n)
	anyPos := false
	for i, v := range comp {
		gn := r.nodes[v]
		if gn.hasPos {
			anyPos = true
		}
		pinned[i] = gn.pinned
	}
	if anyPos {
		for i, v := range comp {
			if gn := r.nodes[v]; gn.hasPos {
				xs[i], ys[i] = gn.pinX, gn.pinY
			}
		}
	}
	smacof(D, xs, ys, pinned)
	if !anyPos {
		principalAxis(xs, ys)
	}
	for i, v := range comp {
		r.nodes[v].x, r.nodes[v].y = xs[i], ys[i]
	}
	r.overlapNodes(comp, 6)
}

// pivotMDS（Brandes–Pich 2006）：取至多 50 个枢轴点（最远点采样，从 0 号开始，结果确定），
// 对双中心化的平方距离矩阵求前两个特征向量。
func pivotMDS(D [][]float64) ([]float64, []float64) {
	n := len(D)
	k := min(n, 50)
	piv := []int{0}
	minD := make([]float64, n)
	for i := range minD {
		minD[i] = D[0][i]
	}
	for len(piv) < k {
		best, bd := -1, -1.0
		for i := 0; i < n; i++ {
			if minD[i] > bd {
				best, bd = i, minD[i]
			}
		}
		if best < 0 || bd <= 0 {
			break
		}
		piv = append(piv, best)
		for i := 0; i < n; i++ {
			minD[i] = math.Min(minD[i], D[best][i])
		}
	}
	k = len(piv)
	// C[i][j] = -1/2 (d²(i, pj) - 行均值 - 列均值 + 总均值)
	C := make([][]float64, n)
	colMean := make([]float64, k)
	rowMean := make([]float64, n)
	total := 0.0
	for i := 0; i < n; i++ {
		C[i] = make([]float64, k)
		for j, p := range piv {
			d := D[i][p]
			if math.IsInf(d, 0) {
				d = 0
			}
			C[i][j] = float64(d * d)
			rowMean[i] += float64(d * d)
			colMean[j] += float64(d * d)
			total += float64(d * d)
		}
	}
	for i := range rowMean {
		rowMean[i] /= float64(k)
	}
	for j := range colMean {
		colMean[j] /= float64(n)
	}
	total /= float64(n * k)
	for i := 0; i < n; i++ {
		for j := 0; j < k; j++ {
			C[i][j] = float64(-0.5 * (C[i][j] - rowMean[i] - colMean[j] + total))
		}
	}
	// M = Cᵀ C（k × k），幂迭代求前两个特征向量
	M := make([][]float64, k)
	for a := 0; a < k; a++ {
		M[a] = make([]float64, k)
		for b := 0; b < k; b++ {
			s := 0.0
			for i := 0; i < n; i++ {
				s += float64(C[i][a] * C[i][b])
			}
			M[a][b] = s
		}
	}
	vecs := make([][]float64, 0, 2)
	for e := 0; e < 2; e++ {
		v := make([]float64, k)
		for i := range v {
			// 确定的初值：两个特征向量用不同的初值
			v[i] = 1 + float64(float64((i*(e+3))%7)*0.1)
		}
		for it := 0; it < 200; it++ {
			w := make([]float64, k)
			for a := 0; a < k; a++ {
				s := 0.0
				for b := 0; b < k; b++ {
					s += float64(M[a][b] * v[b])
				}
				w[a] = s
			}
			// 与前面的特征向量正交
			for _, u := range vecs {
				dot := 0.0
				for i := range w {
					dot += float64(w[i] * u[i])
				}
				for i := range w {
					w[i] -= float64(dot * u[i])
				}
			}
			norm := 0.0
			for _, x := range w {
				norm += float64(x * x)
			}
			norm = math.Sqrt(norm)
			if norm < 1e-12 {
				break
			}
			diff := 0.0
			for i := range w {
				w[i] /= norm
				diff += math.Abs(w[i] - v[i])
			}
			v = w
			if diff < 1e-9 {
				break
			}
		}
		vecs = append(vecs, v)
	}
	xs := make([]float64, n)
	ys := make([]float64, n)
	for i := 0; i < n; i++ {
		for j := 0; j < k; j++ {
			xs[i] += float64(C[i][j] * vecs[0][j])
			ys[i] += float64(C[i][j] * vecs[1][j])
		}
	}
	// 退化（例如两个点、共线）时给一点确定的扰动
	spread := 0.0
	for i := range ys {
		spread += math.Abs(ys[i])
	}
	if spread < 1e-6 {
		for i := range ys {
			ys[i] = float64(float64(float64(i%3-1)*1e-3) * (1 + float64(i)))
		}
	}
	return xs, ys
}

// smacof 局部化的应力优化：每个点移到使其应力最小的位置（权重 d⁻²）。
func smacof(D [][]float64, xs, ys []float64, pinned []bool) {
	n := len(xs)
	fitScale(D, xs, ys)
	maxIter := 300
	if work := n * n; work > 0 {
		maxIter = max(30, min(300, 60_000_000/work))
		if n > 1000 {
			maxIter = max(10, 30_000_000/work)
		}
	}
	prev := math.Inf(1)
	for it := 0; it < maxIter; it++ {
		for i := 0; i < n; i++ {
			if pinned[i] {
				continue
			}
			var sx, sy, sw float64
			for j := 0; j < n; j++ {
				if j == i {
					continue
				}
				d := D[i][j]
				if math.IsInf(d, 0) || d <= 0 {
					continue
				}
				w := 1 / (float64(d * d))
				dx, dy := xs[i]-xs[j], ys[i]-ys[j]
				e := fmath.Hypot(dx, dy)
				if e < 1e-9 {
					// 重合：沿确定方向错开
					a := float64(float64(i*7+j*3) * 0.618)
					dx, dy, e = fmath.Cos(a), fmath.Sin(a), 1
				}
				sx += float64(w * (xs[j] + float64(d*dx)/e))
				sy += float64(w * (ys[j] + float64(d*dy)/e))
				sw += w
			}
			if sw > 0 {
				xs[i], ys[i] = sx/sw, sy/sw
			}
		}
		if it%5 == 4 || it == maxIter-1 {
			s := stress(D, xs, ys)
			if prev-s < float64(1e-5*prev) {
				break
			}
			prev = s
		}
	}
}

// fitScale 把坐标整体缩放到与理想距离同一尺度（加权最小二乘，权重 d⁻²）。
func fitScale(D [][]float64, xs, ys []float64) {
	n := len(xs)
	num, den := 0.0, 0.0
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			d := D[i][j]
			if math.IsInf(d, 0) || d <= 0 {
				continue
			}
			e := fmath.Hypot(xs[i]-xs[j], ys[i]-ys[j])
			w := 1 / (float64(d * d))
			num += float64(float64(w*d) * e)
			den += float64(float64(w*e) * e)
		}
	}
	if den > 0 {
		s := num / den
		for i := range xs {
			xs[i] *= s
			ys[i] *= s
		}
	}
}

func stress(D [][]float64, xs, ys []float64) float64 {
	s := 0.0
	n := len(xs)
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			d := D[i][j]
			if math.IsInf(d, 0) || d <= 0 {
				continue
			}
			e := fmath.Hypot(xs[i]-xs[j], ys[i]-ys[j]) - d
			s += float64(e*e) / (float64(d * d))
		}
	}
	return s
}
