// Package graphlink 把公共引擎的图谱布局（render/graph）接到服务端链接索引（linkindex.Layout）上：
// 导入本包（空导入即可）后 /api/graph 返回 laid_out: true，网页版、核心与服务端用同一份布局结果。
// 单独成包是为了让 render/graph 保持零依赖（核心、移动端也能单独用）。
package graphlink

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/linkindex"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/graph"
)

func init() { linkindex.Layout = Apply }

// Apply 按 graph.Layout 给图谱排位置：节点半径沿用 linkindex 给的 R，固定节点取 o.Pinned，外框写回 g.Bounds。
func Apply(g *linkindex.Graph, o linkindex.GraphOptions) {
	nodes := make([]graph.Node, len(g.Nodes))
	for i, n := range g.Nodes {
		nodes[i] = graph.Node{ID: n.ID, R: n.R}
	}
	edges := make([]graph.Edge, len(g.Edges))
	for i, e := range g.Edges {
		edges[i] = graph.Edge{A: e.A, B: e.B}
	}
	res := graph.Layout(nodes, edges, graph.Options{Pinned: o.Pinned})
	for i := range g.Nodes {
		g.Nodes[i].X, g.Nodes[i].Y, g.Nodes[i].R = round2(res.X[i]), round2(res.Y[i]), round2(res.R[i])
	}
	g.Bounds = [4]float64{round2(res.Bounds[0]), round2(res.Bounds[1]), round2(res.Bounds[2]), round2(res.Bounds[3])}
}

func round2(v float64) float64 {
	if v < 0 {
		return -float64(int64(float64(-v*100)+0.5)) / 100
	}
	return float64(int64(float64(v*100)+0.5)) / 100
}
