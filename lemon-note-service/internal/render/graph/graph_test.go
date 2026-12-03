package graph

import (
	"encoding/json"
	"fmt"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"os"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/golden"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

func ring(n int, prefix string) ([]Node, []Edge) {
	var ns []Node
	var es []Edge
	for i := 0; i < n; i++ {
		ns = append(ns, Node{ID: fmt.Sprintf("%s%d", prefix, i)})
		es = append(es, Edge{A: fmt.Sprintf("%s%d", prefix, i), B: fmt.Sprintf("%s%d", prefix, (i+1)%n)})
	}
	return ns, es
}

// 金样用的图：星形、链、环、两个团、孤立点、树。
func samples() map[string]func() ([]Node, []Edge, Options) {
	return map[string]func() ([]Node, []Edge, Options){
		"star": func() ([]Node, []Edge, Options) {
			ns := []Node{{ID: "c"}}
			var es []Edge
			for i := 0; i < 12; i++ {
				id := fmt.Sprintf("s%d", i)
				ns = append(ns, Node{ID: id})
				es = append(es, Edge{A: "c", B: id})
			}
			return ns, es, Options{}
		},
		"chain": func() ([]Node, []Edge, Options) {
			var ns []Node
			var es []Edge
			for i := 0; i < 15; i++ {
				ns = append(ns, Node{ID: fmt.Sprintf("n%02d", i)})
				if i > 0 {
					es = append(es, Edge{A: fmt.Sprintf("n%02d", i-1), B: fmt.Sprintf("n%02d", i)})
				}
			}
			return ns, es, Options{}
		},
		"ring": func() ([]Node, []Edge, Options) { ns, es := ring(20, "r"); return ns, es, Options{} },
		"two-cliques": func() ([]Node, []Edge, Options) {
			var ns []Node
			var es []Edge
			for _, p := range []string{"a", "b"} {
				for i := 0; i < 6; i++ {
					ns = append(ns, Node{ID: fmt.Sprintf("%s%d", p, i)})
					for j := 0; j < i; j++ {
						es = append(es, Edge{A: fmt.Sprintf("%s%d", p, i), B: fmt.Sprintf("%s%d", p, j)})
					}
				}
			}
			es = append(es, Edge{A: "a0", B: "b0"})
			return ns, es, Options{}
		},
		"orphans": func() ([]Node, []Edge, Options) {
			ns, es := ring(6, "r")
			for i := 0; i < 8; i++ {
				ns = append(ns, Node{ID: fmt.Sprintf("o%d", i)})
			}
			return ns, es, Options{}
		},
		"tree": func() ([]Node, []Edge, Options) {
			var ns []Node
			var es []Edge
			for i := 0; i < 31; i++ {
				ns = append(ns, Node{ID: fmt.Sprintf("t%02d", i)})
				if i > 0 {
					es = append(es, Edge{A: fmt.Sprintf("t%02d", (i-1)/2), B: fmt.Sprintf("t%02d", i)})
				}
			}
			return ns, es, Options{}
		},
		"pinned": func() ([]Node, []Edge, Options) {
			ns, es := ring(10, "p")
			return ns, es, Options{Pinned: map[string][2]float64{"p0": {200, 0}, "p5": {-200, 0}}}
		},
		"hub-tags": func() ([]Node, []Edge, Options) {
			var ns []Node
			var es []Edge
			for i := 0; i < 4; i++ {
				ns = append(ns, Node{ID: fmt.Sprintf("#tag%d", i), R: 6})
			}
			for i := 0; i < 24; i++ {
				id := fmt.Sprintf("page%02d", i)
				ns = append(ns, Node{ID: id})
				es = append(es, Edge{A: id, B: fmt.Sprintf("#tag%d", i%4)})
				if i%3 == 0 {
					es = append(es, Edge{A: id, B: fmt.Sprintf("#tag%d", (i+1)%4)})
				}
			}
			return ns, es, Options{}
		},
		"grid": func() ([]Node, []Edge, Options) {
			var ns []Node
			var es []Edge
			id := func(x, y int) string { return fmt.Sprintf("g%d_%d", x, y) }
			for x := 0; x < 6; x++ {
				for y := 0; y < 6; y++ {
					ns = append(ns, Node{ID: id(x, y)})
					if x > 0 {
						es = append(es, Edge{A: id(x-1, y), B: id(x, y)})
					}
					if y > 0 {
						es = append(es, Edge{A: id(x, y-1), B: id(x, y)})
					}
				}
			}
			return ns, es, Options{}
		},
		"dup-and-bad-edges": func() ([]Node, []Edge, Options) {
			ns := []Node{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "a"}}
			es := []Edge{{A: "a", B: "b"}, {A: "b", B: "a"}, {A: "a", B: "a"}, {A: "x", B: "b"}, {A: "b", B: "c"}}
			return ns, es, Options{}
		},
	}
}

// draw 把布局画成场景（金样与人工检查）。
func draw(ns []Node, es []Edge, r Result) *scene.Scene {
	b := r.Bounds
	pad := 20.0
	sc := scene.New(b[2]-b[0]+2*pad, b[3]-b[1]+2*pad, "#ffffff")
	pos := map[string]int{}
	for i, n := range ns {
		if _, ok := pos[n.ID]; !ok {
			pos[n.ID] = i
		}
	}
	tx, ty := pad-b[0], pad-b[1]
	for _, e := range es {
		a, ok1 := pos[e.A]
		c, ok2 := pos[e.B]
		if !ok1 || !ok2 || a == c {
			continue
		}
		sc.Add(&scene.Line{X1: r.X[a] + tx, Y1: r.Y[a] + ty, X2: r.X[c] + tx, Y2: r.Y[c] + ty, Stroke: "#9a9994"})
	}
	for i := range ns {
		sc.Add(&scene.Circle{CX: r.X[i] + tx, CY: r.Y[i] + ty, R: r.R[i], Fill: "#2f6fde"})
	}
	return sc
}

func TestGolden(t *testing.T) {
	for name, mk := range samples() {
		ns, es, o := mk()
		r := Layout(ns, es, o)
		golden.Assert(t, "testdata/"+name+".svg", []byte(scene.SVG(draw(ns, es, r), nil, scene.SVGOptions{})))
		if out := os.Getenv("LEMON_GRAPH_OUT"); out != "" {
			_ = os.WriteFile(out+"/"+name+".svg", []byte(scene.SVG(draw(ns, es, r), nil, scene.SVGOptions{})), 0o644)
		}
	}
}

func TestDeterministic(t *testing.T) {
	ns, es, o := samples()["two-cliques"]()
	a, _ := json.Marshal(Layout(ns, es, o))
	b, _ := json.Marshal(Layout(ns, es, o))
	if string(a) != string(b) {
		t.Fatal("同样输入应得到同样结果")
	}
}

func TestPinnedStay(t *testing.T) {
	ns, es, o := samples()["pinned"]()
	r := Layout(ns, es, o)
	if r.X[0] != 200 || r.Y[0] != 0 || r.X[5] != -200 {
		t.Fatalf("固定节点被挪动：%v %v", r.X[0], r.X[5])
	}
	// 其余节点在两个固定点之间展开
	for i := range ns {
		if r.X[i] < -260 || r.X[i] > 260 {
			t.Errorf("节点 %s 离得太远：%v", ns[i].ID, r.X[i])
		}
	}
}

func TestNoOverlapAndConnectedCloser(t *testing.T) {
	ns, es, o := samples()["two-cliques"]()
	r := Layout(ns, es, o)
	for i := range ns {
		for j := i + 1; j < len(ns); j++ {
			if d := fmath.Hypot(r.X[i]-r.X[j], r.Y[i]-r.Y[j]); d < r.R[i]+r.R[j]-0.5 {
				t.Errorf("%s 与 %s 重叠：%.2f", ns[i].ID, ns[j].ID, d)
			}
		}
	}
	// 团内平均距离小于团间
	in, out := 0.0, 0.0
	ni, no := 0, 0
	for i := range ns {
		for j := i + 1; j < len(ns); j++ {
			d := fmath.Hypot(r.X[i]-r.X[j], r.Y[i]-r.Y[j])
			if ns[i].ID[0] == ns[j].ID[0] {
				in += d
				ni++
			} else {
				out += d
				no++
			}
		}
	}
	if in/float64(ni) >= out/float64(no) {
		t.Fatalf("团内平均距离 %.1f 应小于团间 %.1f", in/float64(ni), out/float64(no))
	}
}

func TestIncrementalStable(t *testing.T) {
	ns, es, o := samples()["tree"]()
	r := Layout(ns, es, o)
	prev := map[string][2]float64{}
	for i, n := range ns {
		prev[n.ID] = [2]float64{r.X[i], r.Y[i]}
	}
	ns = append(ns, Node{ID: "new"})
	es = append(es, Edge{A: "t00", B: "new"})
	r2 := Layout(ns, es, Options{Prev: prev})
	moved := 0.0
	for i := range ns[:len(ns)-1] {
		moved += fmath.Hypot(r2.X[i]-r.X[i], r2.Y[i]-r.Y[i])
	}
	if avg := moved / float64(len(ns)-1); avg > 30 {
		t.Fatalf("增量重排平均挪动 %.1f，太大", avg)
	}
}

func TestLargeCoarsened(t *testing.T) {
	var ns []Node
	var es []Edge
	n := 5000
	seed := uint32(7)
	rnd := func(k int) int { seed = seed*1664525 + 1013904223; return int(seed>>8) % k }
	for i := 0; i < n; i++ {
		ns = append(ns, Node{ID: fmt.Sprintf("n%d", i)})
		if i > 0 {
			es = append(es, Edge{A: fmt.Sprintf("n%d", i), B: fmt.Sprintf("n%d", rnd(i))})
		}
	}
	for i := 0; i < n/2; i++ {
		es = append(es, Edge{A: fmt.Sprintf("n%d", rnd(n)), B: fmt.Sprintf("n%d", rnd(n))})
	}
	start := time.Now()
	r := Layout(ns, es, Options{})
	el := time.Since(start)
	if el > 20*time.Second {
		t.Fatalf("5000 节点用了 %v", el)
	}
	for i := range ns {
		if math.IsNaN(r.X[i]) || math.IsNaN(r.Y[i]) || math.IsInf(r.X[i], 0) {
			t.Fatalf("坐标非法：%d", i)
		}
	}
	t.Logf("5000 节点 %v，外框 %v", el, r.Bounds)
}

func TestEmptyAndSingle(t *testing.T) {
	r := Layout(nil, nil, Options{})
	if len(r.X) != 0 {
		t.Fatal("空图")
	}
	r = Layout([]Node{{ID: "x"}}, nil, Options{})
	if r.X[0] != 0 || r.Y[0] != 0 || r.R[0] != 4 {
		t.Fatalf("单个节点 %+v", r)
	}
}
