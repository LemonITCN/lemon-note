package graphviz

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"sort"
)

// circo：环形布局。每个连通分量求双连通分量（块），每块的节点放在一个圆上；块之间按块—割点树展开：
// 子块挂在割点上，圆心沿「父圆心 → 割点」方向向外，同一割点上的多个子块在扇形里分开。根块取最大的块。

func (r *renderer) layoutCirco() {
	adj := r.adjacency()
	comps := componentsOf(adj)
	for _, comp := range comps {
		r.circoComponent(comp, adj)
	}
	r.packComponents(comps)
	r.straightEdges()
}

// biconnected 求分量里的双连通分量（Tarjan，迭代实现），每块是节点列表；桥是两个节点的块。
func biconnected(comp []int, adj [][]int) [][]int {
	n := len(adj)
	disc := make([]int, n)
	low := make([]int, n)
	for _, v := range comp {
		disc[v] = -1
	}
	var blocks [][]int
	type frame struct {
		v, parent, i int
	}
	var estack [][2]int
	t := 0
	root := comp[0]
	disc[root] = t
	low[root] = t
	t++
	stack := []frame{{root, -1, 0}}
	for len(stack) > 0 {
		f := &stack[len(stack)-1]
		if f.i < len(adj[f.v]) {
			w := adj[f.v][f.i]
			f.i++
			if disc[w] == -1 {
				estack = append(estack, [2]int{f.v, w})
				disc[w] = t
				low[w] = t
				t++
				stack = append(stack, frame{w, f.v, 0})
			} else if w != f.parent && disc[w] < disc[f.v] {
				estack = append(estack, [2]int{f.v, w})
				low[f.v] = min(low[f.v], disc[w])
			}
			continue
		}
		v, p := f.v, f.parent
		stack = stack[:len(stack)-1]
		if p < 0 {
			continue
		}
		low[p] = min(low[p], low[v])
		if low[v] >= disc[p] {
			// p 是割点（或根）：弹出一个块
			seen := map[int]bool{}
			var blk []int
			for len(estack) > 0 {
				e := estack[len(estack)-1]
				estack = estack[:len(estack)-1]
				for _, x := range e {
					if !seen[x] {
						seen[x] = true
						blk = append(blk, x)
					}
				}
				if e[0] == p && e[1] == v {
					break
				}
			}
			blocks = append(blocks, blk)
		}
	}
	return blocks
}

type circoBlock struct {
	nodes    []int
	order    []int // 圆上的顺序
	radius   float64
	children map[int][]int // 割点 → 子块
}

func (r *renderer) circoComponent(comp []int, adj [][]int) {
	if len(comp) == 1 {
		gn := r.nodes[comp[0]]
		gn.x, gn.y = 0, 0
		return
	}
	blocks := biconnected(comp, adj)
	if len(blocks) == 0 {
		return
	}
	// 每个节点所在的块
	nodeBlocks := map[int][]int{}
	for b, blk := range blocks {
		for _, v := range blk {
			nodeBlocks[v] = append(nodeBlocks[v], b)
		}
	}
	// 根块：最大的块（同样大时取先出现的节点所在的块）
	rootB := 0
	for b := range blocks {
		if len(blocks[b]) > len(blocks[rootB]) {
			rootB = b
		}
	}
	mindist := float64(float64(num(r.root["mindist"], 1.0)*inch) * 0.4)
	cb := make([]*circoBlock, len(blocks))
	for b, blk := range blocks {
		cb[b] = &circoBlock{nodes: blk, children: map[int][]int{}}
	}
	// 块—割点树：BFS
	parentCut := make([]int, len(blocks))
	visited := make([]bool, len(blocks))
	visited[rootB] = true
	parentCut[rootB] = -1
	queue := []int{rootB}
	for k := 0; k < len(queue); k++ {
		b := queue[k]
		for _, v := range cb[b].nodes {
			for _, c := range nodeBlocks[v] {
				if !visited[c] {
					visited[c] = true
					parentCut[c] = v
					cb[b].children[v] = append(cb[b].children[v], c)
					queue = append(queue, c)
				}
			}
		}
	}
	// 圆上的顺序与半径
	for b, blk := range cb {
		blk.order = circleOrder(blk.nodes, adj, parentCut[b])
		circ := 0.0
		for _, v := range blk.order {
			circ += float64(2*r.nodes[v].radius()) + mindist
		}
		k := len(blk.order)
		if k == 2 {
			a, c := r.nodes[blk.order[0]], r.nodes[blk.order[1]]
			blk.radius = (a.radius() + c.radius() + mindist) / 2
		} else {
			blk.radius = circ / (2 * math.Pi)
			// 相邻两点的弦长不小于两者半径之和加间距
			for i := 0; i < k; i++ {
				a, c := r.nodes[blk.order[i]], r.nodes[blk.order[(i+1)%k]]
				blk.radius = math.Max(blk.radius, (a.radius()+c.radius()+mindist)/(float64(2*fmath.Sin(math.Pi/float64(k)))))
			}
		}
	}
	pos := map[int]pt{}
	// 子树半径：从块圆心算起能装下整棵子树
	var extent func(b int) float64
	ext := map[int]float64{}
	extent = func(b int) float64 {
		if e, ok := ext[b]; ok {
			return e
		}
		blk := cb[b]
		e := blk.radius
		for _, v := range blk.order {
			e = math.Max(e, blk.radius+r.nodes[v].radius())
			for _, c := range blk.children[v] {
				e = math.Max(e, blk.radius+float64(2*extent(c)))
			}
		}
		ext[b] = e
		return e
	}
	var placeBlock func(b int, center pt, startAng float64)
	placeBlock = func(b int, center pt, startAng float64) {
		blk := cb[b]
		k := len(blk.order)
		// 按节点大小分配圆周（大的节点占的角度多）
		total := 0.0
		for _, v := range blk.order {
			total += float64(2*r.nodes[v].radius()) + mindist
		}
		ang := startAng
		angles := make([]float64, k)
		for i, v := range blk.order {
			share := float64(float64((float64(2*r.nodes[v].radius())+mindist)/total*2) * math.Pi)
			if i > 0 {
				prev := float64(float64((float64(2*r.nodes[blk.order[i-1]].radius())+mindist)/total*2) * math.Pi)
				ang += (prev + share) / 2
			}
			angles[i] = ang
		}
		for i, v := range blk.order {
			if i == 0 && parentCut[b] >= 0 {
				continue // 割点已放好
			}
			pos[v] = pt{center[0] + float64(blk.radius*fmath.Cos(angles[i])), center[1] + float64(blk.radius*fmath.Sin(angles[i]))}
		}
		for i, v := range blk.order {
			ch := blk.children[v]
			if len(ch) == 0 {
				continue
			}
			out := angles[i] // 向外的方向
			// 子块按扇形分开：每个子块要的角度按它整棵子树（从割点看）张开的角度算，合计超过 270° 时按比例压缩
			want := make([]float64, len(ch))
			sum := 0.0
			for j, c := range ch {
				// 从割点看子树张开的角度：两点块（桥）的子树在远端节点处，环形块的子树以块圆心为中心
				rc := math.Max(cb[c].radius, 1)
				e, dist := extent(c), rc
				if len(cb[c].order) == 2 {
					e, dist = math.Max(extent(c)-rc, 1), float64(2*rc)
				}
				want[j] = float64(2 * fmath.Asin(math.Min(1, float64(e*1.2)/dist)))
				sum += want[j]
			}
			limit := 1.5 * math.Pi
			if parentCut[b] < 0 && k == 1 {
				limit = 2 * math.Pi
			}
			scale := 1.0
			if sum > limit {
				scale = limit / sum
			}
			a := out - float64(sum*scale)/2
			for j, c := range ch {
				dir := a + float64(want[j]*scale)/2
				a += float64(want[j] * scale)
				if len(ch) == 1 {
					dir = out
				}
				d := cb[c].radius
				cp := pos[v]
				cc := pt{cp[0] + float64(d*fmath.Cos(dir)), cp[1] + float64(d*fmath.Sin(dir))}
				// 割点在子块圆上：指向割点的角度
				// 圆心推远后子块的圆不再经过割点，割点之外的节点照样从这个角度起排在圆上
				back := fmath.Atan2(cp[1]-cc[1], cp[0]-cc[0])
				placeBlock(c, cc, back)
			}
		}
	}
	// 根块：圆心在原点，第一个节点在左边
	placeBlock(rootB, pt{0, 0}, math.Pi)
	for _, v := range comp {
		p, ok := pos[v]
		if !ok {
			continue
		}
		r.nodes[v].x, r.nodes[v].y = p[0], p[1]
	}
	r.overlapNodes(comp, 4)
}

// circleOrder 给块里的节点排圆上的顺序：从割点（根块从编号最小的节点）出发深度优先，邻居按编号，
// 环状的块得到环的顺序，交叉少。first 为父割点（-1 = 根块）。
func circleOrder(nodes []int, adj [][]int, first int) []int {
	in := map[int]bool{}
	for _, v := range nodes {
		in[v] = true
	}
	start := first
	if start < 0 || !in[start] {
		start = nodes[0]
		for _, v := range nodes {
			if v < start {
				start = v
			}
		}
	}
	seen := map[int]bool{start: true}
	order := []int{start}
	var dfs func(v int)
	dfs = func(v int) {
		nb := append([]int(nil), adj[v]...)
		sort.Ints(nb)
		for _, w := range nb {
			if in[w] && !seen[w] {
				seen[w] = true
				order = append(order, w)
				dfs(w)
			}
		}
	}
	dfs(start)
	for _, v := range nodes {
		if !seen[v] {
			order = append(order, v)
		}
	}
	return order
}
