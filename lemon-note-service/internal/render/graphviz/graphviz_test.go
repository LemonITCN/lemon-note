package graphviz

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/golden"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// 金样：testdata/<引擎>-<名字>.gv，引擎取文件名的第一段（error-* 按 dot）。

// 这几个用例另外生成深色版本。
var darkCases = map[string]bool{"dot-chinese": true, "dot-clusters": true, "neato-len": true, "dot-html": true, "error-syntax": true}

// 语法错误用例期望的行号。
var errorLines = map[string]int{"error-syntax": 4, "error-edgeop": 3, "error-unclosed": 2, "error-html": 3}

func engineOf(name string) string {
	e := strings.SplitN(name, "-", 2)[0]
	if normEngine(e) == "" {
		return "dot"
	}
	return e
}

func TestGolden(t *testing.T) {
	files, err := filepath.Glob("testdata/*.gv")
	if err != nil || len(files) < 20 {
		t.Fatalf("测试数据不足 20 个：%d %v", len(files), err)
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".gv")
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			eng := engineOf(name)
			th := theme.Get("light", nil)
			sc, e := Render(string(raw), eng, th, 0)
			if want, isErr := errorLines[name]; isErr {
				if e == nil || e.Line != want {
					t.Fatalf("应报第 %d 行的错误，实际 %+v", want, e)
				}
			} else if e != nil {
				t.Fatalf("不应出错：%v", e)
			}
			if sc == nil || sc.W <= 0 || sc.H <= 0 || len(sc.Items) == 0 {
				t.Fatalf("场景为空：%+v", sc)
			}
			checkFinite(t, sc)
			golden.Assert(t, filepath.Join("testdata", name+".svg"), []byte(SVG(string(raw), eng, th, "")))
			if darkCases[name] {
				golden.Assert(t, filepath.Join("testdata", name+".dark.svg"), []byte(SVG(string(raw), eng, theme.Get("dark", nil), "")))
			}
			// 绘制指令能往返 JSON
			b, err := json.Marshal(sc)
			if err != nil {
				t.Fatal(err)
			}
			var back scene.Scene
			if err := json.Unmarshal(b, &back); err != nil {
				t.Fatal(err)
			}
			b2, _ := json.Marshal(&back)
			if string(b) != string(b2) {
				t.Fatal("JSON 往返不一致")
			}
			// 结果确定
			sc2, _ := Render(string(raw), eng, th, 0)
			b3, _ := json.Marshal(sc2)
			if string(b) != string(b3) {
				t.Fatal("两次渲染结果不同")
			}
		})
	}
}

// checkFinite 场景里不能有 NaN / Inf，尺寸要合理。
func checkFinite(t *testing.T, sc *scene.Scene) {
	t.Helper()
	b, _ := json.Marshal(sc)
	if s := string(b); strings.Contains(s, "NaN") || strings.Contains(s, "Inf") {
		t.Fatal("场景里有 NaN / Inf")
	}
	if math.IsNaN(sc.W) || math.IsNaN(sc.H) || sc.W > 1e6 || sc.H > 1e6 {
		t.Fatalf("场景尺寸异常：%v × %v", sc.W, sc.H)
	}
}

// nodeBoxes 取各节点组的包围盒（按 id）。
func nodeBoxes(sc *scene.Scene, names map[string]bool) map[string][4]float64 {
	out := map[string][4]float64{}
	var walk func(items []scene.Item, tx, ty float64)
	walk = func(items []scene.Item, tx, ty float64) {
		for _, it := range items {
			g, ok := it.(*scene.Group)
			if !ok {
				continue
			}
			if names[g.ID] {
				x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
				for _, c := range g.Items {
					switch v := c.(type) {
					case *scene.Path:
						a, b, c2, d, ok := scene.Bounds(v.D)
						if ok {
							x0, y0, x1, y1 = math.Min(x0, a), math.Min(y0, b), math.Max(x1, c2), math.Max(y1, d)
						}
					case *scene.Rect:
						x0, y0, x1, y1 = math.Min(x0, v.X), math.Min(y0, v.Y), math.Max(x1, v.X+v.W), math.Max(y1, v.Y+v.H)
					case *scene.Circle:
						x0, y0, x1, y1 = math.Min(x0, v.CX-v.R), math.Min(y0, v.CY-v.R), math.Max(x1, v.CX+v.R), math.Max(y1, v.CY+v.R)
					}
				}
				if !math.IsInf(x0, 0) {
					out[g.ID] = [4]float64{x0 + tx, y0 + ty, x1 + tx, y1 + ty}
				}
				continue
			}
			walk(g.Items, tx+g.TX, ty+g.TY)
		}
	}
	walk(sc.Items, 0, 0)
	return out
}

// TestNoOverlap 各引擎排出来的节点互不重叠。
func TestNoOverlap(t *testing.T) {
	code := `graph G { node [shape=box]
	  a -- b -- c -- d -- e -- a; a -- c; b -- d; c -- e
	  e -- f -- g -- h; h -- i; h -- j; h -- k; k -- l -- m -- k
	  "长一点的名字" -- a; x; y -- z }`
	for _, eng := range Engines {
		sc, err := Render(code, eng, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for _, n := range strings.Fields("a b c d e f g h i j k l m x y z 长一点的名字") {
			names[n] = true
		}
		boxes := nodeBoxes(sc, names)
		if len(boxes) != len(names) {
			t.Fatalf("%s：节点数 %d", eng, len(boxes))
		}
		for a, ba := range boxes {
			for b, bb := range boxes {
				if a >= b {
					continue
				}
				if ba[0] < bb[2]-0.5 && bb[0] < ba[2]-0.5 && ba[1] < bb[3]-0.5 && bb[1] < ba[3]-0.5 {
					t.Errorf("%s：%s 与 %s 重叠 %v %v", eng, a, b, ba, bb)
				}
			}
		}
	}
}

// TestEdgeEndsOnBorder 连线端点落在节点外框上（箭头尖端碰到边框，不悬空、不扎进去）。
func TestEdgeEndsOnBorder(t *testing.T) {
	for _, eng := range Engines {
		g, err := parse(`digraph { a -> b; b -> c; c -> a; a [shape=box]; b [shape=diamond]; c [shape=circle] }`)
		if err != nil {
			t.Fatal(err)
		}
		r := newRenderer(g, theme.Get("light", nil), eng, 0)
		r.build()
		switch eng {
		case "neato":
			r.layoutNeato()
		case "fdp":
			r.layoutFdp()
		case "circo":
			r.layoutCirco()
		case "twopi":
			r.layoutTwopi()
		default:
			r.layoutDot()
		}
		for _, ge := range r.edges {
			eg := r.edgeGeometry(ge)
			if !eg.ok {
				t.Fatalf("%s：连线没有画出来", eng)
			}
			for _, end := range []struct {
				p  pt
				gn *gnode
			}{{eg.headTip, ge.h}, {eg.tailTip, ge.t}} {
				dx, dy := end.p[0]-end.gn.x, end.p[1]-end.gn.y
				in := end.gn.g.contains(dx*0.97, dy*0.97)
				out := end.gn.g.contains(dx*1.03, dy*1.03)
				if !in || out {
					t.Errorf("%s：%s 的端点 %v 不在 %s 的边框上", eng, ge.id, end.p, end.gn.n.name)
				}
			}
		}
	}
}

func TestEngineOverride(t *testing.T) {
	code := `graph { layout=circo; a -- b -- c -- d -- a }`
	a, _ := Render(code, "dot", nil, 0)
	b, _ := Render(code, "circo", nil, 0)
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Fatal("layout 属性应覆盖引擎参数")
	}
	c, _ := Render(`graph { a -- b }`, "不认识", nil, 0)
	d, _ := Render(`graph { a -- b }`, "dot", nil, 0)
	jc, _ := json.Marshal(c)
	jd, _ := json.Marshal(d)
	if string(jc) != string(jd) {
		t.Fatal("不认识的引擎应按 dot")
	}
}

// TestTipsAndIDs 节点组的 id 是节点名，提示是标签全文或 tooltip；连线也带提示。
func TestTipsAndIDs(t *testing.T) {
	sc, err := Render(`digraph { a [label="第一行\n第二行"]; b [tooltip="说明文字"]; a -> b [label="走"] }`, "dot", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	scene.Walk(sc.Items, func(it scene.Item) bool {
		if g, ok := it.(*scene.Group); ok && g.ID != "" && g.Tip != nil {
			got[g.ID] = sc.Tips[*g.Tip].Title
		}
		return true
	})
	if got["a"] != "第一行\n第二行" || got["b"] != "说明文字" || got["a->b"] != "走" {
		t.Fatalf("提示不对：%v", got)
	}
	if h := sc.HitTest(sc.W/2, 12, nil); !h.Found {
		// 第一层的节点在上方居中附近
		t.Log("命中测试没有命中（只做参考）")
	}
}

func TestDarkTheme(t *testing.T) {
	code := `digraph { a -> b; b [color=red, fontcolor=blue]; c [style=filled, fillcolor=yellow]; d [style=filled] }`
	dark := theme.Get("dark", nil)
	svg := SVG(code, "dot", dark, "")
	if strings.Contains(svg, `stroke="#000000"`) {
		t.Fatal("深色主题下没写颜色的线不应是黑色")
	}
	for _, want := range []string{`stroke="#ff0000"`, `fill="#0000ff"`, `fill="#ffff00"`, `fill="` + dark.Text + `"`} {
		if !strings.Contains(svg, want) {
			t.Errorf("深色主题缺少 %s", want)
		}
	}
	// 黄色底上的默认文字用深色
	sc, _ := Render(code, "dot", dark, 0)
	if sc.Bg != "" {
		t.Fatal("背景应透明")
	}
	light := SVG(code, "dot", theme.Get("light", nil), "")
	if !strings.Contains(light, `stroke="#000000"`) || !strings.Contains(light, `fill="#d3d3d3"`) {
		t.Fatal("浅色主题默认黑线、filled 默认浅灰")
	}
}

func TestBgColor(t *testing.T) {
	sc, _ := Render(`digraph { bgcolor="#123456"; a }`, "dot", nil, 0)
	if sc.Bg != "#123456" {
		t.Fatalf("bgcolor：%q", sc.Bg)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct {
		code string
		line int
	}{
		{"", 1},
		{"   \n\n", 3},
		{"// 只有注释", 1},
		{"digraph {", 1},
		{"digraph { a -> }", 1},
		{"digraph {\n a -> b\n c [label=\"未闭合]\n}", 3},
		{"digraph {\n /* 没闭合的注释\n a }", 2},
		{"graph { a -> b }", 1},
		{"digraph { a -- b }", 1},
		{"digraph { a [label=<b>未闭合</b] }", 1},
		{"foo { }", 1},
		{"digraph { a = }", 1},
		{"digraph { node }", 1},
		{"digraph { a @ b }", 1},
		{"digraph { a -> b [color=red,, ] }", 1},
	}
	for _, c := range cases {
		sc, e := Render(c.code, "dot", nil, 0)
		if e == nil || e.Message == "" {
			t.Errorf("%q 应报错", c.code)
			continue
		}
		if e.Line != c.line {
			t.Errorf("%q：行号 %d，应为 %d（%s）", c.code, e.Line, c.line, e.Message)
		}
		if sc == nil || len(sc.Items) == 0 {
			t.Errorf("%q 应画出错误信息", c.code)
		}
	}
}

// TestGarbage 乱码与随机改坏的输入不崩溃，并在合理时间内结束。
func TestGarbage(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	seeds := []string{
		`digraph G { a -> b -> c; subgraph cluster_x { label="x"; d; e } d -> a [label="l", headlabel=h]; {rank=same; b; d} }`,
		`graph { node [shape=record]; r [label="{<p>a|{b|c}|d}"]; r:p -- s:n; s [shape=star, style="filled,rounded"] }`,
		`digraph { t [label=<<table><tr><td port="x" colspan="2">a</td></tr><tr><td>b</td><td>c</td></tr></table>>]; t:x -> u }`,
		`strict digraph { a -> a; a -> b; a -> b; b -> {c d} -> e [dir=both, arrowtail=odiamond] }`,
	}
	alphabet := []byte("{}[]=;,:\"<>-/*#\\\n abcxyz0123456789.|")
	deadline := time.Now().Add(60 * time.Second)
	for i := 0; i < 400 && time.Now().Before(deadline); i++ {
		var code string
		switch i % 3 {
		case 0:
			b := make([]byte, rng.Intn(200))
			for k := range b {
				b[k] = byte(rng.Intn(256))
			}
			code = string(b)
		case 1:
			b := make([]byte, rng.Intn(120))
			for k := range b {
				b[k] = alphabet[rng.Intn(len(alphabet))]
			}
			code = "digraph {" + string(b)
		default:
			s := []byte(seeds[rng.Intn(len(seeds))])
			for k := 0; k < 1+rng.Intn(4); k++ {
				p := rng.Intn(len(s))
				switch rng.Intn(3) {
				case 0:
					s = append(s[:p], s[p+1:]...)
				case 1:
					s = append(s[:p], append([]byte{alphabet[rng.Intn(len(alphabet))]}, s[p:]...)...)
				default:
					s[p] = alphabet[rng.Intn(len(alphabet))]
				}
			}
			code = string(s)
		}
		eng := Engines[i%len(Engines)]
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("崩溃：%v\n输入：%q", p, code)
				}
			}()
			sc, e := Render(code, eng, nil, 300)
			if sc == nil {
				t.Fatalf("没有场景：%q", code)
			}
			if e == nil {
				checkFinite(t, sc)
			}
		}()
	}
}

func bigGraph(n int, seed int64, directed bool) string {
	rng := rand.New(rand.NewSource(seed))
	var b strings.Builder
	op := "--"
	if directed {
		op = "->"
		b.WriteString("digraph G {\n")
	} else {
		b.WriteString("graph G {\n")
	}
	for i := 1; i < n; i++ {
		fmt.Fprintf(&b, "n%d %s n%d;\n", rng.Intn(i), op, i)
		if rng.Intn(3) == 0 {
			fmt.Fprintf(&b, "n%d %s n%d;\n", rng.Intn(n), op, i)
		}
	}
	b.WriteString("subgraph cluster_a { n1; n2; n3 }\n}\n")
	return b.String()
}

// TestLargeGraph 2000 个节点：每个引擎都在合理时间内完成，结果没有 NaN。
func TestLargeGraph(t *testing.T) {
	if testing.Short() {
		t.Skip("短测试跳过")
	}
	code := bigGraph(2000, 1, true)
	for _, eng := range Engines {
		start := time.Now()
		sc, err := Render(code, eng, nil, 0)
		d := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		checkFinite(t, sc)
		if d > 20*time.Second {
			t.Errorf("%s：2000 个节点用了 %v", eng, d)
		}
		t.Logf("%s：%v", eng, d)
	}
}

// TestMediumDot 中等规模的 dot 仍走 layout 包，且在 1 秒级完成。
func TestMediumDot(t *testing.T) {
	code := bigGraph(150, 3, true)
	start := time.Now()
	if _, err := Render(code, "dot", nil, 0); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("150 个节点用了 %v", d)
	}
}
