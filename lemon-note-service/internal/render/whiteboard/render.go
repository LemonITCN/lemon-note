package whiteboard

import (
	"math"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/rough"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/theme"
)

// 本文件把白板渲染成绘制指令：顺序、尺寸与 Excalidraw 0.18 的静态画布一致（绑定文字紧跟容器、嵌入网页最后画、
// 框架裁剪子元素），深色主题照 Excalidraw 的做法把整块画布的颜色经 invert(93%) hue-rotate(180deg) 换算（图片不换）。

const thumbPad = 16.0

type renderer struct {
	s     *scn
	g     *geom
	th    *theme.Theme
	dark  bool
	zoom  float64
	view  rough.Matrix // 画布坐标 → 场景坐标
	vx0   float64      // 可见区域（画布坐标）
	vy0   float64
	vx1   float64
	vy1   float64
	clip  bool
	bg    string // 画布背景（原色）
	items []scene.Item
}

// col 把元素颜色换成输出颜色：透明或不认识的返回空串；深色主题经过滤镜换算。
func (r *renderer) col(c string) string {
	if isTransparent(c) {
		return ""
	}
	rgba, ok := scene.ParseColor(c)
	if !ok || rgba.A == 0 {
		return ""
	}
	if r.dark {
		rgba = darkFilter(rgba)
	}
	return rgba.Hex()
}

// darkFilter 是 CSS 滤镜 invert(93%) hue-rotate(180deg)（sRGB 空间，与浏览器对 canvas 元素的处理一致）。
func darkFilter(c scene.RGBA) scene.RGBA {
	inv := func(v uint8) float64 { return 0.93 - float64(0.86*float64(v))/255 }
	r, g, b := inv(c.R), inv(c.G), inv(c.B)
	// hue-rotate(180deg) 矩阵：cos = -1，sin = 0
	nr := float64(-0.574*r) + float64(1.43*g) + float64(0.144*b)
	ng := float64(0.426*r) + float64(0.43*g) + float64(0.144*b)
	nb := float64(0.426*r) + float64(1.43*g) - float64(0.856*b)
	cl := func(v float64) uint8 { return uint8(math.Round(float64(math.Max(0, math.Min(1, v)) * 255))) }
	return scene.RGBA{R: cl(nr), G: cl(ng), B: cl(nb), A: c.A}
}

// Render 渲染白板。
func Render(req RenderRequest, th *theme.Theme) (*scene.Scene, error) {
	if th == nil {
		th = theme.Get("light", nil)
	}
	d, err := ParseDoc(req.Data)
	if err != nil {
		return nil, err
	}
	bg := gstr(d.AppState, "viewBackgroundColor", "#ffffff")
	s := newScn(d)
	r := &renderer{s: s, g: newGeom(s, bg), th: th, dark: th.Dark, zoom: 1, bg: bg}
	var sc *scene.Scene
	if vp := req.Viewport; vp != nil {
		z := vp.Zoom
		if !(z > 0) || !finite(z) {
			z = 1
		}
		w, h := vp.W, vp.H
		if !(w > 0) || !finite(w) {
			w = 1
		}
		if !(h > 0) || !finite(h) {
			h = 1
		}
		vx, vy := vp.X, vp.Y
		if !finite(vx) {
			vx = 0
		}
		if !finite(vy) {
			vy = 0
		}
		r.zoom = z
		r.view = rough.Matrix{z, 0, 0, z, float64(-vx * z), float64(-vy * z)}
		r.vx0, r.vy0, r.vx1, r.vy1 = vx, vy, vx+w/z, vy+h/z
		r.clip = true
		sc = scene.New(w, h, r.col(bg))
	} else {
		x0, y0, x1, y1, ok := r.contentBounds()
		if !ok {
			x0, y0, x1, y1 = 0, 0, 0, 0
		}
		r.view = rough.Translate(-(x0 - thumbPad), -(y0 - thumbPad))
		sc = scene.New(math.Ceil(x1-x0+thumbPad*2), math.Ceil(y1-y0+thumbPad*2), r.col(bg))
	}
	if r.clip && gbool(d.AppState, "gridModeEnabled") {
		r.grid(gnum(d.AppState, "gridSize", 20), gnum(d.AppState, "gridStep", 5), sc.W, sc.H)
	}
	editing := map[string]bool{}
	if req.Editing != "" {
		editing[req.Editing] = true
		if t := s.textOf[req.Editing]; t != nil {
			editing[t.ID] = true
		}
	}
	for pass := 0; pass < 2; pass++ {
		for _, e := range d.Elements {
			if e == nil || e.IsDeleted {
				continue
			}
			if isIframeLike(e) != (pass == 1) {
				continue
			}
			if s.container(e) != nil {
				continue // 绑定文字随容器画
			}
			if r.clip && !r.visible(e) {
				continue
			}
			var items []scene.Item
			if !editing[e.ID] || e.Type != "text" {
				items = r.group(e, r.element(e), nil)
			}
			if t := s.textOf[e.ID]; t != nil && !editing[t.ID] {
				items = append(items, r.group(t, r.boundText(e, t), e)...)
			}
			if len(items) == 0 {
				continue
			}
			if f := r.frameOf(e); f != nil {
				x0, y0 := r.view.Apply(f.X, f.Y)
				fr := math.Min(8, math.Min(math.Abs(float64(f.W*r.zoom)), math.Abs(float64(f.H*r.zoom)))/2)
				items = []scene.Item{&scene.Group{Items: items, Clip: &[4]float64{x0, y0, float64(f.W * r.zoom), float64(f.H * r.zoom)}, ClipR: fr}}
			}
			r.items = append(r.items, items...)
		}
	}
	r.frameNames()
	r.selection(req.Selected)
	sc.Add(r.items...)
	return sc, nil
}

// contentBounds 是全部可见元素的外框（缩略图用，不含描边余量）。
func (r *renderer) contentBounds() (x0, y0, x1, y1 float64, ok bool) {
	x0, y0 = math.Inf(1), math.Inf(1)
	x1, y1 = math.Inf(-1), math.Inf(-1)
	for _, e := range r.s.d.Elements {
		if e == nil || e.IsDeleted {
			continue
		}
		a, b, c, d := r.g.rotBounds(e)
		if !finite(a) || !finite(b) || !finite(c) || !finite(d) {
			continue
		}
		if isFrame(e) {
			b -= 3 + 14*1.25
		}
		x0, y0, x1, y1 = math.Min(x0, a), math.Min(y0, b), math.Max(x1, c), math.Max(y1, d)
		ok = true
	}
	// 外框极大时限制缩略图尺寸，避免异常数据生成巨图
	if ok && (x1-x0 > 1e6 || y1-y0 > 1e6) {
		x1, y1 = math.Min(x1, x0+1e6), math.Min(y1, y0+1e6)
	}
	return
}

func (r *renderer) visible(e *Elem) bool {
	x0, y0, x1, y1 := r.g.boxOf(e)
	return x1 >= r.vx0 && x0 <= r.vx1 && y1 >= r.vy0 && y0 <= r.vy1
}

func (r *renderer) frameOf(e *Elem) *Elem {
	if e.FrameID == "" || isFrame(e) {
		return nil
	}
	f := r.s.ix[e.FrameID]
	if f == nil || !isFrame(f) {
		return nil
	}
	return f
}

// group 按不透明度（含所在框架的不透明度）包一层。
func (r *renderer) group(e *Elem, items []scene.Item, container *Elem) []scene.Item {
	if len(items) == 0 {
		return nil
	}
	op := e.Opacity / 100
	src := e
	if container != nil {
		src = container
	}
	if f := r.frameOf(src); f != nil {
		op *= f.Opacity / 100
	}
	if op <= 0 {
		return nil
	}
	if op < 1 {
		return []scene.Item{&scene.Group{Items: items, Opacity: op}}
	}
	return items
}

// paths 把手绘图形转成路径并换算颜色。
func (r *renderer) paths(ds []*rough.Drawable, m rough.Matrix) []scene.Item {
	var out []scene.Item
	for _, d := range ds {
		for _, p := range d.ToScene(m, rough.Style{Cap: "round", Join: "round"}) {
			p.Stroke = r.col(p.Stroke)
			p.Fill = r.col(p.Fill)
			if p.Stroke == "" && p.Fill == "" {
				continue
			}
			out = append(out, p)
		}
	}
	return out
}

func (r *renderer) matrix(e *Elem) rough.Matrix { return r.view.Mul(r.g.local(e)) }

func (r *renderer) element(e *Elem) []scene.Item {
	m := r.matrix(e)
	switch e.Type {
	case "rectangle", "diamond", "ellipse", "line", "arrow":
		return r.paths(r.g.shapes(e), m)
	case "embeddable", "iframe":
		items := r.paths(r.g.shapes(e), m)
		return append(items, r.embedLabel(e, m)...)
	case "freedraw":
		items := r.paths(r.g.shapes(e), m)
		if c := r.col(e.StrokeColor); c != "" {
			if d := pathToSegs(freehandPathString(freehandOutline(e)), m); len(d) > 0 {
				items = append(items, &scene.Path{D: d, Fill: c, Rough: &scene.Rough{Seed: e.Seed, Roughness: e.Roughness}})
			}
		}
		return items
	case "text":
		if it := r.text(e, m); it != nil {
			return []scene.Item{it}
		}
	case "image":
		return r.image(e, m)
	case "frame", "magicframe":
		return r.frame(e)
	}
	return nil
}

// fontKind 把 Excalidraw 的字体编号换成绘制指令的字体：手写（Virgil、Excalifont）、等宽（Cascadia、Comic Shanns）、无衬线（其余）。
func fontKind(f int) string {
	switch f {
	case 1, 5:
		return "hand"
	case 3, 8:
		return "mono"
	}
	return ""
}

// verticalOffset 与 Excalidraw 的 getVerticalOffset 相同：第一行的字母基线到文字框顶的距离。
func verticalOffset(family int, size, lineH float64) float64 {
	upm, asc, desc := 1000.0, 886.0, -374.0
	switch family {
	case 2:
		upm, asc, desc = 2048, 1577, -471
	case 3:
		upm, asc, desc = 2048, 1900, -480
	case 6:
		upm, asc, desc = 1000, 1011, -353
	case 7:
		upm, asc, desc = 1000, 923, -220
	case 8:
		upm, asc, desc = 1000, 750, -250
	case 9:
		upm, asc, desc = 2048, 1854, -434
	}
	em := size / upm
	gap := (lineH - float64(em*asc) + float64(em*desc)) / 2
	return float64(em*asc) + gap
}

func normText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func (r *renderer) text(e *Elem, m rough.Matrix) scene.Item {
	c := r.col(e.StrokeColor)
	if c == "" || e.Text == "" {
		return nil
	}
	lh := float64(e.LineHeight * e.FontSize)
	hx, anchor := 0.0, ""
	switch e.TextAlign {
	case "center":
		hx, anchor = e.W/2, "middle"
	case "right":
		hx, anchor = e.W, "end"
	}
	x, y := m.Apply(hx, verticalOffset(e.FontFamily, e.FontSize, lh))
	return &scene.Text{X: x, Y: y, S: normText(e.Text), Size: float64(e.FontSize * r.zoom), Color: c, Font: fontKind(e.FontFamily),
		Anchor: anchor, LH: float64(lh * r.zoom), Rot: float64(e.Angle*180) / math.Pi}
}

// boundText 画容器里的文字；连线标签下面先用画布背景色垫一块（Excalidraw 用遮罩把标签下的线挖掉）。
func (r *renderer) boundText(c, t *Elem) []scene.Item {
	m := r.matrix(t)
	var out []scene.Item
	if c.Type == "arrow" {
		if bg := r.col(r.bg); bg != "" {
			p := scene.P()
			for i, q := range [][2]float64{{0, 0}, {t.W, 0}, {t.W, t.H}, {0, t.H}} {
				x, y := m.Apply(q[0], q[1])
				if i == 0 {
					p.M(x, y)
				} else {
					p.L(x, y)
				}
			}
			out = append(out, &scene.Path{D: p.Z().D, Fill: bg})
		}
	}
	if it := r.text(t, m); it != nil {
		out = append(out, it)
	}
	return out
}

// embedLabel 是嵌入网页的占位文字（与 createPlaceholderEmbeddableLabel 相同：居中、Helvetica、按宽度定字号）。
func (r *renderer) embedLabel(e *Elem, m rough.Matrix) []scene.Item {
	text := e.Link
	if e.Type == "iframe" {
		text = "IFrame element"
	} else if text == "" {
		text = "Empty Web-Embed"
	}
	n := float64(len([]rune(text)))
	size := math.Max(math.Min(e.W/2, e.W/n), e.W/30)
	if !(size > 0) {
		return nil
	}
	color := e.StrokeColor
	if color == "transparent" {
		color = "black"
	}
	c := r.col(color)
	if c == "" {
		return nil
	}
	lines := r.th.M.Wrap(text, scene.Font{Size: size}, math.Max(1, e.W-20))
	lh := float64(size * 1.15)
	h := float64(lh * float64(len(lines)))
	x, y := m.Apply(e.W/2, e.H/2-h/2+verticalOffset(2, size, lh))
	return []scene.Item{&scene.Text{X: x, Y: y, S: strings.Join(lines, "\n"), Size: float64(size * r.zoom), Color: c, Anchor: "middle",
		LH: float64(lh * r.zoom), Rot: float64(e.Angle*180) / math.Pi}}
}

// imageSrc 取图片地址：files[fileId].dataURL；lemon://file/<id> 换成 file:<id>。
func (r *renderer) imageSrc(e *Elem) string {
	if e.FileID == "" {
		return ""
	}
	f, _ := r.s.d.Files[e.FileID].(map[string]any)
	if f == nil {
		return ""
	}
	src := gstr(f, "dataURL", "")
	switch {
	case strings.HasPrefix(src, "lemon://file/"):
		return "file:" + strings.TrimPrefix(src, "lemon://file/")
	case strings.HasPrefix(src, "file:"), strings.HasPrefix(src, "data:"), strings.HasPrefix(src, "https://"), strings.HasPrefix(src, "http://"):
		return src
	}
	return ""
}

// image 画图片：旋转（元素 angle）与翻转（scale 为负）交给图片元素的 rot、flip_x、flip_y（绕中心）。
func (r *renderer) image(e *Elem, m rough.Matrix) []scene.Item {
	cx, cy := m.Apply(e.W/2, e.H/2)
	w, h := float64(math.Abs(e.W)*r.zoom), float64(math.Abs(e.H)*r.zoom)
	x, y := cx-w/2, cy-h/2
	src := r.imageSrc(e)
	if src == "" || e.Status == "error" {
		items := []scene.Item{&scene.Rect{X: x, Y: y, W: w, H: h, Fill: r.col("#e7e7e7")}}
		// 占位图标（与 Excalidraw 的灰色图片图标同位置、同大小）
		s := math.Min(math.Min(w, h), math.Min(float64(math.Min(w, h)*0.4), float64(100*r.zoom)))
		if s > 4 {
			ix, iy := cx-s/2, cy-s/2
			g := r.col("#888888")
			items = append(items,
				&scene.Rect{X: ix, Y: iy + float64(s*0.125), W: s, H: float64(s * 0.75), R: float64(s * 0.09), Stroke: g, SW: math.Max(1, float64(s*0.06))},
				&scene.Circle{CX: ix + float64(s*0.3), CY: iy + float64(s*0.37), R: float64(s * 0.09), Fill: g},
				&scene.Path{D: scene.P().M(ix+float64(s*0.12), iy+float64(s*0.75)).L(ix+float64(s*0.4), iy+float64(s*0.5)).L(ix+float64(s*0.55), iy+float64(s*0.62)).L(ix+float64(s*0.72), iy+float64(s*0.42)).L(ix+float64(s*0.88), iy+float64(s*0.6)).L(ix+float64(s*0.88), iy+float64(s*0.75)).Z().D, Fill: g})
		}
		return items
	}
	im := &scene.Image{Src: src, X: x, Y: y, W: w, H: h}
	if e.Crop != nil {
		im.Crop = &[4]float64{e.Crop.X, e.Crop.Y, e.Crop.W, e.Crop.H}
	}
	if e.Roundness != nil {
		im.R = float64(cornerRadius(math.Min(math.Abs(e.W), math.Abs(e.H)), e) * r.zoom)
	}
	im.Rot = float64(e.Angle*180) / math.Pi
	im.FlipX, im.FlipY = e.Scale[0] < 0, e.Scale[1] < 0
	return []scene.Item{im}
}

// frame 画框架边框：屏幕上 2 像素宽、8 像素圆角（不随缩放变）。
func (r *renderer) frame(e *Elem) []scene.Item {
	x, y := r.view.Apply(e.X, e.Y)
	w, h := float64(e.W*r.zoom), float64(e.H*r.zoom)
	stroke := "#bbbbbb"
	if e.Type == "magicframe" {
		stroke = "#7affd7"
		if r.dark {
			stroke = "#1d8264"
		}
	}
	rad := math.Min(8, math.Min(math.Abs(w), math.Abs(h))/2)
	return []scene.Item{&scene.Rect{Base: scene.Base{ID: e.ID}, X: x, Y: y, W: w, H: h, R: rad, Stroke: r.col(stroke), SW: 2}}
}

func frameTitle(e *Elem) string {
	if e.Name != nil {
		return *e.Name
	}
	if e.Type == "frame" {
		return "Frame"
	}
	return "AI Frame"
}

// frameNames 画框架名字：框架左上角上方 3 像素、14 像素字、不随缩放变（Excalidraw 用网页元素叠在画布上）。
func (r *renderer) frameNames() {
	for _, e := range r.s.d.Elements {
		if e == nil || e.IsDeleted || !isFrame(e) {
			continue
		}
		if r.clip && !r.visible(e) {
			continue
		}
		name := frameTitle(e)
		if name == "" {
			continue
		}
		x, y := r.view.Apply(e.X, e.Y)
		c := "#999999"
		if r.dark {
			c = "#7a7a7a"
		}
		r.items = append(r.items, &scene.Text{X: x, Y: y - 3, S: strings.ReplaceAll(name, "\n", " "), Size: 14, Color: c,
			Baseline: "bottom", LH: 14 * 1.25, MaxW: math.Max(1, float64(e.W*r.zoom))})
	}
}

// grid 画网格（appState.gridModeEnabled 时；与 Excalidraw 的 strokeGrid 相同：每 gridStep 格一条粗线）。
func (r *renderer) grid(size, step, w, h float64) {
	if !(size > 0) || float64(size*r.zoom) < 2 {
		return
	}
	reg, bold := r.col("#e5e5e5"), r.col("#dddddd")
	gs := float64(size * r.zoom)
	start := func(v0 float64) float64 { return float64(math.Floor(v0/size) * size) }
	for x := start(r.vx0); x <= r.vx1; x += size {
		isBold := step > 1 && math.Mod(math.Round(x), float64(step*size)) == 0
		if !isBold && gs < 10 {
			continue
		}
		sx, _ := r.view.Apply(x, 0)
		ln := &scene.Line{X1: sx, Y1: 0, X2: sx, Y2: h, Stroke: reg, SW: 1, Dash: []float64{3, 2}}
		if isBold {
			ln.Stroke, ln.Dash = bold, nil
		}
		r.items = append(r.items, ln)
	}
	for y := start(r.vy0); y <= r.vy1; y += size {
		isBold := step > 1 && math.Mod(math.Round(y), float64(step*size)) == 0
		if !isBold && gs < 10 {
			continue
		}
		_, sy := r.view.Apply(0, y)
		ln := &scene.Line{X1: 0, Y1: sy, X2: w, Y2: sy, Stroke: reg, SW: 1, Dash: []float64{3, 2}}
		if isBold {
			ln.Stroke, ln.Dash = bold, nil
		}
		r.items = append(r.items, ln)
	}
}
