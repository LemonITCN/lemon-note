package mermaid

import (
	"math"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 时间线（timeline）：title、section、时间段「时间 : 事件 : 事件」，以 : 开头的行是上一个时间段的续行事件。
// 排版同 mermaid：分段横条在最上面，时间段方框排成一行，下面一条带箭头的横线，事件方框在各自时间段下方竖排，
// 用虚线连到时间段。没有分段时每个时间段一种颜色，有分段时同一分段（及其时间段、事件）一种颜色。

type tlPeriod struct {
	text    string
	events  []string
	section int
}

type timeline struct {
	sections []string
	periods  []*tlPeriod
}

func renderTimeline(c *ctx, lines []srcLine) (*scene.Scene, *Error) {
	t := &timeline{}
	section := -1
	for _, l := range lines[1:] {
		s := l.s
		word := strings.ToLower(firstWord(s))
		rest := strings.TrimSpace(s[len(firstWord(s)):])
		switch word {
		case "title":
			if c.title == "" {
				c.title = cleanLabel(rest)
			}
			continue
		case "section":
			t.sections = append(t.sections, cleanLabel(rest))
			section = len(t.sections) - 1
			continue
		case "acctitle", "accdescr":
			continue
		}
		parts := splitColon(s)
		if strings.HasPrefix(s, ":") {
			if len(t.periods) == 0 {
				return nil, &Error{Line: l.no, Message: "续行事件前面没有时间段"}
			}
			p := t.periods[len(t.periods)-1]
			for _, e := range parts[1:] {
				if e = cleanLabel(e); e != "" {
					p.events = append(p.events, e)
				}
			}
			continue
		}
		p := &tlPeriod{text: cleanLabel(parts[0]), section: section}
		if p.text == "" {
			return nil, &Error{Line: l.no, Message: "时间段写法应为 时间 : 事件 : 事件"}
		}
		for _, e := range parts[1:] {
			if e = cleanLabel(e); e != "" {
				p.events = append(p.events, e)
			}
		}
		t.periods = append(t.periods, p)
	}
	if len(t.periods) == 0 {
		return nil, &Error{Line: lines[0].no, Message: "时间线里没有时间段"}
	}
	return t.render(c), nil
}

// splitColon 按冒号切开（引号里的冒号不算）。
func splitColon(s string) []string {
	var out []string
	inQ := false
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQ = !inQ
		case ':':
			if !inQ {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

const (
	tlW    = 150.0 // 方框宽
	tlGap  = 20.0  // 方框间距
	tlPadY = 10.0
)

func (t *timeline) render(c *ctx) *scene.Scene {
	th := c.th
	pl := c.p
	f := scene.Font{Size: 14}
	fe := scene.Font{Size: 13}
	n := len(t.periods)
	box := func(s string, font scene.Font) (string, float64) {
		w := c.wrapText(s, font, tlW-20)
		_, h := c.textBox(w, font)
		return w, math.Max(h+2*tlPadY, 40)
	}
	// 各行高度
	secH := 0.0
	secText := make([]string, len(t.sections))
	for i, s := range t.sections {
		// 分段横条的宽度按它下面的时间段数算
		cnt := 0
		for _, p := range t.periods {
			if p.section == i {
				cnt++
			}
		}
		w := float64(float64(max(cnt, 1))*(tlW+tlGap)) - tlGap
		secText[i] = c.wrapText(s, f, w-20)
		_, h := c.textBox(secText[i], f)
		secH = math.Max(secH, math.Max(h+2*tlPadY, 40))
	}
	perH := 0.0
	perText := make([]string, n)
	evText := make([][]string, n)
	evH := make([][]float64, n)
	for i, p := range t.periods {
		var h float64
		perText[i], h = box(p.text, f)
		perH = math.Max(perH, h)
		for _, e := range p.events {
			tx, eh := box(e, fe)
			evText[i] = append(evText[i], tx)
			evH[i] = append(evH[i], eh)
		}
	}
	// 时间段的横坐标：有分段时没有分段的时间段（出现在第一个 section 之前）照样一格一格排
	xOf := func(i int) float64 { return float64(float64(i) * (tlW + tlGap)) }
	colorIdx := func(i int) int {
		if len(t.sections) > 0 && t.periods[i].section >= 0 {
			return t.periods[i].section
		}
		return i
	}
	b := scene.New(0, 0, "")
	y := 0.0
	if len(t.sections) > 0 {
		for si := range t.sections {
			first, last := -1, -1
			for i, p := range t.periods {
				if p.section == si {
					if first < 0 {
						first = i
					}
					last = i
				}
			}
			if first < 0 {
				continue
			}
			x0 := xOf(first)
			w := xOf(last) + tlW - x0
			fill, tc := pick(pl.Scale, si), pick(pl.ScaleText, si)
			drawTLBox(b, x0, y, w, secH, fill, th.Dark)
			b.Add(&scene.Text{X: x0 + w/2, Y: y + secH/2, S: secText[si], Size: 14, Weight: 700, Color: tc, Anchor: "middle", Baseline: "middle"})
		}
		y += secH + 16
	}
	perY := y
	for i := range t.periods {
		ci := colorIdx(i)
		fill, tc := pick(pl.Scale, ci), pick(pl.ScaleText, ci)
		drawTLBox(b, xOf(i), perY, tlW, perH, fill, th.Dark)
		b.Add(&scene.Text{X: xOf(i) + tlW/2, Y: perY + perH/2, S: perText[i], Size: 14, Weight: 700, Color: tc, Anchor: "middle", Baseline: "middle"})
	}
	axisY := perY + perH + 24
	evTop := axisY + 24
	bottom := axisY + 10
	var front []scene.Item
	for i := range t.periods {
		ci := colorIdx(i)
		fill, tc := pick(pl.Scale, ci), pick(pl.ScaleText, ci)
		cx := xOf(i) + tlW/2
		ey := evTop
		for k, tx := range evText[i] {
			eb := scene.New(0, 0, "")
			drawTLBox(eb, xOf(i), ey, tlW, evH[i][k], fill, th.Dark)
			eb.Add(&scene.Text{X: cx, Y: ey + evH[i][k]/2, S: tx, Size: 13, Color: tc, Anchor: "middle", Baseline: "middle"})
			front = append(front, eb.Items...)
			ey += evH[i][k] + 10
		}
		if len(evText[i]) > 0 {
			b.Add(&scene.Line{X1: cx, Y1: perY + perH, X2: cx, Y2: ey - 10 + 12, Stroke: th.Diagram.Line, SW: 1.5, Dash: []float64{5, 5}})
			bottom = math.Max(bottom, ey-10+12)
		} else {
			b.Add(&scene.Line{X1: cx, Y1: perY + perH, X2: cx, Y2: axisY, Stroke: th.Diagram.Line, SW: 1.5, Dash: []float64{5, 5}})
		}
	}
	right := xOf(n-1) + tlW
	b.Add(&scene.Line{X1: -10, Y1: axisY, X2: right + 16, Y2: axisY, Stroke: th.Diagram.Line, SW: 3})
	drawHead(b, headArrow, pt{right + 30, axisY}, pt{0, axisY}, th.Diagram.Line, th.Bg, 3)
	b.Add(front...)
	g := &scene.Group{Items: b.Items, TX: 10}
	return c.finish([]scene.Item{g}, right+40, bottom, b.Tips)
}

// drawTLBox 时间线的方框：圆角矩形，底边一条深一些的线（同 mermaid 的默认节点）。
func drawTLBox(b *scene.Scene, x, y, w, h float64, fill string, dark bool) {
	r := &scene.Rect{X: x, Y: y, W: w, H: h, R: 5, Fill: fill}
	if !dark && scene.Luminance(fill) > 0.8 {
		r.Stroke = "#bbbbbb" // 白色、浅灰的方框在白底上加一圈细边
	}
	b.Add(r)
	edge := scene.Mix(fill, "#000000", 0.3)
	if dark {
		edge = scene.Mix(fill, "#ffffff", 0.3)
	}
	b.Add(&scene.Line{X1: x + 2, Y1: y + h, X2: x + w - 2, Y2: y + h, Stroke: edge, SW: 2})
}
