package rough

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/golden"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 参考数据由 scripts/render-rough-ref/gen-ref.mjs 用 roughjs 4.6.6 原版生成。

type refCase struct {
	Name    string            `json:"name"`
	Method  string            `json:"method"`
	Args    []json.RawMessage `json:"args"`
	Options map[string]any    `json:"options"`
	Shape   string            `json:"shape"`
	Sets    []struct {
		Type string  `json:"type"`
		Ops  [][]any `json:"ops"`
	} `json:"sets"`
}

func applyOptions(t *testing.T, m map[string]any) Options {
	o := Defaults()
	f := func(k string) float64 { return m[k].(float64) }
	for k, v := range m {
		switch k {
		case "seed":
			o.Seed = int64(f(k))
		case "roughness":
			o.Roughness = f(k)
		case "bowing":
			o.Bowing = f(k)
		case "strokeWidth":
			o.StrokeWidth = f(k)
		case "fillWeight":
			o.FillWeight = f(k)
		case "hachureGap":
			o.HachureGap = f(k)
		case "hachureAngle":
			o.HachureAngle = f(k)
		case "curveFitting":
			o.CurveFitting = f(k)
		case "simplification":
			o.Simplification = f(k)
		case "zigzagOffset":
			o.ZigzagOffset = f(k)
		case "dashOffset":
			o.DashOffset = f(k)
		case "dashGap":
			o.DashGap = f(k)
		case "stroke":
			o.Stroke = v.(string)
		case "fill":
			o.Fill = v.(string)
		case "fillStyle":
			o.FillStyle = v.(string)
		case "preserveVertices":
			o.PreserveVertices = v.(bool)
		case "disableMultiStroke":
			o.DisableMultiStroke = v.(bool)
		case "disableMultiStrokeFill":
			o.DisableMultiStrokeFill = v.(bool)
		case "strokeLineDash":
			for _, x := range v.([]any) {
				o.StrokeLineDash = append(o.StrokeLineDash, x.(float64))
			}
		default:
			t.Fatalf("测试不认识参数 %s", k)
		}
	}
	return o
}

func nums(t *testing.T, raw []json.RawMessage) []float64 {
	var out []float64
	for _, r := range raw {
		var v float64
		if err := json.Unmarshal(r, &v); err == nil {
			out = append(out, v)
			continue
		}
		var b bool
		if err := json.Unmarshal(r, &b); err == nil {
			if b {
				out = append(out, 1)
			} else {
				out = append(out, 0)
			}
			continue
		}
		t.Fatalf("参数不是数：%s", r)
	}
	return out
}

func points(t *testing.T, raw json.RawMessage) []Point {
	var p []Point
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func run(t *testing.T, c refCase) *Drawable {
	o := applyOptions(t, c.Options)
	switch c.Method {
	case "line":
		a := nums(t, c.Args)
		return Line(a[0], a[1], a[2], a[3], o)
	case "rectangle":
		a := nums(t, c.Args)
		return Rectangle(a[0], a[1], a[2], a[3], o)
	case "ellipse":
		a := nums(t, c.Args)
		return Ellipse(a[0], a[1], a[2], a[3], o)
	case "circle":
		a := nums(t, c.Args)
		return Circle(a[0], a[1], a[2], o)
	case "arc":
		a := nums(t, c.Args)
		return Arc(a[0], a[1], a[2], a[3], a[4], a[5], a[6] != 0, o)
	case "linearPath":
		return LinearPath(points(t, c.Args[0]), o)
	case "polygon":
		return Polygon(points(t, c.Args[0]), o)
	case "curve":
		return Curve(points(t, c.Args[0]), o)
	case "path":
		var d string
		if err := json.Unmarshal(c.Args[0], &d); err != nil {
			t.Fatal(err)
		}
		return Path(d, o)
	}
	t.Fatalf("测试不认识方法 %s", c.Method)
	return nil
}

var opNames = map[byte]string{'M': "move", 'L': "lineTo", 'C': "bcurveTo"}

func TestAgainstRoughjs(t *testing.T) {
	raw, err := os.ReadFile("testdata/rough-ref.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []refCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 40 {
		t.Fatalf("参考数据太少：%d", len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			d := run(t, c)
			if d.Shape != c.Shape {
				t.Fatalf("形状 %s，期望 %s", d.Shape, c.Shape)
			}
			if len(d.Sets) != len(c.Sets) {
				t.Fatalf("命令组 %d 个，期望 %d 个", len(d.Sets), len(c.Sets))
			}
			worst := 0.0
			for i, want := range c.Sets {
				got := d.Sets[i]
				if got.Type != want.Type {
					t.Fatalf("第 %d 组类型 %s，期望 %s", i, got.Type, want.Type)
				}
				if len(got.Ops) != len(want.Ops) {
					t.Fatalf("第 %d 组（%s）%d 条命令，期望 %d 条", i, want.Type, len(got.Ops), len(want.Ops))
				}
				for j, w := range want.Ops {
					g := got.Ops[j]
					if opNames[g.Op] != w[0].(string) {
						t.Fatalf("第 %d 组第 %d 条命令 %c，期望 %s", i, j, g.Op, w[0])
					}
					for k := 1; k < len(w); k++ {
						diff := math.Abs(g.Data[k-1] - w[k].(float64))
						worst = math.Max(worst, diff)
						if !(diff <= 0.01) {
							t.Fatalf("第 %d 组第 %d 条命令第 %d 个数 %.6f，期望 %.6f", i, j, k-1, g.Data[k-1], w[k].(float64))
						}
					}
				}
			}
			if worst > 0.001 {
				t.Logf("最大误差 %.6f", worst)
			}
		})
	}
}

func TestRandom(t *testing.T) {
	r := NewRandom(1)
	// 与 roughjs：new Random(1).next() 前三个数一致
	want := []float64{48271.0 / 2147483648, 182605793.0 / 2147483648, 1291342511.0 / 2147483648}
	for i, w := range want {
		if g := r.Next(); math.Abs(g-w) > 1e-15 {
			t.Fatalf("第 %d 个随机数 %v，期望 %v", i, g, w)
		}
	}
}

func TestParsePathErrors(t *testing.T) {
	for _, d := range []string{"M 0 0 L 10", "M 0 0 Z 5", "M a b", "M 0 0 X 3", "", "1e309 2", "M 1e400 0 L 2 3"} {
		d := Path(d, Defaults())
		_ = d.ToScene(Identity, Style{})
	}
	// 大量随机内容不崩溃
	for _, d := range []string{"M0,0L1e308,1e308", "M0 0 A 0 0 0 0 0 10 10", "M0 0 A 1 1 0 1 1 0 0", "M0 0 Q 1 1", "M 0 0 C NaN 1 2 3 4 5"} {
		o := Defaults()
		o.Fill = "#000"
		o.Seed = 3
		_ = Path(d, o)
	}
}

func TestDegenerate(t *testing.T) {
	o := Defaults()
	o.Seed = 9
	o.Fill = "#000"
	for _, fs := range []string{"hachure", "solid", "cross-hatch", "zigzag", "dots", "dashed", "zigzag-line"} {
		o.FillStyle = fs
		_ = Rectangle(0, 0, 0, 0, o)
		_ = Ellipse(0, 0, 0, 0, o)
		_ = Polygon(nil, o)
		_ = Polygon([]Point{{0, 0}}, o)
		_ = Curve(nil, o)
		_ = Curve([]Point{{1, 1}}, o)
		_ = Curve([]Point{{1, 1}, {2, 2}}, o)
		_ = Arc(0, 0, 10, 10, 1, 1, true, o)
		_ = Rectangle(0, 0, math.NaN(), 10, o)
		_ = Rectangle(0, 0, 1e9, 1e9, o)
	}
}

// TestSceneSVG 金样：几种填充转成绘制指令后的 SVG。
func TestSceneSVG(t *testing.T) {
	s := scene.New(640, 260, "#ffffff")
	x := 10.0
	for i, fs := range []string{"hachure", "solid", "cross-hatch", "zigzag", "dots", "dashed", "zigzag-line"} {
		o := Defaults()
		o.Seed = int64(100 + i)
		o.Stroke = "#1e1e1e"
		o.StrokeWidth = 2
		o.FillWeight = 1
		o.HachureGap = 8
		o.Fill = "#1971c2"
		o.FillStyle = fs
		for _, p := range Rectangle(0, 0, 70, 90, o).ToScene(Translate(x, 10), Style{Cap: "round", Join: "round"}) {
			s.Add(p)
		}
		for _, p := range Ellipse(35, 45, 70, 90, o).ToScene(Translate(x, 130), Style{Cap: "round", Join: "round"}) {
			s.Add(p)
		}
		x += 90
	}
	svg := scene.SVG(s, nil, scene.SVGOptions{})
	if !strings.Contains(svg, "<path") {
		t.Fatal("没有路径")
	}
	golden.Assert(t, "testdata/fills.svg", []byte(svg))
	b, _ := json.Marshal(s)
	if !strings.Contains(string(b), `"rough":{"seed":100`) {
		t.Fatalf("缺少 rough 标记：%s", b)
	}
}

// TestTrig 比对 fdlibm 移植与 V8：特定角度（填充用的 49°、139° 等）必须逐位相同，随机角度至少 97% 逐位相同
// （V8 的 sin / cos 在个别参数上与 fdlibm 差 1 位，见 trig.go）。
func TestTrig(t *testing.T) {
	raw, err := os.ReadFile("testdata/trig-ref.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows [][4]float64
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	bad := 0
	for i, r := range rows {
		ok := Cos(r[0]) == r[1] && Sin(r[0]) == r[2] && Atan(r[0]) == r[3]
		if math.Abs(Cos(r[0])-r[1]) > 1e-15 || math.Abs(Sin(r[0])-r[2]) > 1e-15 || math.Abs(Atan(r[0])-r[3]) > 1e-15 {
			t.Fatalf("x=%v 误差过大", r[0])
		}
		if !ok {
			if i >= 2000 {
				t.Fatalf("特定角度 x=%v 与 V8 不一致", r[0])
			}
			bad++
		}
	}
	if bad*100 > len(rows)*3 {
		t.Fatalf("%d / %d 与 V8 不一致", bad, len(rows))
	}
}
