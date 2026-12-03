package scene

import (
	"strconv"
	"strings"
)

// 字体族（与网页版 --font-ui / --font-mono 一致）。
const (
	SansFamily = `-apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', 'Noto Sans CJK SC', 'Helvetica Neue', Arial, sans-serif`
	MonoFamily = `'SF Mono', 'JetBrains Mono', 'Cascadia Code', Menlo, Consolas, monospace`
	// HandFamily 是白板手写体（Excalidraw 的 Virgil / Excalifont）；界面没有手写体时用无衬线体。
	HandFamily = `Excalifont, Virgil, 'Segoe Print', 'Comic Sans MS', ` + SansFamily
)

// SVGOptions 是转 SVG 的选项。
type SVGOptions struct {
	// IDPrefix 是渐变、裁剪区的 id 前缀；同一个 HTML 里内嵌多张 SVG 时要各不相同。默认 "s"。
	IDPrefix string
}

type svgw struct {
	b      strings.Builder
	defs   strings.Builder
	m      *Metrics
	prefix string
	n      int
	glyphs map[string][]Seg
	gdef   map[string]string // 字形名 → defs 里的 id
}

// SVG 把绘制指令转成独立的 SVG 文本（导出、报告内嵌、金样测试用）。
// 文字一律输出为逐行的 <text>、按度量算好字母基线，颜色的透明度拆成 *-opacity，兼容各家 SVG 渲染器。
func SVG(s *Scene, m *Metrics, o SVGOptions) string {
	if m == nil {
		m = DefaultMetrics()
	}
	w := &svgw{m: m, prefix: o.IDPrefix}
	if w.prefix == "" {
		w.prefix = "s"
	}
	w.glyphs = s.Glyphs
	var body strings.Builder
	if s.Bg != "" {
		body.WriteString(`<rect x="0" y="0" width="` + FormatNum(s.W) + `" height="` + FormatNum(s.H) + `"`)
		w.paintAttr(&body, "fill", s.Bg, nil)
		body.WriteString("/>")
	}
	for _, it := range s.Items {
		w.item(&body, it)
	}
	var out strings.Builder
	out.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="` + FormatNum(s.W) + `" height="` + FormatNum(s.H) +
		`" viewBox="0 0 ` + FormatNum(s.W) + ` ` + FormatNum(s.H) + `" font-family="` + SansFamily + `">`)
	if w.defs.Len() > 0 {
		out.WriteString("<defs>")
		out.WriteString(w.defs.String())
		out.WriteString("</defs>")
	}
	out.WriteString(body.String())
	out.WriteString("</svg>")
	return out.String()
}

func (w *svgw) id(kind string) string {
	w.n++
	return w.prefix + kind + strconv.Itoa(w.n)
}

func (w *svgw) gradient(g *Gradient) string {
	id := w.id("g")
	d := &w.defs
	d.WriteString(`<linearGradient id="` + id + `" gradientUnits="userSpaceOnUse" x1="` + FormatNum(g.Lin[0]) + `" y1="` + FormatNum(g.Lin[1]) +
		`" x2="` + FormatNum(g.Lin[2]) + `" y2="` + FormatNum(g.Lin[3]) + `">`)
	for _, st := range g.Stops {
		c, ok := ParseColor(st.Color)
		if !ok {
			c = RGBA{0, 0, 0, 255}
		}
		hex, a := c.Opaque()
		d.WriteString(`<stop offset="` + FormatNum(clamp(st.Off, 0, 1)) + `" stop-color="` + hex + `"`)
		if a < 1 {
			d.WriteString(` stop-opacity="` + strconv.FormatFloat(roundTo(a, 3), 'f', -1, 64) + `"`)
		}
		d.WriteString("/>")
	}
	d.WriteString("</linearGradient>")
	return id
}

func roundTo(v float64, n int) float64 {
	p := 1.0
	for i := 0; i < n; i++ {
		p *= 10
	}
	return float64(int64(float64(v*p)+0.5)) / p
}

// paintAttr 写 fill/stroke 属性（含不透明度）；color 为空且没有渐变时写 none。
func (w *svgw) paintAttr(b *strings.Builder, attr, color string, g *Gradient) {
	if g != nil {
		b.WriteString(` ` + attr + `="url(#` + w.gradient(g) + `)"`)
		return
	}
	if color == "" {
		b.WriteString(` ` + attr + `="none"`)
		return
	}
	c, ok := ParseColor(color)
	if !ok {
		b.WriteString(` ` + attr + `="none"`)
		return
	}
	hex, a := c.Opaque()
	b.WriteString(` ` + attr + `="` + hex + `"`)
	if a < 1 {
		b.WriteString(` ` + attr + `-opacity="` + strconv.FormatFloat(roundTo(a, 3), 'f', -1, 64) + `"`)
	}
}

func strokeAttrs(b *strings.Builder, sw float64, dash []float64, capS, join string) {
	if sw <= 0 {
		sw = 1
	}
	if sw != 1 {
		b.WriteString(` stroke-width="` + FormatNum(sw) + `"`)
	}
	if len(dash) > 0 {
		parts := make([]string, len(dash))
		for i, d := range dash {
			parts[i] = FormatNum(d)
		}
		b.WriteString(` stroke-dasharray="` + strings.Join(parts, " ") + `"`)
	}
	if capS == "round" || capS == "square" {
		b.WriteString(` stroke-linecap="` + capS + `"`)
	}
	if join == "round" || join == "bevel" {
		b.WriteString(` stroke-linejoin="` + join + `"`)
	}
}

func pathData(d []Seg) string {
	var b strings.Builder
	for i, s := range d {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte(s.Op)
		for j := 0; j < s.N(); j++ {
			if j > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(FormatNum(s.V[j]))
		}
	}
	return b.String()
}

func (w *svgw) item(b *strings.Builder, it Item) {
	switch x := it.(type) {
	case *Rect:
		if x.W <= 0 || x.H <= 0 {
			return
		}
		b.WriteString(`<rect x="` + FormatNum(x.X) + `" y="` + FormatNum(x.Y) + `" width="` + FormatNum(x.W) + `" height="` + FormatNum(x.H) + `"`)
		if x.R > 0 {
			b.WriteString(` rx="` + FormatNum(x.R) + `"`)
		}
		w.paintAttr(b, "fill", x.Fill, x.FillG)
		if x.Stroke != "" {
			w.paintAttr(b, "stroke", x.Stroke, nil)
			strokeAttrs(b, x.SW, x.Dash, "", "")
		}
		b.WriteString("/>")
	case *Line:
		b.WriteString(`<line x1="` + FormatNum(x.X1) + `" y1="` + FormatNum(x.Y1) + `" x2="` + FormatNum(x.X2) + `" y2="` + FormatNum(x.Y2) + `"`)
		w.paintAttr(b, "stroke", x.Stroke, nil)
		strokeAttrs(b, x.SW, x.Dash, x.Cap, "")
		b.WriteString("/>")
	case *Path:
		if len(x.D) == 0 {
			return
		}
		b.WriteString(`<path d="` + pathData(x.D) + `"`)
		w.paintAttr(b, "fill", x.Fill, x.FillG)
		if x.Rule == "evenodd" {
			b.WriteString(` fill-rule="evenodd"`)
		}
		if x.Stroke != "" {
			w.paintAttr(b, "stroke", x.Stroke, nil)
			strokeAttrs(b, x.SW, x.Dash, x.Cap, x.Join)
		}
		b.WriteString("/>")
	case *Circle:
		if x.R <= 0 {
			return
		}
		b.WriteString(`<circle cx="` + FormatNum(x.CX) + `" cy="` + FormatNum(x.CY) + `" r="` + FormatNum(x.R) + `"`)
		w.paintAttr(b, "fill", x.Fill, x.FillG)
		if x.Stroke != "" {
			w.paintAttr(b, "stroke", x.Stroke, nil)
			strokeAttrs(b, x.SW, nil, "", "")
		}
		b.WriteString("/>")
	case *Text:
		w.text(b, x)
	case *Image:
		w.image(b, x)
	case *Glyph:
		w.glyph(b, x)
	case *Group:
		if len(x.Items) == 0 {
			return
		}
		closeN := 0
		if x.Clip != nil {
			id := w.id("c")
			rx := ""
			if x.ClipR > 0 {
				rx = `" rx="` + FormatNum(x.ClipR)
			}
			w.defs.WriteString(`<clipPath id="` + id + `"><rect x="` + FormatNum(x.Clip[0]) + `" y="` + FormatNum(x.Clip[1]) +
				`" width="` + FormatNum(x.Clip[2]) + `" height="` + FormatNum(x.Clip[3]) + rx + `"/></clipPath>`)
			b.WriteString(`<g clip-path="url(#` + id + `)">`)
			closeN++
		}
		b.WriteString("<g")
		if x.TX != 0 || x.TY != 0 {
			b.WriteString(` transform="translate(` + FormatNum(x.TX) + ` ` + FormatNum(x.TY) + `)"`)
		}
		if x.Opacity > 0 && x.Opacity < 1 {
			b.WriteString(` opacity="` + FormatNum(x.Opacity) + `"`)
		}
		b.WriteString(">")
		closeN++
		for _, c := range x.Items {
			w.item(b, c)
		}
		for i := 0; i < closeN; i++ {
			b.WriteString("</g>")
		}
	}
}

func (w *svgw) text(b *strings.Builder, t *Text) {
	if t.S == "" || t.Size <= 0 {
		return
	}
	lines := Lines(t.S)
	f := Font{Size: t.Size, Bold: t.Weight >= 600, Mono: t.Font == "mono"}
	lh := w.m.LineHOf(t)
	base := w.m.BaselineLH(t.Y, t.Baseline, t.Size, len(lines), lh)
	if t.Rot != 0 {
		b.WriteString(`<g transform="rotate(` + FormatNum(t.Rot) + ` ` + FormatNum(t.X) + ` ` + FormatNum(t.Y) + `)">`)
	}
	for i, l := range lines {
		if t.MaxW > 0 {
			l = w.m.Truncate(l, f, t.MaxW)
		}
		if l == "" {
			continue
		}
		b.WriteString(`<text x="` + FormatNum(t.X) + `" y="` + FormatNum(base+float64(float64(i)*lh)) + `" font-size="` + FormatNum(t.Size) + `"`)
		w.paintAttr(b, "fill", t.Color, nil)
		if f.Bold {
			b.WriteString(` font-weight="700"`)
		}
		if f.Mono {
			b.WriteString(` font-family="` + MonoFamily + `"`)
		} else if t.Font == "hand" {
			b.WriteString(` font-family="` + HandFamily + `"`)
		}
		if t.Italic {
			b.WriteString(` font-style="italic"`)
		}
		if t.Deco == "underline" || t.Deco == "line-through" {
			b.WriteString(` text-decoration="` + t.Deco + `"`)
		}
		switch t.Anchor {
		case "middle", "end":
			b.WriteString(` text-anchor="` + t.Anchor + `"`)
		}
		if strings.HasPrefix(l, " ") || strings.HasSuffix(l, " ") || strings.Contains(l, "  ") {
			b.WriteString(` xml:space="preserve"`)
		}
		b.WriteString(">")
		b.WriteString(EscapeXML(l))
		b.WriteString("</text>")
	}
	if t.Rot != 0 {
		b.WriteString("</g>")
	}
}

// EscapeXML 转义 XML 文本与属性值，去掉 XML 不允许的控制字符。
func EscapeXML(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&#39;")
		default:
			if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

// image 输出 <image>：data: 与 http(s) 地址直接引用，file:<附件 id> 输出占位框（导出时由调用方替换）。
func (w *svgw) image(b *strings.Builder, im *Image) {
	if im.W <= 0 || im.H <= 0 {
		return
	}
	closeN := 0
	if im.Rot != 0 || im.FlipX || im.FlipY {
		// 绕中心：先翻转再旋转
		cx, cy := im.X+im.W/2, im.Y+im.H/2
		sx, sy := 1.0, 1.0
		if im.FlipX {
			sx = -1
		}
		if im.FlipY {
			sy = -1
		}
		b.WriteString(`<g transform="translate(` + FormatNum(cx) + ` ` + FormatNum(cy) + `) rotate(` + FormatNum(im.Rot) + `) scale(` +
			FormatNum(sx) + ` ` + FormatNum(sy) + `) translate(` + FormatNum(-cx) + ` ` + FormatNum(-cy) + `)">`)
		closeN++
	}
	if im.Clip != nil || im.R > 0 {
		id := w.id("c")
		cx, cy, cw, ch := im.X, im.Y, im.W, im.H
		if im.Clip != nil {
			cx, cy, cw, ch = im.Clip[0], im.Clip[1], im.Clip[2], im.Clip[3]
		}
		w.defs.WriteString(`<clipPath id="` + id + `"><rect x="` + FormatNum(cx) + `" y="` + FormatNum(cy) + `" width="` + FormatNum(cw) +
			`" height="` + FormatNum(ch) + `"`)
		if im.R > 0 {
			w.defs.WriteString(` rx="` + FormatNum(im.R) + `"`)
		}
		w.defs.WriteString(`/></clipPath>`)
		b.WriteString(`<g clip-path="url(#` + id + `)">`)
		closeN++
	}
	op := ""
	if im.Opacity > 0 && im.Opacity < 1 {
		op = ` opacity="` + FormatNum(im.Opacity) + `"`
	}
	if strings.HasPrefix(im.Src, "data:image/") || strings.HasPrefix(im.Src, "https://") || strings.HasPrefix(im.Src, "http://") {
		if im.Crop != nil && im.Crop[2] > 0 && im.Crop[3] > 0 {
			// 取景：嵌套 svg 的 viewBox 选出原图的一块
			b.WriteString(`<svg x="` + FormatNum(im.X) + `" y="` + FormatNum(im.Y) + `" width="` + FormatNum(im.W) + `" height="` + FormatNum(im.H) +
				`" viewBox="` + FormatNum(im.Crop[0]) + ` ` + FormatNum(im.Crop[1]) + ` ` + FormatNum(im.Crop[2]) + ` ` + FormatNum(im.Crop[3]) +
				`" preserveAspectRatio="none"` + op + `><image href="` + EscapeXML(im.Src) + `"/></svg>`)
		} else {
			b.WriteString(`<image x="` + FormatNum(im.X) + `" y="` + FormatNum(im.Y) + `" width="` + FormatNum(im.W) + `" height="` + FormatNum(im.H) +
				`" preserveAspectRatio="none" href="` + EscapeXML(im.Src) + `"` + op + `/>`)
		}
	} else {
		b.WriteString(`<rect x="` + FormatNum(im.X) + `" y="` + FormatNum(im.Y) + `" width="` + FormatNum(im.W) + `" height="` + FormatNum(im.H) +
			`" fill="#8783781f" stroke="#87837866" stroke-dasharray="4 4"` + op + ` data-src="` + EscapeXML(im.Src) + `"/>`)
	}
	for i := 0; i < closeN; i++ {
		b.WriteString("</g>")
	}
}

// glyph 输出 <use>：字形轮廓按名字放进 defs（每个字形一次），再缩放平移引用。
func (w *svgw) glyph(b *strings.Builder, g *Glyph) {
	d, ok := w.glyphs[g.G]
	if !ok || len(d) == 0 || g.Size <= 0 {
		return
	}
	if w.gdef == nil {
		w.gdef = map[string]string{}
	}
	id, ok := w.gdef[g.G]
	if !ok {
		id = w.id("f")
		w.gdef[g.G] = id
		w.defs.WriteString(`<path id="` + id + `" d="` + pathData(d) + `"/>`)
	}
	b.WriteString(`<use href="#` + id + `" transform="translate(` + FormatNum(g.X) + ` ` + FormatNum(g.Y) + `) scale(` +
		strconv.FormatFloat(roundTo(g.Size/1000, 6), 'f', -1, 64) + `)"`)
	w.paintAttr(b, "fill", g.Fill, nil)
	b.WriteString("/>")
}
