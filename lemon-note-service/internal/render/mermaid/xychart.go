package mermaid

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/chart"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// xy 图（xychart-beta）：title、x-axis（类目 [a, b] 或数值 min --> max，可带 "标题"）、y-axis（"标题" min --> max）、
// bar / line（可带 "系列名"，数据 [1, 2, 3]），horizontal 横向。转成 ECharts option 交给 chart 包排版（700×500）。
//
// 桑基图（sankey-beta）：每行 CSV「来源,去向,数值」（字段可加双引号，双引号里的 "" 是一个引号），同样交给 chart 包（600×400）。

type xySeries struct {
	kind, name string
	data       []float64
}

// splitList 解析 [a, "b, c", 3] 这样的列表。
func splitList(s string) ([]string, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		return nil, false
	}
	return splitCSV(s[1 : len(s)-1]), true
}

// splitCSV 按逗号切开，双引号里的逗号不算，"" 是转义的引号；每项去掉首尾空白与外层引号。
func splitCSV(s string) []string {
	var out []string
	var cur strings.Builder
	inQ := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == '"' && inQ && i+1 < len(s) && s[i+1] == '"':
			cur.WriteByte('"')
			i++
		case ch == '"':
			inQ = !inQ
		case ch == ',' && !inQ:
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(ch)
		}
	}
	last := strings.TrimSpace(cur.String())
	if last != "" || len(out) > 0 {
		out = append(out, last)
	}
	return out
}

// leadingTitle 取开头的 "标题"（或不带引号、到 [ 或数字范围之前的文字），返回标题与剩下的部分。
func leadingTitle(s string) (string, string) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, `"`) {
		if e := strings.IndexByte(s[1:], '"'); e >= 0 {
			return s[1 : 1+e], strings.TrimSpace(s[e+2:])
		}
	}
	if strings.HasPrefix(s, "[") {
		return "", s
	}
	if _, _, ok := parseRange(s); ok {
		return "", s
	}
	if i := strings.IndexByte(s, '['); i > 0 {
		return strings.TrimSpace(s[:i]), s[i:]
	}
	// 「标题 1 --> 10」
	if i := strings.Index(s, "-->"); i > 0 {
		head := strings.TrimSpace(s[:i])
		if k := strings.LastIndexAny(head, " \t"); k > 0 {
			return strings.TrimSpace(head[:k]), strings.TrimSpace(head[k:]) + " " + s[i:]
		}
	}
	return s, ""
}

func parseRange(s string) (float64, float64, bool) {
	a, b, ok := strings.Cut(s, "-->")
	if !ok {
		return 0, 0, false
	}
	x, e1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
	y, e2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
	if e1 != nil || e2 != nil {
		return 0, 0, false
	}
	return x, y, true
}

func renderXYChart(c *ctx, lines []srcLine) (*scene.Scene, *Error) {
	horizontal := strings.Contains(strings.ToLower(lines[0].s), "horizontal")
	var cats []string
	xTitle, yTitle := "", ""
	var xMin, xMax, yMin, yMax float64
	xRange, yRange := false, false
	var series []xySeries
	for _, l := range lines[1:] {
		s := l.s
		word := strings.ToLower(firstWord(s))
		rest := strings.TrimSpace(s[len(firstWord(s)):])
		switch word {
		case "title":
			if c.title == "" {
				c.title = cleanLabel(rest)
			}
		case "x-axis":
			t, r := leadingTitle(rest)
			xTitle = cleanLabel(t)
			if r == "" {
				continue
			}
			if list, ok := splitList(r); ok {
				cats = nil
				for _, it := range list {
					cats = append(cats, cleanLabel(it))
				}
			} else if a, b, ok := parseRange(r); ok {
				xMin, xMax, xRange = a, b, true
			} else {
				return nil, &Error{Line: l.no, Message: "x-axis 写法应为 [类目, 类目] 或 最小值 --> 最大值"}
			}
		case "y-axis":
			t, r := leadingTitle(rest)
			yTitle = cleanLabel(t)
			if r == "" {
				continue
			}
			a, b, ok := parseRange(r)
			if !ok {
				return nil, &Error{Line: l.no, Message: "y-axis 写法应为 \"标题\" 最小值 --> 最大值"}
			}
			yMin, yMax, yRange = a, b, true
		case "bar", "line":
			name, r := leadingTitle(rest)
			list, ok := splitList(r)
			if !ok {
				return nil, &Error{Line: l.no, Message: word + " 的数据应写成 [1, 2, 3]"}
			}
			sr := xySeries{kind: word, name: cleanLabel(name)}
			for _, it := range list {
				v, err := strconv.ParseFloat(it, 64)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
					return nil, &Error{Line: l.no, Message: "数据不是数字：" + it}
				}
				sr.data = append(sr.data, v)
			}
			series = append(series, sr)
		case "acctitle", "accdescr":
		default:
			return nil, &Error{Line: l.no, Message: "无法识别：" + s}
		}
	}
	if len(series) == 0 {
		return nil, &Error{Line: lines[0].no, Message: "xy 图里没有 bar 或 line 数据"}
	}
	n := 0
	for _, sr := range series {
		n = max(n, len(sr.data))
	}
	if len(cats) == 0 {
		// 没给类目：数值范围均分，或按序号
		for i := 0; i < n; i++ {
			v := float64(i + 1)
			if xRange && n > 1 {
				v = xMin + float64((xMax-xMin)*float64(i))/float64(n-1)
			}
			cats = append(cats, fmtNum(math.Round(float64(v*100))/100))
		}
	}
	catAxis := map[string]any{"type": "category", "data": cats}
	valAxis := map[string]any{"type": "value", "splitLine": map[string]any{"show": false}}
	// 坐标轴标题放在刻度文字外侧：竖着的轴按刻度文字的最大宽度留距离
	catGap, valGap := 30.0, 50.0
	if horizontal {
		lw := 0.0
		for _, s := range cats {
			lw = math.Max(lw, c.th.M.Width(s, scene.Font{Size: 12}))
		}
		catGap, valGap = lw+16, 30
		catAxis["inverse"] = true // 横向时第一个类目在最上面（同 mermaid）
	}
	if xTitle != "" {
		catAxis["name"], catAxis["nameLocation"], catAxis["nameGap"] = xTitle, "middle", catGap
	}
	if yTitle != "" {
		valAxis["name"], valAxis["nameLocation"], valAxis["nameGap"] = yTitle, "middle", valGap
	}
	left := 70.0
	if horizontal {
		left = catGap + 30
	}
	if yRange {
		valAxis["min"], valAxis["max"] = math.Min(yMin, yMax), math.Max(yMin, yMax)
	}
	var ser []any
	for i, sr := range series {
		o := map[string]any{"type": sr.kind, "data": sr.data, "name": sr.name}
		col := pick(xyColors(c), i)
		o["itemStyle"] = map[string]any{"color": col}
		if sr.kind == "line" {
			o["lineStyle"] = map[string]any{"width": 2, "color": col}
			o["symbol"] = "none"
		}
		ser = append(ser, o)
	}
	opt := map[string]any{"series": ser, "grid": map[string]any{"left": left, "right": 30, "top": 30, "bottom": 50}, "tooltip": map[string]any{"trigger": "axis"}}
	if horizontal {
		opt["xAxis"], opt["yAxis"] = valAxis, catAxis
	} else {
		opt["xAxis"], opt["yAxis"] = catAxis, valAxis
	}
	if c.title != "" {
		opt["title"] = map[string]any{"text": c.title, "left": "center"}
		opt["grid"] = map[string]any{"left": left, "right": 30, "top": 56, "bottom": 50}
	}
	return chartScene(c, opt, 700, 500, lines[0].no)
}

// xyColors xy 图的系列色：浅色取 mermaid neutral 的 plotColorPalette（第一个 #EEE 在白底上看不见，跳过），深色取 dark 的。
func xyColors(c *ctx) []string {
	if c.th.Dark {
		return []string{"#3498db", "#2ecc71", "#e74c3c", "#f1c40f", "#bdc3c7", "#ffffff", "#34495e", "#9b59b6", "#1abc9c", "#e67e22"}
	}
	return []string{"#6bb8e4", "#8acb88", "#c7acd6", "#e8dcc2", "#ffb2a8", "#fff380", "#7e8d91", "#ffd8b1", "#faf3e0"}
}

// chartScene 用 chart 包排版 ECharts option，背景透明。
func chartScene(c *ctx, opt map[string]any, w, h float64, no int) (*scene.Scene, *Error) {
	if c.maxW > 0 && w > c.maxW {
		h = float64(h*c.maxW) / w
		w = c.maxW
	}
	raw, err := json.Marshal(opt)
	if err != nil {
		return nil, &Error{Line: no, Message: "数据无法转换：" + err.Error()}
	}
	ch, err := chart.Prepare(raw)
	if err != nil {
		return nil, &Error{Line: no, Message: "数据无法转换：" + err.Error()}
	}
	sc := ch.Render(w, h, c.th, chart.State{}, nil)
	sc.Bg = ""
	return sc, nil
}

func renderSankey(c *ctx, lines []srcLine) (*scene.Scene, *Error) {
	type lk struct {
		s, t string
		v    float64
	}
	var links []lk
	seen := map[string]bool{}
	var nodes []any
	for _, l := range lines[1:] {
		f := splitCSV(l.s)
		if len(f) != 3 {
			return nil, &Error{Line: l.no, Message: "每行应是 来源,去向,数值 三列"}
		}
		v, err := strconv.ParseFloat(f[2], 64)
		if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, &Error{Line: l.no, Message: "数值不对：" + f[2]}
		}
		if f[0] == "" || f[1] == "" {
			return nil, &Error{Line: l.no, Message: "来源和去向不能为空"}
		}
		if f[0] == f[1] {
			return nil, &Error{Line: l.no, Message: "来源和去向不能相同：" + f[0]}
		}
		links = append(links, lk{f[0], f[1], v})
		for _, n := range []string{f[0], f[1]} {
			if !seen[n] {
				seen[n] = true
				nodes = append(nodes, map[string]any{"name": n})
			}
		}
	}
	if len(links) == 0 {
		return nil, &Error{Line: lines[0].no, Message: "桑基图里没有数据"}
	}
	var ls []any
	for _, l := range links {
		ls = append(ls, map[string]any{"source": l.s, "target": l.t, "value": l.v})
	}
	// 节点配色同 mermaid（d3 schemeTableau10），连线按两端节点颜色渐变
	opt := map[string]any{
		"color": []string{"#4e79a7", "#f28e2c", "#e15759", "#76b7b2", "#59a14f", "#edc949", "#af7aa1", "#ff9da7", "#9c755f", "#bab0ab"},
		"series": []any{map[string]any{
			"type": "sankey", "data": nodes, "links": ls, "nodeWidth": 10, "nodeGap": 10,
			"lineStyle": map[string]any{"color": "gradient", "opacity": 0.5, "curveness": 0.5},
			"label":     map[string]any{"color": c.th.Diagram.NodeText},
		}},
		"tooltip": map[string]any{"trigger": "item"},
	}
	if c.title != "" {
		opt["title"] = map[string]any{"text": c.title, "left": "center"}
	}
	return chartScene(c, opt, 600, 400, lines[0].no)
}
