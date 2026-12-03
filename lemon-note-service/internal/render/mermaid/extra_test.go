package mermaid

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// 新增图类型与容错的语法错误：行号按传入代码从 1 数，信息是中文。
func TestNewTypeErrors(t *testing.T) {
	th := theme.Get("light", nil)
	cases := []struct {
		code string
		line int
		msg  string
	}{
		{"journey\n  section A\n  任务没有分数", 3, "任务写法"},
		{"journey\n  做饭: 很好: 我", 2, "分数"},
		{"journey\n  title 空的", 1, "没有任务"},
		{"mindmap\n  根\n    子\n  另一个根", 4, "只能有一个根"},
		{"mindmap\n  root((没闭合", 2, "括号"},
		{"timeline\n  : 续行在最前面", 2, "续行"},
		{"quadrantChart\n  A: [0.1]", 2, "点的写法"},
		{"quadrantChart\n  A: [0.1, -0.2]", 2, "0 到 1"},
		{"gitGraph\n  commit\n  merge nope", 3, "不存在"},
		{"gitGraph\n  commit id: \"a\"\n  commit id: \"a\"", 3, "重复"},
		{"gitGraph\n  commit\n  branch main", 3, "已经存在"},
		{"gitGraph\n  branch dev\n  merge main", 3, "还没有提交"},
		{"gitGraph\n  commit\n  cherry-pick id: \"x\"", 3, "找不到"},
		{"gitGraph\n  commit type: WEIRD", 2, "提交类型"},
		{"gitGraph XY:\n  commit", 1, "方向"},
		{"gitGraph\n  rebase main", 2, "无法识别"},
		{"xychart-beta\n  bar [1, x, 3]", 2, "不是数字"},
		{"xychart-beta\n  x-axis [a, b]", 1, "没有 bar"},
		{"sankey-beta\nA,B", 2, "三列"},
		{"sankey-beta\nA,B,-1", 2, "数值"},
		{"block-beta\n  columns x", 2, "columns"},
		{"block-beta\n  block:g\n  a", 3, "缺少 end"},
		{"requirementDiagram\n  requirement r {\n  id: 1\n  color: red\n  }", 4, "不认识的字段"},
		{"requirementDiagram\n  element e {\n  type: x", 2, "缺少 }"},
		{"stateDiagram-v2\n  --", 2, "复合状态"},
		{"gantt\n  weekday funday\n  a :2024-01-01, 1d", 2, "weekday"},
		{"C4Context\n  title x", 1, "不支持的图类型"},
		{"kanban\n  todo", 1, "不支持的图类型"},
	}
	for _, c := range cases {
		sc, e := Render(c.code, th, 0)
		if e == nil || e.Line != c.line || !strings.Contains(e.Message, c.msg) {
			t.Errorf("%q：期望第 %d 行「%s」，实际 %+v", c.code, c.line, c.msg, e)
		}
		if sc == nil || len(sc.Items) == 0 {
			t.Errorf("%q：应画出错误信息", c.code)
		}
	}
}

func TestGitAttrs(t *testing.T) {
	attrs, rest := gitAttrs(`"feature/x y" order: 3 id: "a b" tag: "v1" tag: v2 type:HIGHLIGHT`)
	if rest != "feature/x y" || attrs["order"] != "3" || attrs["id"] != "a b" || attrs["type"] != "HIGHLIGHT" {
		t.Fatalf("属性解析不对：%q %v", rest, attrs)
	}
	if tags := tagsOf(attrs); len(tags) != 2 || tags[0] != "v1" || tags[1] != "v2" {
		t.Fatalf("多个 tag：%v", tags)
	}
}

func TestGitGraphModel(t *testing.T) {
	th := theme.Get("light", nil)
	sc, e := Render("gitGraph\n commit id: \"a\"\n branch dev order: 1\n commit id: \"b\"\n checkout main\n branch hot order: 0.5\n commit id: \"h\"\n switch main\n merge dev id: \"m\" type: REVERSE\n cherry-pick id: \"h\"", th, 0)
	if e != nil {
		t.Fatal(e)
	}
	ids := map[string]bool{}
	for _, tip := range sc.Tips {
		ids[tip.Title] = true
	}
	for _, id := range []string{"a", "b", "h", "m"} {
		if !ids[id] {
			t.Errorf("缺少提交 %s 的提示：%v", id, ids)
		}
	}
	if len(sc.Tips) != 5 {
		t.Errorf("应有 5 个提交，实际 %d", len(sc.Tips))
	}
}

func TestSplitCSV(t *testing.T) {
	got := splitCSV(`a, "b, c", "say ""hi""", 3`)
	want := []string{"a", "b, c", `say "hi"`, "3"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%q", got)
	}
}

func TestParseMD(t *testing.T) {
	runs := parseMD("普通 **粗体** 与 *斜体* 以及 snake_case_name")
	var b strings.Builder
	for _, r := range runs {
		switch {
		case r.bold:
			b.WriteString("[B:" + r.s + "]")
		case r.italic:
			b.WriteString("[I:" + r.s + "]")
		default:
			b.WriteString(r.s)
		}
	}
	if got := b.String(); got != "普通 [B:粗体] 与 [I:斜体] 以及 snake_case_name" {
		t.Fatalf("%s", got)
	}
	if s, ok := mdLabel("\"`**a** #quot;b#quot;<br>c`\""); !ok || s != "**a** \"b\"\nc" {
		t.Fatalf("mdLabel：%q %v", s, ok)
	}
}

// 流程图容错：@{} 新写法、连线 ID、A & B --> C & D、单独一行的连线属性、子图 direction。
func TestFlowchartTolerance(t *testing.T) {
	f := &flowchart{dir: "TB", nodes: map[string]*fnode{}, clIdx: map[string]*fcluster{}, classDef: map[string]map[string]string{}, linkSt: map[int]map[string]string{}}
	for i, l := range []string{
		`A@{ shape: cyl, label: "数据库, 主库" } e1@--> B@{ shape: unknown-thing }`,
		`C@{ shape: "lean-l" } & D --> E & F`,
		`e1@{ animate: true }`,
		`subgraph S`, `direction LR`, `x --> y`, `end`,
		`G["` + "`**粗**`" + `"]`,
	} {
		if err := f.parseLine(l, i+1); err != nil {
			t.Fatalf("%s：%v", l, err)
		}
	}
	if n := f.nodes["A"]; n.shape != "cyl" || n.label != "数据库, 主库" {
		t.Fatalf("@{} 形状：%+v", n)
	}
	if f.nodes["B"].shape != "rect" || f.nodes["C"].shape != "paraAlt" {
		t.Fatalf("未知形状应退回矩形、lean-l 是反平行四边形：%+v %+v", f.nodes["B"], f.nodes["C"])
	}
	if !f.edgeIDs["e1"] || len(f.edges) != 6 {
		t.Fatalf("连线 ID 与 & 展开：%v %d", f.edgeIDs, len(f.edges))
	}
	if _, ok := f.nodes["e1"]; ok {
		t.Fatal("连线属性行不应生成节点")
	}
	if f.dirOf["S"] != "LR" {
		t.Fatal("子图 direction 没记下")
	}
	if n := f.nodes["G"]; !n.md || n.label != "**粗**" {
		t.Fatalf("Markdown 标签：%+v", n)
	}
}

// 子图写了 direction 且与外面不相连时单独排：LR 子图里的节点应横排。
func TestSubgraphDirection(t *testing.T) {
	th := theme.Get("light", nil)
	sc, e := Render("flowchart TB\n  subgraph S\n    direction LR\n    a[甲] --> b[乙] --> c[丙]\n  end\n  start --> S", th, 0)
	if e != nil {
		t.Fatal(e)
	}
	pos := map[string][2]float64{}
	var walk func(items []scene.Item, dx, dy float64)
	walk = func(items []scene.Item, dx, dy float64) {
		for _, it := range items {
			switch v := it.(type) {
			case *scene.Group:
				walk(v.Items, dx+v.TX, dy+v.TY)
			case *scene.Text:
				pos[v.S] = [2]float64{v.X + dx, v.Y + dy}
			}
		}
	}
	walk(sc.Items, 0, 0)
	a, b, c := pos["甲"], pos["乙"], pos["丙"]
	if !(a[0] < b[0] && b[0] < c[0]) || a[1] != b[1] || b[1] != c[1] {
		t.Fatalf("LR 子图里应横排：%v %v %v", a, b, c)
	}
	// 与外面相连时跟随整张图（TB 竖排）
	sc, _ = Render("flowchart TB\n  subgraph S\n    direction LR\n    a[甲] --> b[乙]\n  end\n  start --> a", th, 0)
	pos = map[string][2]float64{}
	walk(sc.Items, 0, 0)
	if pos["甲"][1] >= pos["乙"][1] {
		t.Fatalf("与外面相连的子图应按整张图的方向：%v %v", pos["甲"], pos["乙"])
	}
}

func TestSequenceCreateDestroy(t *testing.T) {
	p := &seqParser{byID: map[string]*seqActor{}, inBox: -1, step: 1, next: 1, pendC: map[int]bool{}, pendD: map[int]bool{}}
	for i, l := range []string{"participant A", "create participant B as 乙", "A->>B: 新建", "destroy B", "A-xB: 销毁", "participant C@{ \"type\": \"database\" }"} {
		if err := p.line(srcLine{no: i + 2, s: l}); err != nil {
			t.Fatal(err)
		}
	}
	b := p.byID["B"]
	if !b.created || !b.destroyed || b.label != "乙" || p.byID["C"] == nil {
		t.Fatalf("create / destroy / @{} 解析：%+v %+v", b, p.byID)
	}
	if p.events[0].create != b.idx || p.events[1].destroy != b.idx {
		t.Fatalf("事件上的创建、销毁：%+v %+v", p.events[0], p.events[1])
	}
}

func TestStateRegions(t *testing.T) {
	th := theme.Get("light", nil)
	sc, e := Render("stateDiagram-v2\n state P {\n  [*] --> a\n  --\n  [*] --> b\n  --\n  [*] --> c\n }", th, 0)
	if e != nil {
		t.Fatal(e)
	}
	dashed := 0
	scene.Walk(sc.Items, func(it scene.Item) bool {
		if r, ok := it.(*scene.Rect); ok && len(r.Dash) > 0 {
			dashed++
		}
		return true
	})
	if dashed != 3 {
		t.Fatalf("三块并发区应画三个虚线框，实际 %d", dashed)
	}
}

func TestClassNoteNamespace(t *testing.T) {
	th := theme.Get("light", nil)
	sc, e := Render("classDiagram\n namespace N {\n  class A\n }\n Note --> A\n note for A \"说明\"\n note \"自由注释\"\n cssClass \"A\" hot\n classDef hot fill:#ff0000", th, 0)
	if e != nil {
		t.Fatal(e)
	}
	found := map[string]bool{}
	red := false
	scene.Walk(sc.Items, func(it scene.Item) bool {
		switch v := it.(type) {
		case *scene.Text:
			found[v.S] = true
		case *scene.Rect:
			if v.Fill == "#ff0000" {
				red = true
			}
		}
		return true
	})
	for _, s := range []string{"N", "说明", "自由注释", "Note", "A"} {
		if !found[s] {
			t.Errorf("缺少文字 %s", s)
		}
	}
	if !red {
		t.Error("cssClass 没生效")
	}
}

// 主题：浅色接近 mermaid neutral，深色接近 dark；mermaid 包自己的配色不改 theme 包。
func TestPalette(t *testing.T) {
	light := theme.Get("light", nil)
	before := light.Diagram.NodeFill
	sc, _ := Render("flowchart LR\n a --> b", light, 0)
	if light.Diagram.NodeFill != before {
		t.Fatal("不应改调用方的主题")
	}
	fills := map[string]bool{}
	scene.Walk(sc.Items, func(it scene.Item) bool {
		if r, ok := it.(*scene.Rect); ok {
			fills[r.Fill] = true
		}
		return true
	})
	if !fills["#eeeeee"] {
		t.Fatalf("浅色节点应是 neutral 的 #eeeeee：%v", fills)
	}
	sc, _ = Render("flowchart LR\n a --> b", theme.Get("dark", nil), 0)
	fills = map[string]bool{}
	scene.Walk(sc.Items, func(it scene.Item) bool {
		if r, ok := it.(*scene.Rect); ok {
			fills[r.Fill] = true
		}
		return true
	})
	if !fills["#1f2020"] {
		t.Fatalf("深色节点应是 dark 的 #1f2020：%v", fills)
	}
}

// 乱码输入：随机字节、随机关键字拼接，各图类型都不应 panic，且总有场景。
func TestGarbageNoPanic(t *testing.T) {
	th := theme.Get("light", nil)
	heads := []string{"flowchart TD", "sequenceDiagram", "classDiagram", "stateDiagram-v2", "erDiagram", "pie", "gantt", "journey", "mindmap",
		"timeline", "quadrantChart", "gitGraph", "xychart-beta", "sankey-beta", "block-beta", "requirementDiagram", "\x00\xff", ""}
	words := []string{"[", "]", "(", ")", "((", "))", "{{", "}}", "-->", "---", ":", ":::", "@{", "}", "\"", "`", "**", "&", "|", "section", "title",
		"commit", "branch", "merge", "checkout", "x-axis", "y-axis", "[0.5, 0.5]", "end", "block:", "columns", "space:3", "note", "--", "{",
		"<br>", "#quot;", "中文", "\t", "\n", "  ", "a", "b", "1", "-1", "1e309", "NaN", "create", "destroy", "direction LR", "subgraph", "style a fill:#f00"}
	rng := rand.New(rand.NewSource(7))
	for k := 0; k < 3000; k++ {
		var b strings.Builder
		b.WriteString(heads[rng.Intn(len(heads))])
		b.WriteByte('\n')
		n := rng.Intn(40)
		for i := 0; i < n; i++ {
			if rng.Intn(8) == 0 {
				b.WriteByte(byte(rng.Intn(256)))
			} else {
				b.WriteString(words[rng.Intn(len(words))])
			}
			if rng.Intn(3) == 0 {
				b.WriteByte(' ')
			}
		}
		code := b.String()
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panic：%v\n%q", r, code)
				}
			}()
			sc, _ := Render(code, th, 0)
			if sc == nil || sc.W <= 0 || sc.H <= 0 {
				t.Fatalf("没有场景：%q", code)
			}
		}()
	}
}
