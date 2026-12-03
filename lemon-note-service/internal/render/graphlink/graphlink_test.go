package graphlink

import (
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/linkindex"
)

func TestHookInstalledAndApplied(t *testing.T) {
	if linkindex.Layout == nil {
		t.Fatal("导入本包后 linkindex.Layout 应已设置")
	}
	g := &linkindex.Graph{
		Nodes: []linkindex.GraphNode{{ID: "a", R: 6}, {ID: "b", R: 4}, {ID: "c", R: 4}, {ID: "d", R: 4}},
		Edges: []linkindex.GraphEdge{{A: "a", B: "b"}, {A: "a", B: "c"}, {A: "c", B: "d"}},
	}
	linkindex.Layout(g, linkindex.GraphOptions{Pinned: map[string][2]float64{"a": {10, 20}}})
	if g.Nodes[0].X != 10 || g.Nodes[0].Y != 20 {
		t.Fatalf("固定节点应留在原位：%+v", g.Nodes[0])
	}
	distinct := map[[2]float64]bool{}
	for _, n := range g.Nodes {
		distinct[[2]float64{n.X, n.Y}] = true
		if n.R <= 0 {
			t.Fatalf("半径 %+v", n)
		}
	}
	if len(distinct) != 4 {
		t.Fatalf("节点应各有位置：%+v", g.Nodes)
	}
	b := g.Bounds
	if !(b[0] < b[2] && b[1] < b[3]) {
		t.Fatalf("外框 %v", b)
	}
}
