package mermaid

import (
	"math"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 用户旅程（journey）：title、section、任务「名称: 分数: 参与者, 参与者」。
// 排版同 mermaid：左侧参与者图例；分段横条在上，任务方框排成一行（宽 150、间距 50），
// 每个任务往下一条虚线，表情脸按分数落在 5（最高）到 1（最低）五档上；分段与任务之间有一条带箭头的粗横线。

type jTask struct {
	name    string
	score   float64
	people  []string
	section int
	no      int
}

type journey struct {
	sections []string
	tasks    []*jTask
	actors   []string
}

func renderJourney(c *ctx, lines []srcLine) (*scene.Scene, *Error) {
	j := &journey{}
	section := -1
	seen := map[string]bool{}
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
			j.sections = append(j.sections, cleanLabel(rest))
			section = len(j.sections) - 1
			continue
		case "acctitle", "accdescr":
			continue
		}
		name, meta, ok := strings.Cut(s, ":")
		if !ok || strings.TrimSpace(name) == "" {
			return nil, &Error{Line: l.no, Message: "任务写法应为 名称: 分数: 参与者"}
		}
		scoreS, people, _ := strings.Cut(meta, ":")
		scoreS = strings.TrimSpace(scoreS)
		v, err := strconv.ParseFloat(scoreS, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, &Error{Line: l.no, Message: "分数应是 1 到 5 的数字：" + scoreS}
		}
		t := &jTask{name: cleanLabel(name), score: v, no: l.no}
		for _, p := range strings.Split(people, ",") {
			if p = strings.TrimSpace(p); p != "" {
				t.people = append(t.people, p)
				if !seen[p] {
					seen[p] = true
					j.actors = append(j.actors, p)
				}
			}
		}
		if section < 0 {
			j.sections = append(j.sections, "")
			section = 0
		}
		t.section = section
		j.tasks = append(j.tasks, t)
	}
	if len(j.tasks) == 0 {
		return nil, &Error{Line: lines[0].no, Message: "旅程图里没有任务"}
	}
	return j.render(c), nil
}

const (
	jTaskW   = 150.0
	jTaskGap = 50.0
	jBoxH    = 50.0
)

func (j *journey) render(c *ctx) *scene.Scene {
	th := c.th
	m := th.M
	pl := c.p
	d := th.Diagram
	fl := scene.Font{Size: 14}
	// 参与者图例
	legendW := 0.0
	for _, a := range j.actors {
		legendW = math.Max(legendW, m.Width(a, fl))
	}
	left := 0.0
	if len(j.actors) > 0 {
		left = 24 + legendW + 40
	}
	b := scene.New(0, 0, "")
	actorColor := map[string]string{}
	for i, a := range j.actors {
		col := pick(pl.Actor, i)
		actorColor[a] = col
		y := 16 + float64(float64(i)*24)
		b.Add(&scene.Circle{CX: 8, CY: y, R: 7, Fill: col, Stroke: "#000000", SW: 1})
		b.Add(text(24, y, a, 14, d.NodeText, "start", "middle", false))
	}
	secY := 0.0
	taskY := secY + jBoxH + 10
	axisY := secY + 150
	faceTop := secY + 250 // 5 分的脸心
	lineEnd := faceTop + 4*30 + 30
	n := len(j.tasks)
	xOf := func(i int) float64 { return left + float64(float64(i)*(jTaskW+jTaskGap)) }
	right := xOf(n-1) + jTaskW
	// 箭头横线（在虚线之下）
	b.Add(&scene.Line{X1: left, Y1: axisY, X2: right + 20, Y2: axisY, Stroke: pl.Axis, SW: 4})
	drawHead(b, headArrow, pt{right + 34, axisY}, pt{left, axisY}, pl.Axis, th.Bg, 4)
	// 分段
	for i := 0; i < n; {
		k := i
		for k < n && j.tasks[k].section == j.tasks[i].section {
			k++
		}
		si := j.tasks[i].section
		x0 := xOf(i)
		w := xOf(k-1) + jTaskW - x0
		fill := pick(pl.JourneyFill, si)
		b.Add(&scene.Rect{X: x0, Y: secY, W: w, H: jBoxH, R: 3, Fill: fill, Stroke: d.NodeStroke, SW: 1})
		if s := j.sections[si]; s != "" {
			label := c.wrapText(s, fl, w-12)
			b.Add(&scene.Text{X: x0 + w/2, Y: secY + jBoxH/2, S: label, Size: 14, Color: d.NodeText, Anchor: "middle", Baseline: "middle", MaxW: w - 8})
		}
		i = k
	}
	// 任务
	for i, t := range j.tasks {
		x0 := xOf(i)
		cx := x0 + jTaskW/2
		score := clampF(t.score, 1, 5)
		fy := faceTop + float64((5-score)*30)
		b.Add(&scene.Line{X1: cx, Y1: taskY + jBoxH, X2: cx, Y2: lineEnd, Stroke: "#666666", SW: 1, Dash: []float64{4, 2}})
		rows := []scene.TipRow{{Label: "分数", Value: strconv.FormatFloat(t.score, 'f', -1, 64)}}
		if len(t.people) > 0 {
			rows = append(rows, scene.TipRow{Label: "参与者", Value: strings.Join(t.people, "、")})
		}
		tip := b.AddTip(scene.Tip{Title: t.name, Rows: rows})
		drawFace(b, cx, fy, score, pl)
		fill := pick(pl.JourneyFill, t.section)
		b.Add(&scene.Rect{Base: scene.Base{Tip: tip}, X: x0, Y: taskY, W: jTaskW, H: jBoxH, R: 3, Fill: fill, Stroke: d.NodeStroke, SW: 1})
		label := c.wrapText(t.name, fl, jTaskW-16)
		b.Add(&scene.Text{X: cx, Y: taskY + jBoxH/2, S: label, Size: 14, Color: d.NodeText, Anchor: "middle", Baseline: "middle", MaxW: jTaskW - 8})
		px := x0 + 14
		for _, p := range t.people {
			b.Add(&scene.Circle{CX: px, CY: taskY, R: 7, Fill: actorColor[p], Stroke: "#000000", SW: 1})
			px += 10
		}
	}
	h := math.Max(lineEnd, 16+float64(float64(len(j.actors))*24))
	return c.finish(b.Items, right+40, h+4, b.Tips)
}

// drawFace 画表情脸：分数大于 3 笑脸、小于 3 哭脸、等于 3 平嘴（同 mermaid）。
func drawFace(b *scene.Scene, cx, cy, score float64, pl *palette) {
	const r = 15.0
	b.Add(&scene.Circle{CX: cx, CY: cy, R: r, Fill: pl.FaceFill, Stroke: pl.FaceStroke, SW: 2})
	b.Add(&scene.Circle{CX: cx - r/3, CY: cy - r/3, R: 1.5, Fill: "#666666", Stroke: "#666666", SW: 2})
	b.Add(&scene.Circle{CX: cx + r/3, CY: cy - r/3, R: 1.5, Fill: "#666666", Stroke: "#666666", SW: 2})
	mr := r / 2.1
	switch {
	case score > 3:
		b.Add(&scene.Path{D: scene.P().Arc(cx, cy+2, mr, 0, math.Pi, true).D, Stroke: "#666666", SW: 1.5, Cap: "round"})
	case score < 3:
		b.Add(&scene.Path{D: scene.P().Arc(cx, cy+7+float64(mr*0.15), mr, math.Pi, 2*math.Pi, true).D, Stroke: "#666666", SW: 1.5, Cap: "round"})
	default:
		b.Add(&scene.Line{X1: cx - 5, Y1: cy + 7, X2: cx + 5, Y2: cy + 7, Stroke: "#666666", SW: 1.5, Cap: "round"})
	}
}
