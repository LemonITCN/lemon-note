package tex

import "math"

// 本文件移植自 KaTeX 的 Style.ts、Options.ts、fontMetrics.ts（sigma 参数）与 units.ts。

// mathStyle 是 TeX 的八种数学样式（D、D'、T、T'、S、S'、SS、SS'）。
type mathStyle struct {
	id      int
	size    int // 0 display、1 text、2 script、3 scriptscript
	cramped bool
}

const (
	styD = iota
	styDc
	styT
	styTc
	styS
	stySc
	stySS
	stySSc
)

var styles = [8]*mathStyle{
	{styD, 0, false}, {styDc, 0, true}, {styT, 1, false}, {styTc, 1, true},
	{styS, 2, false}, {stySc, 2, true}, {stySS, 3, false}, {stySSc, 3, true},
}

var (
	styleDisplay      = styles[styD]
	styleText         = styles[styT]
	styleScript       = styles[styS]
	styleScriptScript = styles[stySS]

	supTable     = [8]int{styS, stySc, styS, stySc, stySS, stySSc, stySS, stySSc}
	subTable     = [8]int{stySc, stySc, stySc, stySc, stySSc, stySSc, stySSc, stySSc}
	fracNumTable = [8]int{styT, styTc, styS, stySc, stySS, stySSc, stySS, stySSc}
	fracDenTable = [8]int{styTc, styTc, stySc, stySc, stySSc, stySSc, stySSc, stySSc}
	crampTable   = [8]int{styDc, styDc, styTc, styTc, stySc, stySc, stySSc, stySSc}
	textTable    = [8]int{styD, styDc, styT, styTc, styT, styTc, styT, styTc}
)

func (s *mathStyle) sup() *mathStyle     { return styles[supTable[s.id]] }
func (s *mathStyle) sub() *mathStyle     { return styles[subTable[s.id]] }
func (s *mathStyle) fracNum() *mathStyle { return styles[fracNumTable[s.id]] }
func (s *mathStyle) fracDen() *mathStyle { return styles[fracDenTable[s.id]] }
func (s *mathStyle) cramp() *mathStyle   { return styles[crampTable[s.id]] }
func (s *mathStyle) text() *mathStyle    { return styles[textTable[s.id]] }
func (s *mathStyle) isTight() bool       { return s.size >= 2 }

var styleByName = map[string]*mathStyle{
	"display": styleDisplay, "text": styleText, "script": styleScript, "scriptscript": styleScriptScript,
}

// fontMetricsT 是一个字号档（text / script / scriptscript）的 TeX 参数（sigma、xi）。
type fontMetricsT struct {
	slant, space, stretch, shrink, xHeight, quad, extraSpace              float64
	num1, num2, num3, denom1, denom2, sup1, sup2, sup3, sub1, sub2        float64
	supDrop, subDrop, delim1, delim2, axisHeight                          float64
	defaultRuleThickness, bigOpSpacing1, bigOpSpacing2                    float64
	bigOpSpacing3, bigOpSpacing4, bigOpSpacing5, sqrtRuleThickness        float64
	ptPerEm, doubleRuleSep, arrayRuleWidth, fboxsep, fboxrule, cssEmPerMu float64
}

var globalMetrics = [3]fontMetricsT{
	mkMetrics(0), mkMetrics(1), mkMetrics(2),
}

func mkMetrics(i int) fontMetricsT {
	pick := func(v [3]float64) float64 { return v[i] }
	m := fontMetricsT{
		slant: 0.25, xHeight: 0.431,
		quad:                 pick([3]float64{1.000, 1.171, 1.472}),
		num1:                 pick([3]float64{0.677, 0.732, 0.925}),
		num2:                 pick([3]float64{0.394, 0.384, 0.387}),
		num3:                 pick([3]float64{0.444, 0.471, 0.504}),
		denom1:               pick([3]float64{0.686, 0.752, 1.025}),
		denom2:               pick([3]float64{0.345, 0.344, 0.532}),
		sup1:                 pick([3]float64{0.413, 0.503, 0.504}),
		sup2:                 pick([3]float64{0.363, 0.431, 0.404}),
		sup3:                 pick([3]float64{0.289, 0.286, 0.294}),
		sub1:                 pick([3]float64{0.150, 0.143, 0.200}),
		sub2:                 pick([3]float64{0.247, 0.286, 0.400}),
		supDrop:              pick([3]float64{0.386, 0.353, 0.494}),
		subDrop:              pick([3]float64{0.050, 0.071, 0.100}),
		delim1:               pick([3]float64{2.390, 1.700, 1.980}),
		delim2:               pick([3]float64{1.010, 1.157, 1.420}),
		axisHeight:           0.25,
		defaultRuleThickness: pick([3]float64{0.04, 0.049, 0.049}),
		bigOpSpacing1:        0.111,
		bigOpSpacing2:        0.166,
		bigOpSpacing3:        0.2,
		bigOpSpacing4:        pick([3]float64{0.6, 0.611, 0.611}),
		bigOpSpacing5:        pick([3]float64{0.1, 0.143, 0.143}),
		sqrtRuleThickness:    0.04,
		ptPerEm:              10,
		doubleRuleSep:        0.2,
		arrayRuleWidth:       0.04,
		fboxsep:              0.3,
		fboxrule:             0.04,
	}
	m.cssEmPerMu = m.quad / 18
	return m
}

var sizeStyleMap = [11][3]int{
	{1, 1, 1}, {2, 1, 1}, {3, 1, 1}, {4, 2, 1}, {5, 2, 1}, {6, 3, 1},
	{7, 4, 2}, {8, 6, 3}, {9, 7, 6}, {10, 8, 7}, {11, 10, 9},
}

var sizeMultipliers = [11]float64{0.5, 0.6, 0.7, 0.8, 0.9, 1.0, 1.2, 1.44, 1.728, 2.074, 2.488}

func sizeAtStyle(size int, s *mathStyle) int {
	if s.size < 2 {
		return size
	}
	return sizeStyleMap[size-1][s.size-1]
}

const baseSize = 6

// options 是排版时的环境（样式、字号、颜色、字体），不可变：每次修改都复制一份。
type options struct {
	style          *mathStyle
	color          string
	size, textSize int
	phantom        bool
	font           string // mathbf、mathrm、boldsymbol…
	fontFamily     string // textrm、textsf、texttt
	fontWeight     string // textbf、textmd
	fontShape      string // textit、textup
	sizeMultiplier float64
	maxSize        float64
	minRuleThick   float64
}

func newOptions(style *mathStyle) *options {
	o := &options{style: style, size: baseSize, textSize: baseSize, maxSize: math.Inf(1)}
	o.sizeMultiplier = sizeMultipliers[o.size-1]
	return o
}

func (o *options) clone() *options {
	n := *o
	return &n
}

func (o *options) fix() *options {
	if o.size < 1 {
		o.size = 1
	}
	if o.size > 11 {
		o.size = 11
	}
	o.sizeMultiplier = sizeMultipliers[o.size-1]
	return o
}

func (o *options) havingStyle(s *mathStyle) *options {
	if o.style == s {
		return o
	}
	n := o.clone()
	n.style = s
	n.size = sizeAtStyle(o.textSize, s)
	return n.fix()
}

func (o *options) havingCrampedStyle() *options { return o.havingStyle(o.style.cramp()) }

func (o *options) havingSize(size int) *options {
	if o.size == size && o.textSize == size {
		return o
	}
	n := o.clone()
	n.style = o.style.text()
	n.size = size
	n.textSize = size
	return n.fix()
}

func (o *options) havingBaseStyle(s *mathStyle) *options {
	if s == nil {
		s = o.style.text()
	}
	want := sizeAtStyle(baseSize, s)
	if o.size == want && o.textSize == baseSize && o.style == s {
		return o
	}
	n := o.clone()
	n.style = s
	n.size = want
	return n.fix()
}

func (o *options) havingBaseSizing() *options {
	size := 6
	switch o.style.id {
	case 4, 5:
		size = 3
	case 6, 7:
		size = 1
	}
	n := o.clone()
	n.style = o.style.text()
	n.size = size
	return n.fix()
}

func (o *options) withColor(c string) *options {
	n := o.clone()
	n.color = c
	return n
}

func (o *options) withPhantom() *options {
	n := o.clone()
	n.phantom = true
	return n
}

func (o *options) withFont(f string) *options {
	n := o.clone()
	n.font = f
	return n
}

func (o *options) withTextFontFamily(f string) *options {
	n := o.clone()
	n.fontFamily = f
	n.font = ""
	return n
}

func (o *options) withTextFontWeight(w string) *options {
	n := o.clone()
	n.fontWeight = w
	n.font = ""
	return n
}

func (o *options) withTextFontShape(s string) *options {
	n := o.clone()
	n.fontShape = s
	n.font = ""
	return n
}

// sizingClasses 是从 old 字号换到本字号的 sizing 类（字号相对 old 缩放）。
func (o *options) sizingClasses(old *options) []string {
	if old.size != o.size {
		return []string{"sizing", "reset-size" + itoa(old.size), "size" + itoa(o.size)}
	}
	return nil
}

func (o *options) baseSizingClasses() []string {
	if o.size != baseSize {
		return []string{"sizing", "reset-size" + itoa(o.size), "size" + itoa(baseSize)}
	}
	return nil
}

func (o *options) fontMetrics() *fontMetricsT {
	switch {
	case o.size >= 5:
		return &globalMetrics[0]
	case o.size >= 3:
		return &globalMetrics[1]
	}
	return &globalMetrics[2]
}

func (o *options) getColor() string {
	if o.phantom {
		return "transparent"
	}
	return o.color
}

func itoa(i int) string {
	if i >= 0 && i < 10 {
		return string(rune('0' + i))
	}
	return string(rune('0'+i/10)) + string(rune('0'+i%10))
}

// measurement 是带单位的长度（\kern、\rule、\hspace 等的参数）。
type measurement struct {
	number float64
	unit   string
}

var ptPerUnit = map[string]float64{
	"pt": 1, "mm": 7227.0 / 2540, "cm": 7227.0 / 254, "in": 72.27, "bp": 803.0 / 800, "pc": 12,
	"dd": 1238.0 / 1157, "cc": 14856.0 / 1157, "nd": 685.0 / 642, "nc": 1370.0 / 107, "sp": 1.0 / 65536, "px": 803.0 / 800,
}

func validUnit(u string) bool {
	if _, ok := ptPerUnit[u]; ok {
		return true
	}
	return u == "em" || u == "ex" || u == "mu"
}

// calculateSize 把长度换成当前字号下的 em（与 KaTeX units.ts 一致）。
func calculateSize(m measurement, o *options) float64 {
	var scale float64
	if p, ok := ptPerUnit[m.unit]; ok {
		scale = p / o.fontMetrics().ptPerEm / o.sizeMultiplier
	} else if m.unit == "mu" {
		scale = o.fontMetrics().cssEmPerMu
	} else {
		uo := o
		if o.style.isTight() {
			uo = o.havingStyle(o.style.text())
		}
		if m.unit == "ex" {
			scale = uo.fontMetrics().xHeight
		} else {
			scale = uo.fontMetrics().quad
		}
		if uo != o {
			scale *= uo.sizeMultiplier / o.sizeMultiplier
		}
	}
	return math.Min(float64(m.number*scale), o.maxSize)
}

// makeEm 与 KaTeX 一致：样式里的 em 值保留 4 位小数。
func makeEm(v float64) float64 {
	return math.Round(float64(v*1e4)) / 1e4
}
