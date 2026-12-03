package layout

import "math"

// RankConstraints 是分层的附加约束（Graphviz dot 的 rank=same/min/max/source/sink 与 constraint=false）。
type RankConstraints struct {
	Same   [][]string // 每组节点放在同一层
	Min    []string   // 放在最上层（可以与别的节点同层）
	Source []string   // 独占最上层
	Max    []string   // 放在最下层（可以与别的节点同层）
	Sink   []string   // 独占最下层
	Free   []bool     // 与 Graph.Edges 一一对应：为真的连线不参与分层（照常画出）；可以比 Edges 短
}

// LayoutRanked 与 Layout 相同，但分层时满足 rc 的约束。rc 为空时结果与 Layout 一样。
func LayoutRanked(g *Graph, rc *RankConstraints) *Result {
	s := &lay{g: g}
	s.init()
	s.build()
	if rc == nil {
		s.rankNodes()
	} else {
		s.rankNodesConstrained(rc)
	}
	s.buildLayered()
	s.order()
	s.positionX()
	s.positionY()
	return s.output()
}

// rankNodesConstrained 同 rankNodes：同层组先合并成一个顶点再求解；min/max 组合并后连到其余全部顶点（长度 0），
// source/sink 组长度为一层。不参与分层的连线跳过。
func (s *lay) rankNodesConstrained(rc *RankConstraints) {
	g := s.g
	n := len(s.nodeIDs)
	// 并查集合并同层组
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
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			if ra < rb {
				parent[rb] = ra
			} else {
				parent[ra] = rb
			}
		}
	}
	group := func(ids []string) int {
		first := -1
		for _, id := range ids {
			v, ok := s.nodeIdx[id]
			if !ok {
				continue
			}
			if first < 0 {
				first = v
			} else {
				union(first, v)
			}
		}
		return first
	}
	for _, grp := range rc.Same {
		group(grp)
	}
	minV, srcV := group(rc.Min), group(rc.Source)
	maxV, sinkV := group(rc.Max), group(rc.Sink)
	// 顶点编号：每个并查集代表一个
	rep := make([]int, n)
	repIdx := map[int]int{}
	verts := 0
	for v := 0; v < n; v++ {
		r := find(v)
		i, ok := repIdx[r]
		if !ok {
			i = verts
			repIdx[r] = i
			verts++
		}
		rep[v] = i
	}
	nReps := verts
	var edges []nsEdge
	s.routes = make([]routeInfo, len(g.Edges))
	loopCount := map[int]int{}
	for i, e := range g.Edges {
		a, ok1 := s.resolve(e.From)
		b, ok2 := s.resolve(e.To)
		if !ok1 || !ok2 {
			continue
		}
		r := &s.routes[i]
		r.from, r.to, r.label = a, b, -1
		free := i < len(rc.Free) && rc.Free[i]
		minlen := float64(float64(max(1, e.MinLen)) * 2)
		w := e.Weight
		if w <= 0 {
			w = 1
		}
		if a.node >= 0 && b.node >= 0 {
			r.ok = true
			if a.node == b.node {
				r.loop = true
				lw, lh := s.inner(e.LabelW, e.LabelH)
				s.loops = append(s.loops, loopInfo{edge: i, node: a.node, lw: lw, lh: lh, k: loopCount[a.node]})
				loopCount[a.node]++
				continue
			}
			if free || rep[a.node] == rep[b.node] {
				continue
			}
			edges = append(edges, nsEdge{rep[a.node], rep[b.node], minlen, w})
			continue
		}
		if a.cl >= 0 && b.cl >= 0 && (s.isAncestor(a.cl, b.cl) || s.isAncestor(b.cl, a.cl)) {
			continue
		}
		if a.cl >= 0 && b.node >= 0 && s.isAncestor(a.cl, s.nodeCl[b.node]) {
			continue
		}
		if b.cl >= 0 && a.node >= 0 && s.isAncestor(b.cl, s.nodeCl[a.node]) {
			continue
		}
		r.ok = true
		if free {
			continue
		}
		us, vs := s.members(a), s.members(b)
		gate := verts
		verts++
		for _, u := range us {
			edges = append(edges, nsEdge{rep[u], gate, minlen / 2, w / float64(len(us))})
		}
		for _, v := range vs {
			edges = append(edges, nsEdge{gate, rep[v], minlen / 2, w / float64(len(vs))})
		}
	}
	// 最上 / 最下层约束：只连到真实节点的代表，权重为 0（不影响目标，只约束）
	pin := func(v int, up bool, minlen float64) {
		if v < 0 {
			return
		}
		pv := rep[v]
		for o := 0; o < nReps; o++ {
			if o == pv {
				continue
			}
			if (minV >= 0 && o == rep[minV]) || (srcV >= 0 && o == rep[srcV]) || (maxV >= 0 && o == rep[maxV]) || (sinkV >= 0 && o == rep[sinkV]) {
				continue
			}
			if up {
				edges = append(edges, nsEdge{pv, o, minlen, 0})
			} else {
				edges = append(edges, nsEdge{o, pv, minlen, 0})
			}
		}
	}
	// 先放真正的约束边，再去环（去环按输入顺序，约束边在前时优先保留连线方向之外的约束）
	var cons []nsEdge
	keep := edges
	edges = nil
	pin(minV, true, 0)
	pin(srcV, true, 2)
	pin(maxV, false, 0)
	pin(sinkV, false, 2)
	if srcV >= 0 && minV >= 0 && rep[srcV] != rep[minV] {
		edges = append(edges, nsEdge{rep[srcV], rep[minV], 2, 0})
	}
	if sinkV >= 0 && maxV >= 0 && rep[sinkV] != rep[maxV] {
		edges = append(edges, nsEdge{rep[maxV], rep[sinkV], 2, 0})
	}
	cons = edges
	edges = removeCycles(verts, append(keep, cons...))
	val := networkSimplex(verts, edges, 20*verts+200)
	s.rank = make([]int, n)
	for v := 0; v < n; v++ {
		s.rank[v] = int(math.Round(val[rep[v]]))
	}
}
