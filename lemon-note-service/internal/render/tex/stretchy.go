package tex

import (
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 本文件移植自 KaTeX 的 stretchy.ts：宽重音、伸缩箭头、横向括号、框线。

type imageData struct {
	paths     []string
	minWidth  float64
	vbHeight  float64
	align     string
}

var katexImagesData = map[string]imageData{
	"overrightarrow":      {[]string{"rightarrow"}, 0.888, 522, "xMaxYMin"},
	"overleftarrow":       {[]string{"leftarrow"}, 0.888, 522, "xMinYMin"},
	"underrightarrow":     {[]string{"rightarrow"}, 0.888, 522, "xMaxYMin"},
	"underleftarrow":      {[]string{"leftarrow"}, 0.888, 522, "xMinYMin"},
	"xrightarrow":         {[]string{"rightarrow"}, 1.469, 522, "xMaxYMin"},
	"xleftarrow":          {[]string{"leftarrow"}, 1.469, 522, "xMinYMin"},
	"Overrightarrow":      {[]string{"doublerightarrow"}, 0.888, 560, "xMaxYMin"},
	"xRightarrow":         {[]string{"doublerightarrow"}, 1.526, 560, "xMaxYMin"},
	"xLeftarrow":          {[]string{"doubleleftarrow"}, 1.526, 560, "xMinYMin"},
	"overleftharpoon":     {[]string{"leftharpoon"}, 0.888, 522, "xMinYMin"},
	"xleftharpoonup":      {[]string{"leftharpoon"}, 0.888, 522, "xMinYMin"},
	"xleftharpoondown":    {[]string{"leftharpoondown"}, 0.888, 522, "xMinYMin"},
	"overrightharpoon":    {[]string{"rightharpoon"}, 0.888, 522, "xMaxYMin"},
	"xrightharpoonup":     {[]string{"rightharpoon"}, 0.888, 522, "xMaxYMin"},
	"xrightharpoondown":   {[]string{"rightharpoondown"}, 0.888, 522, "xMaxYMin"},
	"xlongequal":          {[]string{"longequal"}, 0.888, 334, "xMinYMin"},
	"xtwoheadleftarrow":   {[]string{"twoheadleftarrow"}, 0.888, 334, "xMinYMin"},
	"xtwoheadrightarrow":  {[]string{"twoheadrightarrow"}, 0.888, 334, "xMaxYMin"},
	"overleftrightarrow":  {[]string{"leftarrow", "rightarrow"}, 0.888, 522, ""},
	"overbrace":           {[]string{"leftbrace", "midbrace", "rightbrace"}, 1.6, 548, ""},
	"underbrace":          {[]string{"leftbraceunder", "midbraceunder", "rightbraceunder"}, 1.6, 548, ""},
	"underleftrightarrow": {[]string{"leftarrow", "rightarrow"}, 0.888, 522, ""},
	"xleftrightarrow":     {[]string{"leftarrow", "rightarrow"}, 1.75, 522, ""},
	"xLeftrightarrow":     {[]string{"doubleleftarrow", "doublerightarrow"}, 1.75, 560, ""},
	"xrightleftharpoons":  {[]string{"leftharpoondownplus", "rightharpoonplus"}, 1.75, 716, ""},
	"xleftrightharpoons":  {[]string{"leftharpoonplus", "rightharpoondownplus"}, 1.75, 716, ""},
	"xhookleftarrow":      {[]string{"leftarrow", "righthook"}, 1.08, 522, ""},
	"xhookrightarrow":     {[]string{"lefthook", "rightarrow"}, 1.08, 522, ""},
	"overlinesegment":     {[]string{"leftlinesegment", "rightlinesegment"}, 0.888, 522, ""},
	"underlinesegment":    {[]string{"leftlinesegment", "rightlinesegment"}, 0.888, 522, ""},
	"overbracket":         {[]string{"leftbracketover", "rightbracketover"}, 1.6, 440, ""},
	"underbracket":        {[]string{"leftbracketunder", "rightbracketunder"}, 1.6, 410, ""},
	"overgroup":           {[]string{"leftgroup", "rightgroup"}, 0.888, 342, ""},
	"undergroup":          {[]string{"leftgroupunder", "rightgroupunder"}, 0.888, 342, ""},
	"xmapsto":             {[]string{"leftmapsto", "rightarrow"}, 1.5, 522, ""},
	"xtofrom":             {[]string{"leftToFrom", "rightToFrom"}, 1.75, 528, ""},
	"xrightleftarrows":    {[]string{"baraboveleftarrow", "rightarrowabovebar"}, 1.75, 901, ""},
	"xrightequilibrium":   {[]string{"baraboveshortleftharpoon", "rightharpoonaboveshortbar"}, 1.75, 716, ""},
	"xleftequilibrium":    {[]string{"shortbaraboveleftharpoon", "shortrightharpoonabovebar"}, 1.75, 716, ""},
}

// stretchySvg 生成伸缩图形；numChars 是宽重音底下的字数（ordgroup 的元素数）。
func stretchySvg(label string, base *pnode, o *options) *dnode {
	lbl := label[1:]
	var span *dnode
	var minWidth, height float64
	if (lbl == "widehat" || lbl == "widecheck" || lbl == "widetilde" || lbl == "utilde") && base != nil {
		numChars := 1
		if base.typ == "ordgroup" {
			numChars = len(base.body)
		}
		var vbW, vbH float64
		var pathName string
		if numChars > 5 {
			if lbl == "widehat" || lbl == "widecheck" {
				vbH, vbW, height, pathName = 420, 2364, 0.42, lbl+"4"
			} else {
				vbH, vbW, height, pathName = 312, 2340, 0.34, "tilde4"
			}
		} else {
			idx := [6]int{1, 1, 2, 2, 3, 3}[numChars]
			if lbl == "widehat" || lbl == "widecheck" {
				vbW = [5]float64{0, 1062, 2364, 2364, 2364}[idx]
				vbH = [5]float64{0, 239, 300, 360, 420}[idx]
				height = [6]float64{0, 0.24, 0.3, 0.3, 0.36, 0.42}[idx]
				pathName = lbl + itoa(idx)
			} else {
				vbW = [5]float64{0, 600, 1033, 2339, 2340}[idx]
				vbH = [5]float64{0, 260, 286, 306, 312}[idx]
				height = [6]float64{0, 0.26, 0.286, 0.3, 0.306, 0.34}[idx]
				pathName = "tilde" + itoa(idx)
			}
		}
		svg := &svgData{paths: [][]scene.Seg{fd().paths[pathName]}, vb: [4]float64{0, 0, vbW, vbH}, par: "none", widthEm: unset}
		span = makeSvgSpan(nil, svg, o)
	} else {
		d, ok := katexImagesData[lbl]
		if !ok {
			fail(0, "没有图形："+lbl)
		}
		minWidth = d.minWidth
		height = d.vbHeight / 1000
		n := len(d.paths)
		var widthClasses, aligns []string
		switch n {
		case 1:
			widthClasses, aligns = []string{"hide-tail"}, []string{d.align}
		case 2:
			widthClasses, aligns = []string{"halfarrow-left", "halfarrow-right"}, []string{"xMinYMin", "xMaxYMin"}
		default:
			widthClasses, aligns = []string{"brace-left", "brace-center", "brace-right"}, []string{"xMinYMin", "xMidYMin", "xMaxYMin"}
		}
		var spans []*dnode
		for i := 0; i < n; i++ {
			svg := &svgData{paths: [][]scene.Seg{fd().paths[d.paths[i]]}, vb: [4]float64{0, 0, 400000, d.vbHeight},
				par: aligns[i], slice: true, widthEm: unset}
			s := makeSvgSpan([]string{widthClasses[i]}, svg, o)
			if n == 1 {
				span = s
				break
			}
			s.st.height = makeEm(height)
			spans = append(spans, s)
		}
		if n > 1 {
			span = makeSpan([]string{"stretchy"}, spans, o)
		}
	}
	span.height = height
	span.st.height = makeEm(height)
	if minWidth > 0 {
		span.st.minWidth = makeEm(minWidth)
	}
	return span
}

// stretchyEnclose 生成 \fbox、\cancel 等的框线 / 斜线。
func stretchyEnclose(inner *dnode, label string, topPad, bottomPad float64, o *options) *dnode {
	total := inner.height + inner.depth + topPad + bottomPad
	var img *dnode
	if label == "fbox" || label == "colorbox" || label == "fcolorbox" || label == "angl" {
		img = makeSpan([]string{"stretchy", label}, nil, o)
		if label == "fbox" && o.color != "" {
			img.st.borderColor = o.getColor()
		}
	} else {
		svg := &svgData{lineW: 0.046, widthEm: unset, par: "none"}
		if label == "bcancel" || label == "xcancel" {
			svg.lines = append(svg.lines, [4]float64{0, 0, 1, 1})
		}
		if label == "cancel" || label == "xcancel" {
			svg.lines = append(svg.lines, [4]float64{0, 1, 1, 0})
		}
		img = makeSvgSpan(nil, svg, o)
	}
	img.height = total
	img.st.height = makeEm(total)
	return img
}
