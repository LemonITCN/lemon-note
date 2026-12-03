package desktop

import (
	"fmt"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/linkindex"
)

// 图谱标签显示阈值：节点少时全部显示；多时中心与链接最多的总是显示，其余按重要程度逐级出现。
func TestGraphLabelZooms(t *testing.T) {
	small := linkindex.Graph{Bounds: [4]float64{0, 0, 100, 100}}
	for i := 0; i < 10; i++ {
		small.Nodes = append(small.Nodes, linkindex.GraphNode{ID: fmt.Sprint(i)})
	}
	for _, z := range labelZooms(small, "") {
		if z != 0 {
			t.Fatal("节点少时标签应总是显示")
		}
	}
	big := linkindex.Graph{Bounds: [4]float64{-500, -500, 500, 500}}
	for i := 0; i < 200; i++ {
		big.Nodes = append(big.Nodes, linkindex.GraphNode{ID: fmt.Sprint(i), Links: 200 - i})
	}
	z := labelZooms(big, "150")
	if z[0] != 0 || z[11] != 0 || z[150] != 0 {
		t.Fatalf("链接最多的与中心页面应总是显示：%v %v %v", z[0], z[11], z[150])
	}
	if !(z[20] > 0 && z[199] > z[20]) {
		t.Fatalf("越不重要的节点越晚显示标签：%v %v", z[20], z[199])
	}
}
