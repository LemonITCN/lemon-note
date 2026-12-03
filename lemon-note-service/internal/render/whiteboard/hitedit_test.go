package whiteboard

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"testing"
)

func hit(t *testing.T, data json.RawMessage, x, y float64, sel ...string) HitResult {
	t.Helper()
	r, err := Hit(HitRequest{Data: data, X: x, Y: y, Tolerance: 4, Selected: sel})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestHitShapes(t *testing.T) {
	d := board(
		mk("rectangle", "filled", 0, 0, 100, 100, "backgroundColor", "#ffc9c9"),
		mk("rectangle", "hollow", 200, 0, 100, 100),
		mk("ellipse", "ell", 400, 0, 100, 60),
		mk("rectangle", "rot", 0, 200, 200, 20, "angle", math.Pi/2, "backgroundColor", "#000000"),
		mk("rectangle", "top", 50, 50, 100, 100, "backgroundColor", "#a5d8ff"),
		mk("rectangle", "locked", 600, 0, 50, 50, "backgroundColor", "#000", "locked", true),
		mk("rectangle", "gone", 700, 0, 50, 50, "backgroundColor", "#000", "isDeleted", true),
		mk("line", "ln", 0, 400, 200, 0, "points", pts(0, 0, 200, 0)),
		mk("rectangle", "grp", 800, 0, 50, 50, "backgroundColor", "#000", "groupIds", []any{"g1"}),
	)
	cases := []struct {
		x, y float64
		want string
	}{
		{10, 10, "filled"},
		{60, 60, "top"}, // 上层优先
		{250, 50, ""},   // 空心矩形中间不中
		{201, 50, "hollow"},
		{250, 103, "hollow"}, // 描边外 3 像素（容差 4 + 线宽一半）
		{250, 110, ""},
		{450, 30, ""}, // 空心椭圆中间
		{450, 1, "ell"},
		{100, 250, "rot"},  // 旋转 90° 后竖着的条
		{150, 210, ""},     // 未旋转时的位置
		{620, 20, ""},      // 锁定的不中
		{720, 20, ""},      // 删除的不中
		{100, 405, "ln"},   // 线附近
		{100, 420, ""},     //
		{820, 20, "grp"},   // 编组内返回元素自身
	}
	for _, c := range cases {
		if got := hit(t, d, c.x, c.y); got.ID != c.want {
			t.Errorf("(%v, %v) 命中 %q，期望 %q", c.x, c.y, got.ID, c.want)
		}
	}
	r, _ := Hit(HitRequest{Data: d, X: 620, Y: 20, Tolerance: 4, IncludeLocked: true})
	if r.ID != "locked" {
		t.Errorf("IncludeLocked 时应命中锁定元素，得到 %q", r.ID)
	}
}

func TestHitTextFrameLabel(t *testing.T) {
	d := board(
		mk("rectangle", "box", 0, 0, 200, 100, "boundElements", []any{map[string]any{"type": "text", "id": "bt"}}),
		mk("text", "bt", 50, 37.5, 100, 25, "text", "里面", "containerId", "box"),
		mk("text", "free", 300, 0, 100, 25, "text", "自由文字"),
		mk("arrow", "arr", 0, 300, 300, 0, "points", pts(0, 0, 300, 0), "boundElements", []any{map[string]any{"type": "text", "id": "lab"}}),
		mk("text", "lab", 0, 0, 60, 25, "text", "标签", "containerId", "arr"),
		mk("frame", "fr", 500, 100, 200, 200, "name", "框"),
		mk("rectangle", "inframe", 520, 120, 40, 40, "frameId", "fr", "backgroundColor", "#000"),
	)
	for _, c := range []struct {
		x, y float64
		want string
	}{
		{100, 50, "box"},   // 空心容器里的文字 → 容器
		{350, 10, "free"},  // 文字按外框
		{150, 290, "arr"},  // 连线标签（中点上方 10 像素，仍在标签框内）
		{600, 200, ""},     // 框架内部空白不中
		{540, 140, "inframe"},
		{500, 150, "fr"}, // 框架边框
		{505, 90, "fr"},  // 框架标题
	} {
		if got := hit(t, d, c.x, c.y); got.ID != c.want {
			t.Errorf("(%v, %v) 命中 %q，期望 %q", c.x, c.y, got.ID, c.want)
		}
	}
}

func TestHitHandles(t *testing.T) {
	d := board(
		mk("rectangle", "r", 100, 100, 200, 100),
		mk("line", "l", 400, 100, 200, 100, "points", pts(0, 0, 100, 100, 200, 0)),
		mk("arrow", "a", 400, 300, 200, 0, "points", pts(0, 0, 200, 0)),
		mk("rectangle", "r2", 100, 300, 50, 50),
	)
	// 单选矩形：右下角控制点在外框外 4 像素处，旋转点在上方
	if r := hit(t, d, 300+4+4, 200+4+4, "r"); r.ID != "r" || r.Handle != "se" {
		t.Errorf("se 控制点：%+v", r)
	}
	if r := hit(t, d, 200, 100-4-4-16, "r"); r.Handle != "rotation" {
		t.Errorf("旋转点：%+v", r)
	}
	if r := hit(t, d, 200, 100-8, "r"); r.Handle != "n" {
		t.Errorf("n 控制点：%+v", r)
	}
	if r := hit(t, d, 200, 150, "r"); r.ID != "" || r.Handle != "" {
		t.Errorf("空心矩形中间：%+v", r)
	}
	// 线的端点与中间点
	if r := hit(t, d, 401, 101, "l"); r.ID != "l" || r.Handle != "start" {
		t.Errorf("线起点：%+v", r)
	}
	if r := hit(t, d, 500, 200, "l"); r.Handle != "point:1" {
		t.Errorf("线中间点：%+v", r)
	}
	if r := hit(t, d, 600, 100, "l"); r.Handle != "end" {
		t.Errorf("线终点：%+v", r)
	}
	if r := hit(t, d, 599, 300, "a"); r.ID != "a" || r.Handle != "end" {
		t.Errorf("箭头终点：%+v", r)
	}
	// 多选：公共外框的控制点，返回第一个选中元素
	if r := hit(t, d, 300+8, 350+8, "r", "r2"); r.ID != "r" || r.Handle != "se" {
		t.Errorf("多选 se：%+v", r)
	}
}

// ---- 编辑 ----

func fixedRandom(t *testing.T) {
	n := int64(0)
	ids := 0
	oldR, oldI, oldN := randInt, newID, nowMillis
	randInt = func() int64 { n++; return 1000 + n }
	newID = func() string { ids++; return "new" + strconv.Itoa(ids) }
	nowMillis = func() int64 { return 1700000000000 }
	t.Cleanup(func() { randInt, newID, nowMillis = oldR, oldI, oldN })
}

func edit(t *testing.T, data json.RawMessage, op string, args map[string]any) (*Doc, []string, json.RawMessage) {
	t.Helper()
	a, _ := json.Marshal(args)
	r, err := Edit(EditRequest{Data: data, Op: op, Args: a})
	if err != nil {
		t.Fatalf("%s：%v", op, err)
	}
	d, err := ParseDoc(r.Data)
	if err != nil {
		t.Fatal(err)
	}
	return d, r.Changed, r.Data
}

func find(d *Doc, id string) *Elem {
	for _, e := range d.Elements {
		if e != nil && e.ID == id {
			return e
		}
	}
	return nil
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func TestEditAddAndPreserve(t *testing.T) {
	fixedRandom(t)
	files := map[string]any{"f1": map[string]any{"id": "f1", "dataURL": "data:image/png;base64,AAAA", "mimeType": "image/png"}}
	src := boardFiles(files, mk("rectangle", "r", 0, 0, 100, 50, "customField", "保留"))
	d, changed, raw := edit(t, src, "add", map[string]any{"type": "ellipse", "x": 10, "y": 20, "w": 30, "h": 40, "strokeColor": "#e03131", "fillStyle": "hachure", "backgroundColor": "#ffc9c9"})
	if len(changed) != 1 {
		t.Fatalf("changed：%v", changed)
	}
	e := find(d, changed[0])
	if e == nil || e.Type != "ellipse" || e.X != 10 || e.Y != 20 || e.W != 30 || e.H != 40 || e.StrokeColor != "#e03131" || e.FillStyle != "hachure" {
		t.Fatalf("新元素不对：%+v", e)
	}
	if e.Seed == 0 || gnum(e.M, "version", 0) != 1 || e.M["versionNonce"] == nil || e.M["updated"] == nil {
		t.Fatalf("新元素缺 seed / version：%v", e.M)
	}
	if find(d, "r").M["customField"] != "保留" {
		t.Fatal("不认识的字段要原样保留")
	}
	// appState、files、其他顶层字段原样
	var a, b map[string]json.RawMessage
	_ = json.Unmarshal(src, &a)
	_ = json.Unmarshal(raw, &b)
	for _, k := range []string{"appState", "files", "type", "version", "source"} {
		if !bytes.Equal(a[k], b[k]) {
			t.Fatalf("%s 被改了：%s → %s", k, a[k], b[k])
		}
	}
	// 线：点相对首点
	d, changed, _ = edit(t, src, "add", map[string]any{"type": "arrow", "x": 100, "y": 100, "points": [][]float64{{10, 10}, {110, 60}}, "endArrowhead": "triangle"})
	a1 := find(d, changed[0])
	if a1.X != 110 || a1.Y != 110 || a1.Points[1] != [2]float64{100, 50} || a1.W != 100 || a1.H != 50 || a1.EndArrowhead != "triangle" {
		t.Fatalf("箭头不对：%+v", a1)
	}
	// 文字：自动算宽高
	d, changed, _ = edit(t, src, "add", map[string]any{"type": "text", "x": 0, "y": 0, "text": "你好\nworld"})
	tx := find(d, changed[0])
	if tx.Text != "你好\nworld" || !near(tx.H, 2*20*1.25) || tx.W < 40 {
		t.Fatalf("文字尺寸不对：%+v", tx)
	}
	// 不支持的类型报错
	if _, err := Edit(EditRequest{Data: src, Op: "add", Args: json.RawMessage(`{"type":"blob"}`)}); err == nil {
		t.Fatal("应报错")
	}
}

func TestEditTextInContainer(t *testing.T) {
	fixedRandom(t)
	src := board(mk("rectangle", "r", 0, 0, 200, 60))
	d, changed, _ := edit(t, src, "text", map[string]any{"id": "r", "text": "放进去"})
	r := find(d, "r")
	var tx *Elem
	for _, id := range changed {
		if e := find(d, id); e != nil && e.Type == "text" {
			tx = e
		}
	}
	if tx == nil || tx.ContainerID != "r" || len(r.BoundElements) != 1 || r.BoundElements[0].ID != tx.ID {
		t.Fatalf("文字没绑进容器：%+v / %+v", tx, r.BoundElements)
	}
	// 居中
	if !near(tx.X+tx.W/2, 100) || !near(tx.Y+tx.H/2, 30) {
		t.Fatalf("文字没居中：%v %v %v %v", tx.X, tx.Y, tx.W, tx.H)
	}
	// 文字很长：按容器宽度折行并撑高容器
	long := "这是一段很长很长的文字，会在容器里折成好几行，直到放不下为止再把容器撑高"
	d2, _, raw := edit(t, mustData(t, d), "text", map[string]any{"id": "r", "text": long})
	r2 := find(d2, "r")
	tx2 := find(d2, tx.ID)
	if tx2.OriginalText != long || tx2.Text == long || r2.H <= 60 || tx2.W > 190+0.01 {
		t.Fatalf("没有折行或撑高：%q 宽 %v，容器高 %v", tx2.Text, tx2.W, r2.H)
	}
	if gnum(tx2.M, "version", 0) < 2 {
		t.Fatal("version 没加")
	}
	// 空文字删掉文字元素
	d3, _, _ := edit(t, raw, "text", map[string]any{"id": tx.ID, "text": ""})
	if !find(d3, tx.ID).IsDeleted || len(find(d3, "r").BoundElements) != 0 {
		t.Fatal("空文字应删除并从容器解绑")
	}
}

func mustData(t *testing.T, d *Doc) json.RawMessage {
	b, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func linked() json.RawMessage {
	return board(
		mk("rectangle", "a", 0, 0, 100, 100, "boundElements", []any{map[string]any{"type": "text", "id": "at"}, map[string]any{"type": "arrow", "id": "ar"}}),
		mk("text", "at", 25, 37.5, 50, 25, "text", "甲", "containerId", "a", "textAlign", "center", "verticalAlign", "middle"),
		mk("rectangle", "b", 300, 0, 100, 100, "boundElements", []any{map[string]any{"type": "arrow", "id": "ar"}}),
		mk("arrow", "ar", 105, 50, 190, 0, "points", pts(0, 0, 190, 0),
			"startBinding", map[string]any{"elementId": "a", "focus": 0, "gap": 5}, "endBinding", map[string]any{"elementId": "b", "focus": 0, "gap": 5}),
	)
}

func TestEditMove(t *testing.T) {
	fixedRandom(t)
	d, changed, _ := edit(t, linked(), "move", map[string]any{"ids": []string{"a"}, "dx": 10, "dy": 20})
	a, at, ar := find(d, "a"), find(d, "at"), find(d, "ar")
	if a.X != 10 || a.Y != 20 || at.X != 35 || at.Y != 57.5 {
		t.Fatalf("容器与文字没一起动：%v,%v %v,%v", a.X, a.Y, at.X, at.Y)
	}
	g := ar.Points
	start := [2]float64{ar.X + g[0][0], ar.Y + g[0][1]}
	end := [2]float64{ar.X + g[len(g)-1][0], ar.Y + g[len(g)-1][1]}
	if !near(start[0], 115) || !near(start[1], 70) || !near(end[0], 295) || !near(end[1], 50) {
		t.Fatalf("箭头起点应跟着动、终点不动：%v → %v", start, end)
	}
	want := map[string]bool{"a": true, "at": true, "ar": true}
	for _, id := range changed {
		delete(want, id)
	}
	if len(want) != 0 {
		t.Fatalf("changed 缺 %v（%v）", want, changed)
	}
	// 移动绑定文字等于移动容器
	d, _, _ = edit(t, linked(), "move", map[string]any{"ids": []string{"at"}, "dx": 5, "dy": 0})
	if find(d, "a").X != 5 {
		t.Fatal("移动绑定文字应移动容器")
	}
}

func TestEditResize(t *testing.T) {
	fixedRandom(t)
	d, _, _ := edit(t, linked(), "resize", map[string]any{"id": "a", "handle": "se", "x": 200, "y": 150})
	a, at := find(d, "a"), find(d, "at")
	if !near(a.W, 200) || !near(a.H, 150) || a.X != 0 || a.Y != 0 {
		t.Fatalf("缩放不对：%v %v %v %v", a.X, a.Y, a.W, a.H)
	}
	if !near(at.X+at.W/2, 100) || !near(at.Y+at.H/2, 75) {
		t.Fatalf("文字没重新居中：%v %v", at.X, at.Y)
	}
	// 等比
	d, _, _ = edit(t, linked(), "resize", map[string]any{"id": "b", "handle": "e", "x": 500, "y": 0, "keepRatio": true})
	b := find(d, "b")
	if !near(b.W, 200) || !near(b.H, 200) || !near(b.Y, -50) {
		t.Fatalf("等比缩放不对：%v %v %v", b.W, b.H, b.Y)
	}
	// 左上角拖动：右下角不动
	d, _, _ = edit(t, linked(), "resize", map[string]any{"id": "b", "handle": "nw", "x": 350, "y": 50})
	b = find(d, "b")
	if !near(b.X, 350) || !near(b.Y, 50) || !near(b.X+b.W, 400) || !near(b.Y+b.H, 100) {
		t.Fatalf("nw 缩放不对：%v %v %v %v", b.X, b.Y, b.W, b.H)
	}
	// 旋转过的元素：对角固定
	src := board(mk("rectangle", "r", 0, 0, 100, 100, "angle", math.Pi/2))
	d, _, _ = edit(t, src, "resize", map[string]any{"id": "r", "handle": "se", "x": -50, "y": 150})
	r := find(d, "r")
	// 旋转 90° 后 nw 角在画布 (100, 0)，缩放后应不动
	nw := rotPt([2]float64{r.X, r.Y}, [2]float64{r.X + r.W/2, r.Y + r.H/2}, r.Angle)
	if !near(nw[0], 100) || !near(nw[1], 0) {
		t.Fatalf("旋转元素的固定角动了：%v（%v %v %v %v）", nw, r.X, r.Y, r.W, r.H)
	}
	// 直接给外框
	d, _, _ = edit(t, linked(), "resize", map[string]any{"id": "b", "x": 10, "y": 20, "w": 30, "h": 40})
	b = find(d, "b")
	if b.X != 10 || b.Y != 20 || b.W != 30 || b.H != 40 {
		t.Fatalf("外框不对：%+v", b)
	}
	// 文字拖角：字号等比
	src = board(mk("text", "t", 0, 0, 100, 25, "text", "abc"))
	d, _, _ = edit(t, src, "resize", map[string]any{"id": "t", "handle": "se", "x": 200, "y": 50})
	if tt := find(d, "t"); !near(tt.FontSize, 40) {
		t.Fatalf("文字字号应翻倍：%v", tt.FontSize)
	}
	// 线：点按比例缩放
	src = board(mk("line", "l", 0, 0, 100, 50, "points", pts(0, 0, 50, 50, 100, 0)))
	d, _, _ = edit(t, src, "resize", map[string]any{"id": "l", "handle": "e", "x": 200, "y": 0})
	l := find(d, "l")
	if !near(l.W, 200) || !near(l.Points[1][0], 100) || !near(l.Points[2][0], 200) {
		t.Fatalf("线缩放不对：%v %v", l.W, l.Points)
	}
}

func TestEditRotateStyle(t *testing.T) {
	fixedRandom(t)
	d, _, _ := edit(t, linked(), "rotate", map[string]any{"ids": []string{"a"}, "angle": math.Pi / 2})
	if a := find(d, "a"); !near(a.Angle, math.Pi/2) || a.X != 0 || a.Y != 0 {
		t.Fatalf("绕自身中心旋转不对：%+v", a)
	}
	if at := find(d, "at"); !near(at.Angle, math.Pi/2) {
		t.Fatal("绑定文字要跟着旋转")
	}
	d, _, _ = edit(t, linked(), "rotate", map[string]any{"ids": []string{"a", "b"}, "angle": math.Pi})
	if a := find(d, "a"); !near(a.X, 300) || !near(a.Angle, math.Pi) {
		t.Fatalf("绕公共中心旋转不对：%v %v", a.X, a.Angle)
	}
	d, _, _ = edit(t, linked(), "rotate", map[string]any{"ids": []string{"b"}, "angle": 7, "absolute": true})
	if b := find(d, "b"); !near(b.Angle, 7-2*math.Pi) {
		t.Fatalf("绝对角度：%v", b.Angle)
	}
	d, changed, _ := edit(t, linked(), "style", map[string]any{"ids": []string{"a"}, "strokeColor": "#e03131", "backgroundColor": "#ffc9c9",
		"fillStyle": "cross-hatch", "fontSize": 36, "roundness": "round", "bogus": 1, "strokeWidth": "x"})
	a, at := find(d, "a"), find(d, "at")
	if a.StrokeColor != "#e03131" || a.FillStyle != "cross-hatch" || a.Roundness == nil || a.Roundness.Type != 3 || a.StrokeWidth != 2 {
		t.Fatalf("样式不对：%+v", a)
	}
	if at.FontSize != 36 || at.StrokeColor != "#e03131" || !near(at.H, 45) {
		t.Fatalf("容器的文字样式要跟着改：%v %v %v", at.FontSize, at.StrokeColor, at.H)
	}
	if len(changed) != 2 {
		t.Fatalf("changed：%v", changed)
	}
	d, _, _ = edit(t, linked(), "style", map[string]any{"ids": []string{"ar"}, "arrowType": "elbow", "startArrowhead": "dot"})
	if ar := find(d, "ar"); !ar.Elbowed || ar.Roundness != nil || ar.StartArrowhead != "dot" {
		t.Fatalf("箭头样式：%+v", ar)
	}
}

func TestEditBind(t *testing.T) {
	fixedRandom(t)
	src := board(mk("rectangle", "a", 0, 0, 100, 100), mk("ellipse", "b", 300, 0, 100, 100),
		mk("arrow", "ar", 50, 50, 300, 0, "points", pts(0, 0, 300, 0)))
	d, changed, raw := edit(t, src, "bind", map[string]any{"id": "ar", "start": "a", "end": "b"})
	ar := find(d, "ar")
	if ar.StartBinding != "a" || ar.EndBinding != "b" {
		t.Fatalf("绑定没写上：%+v", ar.M)
	}
	if bs := find(d, "a").BoundElements; len(bs) != 1 || bs[0].ID != "ar" || bs[0].Type != "arrow" {
		t.Fatalf("图形的 boundElements 不对：%v", bs)
	}
	// 端点吸到边上（留 5 像素）
	if !near(ar.X, 105) || !near(ar.X+ar.Points[1][0], 295) {
		t.Fatalf("端点没吸到边上：%v → %v", ar.X, ar.X+ar.Points[1][0])
	}
	if len(changed) < 3 {
		t.Fatalf("changed：%v", changed)
	}
	// 解绑
	d, _, _ = edit(t, raw, "bind", map[string]any{"id": "ar", "start": nil})
	if find(d, "ar").StartBinding != "" || len(find(d, "a").BoundElements) != 0 || find(d, "ar").EndBinding != "b" {
		t.Fatal("解绑不对")
	}
	if _, err := Edit(EditRequest{Data: src, Op: "bind", Args: json.RawMessage(`{"id":"a","start":"b"}`)}); err == nil {
		t.Fatal("矩形不能当箭头绑定")
	}
}

func TestEditAlignDistributeOrder(t *testing.T) {
	fixedRandom(t)
	src := board(mk("rectangle", "a", 0, 0, 50, 50), mk("rectangle", "b", 100, 30, 80, 20), mk("rectangle", "c", 400, 60, 20, 20),
		mk("rectangle", "d", 10, 200, 30, 30, "groupIds", []any{"g"}), mk("rectangle", "e", 60, 220, 30, 30, "groupIds", []any{"g"}))
	d, _, _ := edit(t, src, "align", map[string]any{"ids": []string{"a", "b", "c"}, "align": "bottom"})
	for _, id := range []string{"a", "b", "c"} {
		if e := find(d, id); !near(e.Y+e.H, 80) {
			t.Fatalf("%s 下对齐不对：%v", id, e.Y+e.H)
		}
	}
	d, _, _ = edit(t, src, "align", map[string]any{"ids": []string{"a", "d", "e"}, "align": "left"})
	if find(d, "d").X != 0 || find(d, "e").X != 50 {
		t.Fatalf("编组要整体对齐：%v %v", find(d, "d").X, find(d, "e").X)
	}
	d, _, _ = edit(t, src, "distribute", map[string]any{"ids": []string{"a", "b", "c"}, "direction": "horizontal"})
	// 总跨度 0~420，宽度和 150，间距 135
	if b := find(d, "b"); !near(b.X, 185) {
		t.Fatalf("水平分布不对：%v", b.X)
	}
	order := func(d *Doc) string {
		s := ""
		for _, e := range d.Elements {
			s += e.ID
		}
		return s
	}
	d, _, _ = edit(t, src, "order", map[string]any{"ids": []string{"a"}, "order": "front"})
	if o := order(d); o != "bcdea" {
		t.Fatalf("置顶：%s", o)
	}
	d, _, _ = edit(t, src, "order", map[string]any{"ids": []string{"e"}, "order": "back"})
	if o := order(d); o != "eabcd" {
		t.Fatalf("置底：%s", o)
	}
	d, _, _ = edit(t, src, "order", map[string]any{"ids": []string{"a", "c"}, "order": "forward"})
	if o := order(d); o != "bacde" && o != "badce" {
		t.Fatalf("上移一层：%s", o)
	}
	d, _, _ = edit(t, src, "order", map[string]any{"ids": []string{"c"}, "order": "backward"})
	if o := order(d); o != "acbde" {
		t.Fatalf("下移一层：%s", o)
	}
	// 容器与绑定文字一起动、文字紧跟容器
	d, _, _ = edit(t, linked(), "order", map[string]any{"ids": []string{"a"}, "order": "front"})
	if o := order(d); o != "b"+"ar"+"a"+"at" {
		t.Fatalf("容器置顶时文字跟着：%s", o)
	}
}

func TestEditGroupDeleteDuplicate(t *testing.T) {
	fixedRandom(t)
	d, _, raw := edit(t, linked(), "group", map[string]any{"ids": []string{"a", "b"}})
	g := find(d, "a").GroupIDs
	if len(g) != 1 || find(d, "b").GroupIDs[0] != g[0] || find(d, "at").GroupIDs[0] != g[0] {
		t.Fatalf("编组不对：%v", g)
	}
	d, _, _ = edit(t, raw, "ungroup", map[string]any{"ids": []string{"a", "b"}})
	if len(find(d, "a").GroupIDs) != 0 || len(find(d, "at").GroupIDs) != 0 {
		t.Fatal("取消编组不对")
	}
	// 软删除：容器带走文字，连线解绑
	d, changed, _ := edit(t, linked(), "delete", map[string]any{"ids": []string{"a"}})
	if !find(d, "a").IsDeleted || !find(d, "at").IsDeleted || find(d, "ar").StartBinding != "" || find(d, "ar").EndBinding != "b" {
		t.Fatalf("软删除不对，changed %v", changed)
	}
	if len(d.Elements) != 4 {
		t.Fatal("软删除不应移出数组")
	}
	// 真删
	d, _, _ = edit(t, linked(), "delete", map[string]any{"ids": []string{"a"}, "hard": true})
	if len(d.Elements) != 2 || find(d, "a") != nil || find(d, "at") != nil {
		t.Fatalf("真删不对：%d", len(d.Elements))
	}
	// 复制：新 id、偏移 10、绑定文字跟着换 id
	d, changed, _ = edit(t, linked(), "duplicate", map[string]any{"ids": []string{"a"}})
	if len(changed) != 2 || len(d.Elements) != 6 {
		t.Fatalf("复制：changed %v，共 %d", changed, len(d.Elements))
	}
	var nc, nt *Elem
	for _, id := range changed {
		e := find(d, id)
		if e.Type == "rectangle" {
			nc = e
		} else {
			nt = e
		}
	}
	if nc == nil || nt == nil || nc.X != 10 || nc.Y != 10 || nt.ContainerID != nc.ID || len(nc.BoundElements) != 1 || nc.BoundElements[0].ID != nt.ID {
		t.Fatalf("复制品不对：%+v / %+v", nc, nt)
	}
	if nc.Seed == find(d, "a").Seed {
		t.Fatal("复制品要换新 seed")
	}
	// 编组映射：复制整个编组时组 id 换新且一致
	src := board(mk("rectangle", "p", 0, 0, 10, 10, "groupIds", []any{"g"}), mk("rectangle", "q", 20, 0, 10, 10, "groupIds", []any{"g"}))
	d, changed, _ = edit(t, src, "duplicate", map[string]any{"ids": []string{"p", "q"}, "dx": 0, "dy": 50})
	g1, g2 := find(d, changed[0]).GroupIDs, find(d, changed[1]).GroupIDs
	if g1[0] == "g" || g1[0] != g2[0] || find(d, changed[0]).Y != 50 {
		t.Fatalf("编组映射不对：%v %v", g1, g2)
	}
}

func TestEditVersionAndIndex(t *testing.T) {
	fixedRandom(t)
	src := board(mk("rectangle", "a", 0, 0, 10, 10, "index", "a0", "version", 5), mk("rectangle", "b", 0, 0, 10, 10, "index", "a1"),
		mk("rectangle", "c", 0, 0, 10, 10, "index", "a2"))
	d, _, _ := edit(t, src, "move", map[string]any{"ids": []string{"a"}, "dx": 1})
	a := find(d, "a")
	if gnum(a.M, "version", 0) != 6 || gnum(a.M, "versionNonce", 0) == 1 || gnum(a.M, "updated", 0) != 1700000000000 {
		t.Fatalf("版本信息不对：%v", a.M)
	}
	d, changed, _ := edit(t, src, "order", map[string]any{"ids": []string{"a"}, "order": "front"})
	prev := ""
	for _, e := range d.Elements {
		idx, _ := e.M["index"].(string)
		if idx <= prev {
			t.Fatalf("分数索引不递增：%s ≤ %s（%v）", idx, prev, changed)
		}
		prev = idx
	}
	if find(d, "b").M["index"] != "a1" {
		t.Fatal("没动的元素索引不该变")
	}
	d, changed, _ = edit(t, src, "add", map[string]any{"type": "rectangle"})
	if idx, _ := find(d, changed[0]).M["index"].(string); idx <= "a2" {
		t.Fatalf("新元素的索引应排在最后：%s", idx)
	}
}
