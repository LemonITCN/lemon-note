package render

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/code"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/raster"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// TestExportSamples 把代表性的渲染结果经 render.Methods 与 raster 画成 PNG，供人工检查（设置 LEMON_RENDER_SAMPLES=<目录> 时才跑）。
func TestExportSamples(t *testing.T) {
	dir := os.Getenv("LEMON_RENDER_SAMPLES")
	if dir == "" {
		t.Skip("设置 LEMON_RENDER_SAMPLES=<目录> 时导出样例")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(name, th string, sc *scene.Scene, pad float64) {
		t.Helper()
		tm := theme.Get(th, nil)
		// 加边距与主题底色
		out := scene.New(sc.W+2*pad, sc.H+2*pad, tm.Bg)
		out.Glyphs = sc.Glyphs
		out.Add(&scene.Group{Items: sc.Items, TX: pad, TY: pad})
		b, err := raster.PNG(out, raster.Options{Scale: 2, Metrics: tm.M})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".png"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	get := func(method string, p map[string]any) *scene.Scene {
		t.Helper()
		raw, _ := json.Marshal(p)
		res, err := Methods()[method](context.Background(), raw)
		if err != nil {
			t.Fatalf("%s：%v", method, err)
		}
		b, _ := json.Marshal(res)
		var out struct {
			Scene *scene.Scene `json:"scene"`
		}
		if err := json.Unmarshal(b, &out); err != nil || out.Scene == nil {
			t.Fatalf("%s 没有 scene：%v", method, err)
		}
		return out.Scene
	}
	// 公式
	formulas := []string{
		`x = \frac{-b \pm \sqrt{b^2-4ac}}{2a}`,
		`\int_0^{\infty} e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2} \qquad \sum_{k=1}^{n} k^2 = \frac{n(n+1)(2n+1)}{6}`,
		`\mathbf{A} = \begin{pmatrix} a_{11} & a_{12} & \cdots \\ a_{21} & a_{22} & \cdots \\ \vdots & \vdots & \ddots \end{pmatrix},\quad f(x)=\begin{cases} x^2 & x\ge 0\\ -x & x<0\end{cases}`,
		`\left( \frac{\partial^2 u}{\partial t^2} \right) = c^2 \nabla^2 u, \quad \text{其中 } c \text{ 是波速}, \quad \overbrace{a+b}^{\text{和}} \ \widehat{xyz}\ \vec{v}\ \color{#d44c47}{\mathbb{R}^n}\ \unknowncmd`,
	}
	for i, f := range formulas {
		for _, th := range []string{"light", "dark"} {
			save(fmt.Sprintf("公式-%d-%s", i+1, th), th, get("render.math", map[string]any{"latex": f, "display": true, "size": 22, "theme": th}), 16)
		}
	}
	// Mermaid
	mmd := map[string]string{
		"流程图":  "flowchart LR\n  A[收到需求] --> B{需要设计?}\n  B -- 是 --> C[出设计稿]\n  B -- 否 --> D[直接开发]\n  C --> D --> E((上线))\n  classDef hot fill:#fdebec,stroke:#d44c47\n  class E hot",
		"时序图":  "sequenceDiagram\n  autonumber\n  participant 界面\n  participant 核心\n  participant 服务器\n  界面->>核心: render.mermaid\n  核心-->>界面: Scene\n  核心->>服务器: 同步外箱\n  Note over 核心,服务器: 断网时排队\n  服务器-->>核心: 确认",
		"甘特图":  "gantt\n  title 原生客户端\n  dateFormat YYYY-MM-DD\n  section 核心\n  公共引擎 :a1, 2026-12-01, 6d\n  同步 :after a1, 5d\n  section 三端\n  macOS :2026-12-03, 10d\n  Windows :2026-12-04, 10d",
		"思维导图": "mindmap\n  root((柠檬笔记))\n    本地仓库\n      Markdown 文件\n      外部编辑读回\n    云端工作区\n      字符级协同\n      离线补传\n    三端原生\n      macOS\n      Windows\n      Linux",
		"git图": "gitGraph\n  commit id: \"初始\"\n  branch desktop\n  commit id: \"渲染\"\n  commit id: \"公式\"\n  checkout main\n  commit id: \"修复\"\n  merge desktop tag: \"v0.2\"\n  commit",
		"旅程":   "journey\n  title 第一次打开客户端\n  section 安装\n    下载: 4: 用户\n    打开: 5: 用户\n  section 使用\n    导入 Obsidian 库: 3: 用户, 核心\n    同步到服务器: 4: 核心",
	}
	for name, c := range mmd {
		save("Mermaid-"+name, "light", get("render.mermaid", map[string]any{"code": c, "theme": "light"}), 16)
	}
	save("Mermaid-流程图-深色", "dark", get("render.mermaid", map[string]any{"code": mmd["流程图"], "theme": "dark"}), 16)
	// Graphviz
	gv := []struct{ name, engine, code string }{
		{"dot", "dot", "digraph G {\n rankdir=LR\n node [shape=box, style=\"rounded,filled\", fillcolor=\"#e7f3f8\"]\n subgraph cluster_core { label=\"核心\"; 引擎; 投影; 同步 }\n 界面 -> 引擎 [label=\"RPC\"]\n 引擎 -> 投影 -> 文件\n 引擎 -> 同步 -> 服务器 [style=dashed]\n 文件 [shape=folder]\n 服务器 [shape=cylinder]\n}"},
		{"neato", "neato", "graph { node [shape=circle, style=filled, fillcolor=\"#fbf3db\"]; a -- b -- c -- d -- a; a -- c; d -- e; e -- f; f -- d }"},
		{"circo", "circo", "graph { node [shape=ellipse]; 春 -- 夏 -- 秋 -- 冬 -- 春; 夏 -- 荷花; 冬 -- 梅花 }"},
		{"twopi", "twopi", "graph { root=中心; 中心 -- {甲 乙 丙 丁}; 甲 -- {甲1 甲2}; 乙 -- {乙1 乙2 乙3}; 丙 -- 丙1 }"},
		{"fdp", "fdp", "graph { subgraph cluster_a { label=A; x -- y -- z } subgraph cluster_b { label=B; p -- q } z -- p; y -- q }"},
	}
	for _, g := range gv {
		save("Graphviz-"+g.name, "light", get("render.graphviz", map[string]any{"code": g.code, "engine": g.engine, "theme": "light"}), 16)
	}
	save("Graphviz-dot-深色", "dark", get("render.graphviz", map[string]any{"code": gv[0].code, "engine": "dot", "theme": "dark"}), 16)
	// 图表
	charts := map[string]map[string]any{
		"柱状图": {"type": "bar", "title": "季度销量", "source": map[string]any{"kind": "static", "option": map[string]any{
			"legend": map[string]any{}, "tooltip": map[string]any{"trigger": "axis"},
			"xAxis": map[string]any{"type": "category", "data": []string{"一季度", "二季度", "三季度", "四季度"}}, "yAxis": map[string]any{"type": "value"},
			"series": []any{map[string]any{"name": "笔记", "type": "bar", "data": []int{120, 200, 150, 80}}, map[string]any{"name": "白板", "type": "bar", "data": []int{60, 90, 120, 140}}}}}},
		"饼图": {"type": "pie", "title": "内容类型", "source": map[string]any{"kind": "static", "option": map[string]any{"legend": map[string]any{"bottom": 0},
			"series": []any{map[string]any{"type": "pie", "radius": []string{"40%", "65%"}, "data": []any{map[string]any{"name": "文字", "value": 60}, map[string]any{"name": "图片", "value": 20},
				map[string]any{"name": "公式", "value": 8}, map[string]any{"name": "白板", "value": 12}}}}}}},
	}
	for name, d := range charts {
		save("图表-"+name, "light", get("render.chart", map[string]any{"data": d, "width": 560, "height": 320, "theme": "light"}), 8)
		save("图表-"+name+"-深色", "dark", get("render.chart", map[string]any{"data": d, "width": 560, "height": 320, "theme": "dark"}), 8)
	}
	// 思维导图
	mind := map[string]any{"root": map[string]any{"id": "r", "text": "公共引擎", "children": []any{
		map[string]any{"id": "a", "text": "绘制指令", "children": []any{map[string]any{"text": "图片"}, map[string]any{"text": "字形"}, map[string]any{"text": "手绘路径"}}},
		map[string]any{"id": "b", "text": "排版", "children": []any{map[string]any{"text": "公式"}, map[string]any{"text": "Mermaid"}, map[string]any{"text": "Graphviz"}}},
		map[string]any{"id": "c", "text": "交互", "note": "命中与编辑都在核心", "children": []any{map[string]any{"text": "白板"}, map[string]any{"text": "思维导图"}}},
		map[string]any{"id": "d", "text": "图谱布局"}}}}
	for _, l := range []string{"logical", "mind", "org", "tree"} {
		save("思维导图-"+l, "light", get("render.mindmap", map[string]any{"data": mind, "layout": l, "theme": "light", "selected": "b"}), 8)
	}
	save("思维导图-mind-深色", "dark", get("render.mindmap", map[string]any{"data": mind, "layout": "mind", "theme": "dark"}), 8)
	// 白板
	el := func(m map[string]any) map[string]any {
		base := map[string]any{"strokeColor": "#1e1e1e", "backgroundColor": "transparent", "fillStyle": "hachure", "strokeWidth": 2, "strokeStyle": "solid",
			"roughness": 1, "opacity": 100, "angle": 0, "groupIds": []any{}, "seed": 7}
		for k, v := range m {
			base[k] = v
		}
		return base
	}
	board := map[string]any{"elements": []any{
		el(map[string]any{"id": "r1", "type": "rectangle", "x": 0, "y": 0, "width": 180, "height": 90, "backgroundColor": "#a5d8ff", "seed": 101, "roundness": map[string]any{"type": 3}}),
		el(map[string]any{"id": "t1", "type": "text", "x": 40, "y": 32, "width": 100, "height": 25, "text": "需求评审", "fontSize": 20, "fontFamily": 5, "textAlign": "center",
			"verticalAlign": "middle", "containerId": "r1", "originalText": "需求评审", "lineHeight": 1.25}),
		el(map[string]any{"id": "e1", "type": "ellipse", "x": 300, "y": -10, "width": 160, "height": 110, "backgroundColor": "#ffec99", "fillStyle": "cross-hatch", "seed": 202}),
		el(map[string]any{"id": "d1", "type": "diamond", "x": 140, "y": 170, "width": 160, "height": 110, "backgroundColor": "#b2f2bb", "fillStyle": "solid", "seed": 303}),
		el(map[string]any{"id": "a1", "type": "arrow", "x": 182, "y": 45, "width": 116, "height": 0, "points": [][]float64{{0, 0}, {116, 0}}, "endArrowhead": "arrow", "seed": 404,
			"startBinding": map[string]any{"elementId": "r1", "focus": 0, "gap": 2}, "endBinding": map[string]any{"elementId": "e1", "focus": 0, "gap": 2}}),
		el(map[string]any{"id": "a2", "type": "arrow", "x": 380, "y": 102, "width": 160, "height": 120, "points": [][]float64{{0, 0}, {-40, 90}, {-160, 120}}, "endArrowhead": "triangle",
			"roundness": map[string]any{"type": 2}, "strokeStyle": "dashed", "seed": 505}),
		el(map[string]any{"id": "f1", "type": "freedraw", "x": 20, "y": 200, "width": 100, "height": 60, "points": [][]float64{{0, 30}, {10, 10}, {25, 0}, {40, 15}, {55, 40}, {70, 55}, {85, 40}, {100, 20}},
			"pressures": []float64{}, "simulatePressure": true, "seed": 606, "strokeColor": "#e03131"}),
		el(map[string]any{"id": "t2", "type": "text", "x": 330, "y": 230, "width": 160, "height": 25, "text": "手绘风 Hand-drawn", "fontSize": 20, "fontFamily": 5, "strokeColor": "#1971c2", "lineHeight": 1.25}),
	}, "appState": map[string]any{"viewBackgroundColor": "#ffffff"}, "files": map[string]any{}}
	save("白板", "light", get("render.whiteboard", map[string]any{"data": board, "theme": "light", "selected": []string{"d1"}}), 0)
	save("白板-深色", "dark", get("render.whiteboard", map[string]any{"data": board, "theme": "dark"}), 0)
	// 代码着色：把 tokens 画成带颜色的等宽文字
	src := "// 主函数\nfunc main() {\n\tx := 42 + 0x1f\n\tfmt.Println(\"你好，世界\", x)\n}"
	for _, th := range []string{"light", "dark"} {
		tm := theme.Get(th, nil)
		sc := scene.New(420, 120, "")
		toks := code.Tokens("go", src)
		runes := []rune(src)
		col := make([]string, len(runes))
		for i := range col {
			col[i] = tm.Text
		}
		for _, tk := range toks {
			for i := tk[0].(int); i < tk[0].(int)+tk[1].(int) && i < len(col); i++ {
				col[i] = tm.Syntax[tk[2].(string)]
			}
		}
		x, y := 8.0, 20.0
		for i, r := range runes {
			switch r {
			case '\n':
				x, y = 8, y+20
				continue
			case '\t':
				x += 4 * 7.8
				continue
			}
			sc.Add(&scene.Text{X: x, Y: y, S: string(r), Size: 13, Font: "mono", Color: col[i]})
			x += tm.M.Width(string(r), scene.Font{Size: 13, Mono: true})
		}
		save("代码着色-"+th, th, sc, 8)
	}
	// 图谱
	var nodes []map[string]any
	var edges []map[string]any
	for i := 0; i < 60; i++ {
		nodes = append(nodes, map[string]any{"id": fmt.Sprint(i)})
		if i > 0 {
			edges = append(edges, map[string]any{"a": fmt.Sprint(i), "b": fmt.Sprint((i - 1) / 3)})
		}
	}
	raw, _ := json.Marshal(map[string]any{"nodes": nodes, "edges": edges})
	res, _ := Methods()["render.graph"](context.Background(), raw)
	var g struct {
		Nodes []struct {
			ID      string
			X, Y, R float64
		} `json:"nodes"`
		Bounds [4]float64 `json:"bounds"`
	}
	b, _ := json.Marshal(res)
	_ = json.Unmarshal(b, &g)
	pos := map[string][3]float64{}
	for _, n := range g.Nodes {
		pos[n.ID] = [3]float64{n.X - g.Bounds[0], n.Y - g.Bounds[1], n.R}
	}
	gs := scene.New(g.Bounds[2]-g.Bounds[0], g.Bounds[3]-g.Bounds[1], "")
	for _, e := range edges {
		a, c := pos[e["a"].(string)], pos[e["b"].(string)]
		gs.Add(&scene.Line{X1: a[0], Y1: a[1], X2: c[0], Y2: c[1], Stroke: "#9a9994"})
	}
	for _, n := range g.Nodes {
		p := pos[n.ID]
		gs.Add(&scene.Circle{CX: p[0], CY: p[1], R: p[2], Fill: "#2f6fde"})
	}
	save("图谱布局", "light", gs, 16)
}
