package whiteboard

import (
	"encoding/json"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/golden"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// 测试数据全部在这里手工构造（字段与 Excalidraw 0.18 导出的一致）。

const pngData = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAQAAAADCAIAAAA7ljmRAAAAEElEQVR4nGN4VqEBRww4OQBtmhJJ7vFpqwAAAABJRU5ErkJggg=="

var seedN int64 = 1000

// mk 造一个元素：默认值与 Excalidraw 新建元素相同，kv 覆盖字段。
func mk(typ, id string, x, y, w, h float64, kv ...any) map[string]any {
	seedN += 7919
	m := map[string]any{
		"id": id, "type": typ, "x": x, "y": y, "width": w, "height": h, "angle": 0,
		"strokeColor": "#1e1e1e", "backgroundColor": "transparent", "fillStyle": "solid", "strokeWidth": 2, "strokeStyle": "solid",
		"roughness": 1, "opacity": 100, "groupIds": []any{}, "frameId": nil, "roundness": nil, "seed": seedN, "version": 1,
		"versionNonce": 1, "isDeleted": false, "boundElements": nil, "updated": 1, "link": nil, "locked": false,
	}
	switch typ {
	case "text":
		m["fontSize"], m["fontFamily"], m["lineHeight"] = 20, 5, 1.25
		m["textAlign"], m["verticalAlign"], m["containerId"] = "left", "top", nil
		m["autoResize"] = true
	case "arrow", "line":
		m["points"] = []any{[]any{0, 0}, []any{w, h}}
		m["startBinding"], m["endBinding"] = nil, nil
		m["startArrowhead"] = nil
		if typ == "arrow" {
			m["endArrowhead"] = "arrow"
		} else {
			m["endArrowhead"] = nil
		}
	case "freedraw":
		m["pressures"], m["simulatePressure"] = []any{}, true
	}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	if typ == "text" {
		if _, ok := m["originalText"]; !ok {
			m["originalText"] = m["text"]
		}
	}
	return m
}

func pts(p ...float64) []any {
	var out []any
	for i := 0; i+1 < len(p); i += 2 {
		out = append(out, []any{p[i], p[i+1]})
	}
	return out
}

func board(els ...map[string]any) json.RawMessage {
	return boardFiles(nil, els...)
}

func boardFiles(files map[string]any, els ...map[string]any) json.RawMessage {
	list := make([]any, len(els))
	for i, e := range els {
		list[i] = e
	}
	if files == nil {
		files = map[string]any{}
	}
	b, _ := json.Marshal(map[string]any{"type": "excalidraw", "version": 2, "source": "test",
		"elements": list, "appState": map[string]any{"viewBackgroundColor": "#ffffff", "gridSize": 20}, "files": files})
	return b
}

func round3() map[string]any { return map[string]any{"type": 3} }
func round2() map[string]any { return map[string]any{"type": 2} }

type goldenCase struct {
	name     string
	data     json.RawMessage
	dark     bool
	viewport *Viewport
	selected []string
	editing  string
}

func goldenCases() []goldenCase {
	seedN = 1000
	var cs []goldenCase
	add := func(c goldenCase) { cs = append(cs, c) }

	add(goldenCase{name: "shapes", data: board(
		mk("rectangle", "r1", 20, 20, 160, 100),
		mk("rectangle", "r2", 210, 20, 160, 100, "roundness", round3()),
		mk("diamond", "d1", 400, 20, 140, 110),
		mk("diamond", "d2", 570, 20, 140, 110, "roundness", round3()),
		mk("ellipse", "e1", 20, 160, 160, 100),
		mk("ellipse", "e2", 210, 160, 100, 100, "strokeColor", "#e03131"),
		mk("rectangle", "r3", 340, 160, 160, 100, "roundness", map[string]any{"type": 3, "value": 12}, "strokeColor", "#1971c2"),
		mk("rectangle", "r4", 530, 160, 12, 8),
	)})

	var fills []map[string]any
	for i, fs := range []string{"hachure", "cross-hatch", "solid", "zigzag", "dots", "dashed", "zigzag-line"} {
		x := 20 + float64(i)*130
		fills = append(fills,
			mk("rectangle", "fr"+fs, x, 20, 110, 90, "backgroundColor", "#a5d8ff", "fillStyle", fs, "strokeColor", "#1971c2"),
			mk("ellipse", "fe"+fs, x, 130, 110, 90, "backgroundColor", "#ffc9c9", "fillStyle", fs, "strokeColor", "#e03131"),
			mk("diamond", "fd"+fs, x, 240, 110, 90, "backgroundColor", "#b2f2bb", "fillStyle", fs, "strokeColor", "#2f9e44", "roundness", round3()))
	}
	add(goldenCase{name: "fills", data: board(fills...)})

	var rs []map[string]any
	for i, r := range []float64{0, 1, 2} {
		for j, st := range []string{"solid", "dashed", "dotted"} {
			for k, sw := range []float64{1, 2, 4} {
				x := 20 + float64(j*3+k)*110
				y := 20 + float64(i)*110
				rs = append(rs, mk("rectangle", "rs", x, y, 90, 80, "roughness", r, "strokeStyle", st, "strokeWidth", sw,
					"backgroundColor", "#ffec99", "fillStyle", "hachure"))
			}
		}
	}
	add(goldenCase{name: "roughness-strokes", data: board(rs...)})

	var arrows []map[string]any
	heads := []string{"arrow", "bar", "dot", "circle", "circle_outline", "triangle", "triangle_outline", "diamond", "diamond_outline",
		"crowfoot_one", "crowfoot_many", "crowfoot_one_or_many"}
	for i, h := range heads {
		y := 20 + float64(i)*40
		arrows = append(arrows, mk("arrow", "ah"+h, 20, y, 220, 0, "endArrowhead", h, "startArrowhead", nil, "roundness", round2()))
		arrows = append(arrows, mk("arrow", "as"+h, 300, y, 220, 10, "endArrowhead", nil, "startArrowhead", h, "strokeColor", "#1971c2"))
		arrows = append(arrows, mk("text", "at"+h, 560, y-12, 200, 25, "text", h, "fontFamily", 2, "fontSize", 16, "lineHeight", 1.15))
	}
	arrows = append(arrows, mk("arrow", "adash", 20, 520, 220, 30, "strokeStyle", "dashed", "startArrowhead", "triangle"),
		mk("arrow", "adot", 300, 520, 220, 30, "strokeStyle", "dotted", "endArrowhead", "arrow", "strokeWidth", 4))
	add(goldenCase{name: "arrowheads", data: board(arrows...)})

	add(goldenCase{name: "arrows-curve-elbow", data: board(
		mk("arrow", "c1", 20, 40, 240, 80, "points", pts(0, 0, 120, 80, 240, 0), "roundness", round2(), "strokeColor", "#9c36b5"),
		mk("arrow", "c2", 300, 40, 240, 80, "points", pts(0, 0, 120, 80, 240, 0), "roundness", nil),
		mk("arrow", "c3", 20, 180, 260, 120, "points", pts(0, 0, 130, 0, 130, 120, 260, 120), "elbowed", true, "roundness", nil, "strokeColor", "#1971c2"),
		mk("arrow", "c4", 320, 180, 220, 140, "points", pts(0, 0, 60, 120, 140, 20, 220, 140), "roundness", round2(), "startArrowhead", "dot"),
		mk("arrow", "c5", 20, 360, 300, 0, "points", pts(0, 0, 300, 0), "roughness", 0, "strokeWidth", 1),
	)})

	add(goldenCase{name: "lines", data: board(
		mk("line", "l1", 20, 20, 200, 80, "points", pts(0, 0, 80, 80, 200, 20)),
		mk("line", "l2", 260, 20, 160, 140, "points", pts(0, 0, 160, 20, 120, 140, 10, 100, 2, 3), "backgroundColor", "#ffd8a8", "fillStyle", "hachure"),
		mk("line", "l3", 460, 20, 160, 140, "points", pts(0, 0, 160, 20, 120, 140, 10, 100, 0, 0), "backgroundColor", "#d0bfff", "fillStyle", "solid", "roundness", round2()),
		mk("line", "l4", 20, 200, 300, 60, "points", pts(0, 0, 100, 60, 200, 0, 300, 60), "roundness", round2(), "strokeWidth", 4, "strokeColor", "#2f9e44"),
	)})

	var wave, press []any
	for i := 0; i < 40; i++ {
		wave = append(wave, []any{float64(i) * 5, math.Round(fmath.Sin(float64(i)/4)*30*100) / 100})
	}
	var pr []any
	for i := 0; i < 30; i++ {
		press = append(press, []any{float64(i) * 6, math.Round(fmath.Cos(float64(i)/5)*20*100) / 100})
		pr = append(pr, 0.15+float64(i%10)/12)
	}
	var loop []any
	for i := 0; i <= 36; i++ {
		a := float64(i) / 36 * 2 * math.Pi
		loop = append(loop, []any{math.Round((60+60*fmath.Cos(a))*100) / 100, math.Round((50+40*fmath.Sin(a))*100) / 100})
	}
	add(goldenCase{name: "freedraw", data: board(
		mk("freedraw", "fd1", 20, 60, 195, 60, "points", wave, "strokeColor", "#1971c2"),
		mk("freedraw", "fd2", 260, 60, 174, 40, "points", press, "pressures", pr, "simulatePressure", false, "strokeWidth", 4, "strokeColor", "#e03131"),
		mk("freedraw", "fd3", 480, 20, 120, 90, "points", loop, "backgroundColor", "#b2f2bb", "fillStyle", "hachure", "strokeWidth", 1),
		mk("freedraw", "fd4", 650, 60, 0, 0, "points", pts(0, 0), "strokeWidth", 6),
	)})

	add(goldenCase{name: "text", data: board(
		mk("text", "t1", 20, 20, 220, 25, "text", "Excalifont 手写体", "fontFamily", 5),
		mk("text", "t2", 20, 60, 220, 23, "text", "Helvetica 无衬线", "fontFamily", 2, "lineHeight", 1.15),
		mk("text", "t3", 20, 100, 220, 24, "text", "Cascadia 等宽 code()", "fontFamily", 3, "lineHeight", 1.2),
		mk("text", "t4", 20, 140, 220, 27, "text", "Nunito 圆体", "fontFamily", 6, "lineHeight", 1.35),
		mk("text", "t5", 20, 180, 220, 25, "text", "Virgil 旧手写", "fontFamily", 1),
		mk("text", "t6", 300, 20, 240, 75, "text", "左对齐\n第二行比较长一些\n3", "textAlign", "left"),
		mk("text", "t7", 300, 110, 240, 75, "text", "居中\n第二行比较长一些\n3", "textAlign", "center", "strokeColor", "#1971c2"),
		mk("text", "t8", 300, 200, 240, 75, "text", "右对齐\n第二行比较长一些\n3", "textAlign", "right", "strokeColor", "#e03131"),
		mk("text", "t9", 20, 240, 300, 45, "text", "大字 36", "fontSize", 36),
		mk("text", "t10", 20, 300, 300, 15, "text", "小字 12 small", "fontSize", 12),
	)})

	rect := mk("rectangle", "br", 20, 20, 200, 100, "roundness", round3(), "backgroundColor", "#e7f5ff", "boundElements", []any{map[string]any{"type": "text", "id": "brt"}, map[string]any{"type": "arrow", "id": "bra"}})
	rectT := mk("text", "brt", 70, 57.5, 100, 25, "text", "矩形里的字", "containerId", "br", "textAlign", "center", "verticalAlign", "middle")
	ell := mk("ellipse", "be", 300, 10, 180, 120, "boundElements", []any{map[string]any{"type": "text", "id": "bet"}, map[string]any{"type": "arrow", "id": "bra"}})
	ellT := mk("text", "bet", 350, 57.5, 80, 25, "text", "椭圆", "containerId", "be", "textAlign", "center", "verticalAlign", "middle", "strokeColor", "#e03131")
	dia := mk("diamond", "bd", 560, 10, 160, 120, "boundElements", []any{map[string]any{"type": "text", "id": "bdt"}})
	diaT := mk("text", "bdt", 600, 57.5, 80, 25, "text", "菱形", "containerId", "bd", "textAlign", "center", "verticalAlign", "middle")
	arr := mk("arrow", "bra", 222, 70, 76, 0, "points", pts(0, 0, 76, 0), "startBinding", map[string]any{"elementId": "br", "focus": 0, "gap": 2},
		"endBinding", map[string]any{"elementId": "be", "focus": 0, "gap": 2}, "boundElements", []any{map[string]any{"type": "text", "id": "brat"}})
	arrT := mk("text", "brat", 0, 0, 40, 25, "text", "连到", "containerId", "bra", "textAlign", "center", "verticalAlign", "middle", "fontSize", 16)
	arr2 := mk("arrow", "bra2", 100, 140, 400, 100, "points", pts(0, 0, 200, 100, 400, 0), "roundness", round2(), "boundElements", []any{map[string]any{"type": "text", "id": "bra2t"}})
	arr2T := mk("text", "bra2t", 0, 0, 120, 25, "text", "曲线中点标签", "containerId", "bra2", "textAlign", "center", "verticalAlign", "middle")
	add(goldenCase{name: "bound-text", data: board(rect, rectT, ell, ellT, dia, diaT, arr, arrT, arr2, arr2T)})

	add(goldenCase{name: "rotation", data: board(
		mk("rectangle", "ro1", 40, 40, 160, 90, "angle", 0.5, "backgroundColor", "#ffc9c9", "fillStyle", "hachure"),
		mk("ellipse", "ro2", 260, 40, 160, 90, "angle", 1.2),
		mk("text", "ro3", 460, 60, 160, 25, "text", "旋转的文字", "angle", -0.4, "strokeColor", "#1971c2"),
		mk("arrow", "ro4", 60, 220, 200, 0, "points", pts(0, 0, 200, 0), "angle", 0.6),
		mk("diamond", "ro5", 320, 200, 140, 100, "angle", math.Pi/4, "roundness", round3(), "boundElements", []any{map[string]any{"type": "text", "id": "ro5t"}}),
		mk("text", "ro5t", 365, 237.5, 50, 25, "text", "45°", "containerId", "ro5", "angle", math.Pi/4, "textAlign", "center", "verticalAlign", "middle"),
	)})

	add(goldenCase{name: "frame", data: board(
		mk("frame", "fr1", 20, 40, 300, 200, "name", "流程一", "roughness", 0, "strokeColor", "#bbb"),
		mk("rectangle", "fc1", 40, 80, 120, 70, "frameId", "fr1", "backgroundColor", "#a5d8ff", "fillStyle", "solid"),
		mk("ellipse", "fc2", 240, 170, 160, 120, "frameId", "fr1", "backgroundColor", "#ffc9c9", "fillStyle", "hachure"),
		mk("frame", "fr2", 380, 40, 220, 140, "name", nil, "roughness", 0, "opacity", 60),
		mk("text", "fc3", 400, 90, 120, 25, "text", "半透明框架", "frameId", "fr2"),
		mk("magicframe", "fr3", 380, 220, 220, 100, "name", nil),
	)})

	img := func(id string, x, y float64, kv ...any) map[string]any {
		base := []any{"fileId", "f1", "status", "saved", "scale", []any{1, 1}, "crop", nil}
		return mk("image", id, x, y, 160, 120, append(base, kv...)...)
	}
	add(goldenCase{name: "image", data: boardFiles(map[string]any{
		"f1": map[string]any{"id": "f1", "mimeType": "image/png", "dataURL": pngData, "created": 1},
		"f2": map[string]any{"id": "f2", "mimeType": "image/png", "dataURL": "lemon://file/att-42", "created": 1},
	},
		img("i1", 20, 20),
		img("i2", 200, 20, "fileId", "f2"),
		img("i3", 380, 20, "crop", map[string]any{"x": 1, "y": 0, "width": 2, "height": 3, "naturalWidth": 4, "naturalHeight": 3}, "roundness", round3()),
		img("i4", 20, 170, "fileId", "missing", "status", "pending"),
		img("i5", 200, 170, "opacity", 50),
	)})

	add(goldenCase{name: "embeddable", data: board(
		mk("embeddable", "em1", 20, 20, 320, 180, "link", "https://www.youtube.com/watch?v=abc", "roundness", round3()),
		mk("iframe", "em2", 380, 20, 240, 180),
		mk("embeddable", "em3", 20, 230, 240, 120, "strokeColor", "transparent", "backgroundColor", "transparent"),
	)})

	cs2 := goldenCases2()
	cs = append(cs, cs2...)
	// 深色主题：同样的数据
	for _, c := range cs {
		if c.name == "shapes" || c.name == "bound-text" || c.name == "image" || c.name == "fills" {
			d := c
			d.name += ".dark"
			d.dark = true
			cs = append(cs, d)
		}
	}
	return cs
}

func goldenCases2() []goldenCase {
	var cs []goldenCase
	var many []map[string]any
	for i := 0; i < 6; i++ {
		for j := 0; j < 4; j++ {
			many = append(many, mk("rectangle", "g", float64(i)*150, float64(j)*120, 120, 90, "backgroundColor", []string{"#a5d8ff", "#ffc9c9", "#b2f2bb", "#ffec99"}[j], "fillStyle", "solid"))
		}
	}
	vp := board(many...)
	cs = append(cs, goldenCase{name: "viewport", data: vp, viewport: &Viewport{X: 200, Y: 100, Zoom: 2, W: 640, H: 360}})
	cs = append(cs, goldenCase{name: "viewport-zoomout", data: vp, viewport: &Viewport{X: -100, Y: -50, Zoom: 0.5, W: 400, H: 300}})

	sel := board(
		mk("rectangle", "s1", 40, 60, 160, 100, "angle", 0.3, "roundness", round3()),
		mk("ellipse", "s2", 260, 60, 120, 120),
		mk("arrow", "s3", 440, 60, 200, 80, "points", pts(0, 0, 200, 80)),
		mk("line", "s4", 440, 200, 200, 100, "points", pts(0, 0, 100, 100, 200, 0)),
		mk("image", "s5", 40, 220, 120, 90, "fileId", "nope", "status", "pending", "scale", []any{1, 1}),
		mk("text", "s6", 220, 240, 120, 25, "text", "编辑中的字"),
	)
	cs = append(cs, goldenCase{name: "selection-single", data: sel, selected: []string{"s1"}, viewport: &Viewport{X: 0, Y: 0, Zoom: 1, W: 700, H: 340}, editing: "s6"})
	cs = append(cs, goldenCase{name: "selection-multi", data: sel, selected: []string{"s1", "s2", "s5"}})
	cs = append(cs, goldenCase{name: "selection-arrow", data: sel, selected: []string{"s3"}})
	cs = append(cs, goldenCase{name: "selection-line", data: sel, selected: []string{"s4"}, viewport: &Viewport{X: 400, Y: 150, Zoom: 1.5, W: 400, H: 260}})

	cs = append(cs, goldenCase{name: "misc", data: board(
		mk("rectangle", "m1", 20, 20, 120, 80, "opacity", 40, "backgroundColor", "#e03131", "fillStyle", "solid"),
		mk("rectangle", "m2", 60, 50, 120, 80, "isDeleted", true),
		mk("rectangle", "m3", 200, 20, 120, 80, "locked", true, "groupIds", []any{"g1"}),
		mk("ellipse", "m4", 340, 20, 120, 80, "groupIds", []any{"g1"}, "strokeColor", "transparent", "backgroundColor", "#1971c2", "fillStyle", "cross-hatch"),
		mk("text", "m5", 20, 130, 400, 75, "text", "中文段落：白板里的长文字会按保存的换行显示。\n第二行 English mixed 文字\n第三行", "fontSize", 18, "lineHeight", 1.25),
	)})
	return cs
}

func TestGolden(t *testing.T) {
	cs := goldenCases()
	if len(cs) < 15 {
		t.Fatalf("金样太少：%d", len(cs))
	}
	for _, c := range cs {
		t.Run(c.name, func(t *testing.T) {
			name := "light"
			if c.dark {
				name = "dark"
			}
			sc, err := Render(RenderRequest{Data: c.data, Viewport: c.viewport, Selected: c.selected, Editing: c.editing}, theme.Get(name, nil))
			if err != nil {
				t.Fatal(err)
			}
			svg := scene.SVG(sc, nil, scene.SVGOptions{})
			golden.Assert(t, "testdata/"+c.name+".svg", []byte(svg))
			// JSON 编码可用（三端拿到的就是它）
			if _, err := json.Marshal(sc); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestFreehandAgainstReference 与 perfect-freehand 原版比对笔迹轮廓（scripts/render-rough-ref 生成）。
func TestFreehandAgainstReference(t *testing.T) {
	raw, err := os.ReadFile("testdata/freehand-ref.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name             string       `json:"name"`
		Points           [][]float64  `json:"points"`
		SimulatePressure bool         `json:"simulatePressure"`
		StrokeWidth      float64      `json:"strokeWidth"`
		Last             bool         `json:"last"`
		Outline          [][2]float64 `json:"outline"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			e := &Elem{StrokeWidth: c.StrokeWidth, SimulatePressure: c.SimulatePressure, LastCommitted: c.Last}
			for _, p := range c.Points {
				e.Points = append(e.Points, [2]float64{p[0], p[1]})
				if len(p) > 2 {
					e.Pressures = append(e.Pressures, p[2])
				}
			}
			got := freehandOutline(e)
			if len(got) != len(c.Outline) {
				t.Fatalf("轮廓 %d 个点，期望 %d 个", len(got), len(c.Outline))
			}
			for i := range got {
				if math.Abs(got[i][0]-c.Outline[i][0]) > 0.01 || math.Abs(got[i][1]-c.Outline[i][1]) > 0.01 {
					t.Fatalf("第 %d 个点 %v，期望 %v", i, got[i], c.Outline[i])
				}
			}
		})
	}
}

func TestRenderEditingAndDeleted(t *testing.T) {
	d := board(mk("text", "t", 0, 0, 100, 25, "text", "隐藏"), mk("rectangle", "r", 0, 40, 50, 50, "isDeleted", true),
		mk("rectangle", "c", 0, 100, 100, 60, "boundElements", []any{map[string]any{"type": "text", "id": "ct"}}),
		mk("text", "ct", 10, 117, 80, 25, "text", "容器字", "containerId", "c"))
	sc, err := Render(RenderRequest{Data: d, Editing: "t"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svg := scene.SVG(sc, nil, scene.SVGOptions{})
	if strings.Contains(svg, "隐藏") || !strings.Contains(svg, "容器字") {
		t.Fatalf("editing 的文字不该画，容器文字要画：%s", svg)
	}
	sc, _ = Render(RenderRequest{Data: d, Editing: "c"}, nil)
	if svg := scene.SVG(sc, nil, scene.SVGOptions{}); strings.Contains(svg, "容器字") {
		t.Fatal("编辑容器时其中的文字不该画")
	}
	// 删除的元素不画
	sc, _ = Render(RenderRequest{Data: board(mk("rectangle", "r", 0, 0, 50, 50, "isDeleted", true))}, nil)
	if n := scene.CountItems(sc.Items); n != 0 {
		t.Fatalf("删除的元素被画了：%d", n)
	}
}

func TestViewportCulling(t *testing.T) {
	var els []map[string]any
	for i := 0; i < 50; i++ {
		els = append(els, mk("rectangle", "v", float64(i)*200, 0, 100, 100))
	}
	sc, err := Render(RenderRequest{Data: board(els...), Viewport: &Viewport{X: 0, Y: 0, Zoom: 1, W: 500, H: 300}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sc.W != 500 || sc.H != 300 {
		t.Fatalf("场景大小 %v×%v", sc.W, sc.H)
	}
	// 只有前 3 个矩形与视口相交（每个矩形 1~2 条路径）
	if n := len(sc.Items); n == 0 || n > 6 {
		t.Fatalf("视口裁剪不对：%d 项", n)
	}
}

func TestThumbnailSize(t *testing.T) {
	sc, err := Render(RenderRequest{Data: board(mk("rectangle", "a", 100, 50, 200, 100))}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sc.W != 232 || sc.H != 132 {
		t.Fatalf("缩略图应为外框加 16 边距：%v×%v", sc.W, sc.H)
	}
	sc, _ = Render(RenderRequest{Data: nil}, nil)
	if sc.W != 32 || sc.H != 32 {
		t.Fatalf("空白板缩略图 %v×%v", sc.W, sc.H)
	}
}

func TestDarkFilter(t *testing.T) {
	cases := map[string]string{"#ffffff": "#121212", "#000000": "#ededed", "#1e1e1e": "#d3d3d3"}
	for in, want := range cases {
		c, _ := scene.ParseColor(in)
		if got := darkFilter(c).Hex(); got != want {
			t.Errorf("%s → %s，期望 %s", in, got, want)
		}
	}
}

// TestInvalidData 非法数据不崩溃。
func TestInvalidData(t *testing.T) {
	bad := []string{
		``, `null`, `{}`, `[]`, `"x"`, `{"elements":null}`, `{"elements":{}}`, `{"elements":[1,"a",null,[],{}]}`,
		`{"elements":[{"type":"rectangle","x":"abc","y":null,"width":-5,"height":1e400}]}`,
		`{"elements":[{"type":"arrow","points":"x"},{"type":"arrow","points":[[0,0]]},{"type":"arrow","points":[]},{"type":"line","points":[[0],[1,2,3],["a","b"]]}]}`,
		`{"elements":[{"type":"freedraw","points":[[0,0],[0,0],[0,0]],"pressures":["x"]}]}`,
		`{"elements":[{"type":"text","text":123,"fontSize":-1,"fontFamily":"z"},{"type":"text","containerId":"nope","text":"a"}]}`,
		`{"elements":[{"type":"image","fileId":"x","scale":[0,0],"crop":{"width":-1}}],"files":{"x":{"dataURL":5}}}`,
		`{"elements":[{"id":"a","type":"rectangle","width":10,"height":10,"boundElements":[{"id":"a","type":"text"}]},{"id":"a","type":"text","containerId":"a","text":"自己"}]}`,
		`{"elements":[{"type":"frame","id":"f","width":1e9,"height":1e9},{"type":"rectangle","frameId":"f","width":1e9,"height":1e9,"backgroundColor":"#fff","fillStyle":"dots"}]}`,
		`{"elements":[{"type":"ellipse","angle":"NaN","width":10,"height":10,"seed":0},{"type":"diamond","roughness":99,"strokeWidth":1e6}]}`,
		`{"elements":[{"type":"unknown"},{"type":""}]}`,
		`{"elements":[{"type":"arrow","points":[[0,0],[1e9,1e9]],"elbowed":true}]}`,
	}
	for _, b := range bad {
		raw := json.RawMessage(b)
		for _, vp := range []*Viewport{nil, {X: math.NaN(), Y: 0, Zoom: 0, W: -1, H: 0}, {X: 0, Y: 0, Zoom: 1, W: 300, H: 200}} {
			sc, err := Render(RenderRequest{Data: raw, Viewport: vp, Selected: []string{"a", "f", ""}, Editing: "a"}, nil)
			if err == nil {
				_ = scene.SVG(sc, nil, scene.SVGOptions{})
				if _, err := json.Marshal(sc); err != nil {
					t.Fatalf("%s：%v", b, err)
				}
			}
		}
		_, _ = Hit(HitRequest{Data: raw, X: 5, Y: 5, Selected: []string{"a"}})
		for _, op := range []string{"add", "move", "resize", "rotate", "style", "text", "bind", "align", "distribute", "order", "group", "ungroup", "delete", "duplicate", "nope"} {
			for _, args := range []string{`null`, `{}`, `{"ids":["a","f"],"dx":1,"dy":"x","angle":1,"handle":"se","x":3,"y":4,"text":"t","align":"left","direction":"vertical","order":"front","type":"rectangle","start":"a","end":"f"}`, `[1]`} {
				_, _ = Edit(EditRequest{Data: raw, Op: op, Args: json.RawMessage(args)})
			}
		}
	}
}
