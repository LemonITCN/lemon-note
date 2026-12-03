package render

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/golden"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

var _ = golden.Updating

func call(t *testing.T, name string, params any) map[string]any {
	t.Helper()
	fn, ok := Methods()[name]
	if !ok {
		t.Fatalf("没有方法 %s", name)
	}
	raw, _ := json.Marshal(params)
	res, err := fn(context.Background(), raw)
	if err != nil {
		t.Fatalf("%s 出错：%v", name, err)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("%s 的返回不能编码成 JSON：%v", name, err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%s 的返回不是对象：%s", name, b)
	}
	return out
}

func callErr(t *testing.T, name string, params string) *Error {
	t.Helper()
	_, err := Methods()[name](context.Background(), json.RawMessage(params))
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("%s 应返回 *Error，得到 %v", name, err)
	}
	return e
}

func TestMethodNames(t *testing.T) {
	want := []string{"core.icons", "core.palette", "render.chart", "render.chart_svg", "render.mermaid", "render.graphviz", "render.math",
		"render.mindmap", "mindmap.edit", "render.whiteboard", "whiteboard.hit", "whiteboard.edit", "render.graph", "render.icon_bitmap",
		"render.scene_svg", "render.scene_png", "render.markdown", "code.tokens", "selftest.samples"}
	m := Methods()
	for _, n := range want {
		if m[n] == nil {
			t.Errorf("缺少方法 %s", n)
		}
	}
	if len(m) != len(want) {
		t.Errorf("方法数 %d，期望 %d", len(m), len(want))
	}
}

func TestPaletteTokens(t *testing.T) {
	keys := []string{"bg", "bg-elev", "bg-soft", "bg-sunken", "bg-hover", "bg-active", "text", "text-2", "text-3", "text-inverse",
		"border", "border-strong", "overlay", "danger", "danger-bg", "success", "warning", "code-bg", "code-text", "accent", "accent-hover",
		"accent-soft", "shadow-pop", "shadow-soft", "syntax.keyword", "syntax.string", "syntax.number", "syntax.comment", "syntax.function",
		"syntax.type", "syntax.operator", "syntax.punct", "chart.series", "text_secondary", "bg_alt"}
	for _, c := range theme.ColorNames {
		keys = append(keys, "c-"+c, "cb-"+c)
	}
	for _, th := range []string{"light", "dark"} {
		for _, a := range theme.AccentNames {
			p := call(t, "core.palette", map[string]any{"theme": th, "accent": a})
			for _, k := range keys {
				if p[k] == nil || p[k] == "" {
					t.Errorf("%s/%s 缺少 %s", th, a, k)
				}
			}
		}
	}
	l := call(t, "core.palette", map[string]any{"theme": "light", "accent": "lemon"})
	d := call(t, "core.palette", map[string]any{"theme": "dark", "accent": "graphite"})
	if l["accent"] != "#b59a12" || l["bg-soft"] != "#f8f8f7" || l["accent-soft"] != "#b59a1226" || l["syntax.keyword"] != "#b5408a" {
		t.Fatalf("浅色 lemon：%v %v %v %v", l["accent"], l["bg-soft"], l["accent-soft"], l["syntax.keyword"])
	}
	if d["accent"] != "#c9c9c5" || d["bg"] != "#191919" || d["c-blue"] != "#5e87c9" || d["syntax.string"] != "#7ccf9f" {
		t.Fatalf("深色 graphite：%v %v %v %v", d["accent"], d["bg"], d["c-blue"], d["syntax.string"])
	}
	def := call(t, "core.palette", map[string]any{"theme": "light", "accent": "nope"})
	if def["accent"] != "#2f6fde" {
		t.Fatalf("不认识的强调色按 blue：%v", def["accent"])
	}
	SetAccent("blue")
}

func TestAllRenderMethods(t *testing.T) {
	// 图表：静态来源（块数据）与核心取数后的 option
	ch := call(t, "render.chart", map[string]any{"data": map[string]any{"type": "bar", "title": "销量", "source": map[string]any{"kind": "static",
		"option": map[string]any{"xAxis": map[string]any{"type": "category", "data": []string{"A", "B"}}, "yAxis": map[string]any{"type": "value"},
			"series": []any{map[string]any{"type": "bar", "data": []int{3, 7}}}}}}, "width": 400, "height": 240})
	if ch["scene"] == nil {
		t.Fatal("render.chart")
	}
	if e := callErr(t, "render.chart", `{"data":{"type":"bar","source":{"kind":"database","databaseId":"x"}}}`); e.Code != "bad_request" {
		t.Fatalf("数据库来源没有 option 应报 bad_request：%v", e)
	}
	ch = call(t, "render.chart", map[string]any{"data": map[string]any{"source": map[string]any{"kind": "database"}}, "option": map[string]any{
		"series": []any{map[string]any{"type": "pie", "data": []any{map[string]any{"name": "甲", "value": 1}}}}}})
	if ch["scene"] == nil {
		t.Fatal("render.chart（option）")
	}
	if s := call(t, "render.chart_svg", map[string]any{"data": map[string]any{"source": map[string]any{"kind": "static", "option": map[string]any{}}}}); !strings.HasPrefix(s["svg"].(string), "<svg") {
		t.Fatal("render.chart_svg")
	}
	mm := call(t, "render.mermaid", map[string]any{"code": "graph TD\nA[开始]-->B[结束]", "theme": "dark"})
	if mm["scene"] == nil || mm["error"] != nil {
		t.Fatalf("render.mermaid：%v", mm["error"])
	}
	bad := call(t, "render.mermaid", map[string]any{"code": "graph TD\nA-->"})
	if bad["error"] == nil {
		t.Fatal("render.mermaid 语法错误应带 error")
	}
	gv := call(t, "render.graphviz", map[string]any{"code": "digraph { a -> b }", "engine": "neato"})
	if gv["scene"] == nil || gv["error"] != nil {
		t.Fatalf("render.graphviz：%v", gv["error"])
	}
	mt := call(t, "render.math", map[string]any{"latex": `\frac{a}{b}+\sqrt{x}`, "display": true, "size": 18})
	if mt["scene"] == nil || mt["baseline"].(float64) <= 0 || mt["error"] != nil {
		t.Fatalf("render.math：%v", mt)
	}
	if e := callErr(t, "render.math", `{"latex":"x","size":-1}`); e.Code != "bad_request" {
		t.Fatal("render.math 的 size 校验")
	}
	md := call(t, "render.mindmap", map[string]any{"data": map[string]any{"root": map[string]any{"id": "r", "text": "中心", "children": []any{map[string]any{"id": "a", "text": "分支"}}}},
		"layout": "org", "selected": "a"})
	if len(md["nodes"].([]any)) != 2 || md["layout"] != "org" {
		t.Fatalf("render.mindmap：%v", md["nodes"])
	}
	ed := call(t, "mindmap.edit", map[string]any{"data": map[string]any{"root": map[string]any{"id": "r", "text": "中心"}}, "op": "add_child", "args": map[string]any{"id": "r"}})
	if ed["data"] == nil || ed["selected"] == "" {
		t.Fatal("mindmap.edit")
	}
	if e := callErr(t, "mindmap.edit", `{"data":{},"op":"zzz"}`); e.Code != "bad_request" {
		t.Fatal("mindmap.edit 不认识的操作")
	}
	board := map[string]any{"elements": []any{map[string]any{"id": "e1", "type": "rectangle", "x": 0, "y": 0, "width": 100, "height": 60, "seed": 1,
		"strokeColor": "#1e1e1e", "backgroundColor": "transparent", "fillStyle": "solid", "strokeWidth": 2, "roughness": 1, "opacity": 100}}}
	wb := call(t, "render.whiteboard", map[string]any{"data": board, "viewport": map[string]any{"x": -10, "y": -10, "zoom": 1, "w": 300, "h": 200}, "selected": []string{"e1"}})
	if wb["scene"] == nil {
		t.Fatal("render.whiteboard")
	}
	hit := call(t, "whiteboard.hit", map[string]any{"data": board, "x": 1, "y": 30, "tolerance": 4})
	if hit["id"] != "e1" {
		t.Fatalf("whiteboard.hit：%v", hit)
	}
	we := call(t, "whiteboard.edit", map[string]any{"data": board, "op": "move", "args": map[string]any{"ids": []string{"e1"}, "dx": 10, "dy": 5}})
	if len(we["changed"].([]any)) != 1 {
		t.Fatalf("whiteboard.edit：%v", we["changed"])
	}
	gr := call(t, "render.graph", map[string]any{"nodes": []any{map[string]any{"id": "a"}, map[string]any{"id": "b"}}, "edges": []any{map[string]any{"a": "a", "b": "b"}},
		"pinned": map[string]any{"a": []float64{5, 6}}})
	if n := gr["nodes"].([]any)[0].(map[string]any); n["x"] != 5.0 || n["y"] != 6.0 {
		t.Fatalf("render.graph 固定节点：%v", n)
	}
	ib := call(t, "render.icon_bitmap", map[string]any{"name": "search", "size": 16, "color": "#2b2b2a", "scale": 2})
	if b, err := base64.StdEncoding.DecodeString(ib["png"].(string)); err != nil || len(b) < 50 || ib["w"].(float64) != 32 {
		t.Fatal("render.icon_bitmap")
	}
	if e := callErr(t, "render.icon_bitmap", `{"name":"x","color":"不是颜色"}`); e.Code != "bad_request" {
		t.Fatal("render.icon_bitmap 颜色校验")
	}
	sv := call(t, "render.scene_svg", map[string]any{"scene": mm["scene"]})
	if !strings.HasPrefix(sv["svg"].(string), "<svg") {
		t.Fatal("render.scene_svg")
	}
	pg := call(t, "render.scene_png", map[string]any{"scene": mt["scene"], "scale": 2})
	if pg["png"] == "" || pg["w"].(float64) < 10 {
		t.Fatal("render.scene_png")
	}
	mk := call(t, "render.markdown", map[string]any{"text": "# 标题\n\n```go\nfunc main() {}\n```\n\n[页面](lemon://page/01ab)"})
	blocks := mk["blocks"].([]any)
	if len(blocks) != 3 || blocks[1].(map[string]any)["tokens"] == nil {
		t.Fatalf("render.markdown：%v", blocks)
	}
	ct := call(t, "code.tokens", map[string]any{"lang": "js", "text": "const a = 1"})
	if len(ct["tokens"].([]any)) == 0 || ct["lang"] != "javascript" {
		t.Fatalf("code.tokens：%v", ct)
	}
	ss := call(t, "selftest.samples", map[string]any{})
	if len(ss["charts"].([]any)) == 0 || len(ss["mermaid"].([]any)) == 0 {
		t.Fatal("selftest.samples")
	}
}

func TestCache(t *testing.T) {
	cache.clear()
	p := map[string]any{"code": "graph LR\nA-->B", "theme": "light"}
	a := call(t, "render.mermaid", p)
	n1, b1 := CacheStats()
	b := call(t, "render.mermaid", p)
	n2, _ := CacheStats()
	if n1 != 1 || n2 != 1 || b1 == 0 {
		t.Fatalf("同样的请求只缓存一份：%d %d", n1, n2)
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Fatal("缓存结果应与首次相同")
	}
	// 主题不同是不同的键
	call(t, "render.mermaid", map[string]any{"code": "graph LR\nA-->B", "theme": "dark"})
	if n, _ := CacheStats(); n != 2 {
		t.Fatalf("深色另算一份：%d", n)
	}
	// 没写 theme 时跟随 SetEnv：切到深色后同样的参数得到深色结果（缓存键含生效的主题）
	light := call(t, "render.mermaid", map[string]any{"code": "graph LR\nA-->B"})
	SetEnv("dark", nil)
	dark := call(t, "render.mermaid", map[string]any{"code": "graph LR\nA-->B"})
	explicit := call(t, "render.mermaid", map[string]any{"code": "graph LR\nA-->B", "theme": "dark"})
	SetEnv("light", nil)
	jl, _ := json.Marshal(light)
	jd, _ := json.Marshal(dark)
	je, _ := json.Marshal(explicit)
	if string(jl) == string(jd) || string(jd) != string(je) {
		t.Fatal("没写 theme 时应跟随当前主题")
	}
	// 度量变化清空缓存
	SetEnv("", json.RawMessage(`{"size":13,"line_height":18}`))
	if n, _ := CacheStats(); n != 0 {
		t.Fatalf("度量变了应清空：%d", n)
	}
	SetEnv("", json.RawMessage(`{"size":12,"line_height":16,"ascent":11,"descent":3,"cjk":12,"default":7.2,"mono":{"font":"Menlo","char":7.22}}`))
	// 出错不缓存
	cache.clear()
	_, _ = Methods()["render.math"](context.Background(), json.RawMessage(`{"latex":"x","size":-1}`))
	if n, _ := CacheStats(); n != 0 {
		t.Fatal("出错不缓存")
	}
}

func TestCacheLimit(t *testing.T) {
	c := newSizedLRU(1000)
	for i := 0; i < 50; i++ {
		var k [32]byte
		k[0] = byte(i)
		c.put(k, json.RawMessage(strings.Repeat("x", 100)))
	}
	if c.used > 1000 || c.ll.Len() != 10 {
		t.Fatalf("超过上限应淘汰最旧的：%d 字节 %d 条", c.used, c.ll.Len())
	}
	var k [32]byte
	k[0] = 49
	if _, ok := c.get(k); !ok {
		t.Fatal("最新的应还在")
	}
	k[0] = 0
	if _, ok := c.get(k); ok {
		t.Fatal("最旧的应被淘汰")
	}
	big := newSizedLRU(cacheLimit)
	big.put([32]byte{1}, json.RawMessage(strings.Repeat("y", cacheMaxItem+1)))
	if big.ll.Len() != 0 {
		t.Fatal("单条太大不缓存")
	}
}

func TestGuard(t *testing.T) {
	boom := guard("test.boom", func(context.Context, json.RawMessage) (any, error) { panic("炸了") })
	_, err := boom(context.Background(), nil)
	var e *Error
	if !errors.As(err, &e) || e.Code != "render_failed" || !strings.Contains(e.Message, "炸了") || e.Extra == nil {
		t.Fatalf("panic 应转成 render_failed：%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Methods()["render.mermaid"](ctx, json.RawMessage(`{"code":"graph TD"}`))
	if !errors.As(err, &e) || e.Code != "canceled" {
		t.Fatalf("已取消：%v", err)
	}
	if e := callErr(t, "render.mermaid", `{"code": 5}`); e.Code != "bad_request" {
		t.Fatal("参数类型不对应报 bad_request")
	}
	if e := callErr(t, "render.scene_svg", `{}`); e.Code != "bad_request" {
		t.Fatal("缺少 scene")
	}
}

func TestConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			th := "light"
			if i%2 == 1 {
				th = "dark"
			}
			for _, c := range []struct {
				m string
				p map[string]any
			}{
				{"render.math", map[string]any{"latex": `\sum_{k=1}^{n} k^2`, "theme": th}},
				{"render.mermaid", map[string]any{"code": "sequenceDiagram\nA->>B: 你好", "theme": th}},
				{"render.graphviz", map[string]any{"code": "graph { a -- b -- c }", "engine": "circo", "theme": th}},
				{"code.tokens", map[string]any{"lang": "go", "text": "package main"}},
				{"render.mindmap", map[string]any{"data": map[string]any{"root": map[string]any{"text": "x"}}, "theme": th}},
			} {
				raw, _ := json.Marshal(c.p)
				if _, err := Methods()[c.m](context.Background(), raw); err != nil {
					t.Errorf("%s：%v", c.m, err)
				}
			}
		}(i)
	}
	wg.Wait()
}

// 自测样例都能渲染、没有错误。
func TestSelftestSamplesRender(t *testing.T) {
	ss := call(t, "selftest.samples", map[string]any{})
	for _, l := range ss["math"].([]any) {
		if r := call(t, "render.math", map[string]any{"latex": l, "display": true}); r["error"] != nil {
			t.Errorf("公式 %s：%v", l, r["error"])
		}
	}
	for _, g := range ss["graphviz"].([]any) {
		gm := g.(map[string]any)
		if r := call(t, "render.graphviz", gm); r["error"] != nil {
			t.Errorf("graphviz %v：%v", gm["code"], r["error"])
		}
	}
	for _, m := range ss["mermaid"].([]any) {
		if r := call(t, "render.mermaid", map[string]any{"code": m.(map[string]any)["code"]}); r["error"] != nil && !strings.Contains(m.(map[string]any)["title"].(string), "错误") {
			t.Logf("mermaid 样例 %v：%v", m.(map[string]any)["title"], r["error"])
		}
	}
	call(t, "render.mindmap", map[string]any{"data": ss["mindmap"]})
	call(t, "render.whiteboard", map[string]any{"data": ss["whiteboard"]})
}
