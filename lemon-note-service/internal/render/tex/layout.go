package tex

import (
	"fmt"
	"math"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 本文件按 katex.css 的规则把排版树摆放成绘制指令（等价于浏览器对 KaTeX HTML 的行内排版）。
// 宽度算法与 scripts/render-math-ref/gen-ref.mjs 的 w() 一一对应，改一边要同步改另一边。
// 像素级的细节（vlist 的 2px 支柱、竖线 1px 最小宽度）按 0 处理。

var classPad = map[string][2]float64{ // 左、右内边距（em）
	"boxpad":       {0.3, 0.3},
	"x-arrow-pad":  {0.5, 0.5},
	"cd-arrow-pad": {0.55556, 0.27778},
	"cancel-pad":   {0.2, 0.2},
	"anglpad":      {0.03889, 0.03889},
}

// sizingFactor 是 sizing / fontsize-ensurer 类带来的字号缩放。
func sizingFactor(cls []string) float64 {
	has := false
	from, to := 0, 0
	for _, c := range cls {
		switch {
		case c == "sizing" || c == "fontsize-ensurer":
			has = true
		case strings.HasPrefix(c, "reset-size"):
			from = atoiSmall(c[len("reset-size"):])
		case strings.HasPrefix(c, "size"):
			to = atoiSmall(c[len("size"):])
		}
	}
	if !has || from < 1 || to < 1 || from > 11 || to > 11 {
		return 1
	}
	return sizeMultipliers[to-1] / sizeMultipliers[from-1]
}

func atoiSmall(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0
		}
		n = n*10 + int(s[i]-'0')
	}
	return n
}

func num(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return v
}

// layouter 负责测宽与摆放。长度在内部都用根 em，输出时乘 size 变成像素。
type layouter struct {
	m       *scene.Metrics
	size    float64 // 1 em 的像素
	color   string  // 默认文字色
	danger  string  // 不认识的命令用的颜色
	items   []scene.Item
	glyphs  map[string][]scene.Seg
	ink     [4]float64 // 已画内容的包围盒（像素）
	hasInk  bool
	display bool
}

// isWideRune 判断字体里没有、要交给界面字体画的字是不是中日韩等宽字。
func (l *layouter) fallbackWidth(s string, fs float64) float64 {
	return l.m.Width(s, scene.Font{Size: float64(fs * l.size)}) / l.size
}

// symbolWidth 返回符号的宽度（根 em，不含斜体修正）。
func (l *layouter) symbolWidth(n *dnode, fs float64) float64 {
	fm := fd().metrics[n.font]
	w := 0.0
	var fb strings.Builder
	for _, r := range n.text {
		if m, ok := fm[r]; ok {
			w += float64(advanceOf(n.font, r, m) * fs)
		} else {
			fb.WriteRune(r)
		}
	}
	if fb.Len() > 0 {
		w += l.fallbackWidth(fb.String(), fs)
	}
	return w
}

func isPercentWidth(n *dnode) bool {
	// 只装着一个 SVG 的盒子：SVG 是绝对定位、宽 100%，宽度取所在 vlist 行的宽度（宽重音、伸缩箭头等）
	if n.kind == kSpan && len(n.children) == 1 && n.children[0].kind == kSvg && !isSet(n.st.width) {
		return true
	}
	for _, c := range n.classes {
		switch c {
		case "frac-line", "overline-line", "underline-line", "hline", "hdashline", "stretchy", "hide-tail":
			return true
		}
	}
	return false
}

// width 返回节点占的宽度（根 em）；fs 是节点所在的字号（相对根）。
func (l *layouter) width(n *dnode, fs float64) float64 {
	if n.lwSet {
		return n.lw
	}
	w := l.width0(n, fs)
	n.lw, n.lwSet = w, true
	return w
}

func (l *layouter) width0(n *dnode, fs float64) float64 {
	switch n.kind {
	case kSvg:
		return 0
	case kSymbol:
		fs *= sizingFactor(n.classes) // \tiny、\Huge 等字号命令把 sizing 类直接加在符号上
		w := l.symbolWidth(n, fs)
		if n.italic > 0 {
			w += float64(n.italic * fs)
		}
		return w + float64((num(n.st.marginLeft)+num(n.st.marginRight))*fs)
	}
	f := float64(fs * sizingFactor(n.classes))
	content := 0.0
	switch {
	case n.hasClass("vlist-t"):
		for _, row := range n.children {
			content = math.Max(content, l.width(row, f))
		}
	case n.hasClass("vlist"):
		for _, wrap := range n.children {
			x := float64((num(wrap.st.marginLeft) + num(wrap.st.marginRight)) * f)
			for _, c := range wrap.children {
				x += l.width(c, f)
			}
			content = math.Max(content, x)
		}
	case n.hasClass("vlist-s"), n.hasClass("pstrut"), n.hasClass("strut"):
	default:
		for _, c := range n.children {
			content += l.width(c, f)
		}
	}
	if (n.hasClass("accent-body") && !n.hasClass("accent-full")) || n.hasClass("llap") || n.hasClass("rlap") ||
		n.hasClass("clap") || n.hasClass("thinbox") {
		content = 0
	}
	if n.hasClass("nulldelimiter") {
		content = float64(0.12 * f)
	}
	if isSet(n.st.width) {
		content = float64(n.st.width * f)
	}
	if isSet(n.st.minWidth) {
		content = math.Max(content, float64(n.st.minWidth*f))
	}
	extra := num(n.st.paddingLeft)
	for _, c := range n.classes {
		if p, ok := classPad[c]; ok {
			extra += p[0] + p[1]
		}
	}
	if n.hasClass("rule") || n.hasClass("vertical-separator") {
		extra += num(n.st.borderRightWidth)
	}
	extra += num(n.st.marginLeft) + num(n.st.marginRight)
	if n.hasClass("root") {
		extra += 0.2777777778 - 0.5555555556
	}
	if n.hasClass("cancel-lap") {
		extra += -0.4
	}
	return content + float64(extra*f)
}

// 文字对齐方式（vlist 里各行在单元格里的对齐）。
const (
	alignLeft   = 0.0
	alignCenter = 0.5
	alignRight  = 1.0
)

func (l *layouter) addInk(x0, y0, x1, y1 float64) {
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	if y1 < y0 {
		y0, y1 = y1, y0
	}
	if !l.hasInk {
		l.ink = [4]float64{x0, y0, x1, y1}
		l.hasInk = true
		return
	}
	l.ink[0] = math.Min(l.ink[0], x0)
	l.ink[1] = math.Min(l.ink[1], y0)
	l.ink[2] = math.Max(l.ink[2], x1)
	l.ink[3] = math.Max(l.ink[3], y1)
}

// resolveColor 把 KaTeX 的颜色值（颜色名、#rgb 等）换成 Scene 的 #rrggbb(aa)。
func (l *layouter) resolveColor(c string) string {
	if c == "" {
		return l.color
	}
	if c == errColor {
		return l.danger
	}
	if v, ok := cssColors[strings.ToLower(c)]; ok {
		c = v
	}
	rgba, ok := scene.ParseColor(c)
	if !ok {
		return l.color
	}
	if rgba.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", rgba.R, rgba.G, rgba.B)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", rgba.R, rgba.G, rgba.B, rgba.A)
}

func isTransparent(c string) bool { return c == "transparent" }

// place 把节点画在 (x, base)（根 em：x 是左边，base 是基线），返回占的宽度。
// avail 是百分比宽度元素（分数线、伸缩图形）可用的宽度，NaN 表示不在单元格里。
func (l *layouter) place(n *dnode, x, base, fs, align, avail float64, color string) float64 {
	if n.st.color != "" {
		color = n.st.color
	}
	switch n.kind {
	case kSvg:
		return 0
	case kSymbol:
		return l.placeSymbol(n, x, base, fs, color)
	}
	f := float64(fs * sizingFactor(n.classes))
	w := l.width(n, fs)
	// 相对定位与竖直对齐
	if isSet(n.st.top) {
		base += float64(n.st.top * f)
	}
	if isSet(n.st.bottom) {
		base -= float64(n.st.bottom * f)
	}
	if isSet(n.st.verticalAlign) {
		base -= float64(n.st.verticalAlign * f)
	}
	if n.hasClass("accent-body") && isSet(n.st.left) {
		x += float64(n.st.left * f)
	}
	ml := float64(num(n.st.marginLeft) * f)
	if n.hasClass("root") {
		ml += float64(0.2777777778 * f)
	}
	if n.hasClass("cancel-lap") {
		ml += float64(-0.2 * f)
	}
	padL := float64(num(n.st.paddingLeft) * f)
	for _, c := range n.classes {
		if p, ok := classPad[c]; ok {
			padL += float64(p[0] * f)
		}
	}
	cx := x + ml + padL
	// 子节点的对齐方式
	childAlign := align
	switch {
	case n.hasClass("msupsub"), n.hasClass("svg-align"), n.hasClass("col-align-l"):
		childAlign = alignLeft
	case n.hasClass("mfrac"), n.hasClass("op-limits"), n.hasClass("accent"), n.hasClass("col-align-c"),
		n.hasClass("mover"), n.hasClass("munder"), n.hasClass("x-arrow"):
		childAlign = alignCenter
	case n.hasClass("col-align-r"):
		childAlign = alignRight
	}
	// 盒子本身的宽度（百分比宽度的元素取可用宽度）
	boxW := w - float64((num(n.st.marginLeft)+num(n.st.marginRight))*f)
	if isPercentWidth(n) && !math.IsNaN(avail) {
		boxW = math.Max(avail, boxW)
	}
	switch {
	case n.hasClass("vlist-t"):
		if len(n.children) > 0 {
			l.placeVListRow(n.children[0], cx, base, f, childAlign, color)
		}
		return w
	case n.hasClass("pstrut"), n.hasClass("strut"), n.hasClass("vlist-s"), n.hasClass("nulldelimiter"):
		return w
	case n.hasClass("frac-line"), n.hasClass("overline-line"), n.hasClass("underline-line"), n.hasClass("hline"), n.hasClass("hdashline"):
		t := float64(num(n.st.borderBottomWidth) * f)
		l.rect(cx, base-t, boxW, t, color, n.hasClass("hdashline"))
		return w
	case n.hasClass("rule"):
		rw := float64(num(n.st.borderRightWidth) * f)
		rh := float64(num(n.st.borderTopWidth) * f)
		l.rect(cx, base-rh, rw, rh, color, false)
		return w
	case n.hasClass("vertical-separator"):
		bw := float64(num(n.st.borderRightWidth) * f)
		h := float64(num(n.st.height) * f)
		l.rect(cx, base-h, bw, h, color, n.st.borderRightDashed)
		return w
	case n.hasClass("sout"):
		t := float64(0.08 * f)
		l.rect(cx, base-t, boxW, t, color, false)
		return w
	case n.hasClass("stretchy") && (n.hasClass("fbox") || n.hasClass("fcolorbox") || n.hasClass("colorbox") || n.hasClass("angl")):
		l.placeBox(n, cx, base, f, boxW, color)
		return w
	case n.hasClass("llap"), n.hasClass("rlap"), n.hasClass("clap"):
		for _, c := range n.children {
			if !c.hasClass("inner") {
				continue
			}
			iw := l.width(c, f)
			ix := cx
			if n.hasClass("llap") {
				ix = cx - iw
			} else if n.hasClass("clap") {
				ix = cx - iw/2
			}
			l.place(c, ix, base, f, childAlign, math.NaN(), color)
		}
		return w
	}
	// SVG 图形：盒子的下边在基线上（空的行内块）
	if len(n.children) > 0 && n.children[0].kind == kSvg {
		h := float64(num(n.st.height) * f)
		bw := boxW
		if isSet(n.st.width) {
			bw = float64(n.st.width * f)
		}
		l.placeSvg(n.children[0].svg, cx, base-h, bw, h, f, color)
		return w
	}
	if n.hasClass("stretchy") {
		// 两段 / 三段拼起来的伸缩图形
		top := base - float64(num(n.st.height)*f)
		for _, c := range n.children {
			if len(c.children) == 0 || c.children[0].kind != kSvg {
				continue
			}
			var x0, cw float64
			switch {
			case c.hasClass("halfarrow-left"):
				x0, cw = 0, float64(0.502*boxW)
			case c.hasClass("halfarrow-right"):
				x0, cw = boxW-float64(0.502*boxW), float64(0.502*boxW)
			case c.hasClass("brace-left"):
				x0, cw = 0, float64(0.251*boxW)
			case c.hasClass("brace-center"):
				x0, cw = float64(0.25*boxW), float64(0.5*boxW)
			case c.hasClass("brace-right"):
				x0, cw = boxW-float64(0.251*boxW), float64(0.251*boxW)
			}
			ccol := color
			if c.st.color != "" {
				ccol = c.st.color
			}
			l.placeSvg(c.children[0].svg, cx+x0, top, cw, float64(num(c.st.height)*f), f, ccol)
		}
		return w
	}
	// 普通行内内容：子节点从左到右排在同一基线上
	xx := cx
	for _, c := range n.children {
		xx += l.place(c, xx, base, f, childAlign, math.NaN(), color)
	}
	return w
}

// placeVListRow 摆放 vlist 的第一行（单元格 vlist：各行元素按 top 定位，基线 = 单元格底 - (currPos + depth)）。
func (l *layouter) placeVListRow(row *dnode, x, base, f, align float64, color string) {
	for _, cell := range row.children {
		if !cell.hasClass("vlist") {
			continue
		}
		cellW := l.width(cell, f)
		for _, wrap := range cell.children {
			wcol := color
			if wrap.st.color != "" {
				wcol = wrap.st.color
			}
			wAlign := align
			if wrap.hasClass("svg-align") {
				wAlign = alignLeft
			}
			pstrut := 0.0
			var elems []*dnode
			for _, c := range wrap.children {
				if c.hasClass("pstrut") {
					pstrut = num(c.st.height)
					continue
				}
				elems = append(elems, c)
			}
			ml := float64(num(wrap.st.marginLeft) * f)
			mr := float64(num(wrap.st.marginRight) * f)
			inner := cellW - ml - mr
			if isSet(wrap.st.widthMinus) {
				inner = cellW - float64(wrap.st.widthMinus*f)
			}
			ew := 0.0
			for _, e := range elems {
				ew += l.width(e, f)
			}
			ex := x + ml + float64(wAlign*(inner-ew))
			if isPercentWidthRow(elems) {
				ex = x + ml
			}
			eb := base + float64((num(wrap.st.top)+pstrut)*f)
			for _, e := range elems {
				ex += l.place(e, ex, eb, f, wAlign, inner, wcol)
			}
		}
	}
}

func isPercentWidthRow(elems []*dnode) bool {
	return len(elems) == 1 && isPercentWidth(elems[0])
}

func (l *layouter) placeSymbol(n *dnode, x, base, fs float64, color string) float64 {
	fs *= sizingFactor(n.classes)
	start := x
	x += float64(num(n.st.marginLeft) * fs)
	fm := fd().metrics[n.font]
	col := l.resolveColor(color)
	draw := !isTransparent(color)
	px := l.size
	var fb strings.Builder
	fbX := 0.0
	flush := func() {
		if fb.Len() == 0 {
			return
		}
		s := fb.String()
		fw := l.fallbackWidth(s, fs)
		if draw {
			l.items = append(l.items, &scene.Text{X: float64(fbX * px), Y: float64(base * px), S: s, Size: float64(fs * px), Color: col})
			l.addInk(float64(fbX*px), float64((base-float64(0.88*fs))*px), float64((fbX+fw)*px), float64((base+float64(0.12*fs))*px))
		}
		x = fbX + fw
		fb.Reset()
	}
	for _, r := range n.text {
		m, ok := fm[r]
		if !ok {
			if fb.Len() == 0 {
				fbX = x
			}
			fb.WriteRune(r)
			continue
		}
		flush()
		if draw {
			name := glyphName(n.font, r)
			if segs, ok := glyphSegs(name); ok {
				if _, have := l.glyphs[name]; !have {
					l.glyphs[name] = append([]scene.Seg(nil), segs...)
				}
				l.items = append(l.items, &scene.Glyph{G: name, X: float64(x * px), Y: float64(base * px), Size: float64(fs * px), Fill: col})
				l.addInk(float64(x*px), float64((base-float64(m.height*fs))*px), float64((x+float64(math.Max(m.width, advanceOf(n.font, r, m))*fs))*px), float64((base+float64(m.depth*fs))*px))
			}
		}
		x += float64(advanceOf(n.font, r, m) * fs)
	}
	flush()
	if n.italic > 0 {
		x += float64(n.italic * fs)
	}
	x += float64(num(n.st.marginRight) * fs)
	return x - start
}

func (l *layouter) rect(x, y, w, h float64, color string, dashed bool) {
	if isTransparent(color) || w <= 0 || h <= 0 {
		return
	}
	px := l.size
	col := l.resolveColor(color)
	if dashed {
		// 虚线：按 CSS 的 dashed 边框画成一串短矩形（段长约 3 倍线宽）
		seg := math.Max(float64(h*3), 0.06)
		for xx := x; xx < x+w; xx += float64(2 * seg) {
			sw := math.Min(seg, x+w-xx)
			l.items = append(l.items, &scene.Rect{X: float64(xx * px), Y: float64(y * px), W: float64(sw * px), H: float64(h * px), Fill: col})
		}
	} else {
		l.items = append(l.items, &scene.Rect{X: float64(x * px), Y: float64(y * px), W: float64(w * px), H: float64(h * px), Fill: col})
	}
	l.addInk(float64(x*px), float64(y*px), float64((x+w)*px), float64((y+h)*px))
}

// placeBox 画 \fbox / \colorbox / \fcolorbox / \angl 的框。
func (l *layouter) placeBox(n *dnode, x, base, f, w float64, color string) {
	h := float64(num(n.st.height) * f)
	top := base - h
	if n.st.backgroundColor != "" && !isTransparent(color) {
		px := l.size
		l.items = append(l.items, &scene.Rect{X: float64(x * px), Y: float64(top * px), W: float64(w * px), H: float64(h * px), Fill: l.resolveColor(n.st.backgroundColor)})
		l.addInk(float64(x*px), float64(top*px), float64((x+w)*px), float64((top+h)*px))
	}
	bc := color
	if n.st.borderColor != "" {
		bc = n.st.borderColor
	}
	if n.hasClass("angl") {
		t := 0.049
		if isSet(n.st.borderTopWidth) {
			t = n.st.borderTopWidth
		}
		t *= f
		l.rect(x, top, w, t, bc, false)
		l.rect(x+w-t, top, t, h, bc, false)
		return
	}
	bw := 0.0
	if n.hasClass("fbox") || n.hasClass("fcolorbox") {
		bw = 0.04
	}
	if isSet(n.st.borderWidth) {
		bw = n.st.borderWidth
	}
	bw *= f
	if bw <= 0 {
		return
	}
	l.rect(x, top, w, bw, bc, false)
	l.rect(x, top+h-bw, w, bw, bc, false)
	l.rect(x, top+bw, bw, h-float64(2*bw), bc, false)
	l.rect(x+w-bw, top+bw, bw, h-float64(2*bw), bc, false)
}

// placeSvg 把 viewBox 里的路径按 preserveAspectRatio 缩放进盒子 (x, y, w, h)（根 em），超出盒子的部分裁掉。
func (l *layouter) placeSvg(s *svgData, x, y, w, h, f float64, color string) {
	if s == nil || isTransparent(color) || w <= 0 || h <= 0 {
		return
	}
	px := l.size
	col := l.resolveColor(color)
	if len(s.lines) > 0 {
		for _, ln := range s.lines {
			l.items = append(l.items, &scene.Line{X1: float64((x + float64(ln[0]*w)) * px), Y1: float64((y + float64(ln[1]*h)) * px), X2: float64((x + float64(ln[2]*w)) * px),
				Y2: float64((y + float64(ln[3]*h)) * px), Stroke: col, SW: float64(float64(s.lineW*f) * px)})
		}
		l.addInk(float64(x*px), float64(y*px), float64((x+w)*px), float64((y+h)*px))
		return
	}
	vbW, vbH := s.vb[2], s.vb[3]
	if vbW <= 0 || vbH <= 0 {
		return
	}
	sx, sy := w/vbW, h/vbH
	tx, ty := x, y
	if s.par != "none" {
		k := math.Min(sx, sy)
		if s.slice {
			k = math.Max(sx, sy)
		}
		sx, sy = k, k
		switch {
		case strings.HasPrefix(s.par, "xMid"):
			tx += (w - float64(vbW*k)) / 2
		case strings.HasPrefix(s.par, "xMax"):
			tx += w - float64(vbW*k)
		}
		switch {
		case strings.HasSuffix(s.par, "YMid"):
			ty += (h - float64(vbH*k)) / 2
		case strings.HasSuffix(s.par, "YMax"):
			ty += h - float64(vbH*k)
		}
	}
	for _, segs := range s.paths {
		if len(segs) == 0 {
			continue
		}
		d := make([]scene.Seg, len(segs))
		for i, sg := range segs {
			d[i].Op = sg.Op
			for k := 0; k+1 < sg.N(); k += 2 {
				d[i].V[k] = float64((tx + float64((sg.V[k]-s.vb[0])*sx)) * px)
				d[i].V[k+1] = float64((ty + float64((sg.V[k+1]-s.vb[1])*sy)) * px)
			}
		}
		p := &scene.Path{D: d, Fill: col}
		x0, y0, x1, y1, ok := scene.Bounds(d)
		if !ok {
			continue
		}
		bx0, by0, bx1, by1 := float64(x*px), float64(y*px), float64((x+w)*px), float64((y+h)*px)
		if x0 < bx0-0.01 || y0 < by0-0.01 || x1 > bx1+0.01 || y1 > by1+0.01 {
			clip := [4]float64{bx0, by0, bx1 - bx0, by1 - by0}
			l.items = append(l.items, &scene.Group{Clip: &clip, Items: []scene.Item{p}})
			l.addInk(math.Max(x0, bx0), math.Max(y0, by0), math.Min(x1, bx1), math.Min(y1, by1))
		} else {
			l.items = append(l.items, p)
			l.addInk(x0, y0, x1, y1)
		}
	}
}

// shiftItems 把元素整体平移 (dx, dy)（像素）。
func shiftItems(items []scene.Item, dx, dy float64) {
	for _, it := range items {
		switch v := it.(type) {
		case *scene.Glyph:
			v.X += dx
			v.Y += dy
		case *scene.Rect:
			v.X += dx
			v.Y += dy
		case *scene.Text:
			v.X += dx
			v.Y += dy
		case *scene.Line:
			v.X1 += dx
			v.X2 += dx
			v.Y1 += dy
			v.Y2 += dy
		case *scene.Path:
			for i := range v.D {
				for k := 0; k+1 < v.D[i].N(); k += 2 {
					v.D[i].V[k] += dx
					v.D[i].V[k+1] += dy
				}
			}
		case *scene.Group:
			if v.Clip != nil {
				v.Clip[0] += dx
				v.Clip[1] += dy
			}
			shiftItems(v.Items, dx, dy)
		}
	}
}
