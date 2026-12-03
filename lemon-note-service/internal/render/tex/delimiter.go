package tex

import (
	"math"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 本文件移植自 KaTeX 的 delimiter.ts：定界符按 Size1–Size4 选号，再不够就用拼接件伸缩；根号也在这里。

func delimMetrics(sym, font string, mode int) charMetrics {
	if s, ok := symbolsOf(modeMath)[sym]; ok && s.replace != "" {
		sym = s.replace
	}
	m, ok := getCharacterMetrics(sym, font, mode)
	if !ok {
		fail(0, "不支持的定界符："+sym)
	}
	return m
}

func styleWrap(delim *dnode, to *mathStyle, o *options, classes []string) *dnode {
	n := o.havingBaseStyle(to)
	span := makeSpan(append(append([]string{}, classes...), n.sizingClasses(o)...), []*dnode{delim}, o)
	k := n.sizeMultiplier / o.sizeMultiplier
	span.height *= k
	span.depth *= k
	span.maxFontSize = n.sizeMultiplier
	return span
}

func centerSpan(span *dnode, o *options, s *mathStyle) {
	n := o.havingBaseStyle(s)
	shift := float64((1 - o.sizeMultiplier/n.sizeMultiplier) * o.fontMetrics().axisHeight)
	span.classes = append(span.classes, "delimcenter")
	span.st.top = makeEm(shift)
	span.height -= shift
	span.depth += shift
}

func makeSmallDelim(delim string, s *mathStyle, center bool, o *options, mode int, classes []string) *dnode {
	text := makeSymbol(delim, "Main-Regular", mode, o, nil)
	span := styleWrap(text, s, o, classes)
	if center {
		centerSpan(span, o, s)
	}
	return span
}

func makeLargeDelim(delim string, size int, center bool, o *options, mode int, classes []string) *dnode {
	inner := makeSymbol(delim, "Size"+itoa(size)+"-Regular", mode, o, nil)
	span := styleWrap(makeSpan([]string{"delimsizing", "size" + itoa(size)}, []*dnode{inner}, o), styleText, o, classes)
	if center {
		centerSpan(span, o, styleText)
	}
	return span
}

func makeGlyphSpan(sym, font string, mode int) vlistChild {
	cls := "delim-size1"
	if font == "Size4-Regular" {
		cls = "delim-size4"
	}
	corner := makeSpan([]string{"delimsizinginner", cls}, []*dnode{makeSpan(nil, []*dnode{makeSymbol(sym, font, mode, nil, nil)}, nil)}, nil)
	return vElem(corner)
}

func makeInner(ch string, height float64, o *options) vlistChild {
	c := firstRune(ch)
	var width float64
	if m, ok := fd().metrics["Size4-Regular"][c]; ok {
		width = m.width
	} else {
		width = fd().metrics["Size1-Regular"][c].width
	}
	h := math.Round(float64(1000 * height))
	svg := &svgData{paths: [][]scene.Seg{innerPathSegs(ch, h)}, vb: [4]float64{0, 0, float64(1000 * width), h}, par: "xMinYMin", widthEm: unset}
	span := makeSvgSpan(nil, svg, o)
	span.height = height
	span.st.height = makeEm(height)
	span.st.width = makeEm(width)
	return vElem(span)
}

const lapInEms = 0.008

func makeStackedDelim(delim string, heightTotal float64, center bool, o *options, mode int, classes []string) *dnode {
	top, repeat, bottom := delim, delim, delim
	middle := ""
	svgLabel := ""
	viewBoxWidth := 0.0
	font := "Size1-Regular"
	switch delim {
	case "\\uparrow":
		repeat, bottom = "⏐", "⏐"
	case "\\Uparrow":
		repeat, bottom = "‖", "‖"
	case "\\downarrow":
		top, repeat = "⏐", "⏐"
	case "\\Downarrow":
		top, repeat = "‖", "‖"
	case "\\updownarrow":
		top, repeat, bottom = "\\uparrow", "⏐", "\\downarrow"
	case "\\Updownarrow":
		top, repeat, bottom = "\\Uparrow", "‖", "\\Downarrow"
	case "|", "\\lvert", "\\rvert", "\\vert":
		repeat, svgLabel, viewBoxWidth = "∣", "vert", 333
	case "\\|", "\\lVert", "\\rVert", "\\Vert":
		repeat, svgLabel, viewBoxWidth = "∥", "doublevert", 556
	case "[", "\\lbrack":
		top, repeat, bottom, font, svgLabel, viewBoxWidth = "⎡", "⎢", "⎣", "Size4-Regular", "lbrack", 667
	case "]", "\\rbrack":
		top, repeat, bottom, font, svgLabel, viewBoxWidth = "⎤", "⎥", "⎦", "Size4-Regular", "rbrack", 667
	case "\\lfloor", "⌊":
		top, repeat, bottom, font, svgLabel, viewBoxWidth = "⎢", "⎢", "⎣", "Size4-Regular", "lfloor", 667
	case "\\lceil", "⌈":
		top, repeat, bottom, font, svgLabel, viewBoxWidth = "⎡", "⎢", "⎢", "Size4-Regular", "lceil", 667
	case "\\rfloor", "⌋":
		top, repeat, bottom, font, svgLabel, viewBoxWidth = "⎥", "⎥", "⎦", "Size4-Regular", "rfloor", 667
	case "\\rceil", "⌉":
		top, repeat, bottom, font, svgLabel, viewBoxWidth = "⎤", "⎥", "⎥", "Size4-Regular", "rceil", 667
	case "(", "\\lparen":
		top, repeat, bottom, font, svgLabel, viewBoxWidth = "⎛", "⎜", "⎝", "Size4-Regular", "lparen", 875
	case ")", "\\rparen":
		top, repeat, bottom, font, svgLabel, viewBoxWidth = "⎞", "⎟", "⎠", "Size4-Regular", "rparen", 875
	case "\\{", "\\lbrace":
		top, middle, bottom, repeat, font = "⎧", "⎨", "⎩", "⎪", "Size4-Regular"
	case "\\}", "\\rbrace":
		top, middle, bottom, repeat, font = "⎫", "⎬", "⎭", "⎪", "Size4-Regular"
	case "\\lgroup", "⟮":
		top, bottom, repeat, font = "⎧", "⎩", "⎪", "Size4-Regular"
	case "\\rgroup", "⟯":
		top, bottom, repeat, font = "⎫", "⎭", "⎪", "Size4-Regular"
	case "\\lmoustache", "⎰":
		top, bottom, repeat, font = "⎧", "⎭", "⎪", "Size4-Regular"
	case "\\rmoustache", "⎱":
		top, bottom, repeat, font = "⎫", "⎩", "⎪", "Size4-Regular"
	}
	tm := delimMetrics(top, font, mode)
	topH := tm.height + tm.depth
	rm := delimMetrics(repeat, font, mode)
	repH := rm.height + rm.depth
	bm := delimMetrics(bottom, font, mode)
	botH := bm.height + bm.depth
	midH := 0.0
	factor := 1.0
	if middle != "" {
		mm := delimMetrics(middle, font, mode)
		midH = mm.height + mm.depth
		factor = 2
	}
	minHeight := topH + botH + midH
	repeatCount := math.Max(0, math.Ceil((heightTotal-minHeight)/(float64(factor*repH))))
	if repeatCount > 2000 {
		repeatCount = 2000
	}
	realH := minHeight + float64(float64(repeatCount*factor)*repH)
	axis := o.fontMetrics().axisHeight
	if center {
		axis *= o.sizeMultiplier
	}
	depth := realH/2 - axis
	var stack []vlistChild
	if svgLabel != "" {
		mid := realH - topH - botH
		vbH := math.Round(float64(realH * 1000))
		svg := &svgData{paths: [][]scene.Seg{tallDelimSegs(svgLabel, math.Round(float64(mid*1000)))}, vb: [4]float64{0, 0, viewBoxWidth, vbH},
			par: "xMidYMid", widthEm: unset}
		w := makeSvgSpan(nil, svg, o)
		w.height = vbH / 1000
		w.st.width = makeEm(viewBoxWidth / 1000)
		w.st.height = makeEm(vbH / 1000)
		stack = append(stack, vElem(w))
	} else {
		lap := vKern(-lapInEms)
		stack = append(stack, makeGlyphSpan(bottom, font, mode), lap)
		if middle == "" {
			stack = append(stack, makeInner(repeat, realH-topH-botH+2*lapInEms, o))
		} else {
			ih := (realH-topH-botH-midH)/2 + 2*lapInEms
			stack = append(stack, makeInner(repeat, ih, o), lap, makeGlyphSpan(middle, font, mode), lap, makeInner(repeat, ih, o))
		}
		stack = append(stack, lap, makeGlyphSpan(top, font, mode))
	}
	n := o.havingBaseStyle(styleText)
	inner := makeVList(posBottom, depth, stack, n)
	return styleWrap(makeSpan([]string{"delimsizing", "mult"}, []*dnode{inner}, n), styleText, o, classes)
}

const (
	vbPad = 80.0
	emPad = 0.08
)

func sqrtSvg(name string, height, viewBoxHeight, extraVinculum float64, o *options) *dnode {
	svg := &svgData{paths: [][]scene.Seg{sqrtPathSegs(name, extraVinculum, viewBoxHeight)}, vb: [4]float64{0, 0, 400000, viewBoxHeight},
		par: "xMinYMin", slice: true, widthEm: unset}
	return makeSvgSpan([]string{"hide-tail"}, svg, o)
}

var sizeToMaxHeight = [5]float64{0, 1.2, 1.8, 2.4, 3.0}

// makeSqrtImage 返回根号图形、横线粗细与左侧占的宽度。
func makeSqrtImage(height float64, o *options) (*dnode, float64, float64) {
	n := o.havingBaseSizing()
	dt := traverseSequence("\\surd", float64(height*n.sizeMultiplier), stackLargeDelimiterSequence, n)
	sizeMultiplier := n.sizeMultiplier
	extra := math.Max(0, o.minRuleThick-o.fontMetrics().sqrtRuleThickness)
	var span *dnode
	var spanHeight, texHeight, vbH, advance float64
	switch dt.typ {
	case "small":
		vbH = 1000 + float64(1000*extra) + vbPad
		if height < 1.0 {
			sizeMultiplier = 1.0
		} else if height < 1.4 {
			sizeMultiplier = 0.7
		}
		spanHeight = (1.0 + extra + emPad) / sizeMultiplier
		texHeight = (1.0 + extra) / sizeMultiplier
		span = sqrtSvg("sqrtMain", spanHeight, vbH, extra, o)
		span.st.minWidth = 0.853
		advance = 0.833 / sizeMultiplier
	case "large":
		vbH = float64((1000 + vbPad) * sizeToMaxHeight[dt.size])
		texHeight = (sizeToMaxHeight[dt.size] + extra) / sizeMultiplier
		spanHeight = (sizeToMaxHeight[dt.size] + extra + emPad) / sizeMultiplier
		span = sqrtSvg("sqrtSize"+itoa(dt.size), spanHeight, vbH, extra, o)
		span.st.minWidth = 1.02
		advance = 1.0 / sizeMultiplier
	default:
		spanHeight = height + extra + emPad
		texHeight = height + extra
		vbH = math.Floor(float64(1000*height)+extra) + vbPad
		span = sqrtSvg("sqrtTall", spanHeight, vbH, extra, o)
		span.st.minWidth = 0.742
		advance = 1.056
	}
	span.height = texHeight
	span.st.height = makeEm(spanHeight)
	return span, o.fontMetrics().sqrtRuleThickness + extra, advance
}

var stackLargeDelimiters = map[string]bool{"(": true, "\\lparen": true, ")": true, "\\rparen": true, "[": true, "\\lbrack": true,
	"]": true, "\\rbrack": true, "\\{": true, "\\lbrace": true, "\\}": true, "\\rbrace": true, "\\lfloor": true, "\\rfloor": true,
	"⌊": true, "⌋": true, "\\lceil": true, "\\rceil": true, "⌈": true, "⌉": true, "\\surd": true}

var stackAlwaysDelimiters = map[string]bool{"\\uparrow": true, "\\downarrow": true, "\\updownarrow": true, "\\Uparrow": true,
	"\\Downarrow": true, "\\Updownarrow": true, "|": true, "\\|": true, "\\vert": true, "\\Vert": true, "\\lvert": true,
	"\\rvert": true, "\\lVert": true, "\\rVert": true, "\\lgroup": true, "\\rgroup": true, "⟮": true, "⟯": true,
	"\\lmoustache": true, "\\rmoustache": true, "⎰": true, "⎱": true}

var stackNeverDelimiters = map[string]bool{"<": true, ">": true, "\\langle": true, "\\rangle": true, "/": true,
	"\\backslash": true, "\\lt": true, "\\gt": true}

func normDelim(d string) string {
	switch d {
	case "<", "\\lt", "⟨":
		return "\\langle"
	case ">", "\\gt", "⟩":
		return "\\rangle"
	}
	return d
}

func makeSizedDelim(delim string, size int, o *options, mode int, classes []string) *dnode {
	delim = normDelim(delim)
	if stackLargeDelimiters[delim] || stackNeverDelimiters[delim] {
		return makeLargeDelim(delim, size, false, o, mode, classes)
	}
	if stackAlwaysDelimiters[delim] {
		return makeStackedDelim(delim, sizeToMaxHeight[size], false, o, mode, classes)
	}
	fail(0, "无效的定界符："+delim)
	return nil
}

type delimType struct {
	typ   string // small / large / stack
	style *mathStyle
	size  int
}

var (
	stackNeverDelimiterSequence = []delimType{{"small", styleScriptScript, 0}, {"small", styleScript, 0}, {"small", styleText, 0},
		{"large", nil, 1}, {"large", nil, 2}, {"large", nil, 3}, {"large", nil, 4}}
	stackAlwaysDelimiterSequence = []delimType{{"small", styleScriptScript, 0}, {"small", styleScript, 0}, {"small", styleText, 0},
		{"stack", nil, 0}}
	stackLargeDelimiterSequence = []delimType{{"small", styleScriptScript, 0}, {"small", styleScript, 0}, {"small", styleText, 0},
		{"large", nil, 1}, {"large", nil, 2}, {"large", nil, 3}, {"large", nil, 4}, {"stack", nil, 0}}
)

func delimTypeToFont(t delimType) string {
	switch t.typ {
	case "small":
		return "Main-Regular"
	case "large":
		return "Size" + itoa(t.size) + "-Regular"
	}
	return "Size4-Regular"
}

func traverseSequence(delim string, height float64, seq []delimType, o *options) delimType {
	start := min(2, 3-o.style.size)
	for i := start; i < len(seq); i++ {
		t := seq[i]
		if t.typ == "stack" {
			break
		}
		m := delimMetrics(delim, delimTypeToFont(t), modeMath)
		hd := m.height + m.depth
		if t.typ == "small" {
			hd *= o.havingBaseStyle(t.style).sizeMultiplier
		}
		if hd > height {
			return t
		}
	}
	return seq[len(seq)-1]
}

func makeCustomSizedDelim(delim string, height float64, center bool, o *options, mode int, classes []string) *dnode {
	delim = normDelim(delim)
	seq := stackAlwaysDelimiterSequence
	if stackNeverDelimiters[delim] {
		seq = stackNeverDelimiterSequence
	} else if stackLargeDelimiters[delim] {
		seq = stackLargeDelimiterSequence
	}
	t := traverseSequence(delim, height, seq, o)
	switch t.typ {
	case "small":
		return makeSmallDelim(delim, t.style, center, o, mode, classes)
	case "large":
		return makeLargeDelim(delim, t.size, center, o, mode, classes)
	}
	return makeStackedDelim(delim, height, center, o, mode, classes)
}

func makeLeftRightDelim(delim string, height, depth float64, o *options, mode int, classes []string) *dnode {
	axis := float64(o.fontMetrics().axisHeight * o.sizeMultiplier)
	const delimiterFactor = 901
	extend := 5.0 / o.fontMetrics().ptPerEm
	maxDist := math.Max(height-axis, depth+axis)
	total := math.Max(float64(maxDist/500*delimiterFactor), float64(2*maxDist)-extend)
	return makeCustomSizedDelim(delim, total, true, o, mode, classes)
}
