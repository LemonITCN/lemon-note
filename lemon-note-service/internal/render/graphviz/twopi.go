package graphviz

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"sort"
	"strings"
)

// twopi：放射布局。中心取 root 属性（图的 root=节点名，或节点的 root=true），没写时取离心率最小的节点；
// 按 BFS 层放在同心圆上，每个节点分到的角度与它子树的叶子数成比例（同 Graphviz），
// 圆的半径至少相隔 ranksep（缺省 1 英寸），且保证同一圈上的节点不挤在一起。

func (r *renderer) layoutTwopi() {
	adj := r.adjacency()
	comps := componentsOf(adj)
	rootName := strings.TrimSpace(plainValue(r.root["root"]))
	for _, comp := range comps {
		r.twopiComponent(comp, adj, rootName)
	}
	r.packComponents(comps)
	r.straightEdges()
}

func bfsDepth(src int, adj [][]int, dist []int, queue []int) int {
	for i := range dist {
		dist[i] = -1
	}
	dist[src] = 0
	queue = append(queue[:0], src)
	ecc := 0
	for k := 0; k < len(queue); k++ {
		v := queue[k]
		for _, w := range adj[v] {
			if dist[w] < 0 {
				dist[w] = dist[v] + 1
				ecc = max(ecc, dist[w])
				queue = append(queue, w)
			}
		}
	}
	return ecc
}

func (r *renderer) twopiComponent(comp []int, adj [][]int, rootName string) {
	if len(comp) == 1 {
		gn := r.nodes[comp[0]]
		gn.x, gn.y = 0, 0
		return
	}
	root := -1
	for _, v := range comp {
		gn := r.nodes[v]
		if rootName != "" && gn.n.name == rootName {
			root = v
			break
		}
	}
	if root < 0 {
		for _, v := range comp {
			if isTrue(r.nodes[v].n.attr["root"]) {
				root = v
				break
			}
		}
	}
	if root < 0 {
		// 离心率最小的节点（大图只在度数最高的若干节点里找）
		cands := comp
		if len(comp) > 400 {
			cands = topDegree(comp, adj, 40)
		}
		dist := make([]int, len(adj))
		queue := make([]int, 0, len(comp))
		best := math.MaxInt
		for _, v := range cands {
			e := bfsDepth(v, adj, dist, queue)
			if e < best || (e == best && v < root) {
				best, root = e, v
			}
		}
	}
	// BFS 树（子节点按编号）
	parent := map[int]int{root: -1}
	depth := map[int]int{root: 0}
	children := map[int][]int{}
	order := []int{root}
	for k := 0; k < len(order); k++ {
		v := order[k]
		for _, w := range adj[v] {
			if _, ok := parent[w]; !ok {
				parent[w] = v
				depth[w] = depth[v] + 1
				children[v] = append(children[v], w)
				order = append(order, w)
			}
		}
	}
	// 叶子数
	leaves := map[int]float64{}
	for k := len(order) - 1; k >= 0; k-- {
		v := order[k]
		if len(children[v]) == 0 {
			leaves[v] = 1
			continue
		}
		s := 0.0
		for _, c := range children[v] {
			s += leaves[c]
		}
		leaves[v] = s
	}
	// 角度区间
	span := map[int][2]float64{root: {0, 2 * math.Pi}}
	angle := map[int]float64{root: 0}
	for _, v := range order {
		sp := span[v]
		a := sp[0]
		for _, c := range children[v] {
			w := float64((sp[1]-sp[0])*leaves[c]) / leaves[v]
			span[c] = [2]float64{a, a + w}
			angle[c] = a + w/2
			a += w
		}
	}
	// 每层半径
	maxD := 0
	for _, v := range order {
		maxD = max(maxD, depth[v])
	}
	sep := float64(math.Max(0.1, num(strings.Fields(plainValue(r.root["ranksep"]) + " 1")[0], 1)) * inch)
	levelR := make([]float64, maxD+1)
	maxRad := make([]float64, maxD+1)
	for _, v := range order {
		maxRad[depth[v]] = math.Max(maxRad[depth[v]], r.nodes[v].radius())
	}
	for d := 1; d <= maxD; d++ {
		rr := levelR[d-1] + math.Max(sep, maxRad[d-1]+maxRad[d]+12)
		// 同一圈上相邻节点不重叠：按相邻两点的角距算
		var ring []int
		for _, v := range order {
			if depth[v] == d {
				ring = append(ring, v)
			}
		}
		for i := range ring {
			a := r.nodes[ring[i]]
			var gapAng float64
			if len(ring) == 1 {
				continue
			}
			j := (i + 1) % len(ring)
			gapAng = angle[ring[j]] - angle[ring[i]]
			if gapAng <= 0 {
				gapAng += 2 * math.Pi
			}
			need := a.radius() + r.nodes[ring[j]].radius() + 6
			if gapAng < math.Pi {
				// 弦长 2R sin(θ/2) ≥ need
				rr = math.Max(rr, need/(float64(2*fmath.Sin(gapAng/2))))
			}
		}
		levelR[d] = rr
	}
	for _, v := range order {
		d := depth[v]
		a := angle[v]
		r.nodes[v].x = float64(levelR[d] * fmath.Cos(a))
		r.nodes[v].y = float64(levelR[d] * fmath.Sin(a))
	}
	r.overlapNodes(comp, 4)
}

// topDegree 取度数最高的 k 个节点（同度按编号）。
func topDegree(comp []int, adj [][]int, k int) []int {
	out := append([]int(nil), comp...)
	sort.SliceStable(out, func(a, b int) bool {
		da, db := len(adj[out[a]]), len(adj[out[b]])
		if da != db {
			return da > db
		}
		return out[a] < out[b]
	})
	if len(out) > k {
		out = out[:k]
	}
	return out
}
