// Package render 是原生客户端的公共引擎入口（docs/desktop.md §12）：图标、颜色表、图表、Mermaid、Graphviz、公式、思维导图、
// 白板、图谱布局、代码着色、智能体回复的 Markdown、绘制指令转 SVG / PNG。凡是逻辑都只在这里写一份，三端界面只照「绘制指令」
// （Scene，格式同 Lemi §8.4，扩展见 §12.4）画、照结构化数据摆原生控件。
//
// 接线（由客户端核心 internal/desktop 负责，照 Lemi）：
//   - Methods() 的键就是 RPC 方法名，值直接处理该方法的 params；返回值按 JSON 编码作为 r。
//   - SetEnv() 在 core.hello 与 core.set_theme 时调用，记下当前主题、强调色与界面字体度量；各方法参数里显式给了 theme /
//     accent 时以参数为准。
//   - 出错返回 *Error（Code 是稳定的英文标识：bad_request、render_failed、canceled），核心按 Code / Message / Extra 转成 RPC 错误。
//     渲染代码出现意外时不会让核心崩溃，返回 render_failed（Extra.stack 带前 4 KB 调用栈）。
//   - render.* 与 code.tokens 的结果按「方法 + 参数 + 生效的主题、强调色与度量」的哈希缓存（LRU，总量 64 MB），同样的请求直接
//     返回缓存的 JSON。所有方法都是纯计算，可以并发调用。
package render

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/chart"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/code"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/graph"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/graphviz"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/icons"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/markdown"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/mermaid"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/mindmap"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/raster"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/tex"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/whiteboard"
)

// Method 处理一个 RPC 方法。
type Method = func(ctx context.Context, params json.RawMessage) (any, error)

// Error 是公共引擎返回给核心的错误。
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Extra   any    `json:"extra,omitempty"`
}

func (e *Error) Error() string { return e.Message }

func bad(format string, a ...any) *Error {
	return &Error{Status: 400, Code: "bad_request", Message: fmt.Sprintf(format, a...)}
}

// ---------- 环境：当前主题、强调色与字体度量 ----------

var env = struct {
	sync.RWMutex
	theme  string
	accent string
	m      *scene.Metrics
	mkey   string // 度量的指纹（缓存键的一部分）
}{theme: "light", accent: "blue", m: scene.DefaultMetrics()}

// SetEnv 记下当前主题（light / dark）与界面字体度量（Lemi §4.3 的 metrics）。theme 为空时不改主题；
// metrics 为空或解析失败时保留原来的度量（core.set_theme 可以只换主题）。度量变了会清空缓存。
func SetEnv(themeName string, metrics json.RawMessage) {
	var m *scene.Metrics
	if len(metrics) > 0 && string(metrics) != "null" {
		if pm, err := scene.ParseMetrics(metrics); err == nil {
			m = pm
		}
	}
	env.Lock()
	defer env.Unlock()
	if t := strings.ToLower(strings.TrimSpace(themeName)); t == "light" || t == "dark" {
		env.theme = t
	}
	if m != nil {
		b, _ := json.Marshal(m)
		h := sha256.Sum256(b)
		key := base64.RawStdEncoding.EncodeToString(h[:8])
		if key != env.mkey {
			env.m, env.mkey = m, key
			cache.clear()
		}
	}
}

// SetAccent 记下当前强调色（blue / green / purple / orange / pink / lemon / graphite），core.palette 等没给 accent 时用它。
func SetAccent(accent string) {
	env.Lock()
	defer env.Unlock()
	if a := strings.ToLower(strings.TrimSpace(accent)); a != "" {
		env.accent = a
	}
}

// Theme 取主题：参数里给了 light / dark 就用它，否则用 SetEnv 记下的；accent 同理；度量总是 SetEnv 的。
// 核心的其他模块（例如图谱给节点上色）也用它取当前主题。
func Theme(name, accent string) *theme.Theme {
	env.RLock()
	t, a, m := env.theme, env.accent, env.m
	env.RUnlock()
	if n := strings.ToLower(strings.TrimSpace(name)); n == "light" || n == "dark" {
		t = n
	}
	if s := strings.TrimSpace(accent); s != "" {
		a = s
	}
	return theme.GetAccent(t, a, m)
}

func metrics() *scene.Metrics {
	env.RLock()
	defer env.RUnlock()
	return env.m
}

// envKey 是缓存键里的环境部分：生效的主题、强调色与度量指纹。
func envKey(p json.RawMessage) string {
	var in struct {
		Theme  string `json:"theme"`
		Accent string `json:"accent"`
	}
	_ = json.Unmarshal(p, &in)
	th := Theme(in.Theme, in.Accent)
	env.RLock()
	mk := env.mkey
	env.RUnlock()
	return th.Name + "|" + th.AccentName + "|" + mk
}

// ---------- 方法表 ----------

// Methods 返回全部方法：方法名即 RPC 名（docs/desktop.md §12.3）。
func Methods() map[string]Method {
	m := map[string]Method{
		"core.icons":         coreIcons,
		"core.palette":       corePalette,
		"render.chart":       renderChart,
		"render.chart_svg":   renderChartSVG,
		"render.mermaid":     renderMermaid,
		"render.graphviz":    renderGraphviz,
		"render.math":        renderMath,
		"render.mindmap":     renderMindmap,
		"mindmap.edit":       mindmapEdit,
		"render.whiteboard":  renderWhiteboard,
		"whiteboard.hit":     whiteboardHit,
		"whiteboard.edit":    whiteboardEdit,
		"render.graph":       renderGraph,
		"render.icon_bitmap": renderIconBitmap,
		"render.scene_svg":   renderSceneSVG,
		"render.scene_png":   renderScenePNG,
		"render.markdown":    renderMarkdown,
		"code.tokens":        codeTokens,
		"selftest.samples":   selftestSamples,
	}
	cached := map[string]bool{
		"render.chart": true, "render.chart_svg": true, "render.mermaid": true, "render.graphviz": true, "render.math": true,
		"render.mindmap": true, "render.whiteboard": true, "render.graph": true, "render.icon_bitmap": true,
		"render.markdown": true, "code.tokens": true,
	}
	for name, fn := range m {
		f := guard(name, fn)
		if cached[name] {
			f = withCache(name, f)
		}
		m[name] = f
	}
	return m
}

// guard 给每个方法加上：已取消的请求直接返回、意外 panic 转成错误（不让核心进程崩溃）。
func guard(name string, fn Method) Method {
	return func(ctx context.Context, params json.RawMessage) (res any, err error) {
		if ctx != nil {
			if e := ctx.Err(); e != nil {
				return nil, &Error{Status: 499, Code: "canceled", Message: "已取消"}
			}
		}
		defer func() {
			if p := recover(); p != nil {
				res = nil
				stack := string(debug.Stack())
				if len(stack) > 4000 {
					stack = stack[:4000]
				}
				err = &Error{Status: 500, Code: "render_failed", Message: fmt.Sprintf("%s 处理失败：%v", name, p),
					Extra: map[string]any{"stack": stack}}
			}
		}()
		if len(params) == 0 || string(params) == "null" {
			params = json.RawMessage("{}")
		}
		return fn(ctx, params)
	}
}

// withCache 按输入哈希缓存结果（编码好的 JSON）。出错不缓存。
func withCache(name string, fn Method) Method {
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		h := sha256.New()
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write([]byte(envKey(params)))
		h.Write([]byte{0})
		h.Write(params)
		var key [32]byte
		copy(key[:], h.Sum(nil))
		if v, ok := cache.get(key); ok {
			return v, nil
		}
		res, err := fn(ctx, params)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(res)
		if err != nil {
			return nil, &Error{Status: 500, Code: "render_failed", Message: name + " 的结果不能编码：" + err.Error()}
		}
		raw := json.RawMessage(b)
		cache.put(key, raw)
		return raw, nil
	}
}

func bind(params json.RawMessage, v any) error {
	if len(params) == 0 || string(params) == "null" {
		params = json.RawMessage("{}")
	}
	if err := json.Unmarshal(params, v); err != nil {
		return bad("参数格式不对：%s", err.Error())
	}
	return nil
}

type themeParam struct {
	Theme  string `json:"theme"`
	Accent string `json:"accent"`
}

func (t themeParam) get() *theme.Theme { return Theme(t.Theme, t.Accent) }

// ---------- core ----------

// coreIcons：{names?} → {icons: {名字: Icon}, file_kinds: {扩展名: 图标名}, default_file}。不带 names 返回全部
// （网页版图标集 + lucide: 页面图标 + file: 文件类型图标，界面启动时取一次缓存）。
func coreIcons(_ context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Names []string `json:"names"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	var out map[string]icons.Icon
	if len(in.Names) == 0 {
		out = icons.All()
	} else {
		out = map[string]icons.Icon{}
		for _, n := range in.Names {
			if ic, ok := icons.Get(n); ok {
				out[n] = ic
			}
		}
	}
	return map[string]any{"icons": out, "file_kinds": icons.FileKinds(), "default_file": "file:generic"}, nil
}

// corePalette：{theme?, accent?} → §14.3 的全部颜色令牌（见 theme.Palette）。
func corePalette(_ context.Context, p json.RawMessage) (any, error) {
	var in themeParam
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if s := strings.TrimSpace(in.Accent); s != "" {
		SetAccent(s)
	}
	return in.get().Palette(), nil
}

// ---------- 图表 ----------

type chartParams struct {
	themeParam
	Data   json.RawMessage `json:"data"`   // spec §8.4 的图表块数据
	Option json.RawMessage `json:"option"` // 数据源是数据库时，核心经 /api/charts/query 取到的 option
	Chart  json.RawMessage `json:"chart"`  // 也接受 Lemi 的 chart 对象（{kind: echarts, option}）
	Width  float64         `json:"width"`
	Height float64         `json:"height"`
	State  json.RawMessage `json:"state"`
	Camera *scene.Camera   `json:"camera"`
}

func size(w, h float64) (float64, float64) {
	fix := func(v, def float64) float64 {
		if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return def
		}
		return math.Min(math.Max(v, 40), 10000)
	}
	return fix(w, 640), fix(h, 320)
}

// chartObject 把参数转成 chart 包认的对象：给了 option 用它；否则用块数据里静态来源的 option，标题按网页版 ChartView 的写法补上。
func chartObject(in chartParams) (json.RawMessage, string, error) {
	if len(in.Chart) > 0 && string(in.Chart) != "null" {
		return in.Chart, "", nil
	}
	var d struct {
		Type   string `json:"type"`
		Title  string `json:"title"`
		Source struct {
			Kind   string         `json:"kind"`
			Option map[string]any `json:"option"`
		} `json:"source"`
		Kind string `json:"kind"`
		Code string `json:"code"`
	}
	if len(in.Data) > 0 && string(in.Data) != "null" {
		if err := json.Unmarshal(in.Data, &d); err != nil {
			return nil, "", bad("图表数据格式不对：%s", err.Error())
		}
	}
	if d.Kind == "mermaid" {
		return nil, d.Code, nil
	}
	var opt map[string]any
	if len(in.Option) > 0 && string(in.Option) != "null" {
		if err := json.Unmarshal(in.Option, &opt); err != nil {
			return nil, "", bad("option 格式不对：%s", err.Error())
		}
	} else if d.Source.Kind == "database" {
		return nil, "", bad("数据来源是数据库：先经 /api/charts/query 取到 option 再传入")
	} else {
		opt = d.Source.Option
	}
	if opt == nil {
		opt = map[string]any{}
	}
	if d.Title != "" {
		opt["title"] = map[string]any{"text": d.Title, "left": "center", "textStyle": map[string]any{"fontSize": 14}}
	}
	b, err := json.Marshal(map[string]any{"kind": "echarts", "option": opt})
	return b, "", err
}

// 图表缓存：同一个图表对象（按内容哈希）只解析一次，3D 拖动时每次请求只重算投影。
var charts = newLRU(32)

func prepareChart(raw json.RawMessage) (*chart.Chart, error) {
	key := sha256.Sum256(raw)
	if c, ok := charts.get(key); ok {
		return c.(*chart.Chart), nil
	}
	c, err := chart.Prepare(raw)
	if err != nil {
		return nil, bad("图表无法解析：%s", err.Error())
	}
	charts.put(key, c)
	return c, nil
}

func parseState(raw json.RawMessage) (chart.State, error) {
	var st chart.State
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return st, nil
	}
	if raw[0] == '[' {
		if err := json.Unmarshal(raw, &st.Acts); err != nil {
			return st, bad("state 格式不对：%s", err.Error())
		}
		return st, nil
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return st, bad("state 格式不对：%s", err.Error())
	}
	return st, nil
}

func renderChart(_ context.Context, p json.RawMessage) (any, error) {
	var in chartParams
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	th := in.get()
	w, h := size(in.Width, in.Height)
	obj, mmd, err := chartObject(in)
	if err != nil {
		return nil, err
	}
	if obj == nil {
		sc, _ := mermaid.Render(mmd, th, w)
		return map[string]any{"scene": sc}, nil
	}
	st, err := parseState(in.State)
	if err != nil {
		return nil, err
	}
	c, err := prepareChart(obj)
	if err != nil {
		return nil, err
	}
	return map[string]any{"scene": c.Render(w, h, th, st, in.Camera)}, nil
}

func renderChartSVG(_ context.Context, p json.RawMessage) (any, error) {
	var in chartParams
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	th := in.get()
	w, h := size(in.Width, in.Height)
	obj, mmd, err := chartObject(in)
	if err != nil {
		return nil, err
	}
	if obj == nil {
		return map[string]any{"svg": mermaid.SVG(mmd, th, "")}, nil
	}
	c, err := prepareChart(obj)
	if err != nil {
		return nil, err
	}
	sc := c.Render(w, h, th, chart.State{}, in.Camera)
	sc.Bg = th.Bg
	return map[string]any{"svg": scene.SVG(sc, th.M, scene.SVGOptions{})}, nil
}

// ---------- Mermaid、Graphviz、公式 ----------

func maxW(width, maxWidth float64) float64 {
	if maxWidth > 0 {
		return maxWidth
	}
	return width
}

func renderMermaid(_ context.Context, p json.RawMessage) (any, error) {
	var in struct {
		themeParam
		Code     string  `json:"code"`
		Width    float64 `json:"width"`
		MaxWidth float64 `json:"max_width"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	sc, e := mermaid.Render(in.Code, in.get(), maxW(in.Width, in.MaxWidth))
	out := map[string]any{"scene": sc, "w": sc.W, "h": sc.H}
	if e != nil {
		out["error"] = e
	}
	return out, nil
}

func renderGraphviz(_ context.Context, p json.RawMessage) (any, error) {
	var in struct {
		themeParam
		Code     string  `json:"code"`
		Engine   string  `json:"engine"`
		Width    float64 `json:"width"`
		MaxWidth float64 `json:"max_width"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	sc, e := graphviz.Render(in.Code, in.Engine, in.get(), maxW(in.Width, in.MaxWidth))
	out := map[string]any{"scene": sc, "w": sc.W, "h": sc.H}
	if e != nil {
		out["error"] = e
	}
	return out, nil
}

// renderMath：{latex, display, size, color, theme} → {scene, w, h, baseline, width, height, depth, left, error?}。
func renderMath(_ context.Context, p json.RawMessage) (any, error) {
	var in struct {
		themeParam
		Latex   string  `json:"latex"`
		Display bool    `json:"display"`
		Size    float64 `json:"size"`
		Color   string  `json:"color"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.Size < 0 || in.Size > 500 || math.IsNaN(in.Size) {
		return nil, bad("size 不合理")
	}
	r := tex.Render(tex.Request{Latex: in.Latex, Display: in.Display, Size: in.Size, Color: in.Color}, in.get())
	out := map[string]any{"scene": r.Scene, "w": r.Scene.W, "h": r.Scene.H, "baseline": scene.Round2(r.Baseline),
		"width": scene.Round2(r.Width), "height": scene.Round2(r.Height), "depth": scene.Round2(r.Depth), "left": scene.Round2(r.Left)}
	if r.Error != nil {
		out["error"] = r.Error
	}
	return out, nil
}

// ---------- 思维导图 ----------

func renderMindmap(_ context.Context, p json.RawMessage) (any, error) {
	var in struct {
		themeParam
		mindmap.Request
		Selected json.RawMessage `json:"selected"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	in.Request.Selected = idList(in.Selected)
	return mindmap.Render(in.Request, in.get()), nil
}

// idList 接受 "id" 或 ["id", …]。
func idList(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		if one == "" {
			return nil
		}
		return []string{one}
	}
	var many []string
	_ = json.Unmarshal(raw, &many)
	return many
}

func mindmapEdit(_ context.Context, p json.RawMessage) (any, error) {
	var in mindmap.EditRequest
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	res, err := mindmap.Edit(in)
	if err != nil {
		return nil, bad("%s", err.Error())
	}
	return res, nil
}

// ---------- 白板 ----------

func renderWhiteboard(_ context.Context, p json.RawMessage) (any, error) {
	var in struct {
		themeParam
		whiteboard.RenderRequest
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	sc, err := whiteboard.Render(in.RenderRequest, in.get())
	if err != nil {
		return nil, bad("%s", err.Error())
	}
	return map[string]any{"scene": sc, "w": sc.W, "h": sc.H}, nil
}

func whiteboardHit(_ context.Context, p json.RawMessage) (any, error) {
	var in whiteboard.HitRequest
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	res, err := whiteboard.Hit(in)
	if err != nil {
		return nil, bad("%s", err.Error())
	}
	return res, nil
}

func whiteboardEdit(_ context.Context, p json.RawMessage) (any, error) {
	var in whiteboard.EditRequest
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	res, err := whiteboard.Edit(in)
	if err != nil {
		return nil, bad("%s", err.Error())
	}
	return res, nil
}

// ---------- 图谱布局 ----------

// renderGraph：{nodes: [{id, r?}], edges: [{a, b}], pinned?, prev?, iterations?} → {nodes: [{id, x, y, r}], bounds}。
// 纯布局（graph.get 由核心从链接索引取图后调用 graph.Layout，结果同这里）。
func renderGraph(_ context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Nodes []graph.Node `json:"nodes"`
		Edges []graph.Edge `json:"edges"`
		graph.Options
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if len(in.Nodes) > 200000 || len(in.Edges) > 1000000 {
		return nil, bad("图太大")
	}
	r := graph.Layout(in.Nodes, in.Edges, in.Options)
	type out struct {
		ID string  `json:"id"`
		X  float64 `json:"x"`
		Y  float64 `json:"y"`
		R  float64 `json:"r"`
	}
	nodes := make([]out, len(in.Nodes))
	for i, n := range in.Nodes {
		nodes[i] = out{ID: n.ID, X: scene.Round2(r.X[i]), Y: scene.Round2(r.Y[i]), R: scene.Round2(r.R[i])}
	}
	b := r.Bounds
	return map[string]any{"nodes": nodes, "bounds": [4]float64{scene.Round2(b[0]), scene.Round2(b[1]), scene.Round2(b[2]), scene.Round2(b[3])}}, nil
}

// ---------- 位图、SVG ----------

// renderIconBitmap：{name, size, color, scale} → {png: base64, w, h}（w、h 为像素）。
func renderIconBitmap(_ context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Name  string  `json:"name"`
		Size  float64 `json:"size"`
		Color string  `json:"color"`
		Scale float64 `json:"scale"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return nil, bad("缺少 name")
	}
	if in.Color != "" {
		if _, ok := scene.ParseColor(in.Color); !ok {
			return nil, bad("颜色不认识：%s", in.Color)
		}
	}
	b, px, err := raster.IconPNG(in.Name, in.Size, in.Color, in.Scale)
	if err != nil {
		return nil, bad("%s", err.Error())
	}
	return map[string]any{"png": base64.StdEncoding.EncodeToString(b), "w": px, "h": px}, nil
}

func decodeScene(p json.RawMessage) (*scene.Scene, error) {
	var in struct {
		Scene *scene.Scene `json:"scene"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	if in.Scene == nil {
		return nil, bad("缺少 scene")
	}
	return in.Scene, nil
}

func renderSceneSVG(_ context.Context, p json.RawMessage) (any, error) {
	sc, err := decodeScene(p)
	if err != nil {
		return nil, err
	}
	return map[string]any{"svg": scene.SVG(sc, metrics(), scene.SVGOptions{})}, nil
}

// renderScenePNG：{scene, scale?, bg?} → {png: base64, w, h}（调试导出；文字用核心所在机器的系统字体）。
func renderScenePNG(_ context.Context, p json.RawMessage) (any, error) {
	sc, err := decodeScene(p)
	if err != nil {
		return nil, err
	}
	var in struct {
		Scale float64 `json:"scale"`
		Bg    string  `json:"bg"`
	}
	_ = json.Unmarshal(p, &in)
	img, err := raster.Draw(sc, raster.Options{Scale: in.Scale, Metrics: metrics(), Bg: in.Bg})
	if err != nil {
		return nil, bad("%s", err.Error())
	}
	b, err := raster.EncodePNG(img)
	if err != nil {
		return nil, bad("%s", err.Error())
	}
	return map[string]any{"png": base64.StdEncoding.EncodeToString(b), "w": img.Bounds().Dx(), "h": img.Bounds().Dy()}, nil
}

// ---------- Markdown 与代码着色 ----------

// renderMarkdown：{text} → {blocks}（智能体回复的原生渲染，代码块带 code.tokens 的着色）。
func renderMarkdown(_ context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Text   string `json:"text"`
		Tokens *bool  `json:"tokens"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	var hl markdown.Highlighter
	if in.Tokens == nil || *in.Tokens {
		hl = func(l, src string) any {
			if t := code.Tokens(l, src); len(t) > 0 {
				return t
			}
			return nil
		}
	}
	return map[string]any{"blocks": markdown.Parse(in.Text, hl)}, nil
}

// codeTokens：{lang, text} → {tokens: [[开始, 长度, 类别]]}（UTF-16 偏移，§12.6）。
func codeTokens(_ context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Lang string `json:"lang"`
		Text string `json:"text"`
	}
	if err := bind(p, &in); err != nil {
		return nil, err
	}
	return map[string]any{"tokens": code.Tokens(in.Lang, in.Text), "lang": code.Normalize(in.Lang)}, nil
}

// ---------- 自测样例 ----------

// selftestSamples 给 --selftest 与三端的「渲染样例」页面用：每类重内容几条代表性输入。
func selftestSamples(_ context.Context, _ json.RawMessage) (any, error) {
	return map[string]any{
		"charts":   chart.Samples(),
		"mermaid":  mermaid.Samples(),
		"markdown": markdown.Sample(),
		"math": []string{`x = \frac{-b \pm \sqrt{b^2-4ac}}{2a}`, `\int_0^\infty e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2}`,
			`\begin{pmatrix} a & b \\ c & d \end{pmatrix}`, `f(x) = \begin{cases} x^2 & x \ge 0 \\ -x & x < 0 \end{cases}`,
			`\text{面积 } S = \pi r^2`, `\sum_{k=1}^{n} k = \frac{n(n+1)}{2}`},
		"graphviz": []map[string]string{
			{"engine": "dot", "code": "digraph G {\n  rankdir=LR\n  node [shape=box, style=rounded]\n  需求 -> 设计 -> 开发 -> 测试 -> 上线\n  测试 -> 开发 [label=\"返工\", style=dashed]\n}"},
			{"engine": "neato", "code": "graph { a -- b -- c -- a; c -- d; d -- e; e -- c }"},
			{"engine": "circo", "code": "graph { 1 -- 2 -- 3 -- 4 -- 5 -- 6 -- 1 }"},
			{"engine": "twopi", "code": "graph { root -- {a b c}; a -- {a1 a2}; b -- {b1 b2 b3} }"},
		},
		"mindmap": map[string]any{"root": map[string]any{"id": "r", "text": "中心主题", "children": []any{
			map[string]any{"id": "a", "text": "分支一", "children": []any{map[string]any{"id": "a1", "text": "子主题"}}},
			map[string]any{"id": "b", "text": "分支二"}}}, "layout": "mindMap"},
		"whiteboard": map[string]any{"elements": []any{
			map[string]any{"id": "r1", "type": "rectangle", "x": 0, "y": 0, "width": 160, "height": 80, "seed": 11, "strokeColor": "#1e1e1e",
				"backgroundColor": "#a5d8ff", "fillStyle": "hachure", "strokeWidth": 2, "roughness": 1, "opacity": 100, "roundness": map[string]any{"type": 3}},
			map[string]any{"id": "e1", "type": "ellipse", "x": 260, "y": 0, "width": 140, "height": 80, "seed": 12, "strokeColor": "#1e1e1e",
				"backgroundColor": "#ffec99", "fillStyle": "cross-hatch", "strokeWidth": 2, "roughness": 1, "opacity": 100},
			map[string]any{"id": "a1", "type": "arrow", "x": 160, "y": 40, "width": 100, "height": 0, "seed": 13, "strokeColor": "#1e1e1e",
				"points": [][]float64{{0, 0}, {100, 0}}, "endArrowhead": "arrow", "strokeWidth": 2, "roughness": 1, "opacity": 100},
		}},
	}, nil
}

// ---------- LRU ----------

// 结果缓存：总量按编码后的 JSON 字节数计，上限 64 MB；单条超过 8 MB 的不缓存。
const (
	cacheLimit   = 64 << 20
	cacheMaxItem = 8 << 20
)

var cache = newSizedLRU(cacheLimit)

type sizedLRU struct {
	mu    sync.Mutex
	limit int
	used  int
	ll    *list.List
	m     map[[32]byte]*list.Element
}

type sizedEntry struct {
	k [32]byte
	v json.RawMessage
}

func newSizedLRU(limit int) *sizedLRU {
	return &sizedLRU{limit: limit, ll: list.New(), m: map[[32]byte]*list.Element{}}
}

func (c *sizedLRU) get(k [32]byte) (json.RawMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[k]; ok {
		c.ll.MoveToFront(e)
		return e.Value.(*sizedEntry).v, true
	}
	return nil, false
}

func (c *sizedLRU) put(k [32]byte, v json.RawMessage) {
	if len(v) > cacheMaxItem {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[k]; ok {
		c.used += len(v) - len(e.Value.(*sizedEntry).v)
		e.Value.(*sizedEntry).v = v
		c.ll.MoveToFront(e)
	} else {
		c.m[k] = c.ll.PushFront(&sizedEntry{k: k, v: v})
		c.used += len(v)
	}
	for c.used > c.limit && c.ll.Len() > 0 {
		last := c.ll.Back()
		en := last.Value.(*sizedEntry)
		c.ll.Remove(last)
		delete(c.m, en.k)
		c.used -= len(en.v)
	}
}

func (c *sizedLRU) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.m = map[[32]byte]*list.Element{}
	c.used = 0
}

// CacheStats 返回结果缓存的条数与字节数（诊断用）。
func CacheStats() (entries, bytes int) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return cache.ll.Len(), cache.used
}

// 小型 LRU（按条数，图表解析结果用）。
type lru struct {
	mu  sync.Mutex
	max int
	ll  *list.List
	m   map[[32]byte]*list.Element
}

type lruEntry struct {
	k [32]byte
	v any
}

func newLRU(n int) *lru { return &lru{max: n, ll: list.New(), m: map[[32]byte]*list.Element{}} }

func (c *lru) get(k [32]byte) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[k]; ok {
		c.ll.MoveToFront(e)
		return e.Value.(*lruEntry).v, true
	}
	return nil, false
}

func (c *lru) put(k [32]byte, v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[k]; ok {
		e.Value.(*lruEntry).v = v
		c.ll.MoveToFront(e)
		return
	}
	c.m[k] = c.ll.PushFront(&lruEntry{k: k, v: v})
	for c.ll.Len() > c.max {
		last := c.ll.Back()
		c.ll.Remove(last)
		delete(c.m, last.Value.(*lruEntry).k)
	}
}

// ClearCache 清空结果的内存缓存（核心收到系统内存警告时调用，core.trim_memory）。
func ClearCache() { cache.clear() }
