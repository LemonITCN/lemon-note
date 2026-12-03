package graphviz

import (
	"strings"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

func mustParse(t *testing.T, code string) *graph {
	t.Helper()
	g, err := parse(code)
	if err != nil {
		t.Fatalf("解析失败：%v\n%s", err, code)
	}
	return g
}

func edgeList(g *graph) string {
	var parts []string
	for _, e := range g.edges {
		s := e.tail.name
		if e.tailPort != "" {
			s += ":" + e.tailPort
		}
		s += ">" + e.head.name
		if e.headPort != "" {
			s += ":" + e.headPort
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

func TestParseHeader(t *testing.T) {
	g := mustParse(t, `STRICT DiGraph "名字" { }`)
	if !g.strict || !g.directed || g.name != "名字" {
		t.Fatalf("%+v", g)
	}
	g = mustParse(t, `graph { }`)
	if g.strict || g.directed || g.name != "" {
		t.Fatalf("%+v", g)
	}
}

func TestParseIDs(t *testing.T) {
	g := mustParse(t, `digraph {
	  plain_1; -3.5; .5; 42; "quoted \"x\"" ; <<b>html</b>>; 中文名; "a" + "b" + "c";
	  "续\
行"
	}`)
	var names []string
	for _, n := range g.nodes {
		names = append(names, n.name)
	}
	want := []string{"plain_1", "-3.5", ".5", "42", `quoted "x"`, htmlMark + "<b>html</b>", "中文名", "abc", "续行"}
	if strings.Join(names, "|") != strings.Join(want, "|") {
		t.Fatalf("节点名：%q", names)
	}
}

func TestParseComments(t *testing.T) {
	g := mustParse(t, "# 预处理行\ndigraph {\n// 行注释 a -> b\n/* 块注释\n x -> y */ a -> b\n  # 行首的 # 整行忽略\n}")
	_ = g
	g = mustParse(t, "#line 1\ndigraph {\n  a -> b // 注释\n  /* c -> d */\n}")
	if edgeList(g) != "a>b" {
		t.Fatalf("连线：%s", edgeList(g))
	}
}

func TestParseEdges(t *testing.T) {
	g := mustParse(t, `digraph { a -> b -> c; {x y} -> z; p:f1:n -> q:s; r -> subgraph s1 { s t } }`)
	if got := edgeList(g); got != "a>b b>c x>z y>z p:f1:n>q:s r>s r>t" {
		t.Fatalf("连线：%s", got)
	}
	g = mustParse(t, `strict graph { a -- b; b -- a; a -- b [color=red]; a -- a }`)
	if len(g.edges) != 2 || g.edges[0].attr["color"] != "red" {
		t.Fatalf("strict 应合并重边：%s %+v", edgeList(g), g.edges[0].attr)
	}
}

func TestParseDefaults(t *testing.T) {
	g := mustParse(t, `digraph {
	  a
	  node [shape=box, color=red]
	  b
	  subgraph cluster_x {
	    node [color=blue]
	    c
	    a
	    label="框"
	  }
	  d
	  edge [style=dashed]
	  a -> b
	  b -> c [style=bold]
	}`)
	n := g.nodeIdx
	if n["a"].attr["shape"] != "" || n["b"].attr["shape"] != "box" || n["c"].attr["color"] != "blue" || n["d"].attr["color"] != "red" {
		t.Fatalf("默认属性只作用于之后新建的节点：a=%v b=%v c=%v d=%v", n["a"].attr, n["b"].attr, n["c"].attr, n["d"].attr)
	}
	if n["a"].cluster == nil || n["a"].cluster.name != "cluster_x" || n["c"].cluster.name != "cluster_x" || n["d"].cluster != nil {
		t.Fatal("子图成员不对")
	}
	if g.edges[0].attr["style"] != "dashed" || g.edges[1].attr["style"] != "bold" {
		t.Fatal("连线默认属性")
	}
	if len(g.subs) != 1 || g.subs[0].attr["label"] != "框" || !g.subs[0].isCluster() {
		t.Fatal("子图属性")
	}
}

func TestParseSubgraphInherit(t *testing.T) {
	g := mustParse(t, `digraph { color=red; subgraph cluster_a { b } ; subgraph cluster_a { c } ; subgraph { rank=same; d; e } }`)
	if len(g.subs) != 2 {
		t.Fatalf("同名子图应合并：%d", len(g.subs))
	}
	if g.subs[0].attr["color"] != "red" {
		t.Fatal("子图继承父图创建时的属性")
	}
	if len(g.subs[0].members) != 2 || len(g.subs[1].members) != 2 {
		t.Fatal("成员")
	}
}

func TestParseAttrList(t *testing.T) {
	g := mustParse(t, `digraph { a [label="x" color=red; shape=box][style=filled, fixedsize] }`)
	a := g.nodeIdx["a"].attr
	if a["label"] != "x" || a["color"] != "red" || a["shape"] != "box" || a["style"] != "filled" || a["fixedsize"] != "true" {
		t.Fatalf("%v", a)
	}
}

func TestParseErrorsLine(t *testing.T) {
	_, err := parse("digraph {\n  a -> b\n  b -> ;\n}")
	if err == nil || err.Line != 3 {
		t.Fatalf("%+v", err)
	}
	_, err = parse("digraph {\n  a [label=\"x\n\n")
	if err == nil || err.Line != 2 {
		t.Fatalf("%+v", err)
	}
}

func TestEscText(t *testing.T) {
	ctx := escContext{node: "N1", graph: "G", tail: "T", head: "H", edge: "T->H"}
	tb := escText(`\N in \G\nleft\lright\r\T\H\E\q`, ctx, fontSpec{size: 14})
	var lines []string
	for _, l := range tb.lines {
		lines = append(lines, string(l.just)+":"+l.spans[0].s)
	}
	want := "n:N1 in G|l:left|r:right|n:THT->Hq"
	if got := strings.Join(lines, "|"); got != want {
		t.Fatalf("%s", got)
	}
	// 以 \l 结尾不多出空行
	if tb := escText(`a\lb\l`, ctx, fontSpec{size: 14}); len(tb.lines) != 2 {
		t.Fatalf("行数 %d", len(tb.lines))
	}
}

func TestRecord(t *testing.T) {
	f := parseRecord(`<f0> left|{<m> mid\|dle|{a|b}}|right\{x\}`, true, escContext{}, fontSpec{size: 14})
	if f == nil || len(f.kids) != 3 || !f.horiz {
		t.Fatalf("%+v", f)
	}
	if f.kids[0].port != "f0" || f.kids[0].text.plain() != "left" {
		t.Fatalf("字段 0：%+v", f.kids[0])
	}
	mid := f.kids[1]
	if mid.horiz || len(mid.kids) != 2 || mid.kids[0].port != "m" || mid.kids[0].text.plain() != "mid|dle" || !mid.kids[1].horiz {
		t.Fatalf("字段 1：%+v", mid)
	}
	if f.kids[2].text.plain() != "right{x}" {
		t.Fatalf("字段 2：%q", f.kids[2].text.plain())
	}
	if parseRecord(`{a|b`, true, escContext{}, fontSpec{size: 14}) != nil || parseRecord(`a}`, true, escContext{}, fontSpec{size: 14}) != nil {
		t.Fatal("括号不配对应返回 nil")
	}
	m := scene.DefaultMetrics()
	sizeRecord(f, m)
	placeRecord(f, 0, 0, f.w+20, f.h)
	ports := map[string][4]float64{}
	recordPorts(f, ports)
	if _, ok := ports["m"]; !ok || ports["f0"][0] != 0 {
		t.Fatalf("端口：%v", ports)
	}
}

func TestColors(t *testing.T) {
	cases := map[string]string{
		"red":             "#ff0000",
		"Red":             "#ff0000",
		"gray50":          "#7f7f7f",
		"grey100":         "#ffffff",
		"gray":            "#c0c0c0",
		"Light Goldenrod": "#eedd82",
		"/x11/navyblue":   "#000080",
		"#AbCdEf":         "#abcdef",
		"#ff000080":       "#ff000080",
		"#ff0000ff":       "#ff0000",
		"0.0 1.0 1.0":     "#ff0000",
		"0.33333,1,1":     "#00ff00",
		"yellow:green":    "#ffff00",
		"red;0.3:blue":    "#ff0000",
		"transparent":     colorNone,
		"invis":           colorNone,
		"antiquewhite4":   "#8b8378",
	}
	for in, want := range cases {
		got, ok := parseColor(in)
		if !ok || got != want {
			t.Errorf("%q → %q（%v），应为 %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "notacolor", "#12345", "1 2"} {
		if c, ok := parseColor(bad); ok {
			t.Errorf("%q 不应识别（%q）", bad, c)
		}
	}
}

func TestArrowParse(t *testing.T) {
	str := func(ps []arrowPart) string {
		var b []string
		for _, p := range ps {
			s := p.kind
			if p.open {
				s = "o" + s
			}
			if p.side != 0 {
				s = string(p.side) + s
			}
			b = append(b, s)
		}
		return strings.Join(b, ",")
	}
	cases := map[string]string{
		"normal": "normal", "inv": "inv", "odot": "odot", "invdot": "inv,dot", "empty": "onormal", "open": "vee",
		"halfopen": "lvee", "lteeoldiamond": "ltee,lodiamond", "ediamond": "odiamond", "none": "", "obox": "obox",
		"crow": "crow", "curve": "curve", "icurve": "icurve", "nonsense": "normal", "dotodot": "dot,odot",
	}
	for in, want := range cases {
		if got := str(parseArrow(in)); got != want {
			t.Errorf("%q → %q，应为 %q", in, got, want)
		}
	}
}

func TestHTMLParse(t *testing.T) {
	root := parseHTML(`<font color="red">a &amp; b<br align="left"/>c</font><table><tr><td>x</td></tr></table>`)
	if len(root.kids) != 2 || root.kids[0].tag != "font" || root.kids[1].tag != "table" {
		t.Fatalf("%+v", root.kids)
	}
	if root.kids[0].kids[0].text != "a & b" || root.kids[0].kids[1].attr["align"] != "left" {
		t.Fatalf("%+v", root.kids[0].kids)
	}
	hb := &htmlBuilder{m: scene.DefaultMetrics(), base: fontSpec{size: 14}, colorFor: func(v string) string { c, _ := parseColor(v); return c }}
	l := hb.build(parseHTML(`<b>粗</b>体<br/><i>第二行</i>`))
	if l.text == nil || len(l.text.lines) != 2 || !l.text.lines[0].spans[0].f.bold || !l.text.lines[1].spans[0].f.italic {
		t.Fatalf("%+v", l.text)
	}
	l = hb.build(parseHTML(`<table border="1"><tr><td colspan="2" port="h">头</td></tr><tr><td>a</td><td rowspan="2">b</td></tr><tr><td>c</td></tr></table>`))
	if l.table == nil || l.table.ncol != 2 || l.table.nrow != 3 {
		t.Fatalf("%+v", l.table)
	}
	ports := map[string][4]float64{}
	htmlPorts(l, 0, 0, ports)
	if p, ok := ports["h"]; !ok || p[2] <= 0 {
		t.Fatalf("端口：%v", ports)
	}
}

func TestShapesGeometry(t *testing.T) {
	m := scene.DefaultMetrics()
	_ = m
	// 默认椭圆：短标签时为 54 × 36
	g := polyGeom(shapeTable["ellipse"], 1, [2]float64{8 + 16, 16.8 + 8}, 54, 36, false, 1)
	if math2(g.w) != 54 || math2(g.h) != 36 {
		t.Fatalf("椭圆 %v × %v", g.w, g.h)
	}
	// 菱形四个顶点在包围盒的四边中点
	d := shapeTable["diamond"]
	g = polyGeom(d, 4, [2]float64{40, 20}, 54, 36, false, 1)
	if len(g.rings[0]) != 4 {
		t.Fatal("菱形顶点数")
	}
	for _, p := range g.rings[0] {
		if !(near(p[0], 0) || near(p[1], 0)) {
			t.Fatalf("菱形顶点 %v", p)
		}
	}
	// 双圈：外圈比内圈大 2 × 4
	g = polyGeom(shapeTable["doublecircle"], 1, [2]float64{20, 20}, 54, 36, false, 2)
	if len(g.radii) != 2 || !near(g.radii[1][0]-g.radii[0][0], 4) {
		t.Fatalf("%v", g.radii)
	}
	// 边框交点
	g = polyGeom(shapeTable["box"], 4, [2]float64{40, 20}, 54, 36, false, 1)
	p := g.boundaryPoint(0, 0, 1, 0)
	if !near(p[0], 27) || !near(p[1], 0) {
		t.Fatalf("%v", p)
	}
}

func near(a, b float64) bool { return a-b < 0.01 && b-a < 0.01 }

func math2(v float64) float64 { return float64(int(v*100+0.5)) / 100 }
