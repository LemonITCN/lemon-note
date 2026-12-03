package mindmap

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/golden"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

const project = `{"root":{"id":"r","text":"产品发布计划","children":[
 {"id":"a","text":"需求","children":[{"id":"a1","text":"用户调研"},{"id":"a2","text":"竞品分析"},{"id":"a3","text":"需求评审"}]},
 {"id":"b","text":"设计","children":[{"id":"b1","text":"交互稿"},{"id":"b2","text":"视觉稿","children":[{"id":"b21","text":"浅色"},{"id":"b22","text":"深色"}]}]},
 {"id":"c","text":"开发","children":[{"id":"c1","text":"服务端"},{"id":"c2","text":"三端原生"},{"id":"c3","text":"网页版"}]},
 {"id":"d","text":"上线","note":"预计 12 月底","children":[{"id":"d1","text":"灰度"},{"id":"d2","text":"全量"}]}
]},"layout":"logicalStructure","theme":"default"}`

const noIDs = `{"root":{"text":"中心主题","children":[{"text":"分支一"},{"text":"分支二","children":[{"text":"子主题"}]}]},"layout":"mindMap"}`

const styled = `{"root":{"id":"r","text":"Styled root","style":{"fillColor":"#d44c47","fontSize":20},"children":[
 {"id":"x","text":"Bold italic","style":{"fontWeight":"bold","fontStyle":"italic","color":"#2f6fde","borderColor":"#2f6fde","borderWidth":2}},
 {"id":"y","text":"Underline dashed line","style":{"textDecoration":"underline","lineColor":"#c27c0e","lineWidth":3,"lineDasharray":"6,4"}},
 {"id":"z","text":"Filled leaf","style":{"fillColor":"rgb(251, 243, 219)","borderRadius":12}}
]},"layout":"organizationStructure"}`

func longText() string {
	return `{"root":{"id":"r","text":"一个很长的中心主题，用来检查自动折行是否正确，超过五百像素的时候应该换到下一行继续显示，而不是无限延长","children":[{"id":"k","text":"多行\n文字\n节点"}]}}`
}

func render(t *testing.T, data, layout, th string, sel, col []string) *Result {
	t.Helper()
	return Render(Request{Data: json.RawMessage(data), Layout: layout, Selected: sel, Collapsed: col}, theme.Get(th, nil))
}

func TestGolden(t *testing.T) {
	cases := []struct {
		name, data, layout, theme string
		sel, col                  []string
	}{
		{"logical", project, "logical", "light", nil, nil},
		{"logical.dark", project, "logical", "dark", nil, nil},
		{"mind", project, "mind", "light", nil, nil},
		{"mind.dark", project, "mind", "dark", nil, nil},
		{"org", project, "org", "light", nil, nil},
		{"tree", project, "tree", "light", nil, nil},
		{"tree.dark", project, "tree", "dark", nil, nil},
		{"collapsed", project, "logical", "light", []string{"c"}, []string{"b"}},
		{"no-ids", noIDs, "", "light", nil, nil},
		{"styled", styled, "", "light", nil, nil},
		{"long-text", longText(), "logical", "light", nil, nil},
		{"empty", `{}`, "", "light", nil, nil},
	}
	for _, c := range cases {
		r := render(t, c.data, c.layout, c.theme, c.sel, c.col)
		sc := *r.Scene
		th := theme.Get(c.theme, nil)
		sc.Bg = th.Bg
		svg := scene.SVG(&sc, th.M, scene.SVGOptions{})
		golden.Assert(t, "testdata/"+c.name+".svg", []byte(svg))
		if dir := os.Getenv("LEMON_MINDMAP_OUT"); dir != "" {
			_ = os.WriteFile(dir+"/"+c.name+".svg", []byte(svg), 0o644)
		}
	}
}

func overlap(a, b NodeBox) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func TestNoOverlapAllLayouts(t *testing.T) {
	for _, l := range []string{"logical", "mind", "org", "tree"} {
		r := render(t, project, l, "light", nil, nil)
		if len(r.Nodes) != 17 || len(r.Links) != 16 {
			t.Fatalf("%s：节点 %d 连线 %d", l, len(r.Nodes), len(r.Links))
		}
		for i := range r.Nodes {
			for j := i + 1; j < len(r.Nodes); j++ {
				if overlap(r.Nodes[i], r.Nodes[j]) {
					t.Errorf("%s：%s 与 %s 重叠", l, r.Nodes[i].ID, r.Nodes[j].ID)
				}
			}
			n := r.Nodes[i]
			if n.X < 0 || n.Y < 0 || n.X+n.W > r.Scene.W || n.Y+n.H > r.Scene.H {
				t.Errorf("%s：%s 超出场景", l, n.ID)
			}
		}
		if r.Layout != l {
			t.Errorf("布局名 %s", r.Layout)
		}
	}
}

func TestMindSides(t *testing.T) {
	r := render(t, project, "mind", "light", nil, nil)
	side := map[string]int{}
	var rootX float64
	for _, n := range r.Nodes {
		side[n.ID] = n.Side
		if n.ID == "r" {
			rootX = n.X
		}
	}
	if side["a"] != 1 || side["b"] != 1 || side["c"] != -1 || side["d"] != -1 || side["c1"] != -1 {
		t.Fatalf("前一半在右、后一半在左：%v", side)
	}
	for _, n := range r.Nodes {
		if n.Side < 0 && n.X > rootX {
			t.Errorf("%s 应在根左侧", n.ID)
		}
	}
}

func TestCollapsedAndToggle(t *testing.T) {
	r := render(t, project, "logical", "light", nil, []string{"b"})
	ids := map[string]NodeBox{}
	for _, n := range r.Nodes {
		ids[n.ID] = n
	}
	if _, ok := ids["b1"]; ok {
		t.Fatal("折叠的节点的孩子不应显示")
	}
	if ids["b"].Toggle == nil || ids["a"].Toggle == nil || ids["a1"].Toggle != nil {
		t.Fatal("有孩子的节点才有展开按钮")
	}
	found := false
	for _, a := range r.Scene.Acts {
		if a["kind"] == "toggle_node" && a["id"] == "b" {
			found = true
		}
	}
	if !found {
		t.Fatal("折叠按钮带 toggle_node 动作")
	}
	// 数据里的 collapsed 也生效
	d := strings.Replace(project, `"id":"c","text":"开发"`, `"id":"c","text":"开发","collapsed":true`, 1)
	r = render(t, d, "logical", "light", nil, nil)
	for _, n := range r.Nodes {
		if n.ID == "c1" {
			t.Fatal("数据里折叠的节点的孩子不应显示")
		}
	}
}

func TestPathIDsMatchEdit(t *testing.T) {
	r := render(t, noIDs, "", "light", nil, nil)
	var ids []string
	for _, n := range r.Nodes {
		ids = append(ids, n.ID)
	}
	if strings.Join(ids, ",") != "p:,p:0,p:1,p:1/0" {
		t.Fatalf("路径 id：%v", ids)
	}
	res, err := Edit(EditRequest{Data: json.RawMessage(noIDs), Op: "set_text", Args: json.RawMessage(`{"id":"p:1/0","text":"改过"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.Data), `"改过"`) || strings.Contains(string(res.Data), `"id":""`) {
		t.Fatalf("改字：%s", res.Data)
	}
	var d struct {
		Root map[string]any `json:"root"`
	}
	_ = json.Unmarshal(res.Data, &d)
	if id, _ := d.Root["id"].(string); len(id) != 26 {
		t.Fatalf("编辑后补上真 id：%v", d.Root["id"])
	}
}

func edit(t *testing.T, data, op, args string) (string, string) {
	t.Helper()
	res, err := Edit(EditRequest{Data: json.RawMessage(data), Op: op, Args: json.RawMessage(args)})
	if err != nil {
		t.Fatalf("%s %s：%v", op, args, err)
	}
	return string(res.Data), res.Selected
}

func childIDs(t *testing.T, data, id string) []string {
	t.Helper()
	var d struct {
		Root map[string]any `json:"root"`
	}
	_ = json.Unmarshal([]byte(data), &d)
	var find func(n map[string]any) map[string]any
	find = func(n map[string]any) map[string]any {
		if n["id"] == id {
			return n
		}
		for _, k := range kids(n) {
			if f := find(k.(map[string]any)); f != nil {
				return f
			}
		}
		return nil
	}
	n := find(d.Root)
	if n == nil {
		return nil
	}
	var out []string
	for _, k := range kids(n) {
		out = append(out, k.(map[string]any)["id"].(string))
	}
	return out
}

func TestEditOps(t *testing.T) {
	d, sel := edit(t, project, "add_child", `{"id":"a","text":"新的"}`)
	if got := childIDs(t, d, "a"); len(got) != 4 || got[3] != sel {
		t.Fatalf("add_child：%v %s", got, sel)
	}
	d, sel = edit(t, project, "add_sibling", `{"id":"a2"}`)
	if got := childIDs(t, d, "a"); len(got) != 4 || got[2] != sel {
		t.Fatalf("add_sibling：%v", got)
	}
	d, sel = edit(t, project, "add_sibling", `{"id":"a1","before":true}`)
	if got := childIDs(t, d, "a"); got[0] != sel {
		t.Fatalf("add_sibling before：%v", got)
	}
	if _, err := Edit(EditRequest{Data: json.RawMessage(project), Op: "add_sibling", Args: json.RawMessage(`{"id":"r"}`)}); err == nil {
		t.Fatal("根不能加兄弟")
	}
	d, sel = edit(t, project, "add_parent", `{"id":"b2"}`)
	if got := childIDs(t, d, "b"); got[1] != sel || strings.Join(childIDs(t, d, sel), ",") != "b2" {
		t.Fatalf("add_parent：%v", got)
	}
	d, sel = edit(t, project, "delete", `{"ids":["a2","b"]}`)
	if strings.Join(childIDs(t, d, "a"), ",") != "a1,a3" || strings.Join(childIDs(t, d, "r"), ",") != "a,c,d" || sel != "c" {
		t.Fatalf("delete：%v %v %s", childIDs(t, d, "a"), childIDs(t, d, "r"), sel)
	}
	if _, err := Edit(EditRequest{Data: json.RawMessage(project), Op: "delete", Args: json.RawMessage(`{"id":"r"}`)}); err == nil {
		t.Fatal("根不能删")
	}
	d, _ = edit(t, project, "move", `{"id":"a1","parent":"a","index":3}`)
	if strings.Join(childIDs(t, d, "a"), ",") != "a2,a3,a1" {
		t.Fatalf("move 同父后移：%v", childIDs(t, d, "a"))
	}
	d, _ = edit(t, project, "move", `{"id":"c","parent":"b2","index":0}`)
	if strings.Join(childIDs(t, d, "b2"), ",") != "c,b21,b22" {
		t.Fatalf("move 改父：%v", childIDs(t, d, "b2"))
	}
	if _, err := Edit(EditRequest{Data: json.RawMessage(project), Op: "move", Args: json.RawMessage(`{"id":"b","parent":"b21"}`)}); err == nil {
		t.Fatal("不能挪进自己的子树")
	}
	d, _ = edit(t, project, "set_style", `{"ids":["a","b"],"style":{"fillColor":"#ff0000","color":null}}`)
	if strings.Count(d, `"fillColor":"#ff0000"`) != 2 {
		t.Fatalf("set_style：%s", d)
	}
	d, _ = edit(t, d, "set_style", `{"id":"a","style":{"fillColor":null}}`)
	if strings.Count(d, `"fillColor"`) != 1 {
		t.Fatalf("set_style 删除：%s", d)
	}
	d, _ = edit(t, project, "toggle_collapse", `{"id":"b"}`)
	if !strings.Contains(d, `"collapsed":true`) {
		t.Fatal("toggle_collapse")
	}
	d, _ = edit(t, d, "toggle_collapse", `{"id":"b"}`)
	if strings.Contains(d, `"collapsed"`) {
		t.Fatal("toggle_collapse 取反")
	}
	d, _ = edit(t, project, "set_note", `{"id":"d","note":""}`)
	if strings.Contains(d, `"note"`) {
		t.Fatal("set_note 清空")
	}
	d, _ = edit(t, project, "set_layout", `{"layout":"org"}`)
	if !strings.Contains(d, `"layout":"organizationStructure"`) || !strings.Contains(d, `"theme":"default"`) {
		t.Fatalf("set_layout 保留其他字段：%s", d)
	}
	if _, err := Edit(EditRequest{Data: json.RawMessage(project), Op: "nope"}); err == nil {
		t.Fatal("不认识的操作报错")
	}
}

func TestBadInputNoPanic(t *testing.T) {
	for _, d := range []string{``, `null`, `[]`, `{"root":5}`, `{"root":{"children":[1,"x",null,{"text":3}]}}`, `{"root":{"text":"a","children":{}}}`} {
		Render(Request{Data: json.RawMessage(d)}, nil)
		for _, op := range []string{"add_child", "delete", "move", "set_text", "set_style", "toggle_collapse", "set_note", "set_layout", "add_parent"} {
			_, _ = Edit(EditRequest{Data: json.RawMessage(d), Op: op, Args: json.RawMessage(`{"id":"p:","ids":["p:0"],"parent":"p:"}`)})
		}
	}
	// 很深的树
	var b strings.Builder
	for i := 0; i < 400; i++ {
		b.WriteString(`{"text":"x","children":[`)
	}
	for i := 0; i < 400; i++ {
		b.WriteString(`]}`)
	}
	Render(Request{Data: json.RawMessage(`{"root":` + b.String() + `}`)}, nil)
}
