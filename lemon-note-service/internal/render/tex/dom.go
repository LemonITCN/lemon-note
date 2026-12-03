package tex

import (
	"math"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 本文件移植自 KaTeX 的 domTree.ts 与 buildCommon.ts：排版结果是一棵与 KaTeX HTML 输出同构的树，
// 节点带 KaTeX 算好的 height / depth 和内联样式，最后由 layout.go 按 katex.css 的规则摆放成绘制指令。

type nodeKind uint8

const (
	kSpan nodeKind = iota
	kSymbol
	kFragment
	kSvg
)

// unset 表示样式里没写这一项。
var unset = math.NaN()

func isSet(v float64) bool { return !math.IsNaN(v) }

// cssStyle 是节点的内联样式，长度单位都是 em（节点自己的字号）。
type cssStyle struct {
	top, left, bottom                     float64
	marginLeft, marginRight, marginTop    float64
	paddingLeft                           float64
	width, minWidth, height               float64
	widthMinus                            float64 // width: calc(100% - x)
	borderBottomWidth, borderRightWidth   float64
	borderTopWidth, borderWidth           float64
	verticalAlign                         float64
	color, backgroundColor, borderColor   string
	borderRightDashed                     bool
}

func newStyle() cssStyle {
	return cssStyle{
		top: unset, left: unset, bottom: unset, marginLeft: unset, marginRight: unset, marginTop: unset,
		paddingLeft: unset, width: unset, minWidth: unset, height: unset, widthMinus: unset,
		borderBottomWidth: unset, borderRightWidth: unset, borderTopWidth: unset, borderWidth: unset,
		verticalAlign: unset,
	}
}

// svgData 是 SVG 节点（KaTeX 的 SvgNode）：路径在 viewBox 坐标里，按 preserveAspectRatio 缩放到父节点的盒子。
type svgData struct {
	paths   [][]scene.Seg
	lines   [][4]float64 // 直线（\cancel），坐标是盒子的比例（0~1）
	lineW   float64      // 直线粗细（em）
	vb      [4]float64
	par     string // xMinYMin / xMaxYMin / xMidYMin / none
	slice   bool
	widthEm float64 // svg 元素自己的宽度属性（仅静态图形用，NaN = 100%）
}

// middleInfo 记录 \middle 的定界符，等 \left…\right 算出高度后再换成合适大小。
type middleInfo struct {
	delim string
	opts  *options
}

// dnode 是排版树的节点（KaTeX 的 Span / SymbolNode / DocumentFragment / SvgNode）。
type dnode struct {
	kind                       nodeKind
	classes                    []string
	children                   []*dnode
	height, depth, maxFontSize float64
	italic, skew, width        float64
	text                       string // 符号文字
	font                       string // 符号字体（Main-Regular 等）
	st                         cssStyle
	svg                        *svgData
	middle                     *middleInfo

	lw    float64 // 布局时缓存的宽度（根 em）
	lwSet bool
}

func (n *dnode) hasClass(c string) bool {
	if n == nil {
		return false
	}
	for _, x := range n.classes {
		if x == c {
			return true
		}
	}
	return false
}

func (n *dnode) firstClass() string {
	if n == nil || len(n.classes) == 0 {
		return ""
	}
	return n.classes[0]
}

func cleanClasses(cls []string) []string {
	out := make([]string, 0, len(cls)+1)
	for _, c := range cls {
		if c != "" {
			out = append(out, c)
		}
	}
	return out
}

// initNode 对应 KaTeX domTree 的 initNode：tight 样式加 mtight，带颜色时写进样式。
func initNode(n *dnode, o *options) {
	if o == nil {
		return
	}
	if o.style.isTight() {
		n.classes = append(n.classes, "mtight")
	}
	if c := o.getColor(); c != "" {
		n.st.color = c
	}
}

func sizeFromChildren(n *dnode) {
	h, d, m := 0.0, 0.0, 0.0
	for _, c := range n.children {
		if c.height > h {
			h = c.height
		}
		if c.depth > d {
			d = c.depth
		}
		if c.maxFontSize > m {
			m = c.maxFontSize
		}
	}
	n.height, n.depth, n.maxFontSize = h, d, m
}

func makeSpan(classes []string, children []*dnode, o *options) *dnode {
	n := &dnode{kind: kSpan, classes: cleanClasses(classes), children: children, st: newStyle()}
	initNode(n, o)
	sizeFromChildren(n)
	return n
}

// makeSvgSpan 与 makeSpan 一样，只是不按子节点算尺寸（KaTeX 的 SvgSpan）。
func makeSvgSpan(classes []string, svg *svgData, o *options) *dnode {
	n := &dnode{kind: kSpan, classes: cleanClasses(classes), st: newStyle()}
	initNode(n, o)
	n.children = []*dnode{{kind: kSvg, svg: svg, st: newStyle()}}
	return n
}

func makeFragment(children []*dnode) *dnode {
	n := &dnode{kind: kFragment, children: children, st: newStyle()}
	sizeFromChildren(n)
	return n
}

func wrapFragment(n *dnode, o *options) *dnode {
	if n.kind == kFragment {
		return makeSpan(nil, []*dnode{n}, o)
	}
	return n
}

func makeLineSpan(class string, o *options, thickness float64) *dnode {
	line := makeSpan([]string{class}, nil, o)
	if thickness == 0 {
		thickness = o.fontMetrics().defaultRuleThickness
	}
	line.height = math.Max(thickness, o.minRuleThick)
	line.st.borderBottomWidth = makeEm(line.height)
	line.maxFontSize = 1.0
	return line
}

func symbolsOf(mode int) map[string]symInfo { return fd().symbols[mode] }

// lookupSymbol 先按符号表替换，再查度量。
func lookupSymbol(value, font string, mode int) (string, charMetrics, bool) {
	if s, ok := symbolsOf(mode)[value]; ok && s.replace != "" {
		value = s.replace
	}
	m, ok := getCharacterMetrics(value, font, mode)
	return value, m, ok
}

var iCombinations = map[string]string{"î": "ı̂", "ï": "ı̈", "í": "ı́", "ì": "ı̀"}

func makeSymbol(value, font string, mode int, o *options, classes []string) *dnode {
	value, m, ok := lookupSymbol(value, font, mode)
	n := &dnode{kind: kSymbol, text: value, font: font, classes: cleanClasses(classes), st: newStyle()}
	if ok {
		it := m.italic
		if mode == modeText || (o != nil && o.font == "mathit") {
			it = 0
		}
		n.height, n.depth, n.italic, n.skew, n.width = m.height, m.depth, it, m.skew, m.width
	}
	if c := firstRune(n.text); c != 0 && scriptName(c) != "" {
		n.classes = append(n.classes, scriptName(c)+"_fallback")
	}
	if r, ok := iCombinations[n.text]; ok {
		n.text = r
	}
	if o != nil {
		n.maxFontSize = o.sizeMultiplier
		if o.style.isTight() {
			n.classes = append(n.classes, "mtight")
		}
		if c := o.getColor(); c != "" {
			n.st.color = c
		}
	}
	return n
}

func scriptName(c rune) string {
	switch {
	case c >= 0x0100 && c <= 0x024f, c >= 0x0300 && c <= 0x036f:
		return "latin"
	case c >= 0x0400 && c <= 0x04ff:
		return "cyrillic"
	case c >= 0x0530 && c <= 0x058F:
		return "armenian"
	case c >= 0x0900 && c <= 0x109f:
		return "brahmic"
	case c >= 0x10A0 && c <= 0x10ff:
		return "georgian"
	case c >= 0x3000 && c <= 0x30FF, c >= 0x4E00 && c <= 0x9FAF, c >= 0xFF00 && c <= 0xFF60:
		return "cjk"
	case c >= 0xAC00 && c <= 0xD7AF:
		return "hangul"
	}
	return ""
}

func mathsym(value string, mode int, o *options, classes []string) *dnode {
	if o.font == "boldsymbol" {
		if _, _, ok := lookupSymbol(value, "Main-Bold", mode); ok {
			return makeSymbol(value, "Main-Bold", mode, o, append(classes, "mathbf"))
		}
	}
	if s, ok := symbolsOf(mode)[value]; value == "\\" || (ok && s.font == "main") {
		return makeSymbol(value, "Main-Regular", mode, o, classes)
	}
	return makeSymbol(value, "AMS-Regular", mode, o, append(classes, "amsrm"))
}

var fontMap = map[string]string{
	"mathbf": "Main-Bold", "mathrm": "Main-Regular", "textit": "Main-Italic", "mathit": "Main-Italic",
	"mathnormal": "Math-Italic", "mathsfit": "SansSerif-Italic", "mathbb": "AMS-Regular", "mathcal": "Caligraphic-Regular",
	"mathfrak": "Fraktur-Regular", "mathscr": "Script-Regular", "mathsf": "SansSerif-Regular", "mathtt": "Typewriter-Regular",
}

func retrieveTextFontName(family, weight, shape string) string {
	base := family
	switch family {
	case "amsrm":
		base = "AMS"
	case "textrm":
		base = "Main"
	case "textsf":
		base = "SansSerif"
	case "texttt":
		base = "Typewriter"
	}
	v := "Regular"
	switch {
	case weight == "textbf" && shape == "textit":
		v = "BoldItalic"
	case weight == "textbf":
		v = "Bold"
	case shape == "textit":
		v = "Italic"
	}
	return base + "-" + v
}

// wideCharacterFont 与 KaTeX wide-character.ts 一致：数学字母数字区（U+1D400…）的字映射到字体。
func wideCharacterFont(c rune, mode int) (font, class string) {
	type w struct{ mathClass, textClass, font string }
	table := []w{
		{"mathbf", "textbf", "Main-Bold"}, {"mathbf", "textbf", "Main-Bold"},
		{"mathnormal", "textit", "Math-Italic"}, {"mathnormal", "textit", "Math-Italic"},
		{"boldsymbol", "boldsymbol", "Main-BoldItalic"}, {"boldsymbol", "boldsymbol", "Main-BoldItalic"},
		{"mathscr", "textscr", "Script-Regular"}, {"", "", ""},
		{"", "", ""}, {"", "", ""},
		{"mathfrak", "textfrak", "Fraktur-Regular"}, {"mathfrak", "textfrak", "Fraktur-Regular"},
		{"mathbb", "textbb", "AMS-Regular"}, {"mathbb", "textbb", "AMS-Regular"},
		{"mathboldfrak", "textboldfrak", "Fraktur-Regular"}, {"mathboldfrak", "textboldfrak", "Fraktur-Regular"},
		{"mathsf", "textsf", "SansSerif-Regular"}, {"mathsf", "textsf", "SansSerif-Regular"},
		{"mathboldsf", "textboldsf", "SansSerif-Bold"}, {"mathboldsf", "textboldsf", "SansSerif-Bold"},
		{"mathitsf", "textitsf", "SansSerif-Italic"}, {"mathitsf", "textitsf", "SansSerif-Italic"},
		{"", "", ""}, {"", "", ""},
		{"mathtt", "texttt", "Typewriter-Regular"}, {"mathtt", "texttt", "Typewriter-Regular"},
	}
	digits := []w{
		{"mathbf", "textbf", "Main-Bold"}, {"", "", ""}, {"mathsf", "textsf", "SansSerif-Regular"},
		{"mathboldsf", "textboldsf", "SansSerif-Bold"}, {"mathtt", "texttt", "Typewriter-Regular"},
	}
	pick := func(x w) (string, string) {
		if mode == modeText {
			return x.font, x.textClass
		}
		return x.font, x.mathClass
	}
	cp := int(c)
	switch {
	case cp == 0x1D55C:
		return "AMS-Regular", map[bool]string{true: "textbb", false: "mathbb"}[mode == modeText]
	case cp >= 0x1D400 && cp < 0x1D6A4:
		i := (cp - 0x1D400) / 26
		if i < len(table) {
			return pick(table[i])
		}
	case cp >= 0x1D7CE && cp <= 0x1D7FF:
		i := (cp - 0x1D7CE) / 10
		if i < len(digits) {
			return pick(digits[i])
		}
	}
	return "", ""
}

func makeOrd(text string, mode int, o *options, typ string) *dnode {
	classes := []string{"mord"}
	useFont := mode == modeMath || (mode == modeText && o.font != "")
	fontOrFamily := o.fontFamily
	if useFont {
		fontOrFamily = o.font
	}
	c := firstRune(text)
	if c >= 0x1D400 && c <= 0x1D7FF {
		if wf, wc := wideCharacterFont(c, mode); wf != "" {
			return makeSymbol(text, wf, mode, o, append(classes, wc))
		}
	}
	if fontOrFamily != "" {
		var fontName string
		var fontClasses []string
		switch {
		case fontOrFamily == "boldsymbol":
			if _, _, ok := lookupSymbol(text, "Math-BoldItalic", mode); typ != "textord" && ok {
				fontName, fontClasses = "Math-BoldItalic", []string{"boldsymbol"}
			} else {
				fontName, fontClasses = "Main-Bold", []string{"mathbf"}
			}
		case useFont:
			fontName, fontClasses = fontMap[o.font], []string{o.font}
		default:
			fontName = retrieveTextFontName(o.fontFamily, o.fontWeight, o.fontShape)
			fontClasses = []string{o.fontFamily, o.fontWeight, o.fontShape}
		}
		if fontName != "" {
			if _, _, ok := lookupSymbol(text, fontName, mode); ok {
				return makeSymbol(text, fontName, mode, o, append(classes, fontClasses...))
			}
			if (text == "--" || text == "---" || text == "``" || text == "''") && strings.HasPrefix(fontName, "Typewriter") {
				var parts []*dnode
				for _, r := range text {
					parts = append(parts, makeSymbol(string(r), fontName, mode, o, append(append([]string{}, classes...), fontClasses...)))
				}
				return makeFragment(parts)
			}
		}
	}
	if typ == "mathord" {
		return makeSymbol(text, "Math-Italic", mode, o, append(classes, "mathnormal"))
	}
	f := ""
	if s, ok := symbolsOf(mode)[text]; ok {
		f = s.font
	}
	if f == "ams" {
		fn := retrieveTextFontName("amsrm", o.fontWeight, o.fontShape)
		return makeSymbol(text, fn, mode, o, append(classes, "amsrm", o.fontWeight, o.fontShape))
	}
	fn := retrieveTextFontName("textrm", o.fontWeight, o.fontShape)
	return makeSymbol(text, fn, mode, o, append(classes, o.fontWeight, o.fontShape))
}

func classKey(cls []string) string { return strings.Join(cls, " ") }

func styleEqual(a, b *cssStyle) bool {
	eq := func(x, y float64) bool { return (math.IsNaN(x) && math.IsNaN(y)) || x == y }
	return eq(a.top, b.top) && eq(a.left, b.left) && eq(a.marginLeft, b.marginLeft) && eq(a.marginRight, b.marginRight) &&
		a.color == b.color && a.backgroundColor == b.backgroundColor
}

// tryCombineChars 合并相邻、样式相同的符号（KaTeX 同名函数）。
func tryCombineChars(chars []*dnode) []*dnode {
	for i := 0; i < len(chars)-1; i++ {
		prev, next := chars[i], chars[i+1]
		if prev.kind != kSymbol || next.kind != kSymbol {
			continue
		}
		if classKey(prev.classes) != classKey(next.classes) || prev.skew != next.skew || prev.maxFontSize != next.maxFontSize ||
			(prev.italic != 0 && prev.hasClass("mathnormal")) || prev.font != next.font {
			continue
		}
		if len(prev.classes) == 1 && (prev.classes[0] == "mbin" || prev.classes[0] == "mord") {
			continue
		}
		if !styleEqual(&prev.st, &next.st) {
			continue
		}
		prev.text += next.text
		prev.height = math.Max(prev.height, next.height)
		prev.depth = math.Max(prev.depth, next.depth)
		prev.italic = next.italic
		chars = append(chars[:i+1], chars[i+2:]...)
		i--
	}
	return chars
}

// vlistChild 是 makeVList 的一项：元素或间距。
type vlistChild struct {
	kern         bool
	size         float64 // 间距
	elem         *dnode
	shift        float64
	marginLeft   float64
	marginRight  float64
	wrapClasses  []string
	wrapStyle    *cssStyle
}

func vElem(e *dnode) vlistChild { return vlistChild{elem: e, marginLeft: unset, marginRight: unset} }
func vKern(s float64) vlistChild { return vlistChild{kern: true, size: s} }
func vShift(e *dnode, shift float64) vlistChild {
	return vlistChild{elem: e, shift: shift, marginLeft: unset, marginRight: unset}
}

const (
	posIndividual = iota
	posTop
	posBottom
	posShift
	posFirstBaseline
)

// makeVList 与 KaTeX 同名函数一致：把元素竖着排，返回 vlist-t 节点。
// 每个元素的基线在 vlist 基线上方 currPos + depth 处（em，vlist 的字号）。
func makeVList(posType int, posData float64, children []vlistChild, o *options) *dnode {
	var depth float64
	switch posType {
	case posIndividual:
		old := children
		children = []vlistChild{old[0]}
		depth = -old[0].shift - old[0].elem.depth
		curr := depth
		for i := 1; i < len(old); i++ {
			diff := -old[i].shift - curr - old[i].elem.depth
			size := diff - (old[i-1].elem.height + old[i-1].elem.depth)
			curr += diff
			children = append(children, vKern(size), old[i])
		}
	case posTop:
		bottom := posData
		for _, c := range children {
			if c.kern {
				bottom -= c.size
			} else {
				bottom -= c.elem.height + c.elem.depth
			}
		}
		depth = bottom
	case posBottom:
		depth = -posData
	case posShift:
		depth = -children[0].elem.depth - posData
	default:
		depth = -children[0].elem.depth
	}

	pstrut := 0.0
	for _, c := range children {
		if !c.kern {
			pstrut = math.Max(pstrut, math.Max(c.elem.maxFontSize, c.elem.height))
		}
	}
	pstrut += 2
	var real []*dnode
	minPos, maxPos, curr := depth, depth, depth
	for _, c := range children {
		if c.kern {
			curr += c.size
		} else {
			e := c.elem
			ps := &dnode{kind: kSpan, classes: []string{"pstrut"}, st: newStyle()}
			ps.st.height = makeEm(pstrut)
			wrap := makeSpan(c.wrapClasses, []*dnode{ps, e}, nil)
			if c.wrapStyle != nil {
				wrap.st = *c.wrapStyle
			}
			wrap.st.top = makeEm(-pstrut - curr - e.depth)
			if isSet(c.marginLeft) {
				wrap.st.marginLeft = c.marginLeft
			}
			if isSet(c.marginRight) {
				wrap.st.marginRight = c.marginRight
			}
			real = append(real, wrap)
			curr += e.height + e.depth
		}
		minPos = math.Min(minPos, curr)
		maxPos = math.Max(maxPos, curr)
	}
	vlist := makeSpan([]string{"vlist"}, real, nil)
	vlist.st.height = makeEm(maxPos)
	var rows []*dnode
	if minPos < 0 {
		ds := makeSpan([]string{"vlist"}, []*dnode{makeSpan(nil, nil, nil)}, nil)
		ds.st.height = makeEm(-minPos)
		rows = []*dnode{makeSpan([]string{"vlist-r"}, []*dnode{vlist, makeSpan([]string{"vlist-s"}, nil, nil)}, nil),
			makeSpan([]string{"vlist-r"}, []*dnode{ds}, nil)}
	} else {
		rows = []*dnode{makeSpan([]string{"vlist-r"}, []*dnode{vlist}, nil)}
	}
	t := makeSpan([]string{"vlist-t"}, rows, nil)
	if len(rows) == 2 {
		t.classes = append(t.classes, "vlist-t2")
	}
	t.height = maxPos
	t.depth = -minPos
	return t
}

func makeGlue(m measurement, o *options) *dnode {
	r := makeSpan([]string{"mspace"}, nil, o)
	r.st.marginRight = makeEm(calculateSize(m, o))
	return r
}

var staticSvgData = map[string][3]float64{ // 宽、高（em）
	"vec": {0.471, 0.714}, "oiintSize1": {0.957, 0.499}, "oiintSize2": {1.472, 0.659},
	"oiiintSize1": {1.304, 0.499}, "oiiintSize2": {1.98, 0.659},
}

func staticSvg(name string, o *options) *dnode {
	d := staticSvgData[name]
	w, h := d[0], d[1]
	svg := &svgData{paths: [][]scene.Seg{fd().paths[name]}, vb: [4]float64{0, 0, 1000 * w, 1000 * h}, par: "xMinYMin", widthEm: unset}
	s := makeSvgSpan([]string{"overlay"}, svg, o)
	s.height = h
	s.st.height = makeEm(h)
	s.st.width = makeEm(w)
	return s
}
