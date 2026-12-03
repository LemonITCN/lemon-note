package graphviz

import (
	"math"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// HTML 标签（Graphviz 的 HTML-like label）：文字部分支持 <br/>、<b>、<i>、<u>、<s>、<o>、<font>、<sub>、<sup>；
// 表格支持 <table>、<tr>、<td>（colspan、rowspan、bgcolor、color、border、cellborder、cellspacing、cellpadding、
// align、valign、port、width、height、fixedsize、style=rounded）、<hr/>、<vr/> 简化为分隔线。<img> 忽略。

type hnode struct {
	tag  string // 小写标签名；空 = 文字
	attr map[string]string
	kids []*hnode
	text string
}

var htmlEntities = map[string]string{
	"amp": "&", "lt": "<", "gt": ">", "quot": `"`, "apos": "'", "nbsp": " ", "copy": "©", "reg": "®",
	"deg": "°", "plusmn": "±", "times": "×", "divide": "÷", "middot": "·", "hellip": "…", "mdash": "—", "ndash": "–",
	"larr": "←", "rarr": "→", "uarr": "↑", "darr": "↓", "harr": "↔", "lArr": "⇐", "rArr": "⇒", "hArr": "⇔",
	"alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "epsilon": "ε", "lambda": "λ", "mu": "μ", "pi": "π",
	"sigma": "σ", "omega": "ω", "Delta": "Δ", "Sigma": "Σ", "Omega": "Ω", "infin": "∞", "ne": "≠", "le": "≤", "ge": "≥",
	"bull": "•", "laquo": "«", "raquo": "»", "euro": "€", "yen": "¥", "pound": "£", "sect": "§", "para": "¶",
}

func decodeEntities(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '&' {
			b.WriteByte(s[i])
			continue
		}
		j := strings.IndexByte(s[i:], ';')
		if j < 2 || j > 10 {
			b.WriteByte('&')
			continue
		}
		name := s[i+1 : i+j]
		if name[0] == '#' {
			var n int64
			var err error
			if len(name) > 1 && (name[1] == 'x' || name[1] == 'X') {
				n, err = strconv.ParseInt(name[2:], 16, 32)
			} else {
				n, err = strconv.ParseInt(name[1:], 10, 32)
			}
			if err == nil && n > 0 && n < 0x110000 {
				b.WriteRune(rune(n))
				i += j
				continue
			}
		} else if v, ok := htmlEntities[name]; ok {
			b.WriteString(v)
			i += j
			continue
		}
		b.WriteByte('&')
	}
	return b.String()
}

// parseHTML 宽松地解析 HTML 标签：不合法的嵌套按就近闭合处理，不报错。
func parseHTML(s string) *hnode {
	root := &hnode{tag: "#root"}
	stack := []*hnode{root}
	top := func() *hnode { return stack[len(stack)-1] }
	i := 0
	for i < len(s) {
		if s[i] != '<' {
			j := strings.IndexByte(s[i:], '<')
			if j < 0 {
				j = len(s) - i
			}
			t := s[i : i+j]
			top().kids = append(top().kids, &hnode{text: decodeEntities(t)})
			i += j
			continue
		}
		// 注释
		if strings.HasPrefix(s[i:], "<!--") {
			j := strings.Index(s[i+4:], "-->")
			if j < 0 {
				break
			}
			i += 4 + j + 3
			continue
		}
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			top().kids = append(top().kids, &hnode{text: decodeEntities(s[i:])})
			break
		}
		raw := s[i+1 : i+j]
		i += j + 1
		if strings.HasPrefix(raw, "/") {
			name := strings.ToLower(strings.TrimSpace(raw[1:]))
			for k := len(stack) - 1; k > 0; k-- {
				if stack[k].tag == name {
					stack = stack[:k]
					break
				}
			}
			continue
		}
		selfClose := strings.HasSuffix(raw, "/")
		raw = strings.TrimSuffix(raw, "/")
		name, attr := parseTag(raw)
		if name == "" {
			continue
		}
		n := &hnode{tag: name, attr: attr}
		top().kids = append(top().kids, n)
		switch name {
		case "br", "hr", "vr", "img":
			selfClose = true
		}
		if !selfClose {
			stack = append(stack, n)
		}
	}
	return root
}

func parseTag(raw string) (string, map[string]string) {
	raw = strings.TrimSpace(raw)
	k := 0
	for k < len(raw) && raw[k] != ' ' && raw[k] != '\t' && raw[k] != '\n' && raw[k] != '\r' {
		k++
	}
	name := strings.ToLower(raw[:k])
	attr := map[string]string{}
	rest := raw[k:]
	for {
		rest = strings.TrimLeft(rest, " \t\r\n")
		if rest == "" {
			break
		}
		e := strings.IndexAny(rest, "= \t\r\n")
		if e < 0 {
			attr[strings.ToLower(rest)] = ""
			break
		}
		key := strings.ToLower(rest[:e])
		rest = strings.TrimLeft(rest[e:], " \t\r\n")
		if !strings.HasPrefix(rest, "=") {
			attr[key] = ""
			continue
		}
		rest = strings.TrimLeft(rest[1:], " \t\r\n")
		if rest == "" {
			attr[key] = ""
			break
		}
		var val string
		if q := rest[0]; q == '"' || q == '\'' {
			end := strings.IndexByte(rest[1:], q)
			if end < 0 {
				val, rest = rest[1:], ""
			} else {
				val, rest = rest[1:1+end], rest[2+end:]
			}
		} else {
			end := strings.IndexAny(rest, " \t\r\n")
			if end < 0 {
				end = len(rest)
			}
			val, rest = rest[:end], rest[end:]
		}
		attr[key] = decodeEntities(val)
	}
	return name, attr
}

// ---------- 排版 ----------

// hlabel 是 HTML 标签的排版结果：文字或表格。
type hlabel struct {
	text  *textBlock
	table *htable
	w, h  float64
}

type htable struct {
	rows                      [][]*hcell
	border, cellborder        float64
	spacing, padding          float64
	bg, color                 string
	rounded                   bool
	port                      string
	fixedW, fixedH            float64
	ncol, nrow                int
	colW, rowH                []float64
	w, h                      float64
	hasCellBorder, hasCellPad bool
	hrRows, vrCols            map[int]bool // 行前 / 列前有分隔线
}

type hcell struct {
	content          *hlabel
	colspan, rowspan int
	r, c             int
	bg, color        string
	border           float64
	padding          float64
	align, valign    string
	balign           string
	port             string
	fixedW, fixedH   float64
	fixed            bool
	minW, minH       float64
	x, y, w, h       float64 // 排版后（相对表格左上角）
}

type htmlBuilder struct {
	m        *scene.Metrics
	base     fontSpec
	colorFor func(string) string
}

// buildHTML 把 HTML 标签排成 hlabel。
func (hb *htmlBuilder) build(root *hnode) *hlabel {
	// 根下面（忽略空白文字与 font/b/i 等包装）只有一个 table 时按表格排
	if t, f := hb.findTable(root, hb.base); t != nil {
		return hb.tableLabel(t, f)
	}
	tb := hb.text(root.kids, hb.base)
	tb.measure(hb.m)
	return &hlabel{text: tb, w: tb.w, h: tb.h}
}

func (hb *htmlBuilder) findTable(n *hnode, f fontSpec) (*hnode, fontSpec) {
	var found *hnode
	var ff fontSpec
	count := 0
	for _, k := range n.kids {
		if k.tag == "" {
			if strings.TrimSpace(k.text) != "" {
				return nil, f
			}
			continue
		}
		count++
		switch k.tag {
		case "table":
			found, ff = k, f
		case "font", "b", "i", "u", "s", "o", "sub", "sup":
			t, f2 := hb.findTable(k, hb.style(k, f))
			if t == nil {
				return nil, f
			}
			found, ff = t, f2
		default:
			return nil, f
		}
	}
	if count != 1 {
		return nil, f
	}
	return found, ff
}

// style 按标签更新字体。
func (hb *htmlBuilder) style(n *hnode, f fontSpec) fontSpec {
	switch n.tag {
	case "b":
		f.bold = true
	case "i":
		f.italic = true
	case "u":
		f.under = true
	case "s":
		f.strike = true
	case "o":
		f.over = true
	case "sub", "sup":
		f.size = math.Max(6, f.size*0.7)
	case "font":
		if v, ok := n.attr["point-size"]; ok {
			if s := num(v, 0); s > 0 && s < 400 {
				f.size = s
			}
		}
		if v, ok := n.attr["color"]; ok {
			if c := hb.colorFor(v); c != "" {
				f.color = c
			}
		}
		if v, ok := n.attr["face"]; ok {
			applyFace(&f, v)
		}
	}
	return f
}

// applyFace 按字体名判断等宽、粗体、斜体。
func applyFace(f *fontSpec, face string) {
	l := strings.ToLower(face)
	if strings.Contains(l, "courier") || strings.Contains(l, "mono") || strings.Contains(l, "consolas") ||
		strings.Contains(l, "menlo") || strings.Contains(l, "monaco") || strings.Contains(l, "code") {
		f.mono = true
	}
	if strings.Contains(l, "bold") {
		f.bold = true
	}
	if strings.Contains(l, "italic") || strings.Contains(l, "oblique") {
		f.italic = true
	}
}

// text 把行内内容排成多行文字（空白折叠，<br/> 换行）。
func (hb *htmlBuilder) text(kids []*hnode, f fontSpec) *textBlock {
	tb := &textBlock{}
	cur := tline{just: 'n'}
	var walk func(ns []*hnode, f fontSpec)
	addText := func(s string, f fontSpec) {
		// 折叠空白（HTML 标签里换行与连续空格当一个空格）
		var b strings.Builder
		sp := false
		for _, r := range s {
			if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
				if !sp {
					b.WriteByte(' ')
				}
				sp = true
				continue
			}
			sp = false
			b.WriteRune(r)
		}
		t := b.String()
		if t == "" {
			return
		}
		if n := len(cur.spans); n > 0 && cur.spans[n-1].f == f {
			cur.spans[n-1].s += t
			return
		}
		cur.spans = append(cur.spans, span{s: t, f: f})
	}
	endLine := func(just byte) {
		// 去掉行首行尾的空格
		if n := len(cur.spans); n > 0 {
			cur.spans[0].s = strings.TrimLeft(cur.spans[0].s, " ")
			cur.spans[n-1].s = strings.TrimRight(cur.spans[n-1].s, " ")
		}
		if len(cur.spans) == 0 {
			cur.spans = []span{{s: "", f: f}}
		}
		cur.just = just
		tb.lines = append(tb.lines, cur)
		cur = tline{just: 'n'}
	}
	walk = func(ns []*hnode, f fontSpec) {
		for _, n := range ns {
			switch n.tag {
			case "":
				addText(n.text, f)
			case "br":
				j := byte('n')
				switch strings.ToLower(n.attr["align"]) {
				case "left":
					j = 'l'
				case "right":
					j = 'r'
				}
				endLine(j)
			case "table", "img", "hr", "vr":
				// 文字里夹表格：只取表格里的文字
				if n.tag == "table" {
					walk(n.kids, f)
				}
			case "tr":
				walk(n.kids, f)
				endLine('n')
			case "td":
				walk(n.kids, f)
				addText(" ", f)
			default:
				walk(n.kids, hb.style(n, f))
			}
		}
	}
	walk(kids, f)
	if len(cur.spans) > 0 || len(tb.lines) == 0 {
		endLine('n')
	}
	return tb
}

func attrNum(a map[string]string, k string, def float64) float64 {
	if v, ok := a[k]; ok {
		return num(v, def)
	}
	return def
}

func (hb *htmlBuilder) tableLabel(n *hnode, f fontSpec) *hlabel {
	t := hb.table(n, f)
	return &hlabel{table: t, w: t.w, h: t.h}
}

func (hb *htmlBuilder) table(n *hnode, f fontSpec) *htable {
	t := &htable{border: 1, spacing: 2, padding: 2, hrRows: map[int]bool{}, vrCols: map[int]bool{}}
	a := n.attr
	t.border = attrNum(a, "border", 1)
	if _, ok := a["cellborder"]; ok {
		t.cellborder = attrNum(a, "cellborder", 1)
		t.hasCellBorder = true
	} else {
		t.cellborder = t.border
	}
	t.spacing = attrNum(a, "cellspacing", 2)
	if _, ok := a["cellpadding"]; ok {
		t.padding = attrNum(a, "cellpadding", 2)
		t.hasCellPad = true
	}
	if v, ok := a["bgcolor"]; ok {
		t.bg = hb.colorFor(v)
	}
	if v, ok := a["color"]; ok {
		t.color = hb.colorFor(v)
	}
	t.rounded = strings.Contains(strings.ToLower(a["style"]), "rounded")
	t.port = a["port"]
	if isTrue(a["fixedsize"]) {
		t.fixedW, t.fixedH = attrNum(a, "width", 0), attrNum(a, "height", 0)
	} else {
		t.fixedW, t.fixedH = attrNum(a, "width", 0), attrNum(a, "height", 0)
	}
	// 行与单元格（rowspan 占位）
	occupied := map[[2]int]bool{}
	r := 0
	for _, k := range n.kids {
		switch k.tag {
		case "hr":
			t.hrRows[r] = true
			continue
		case "tr":
		default:
			continue
		}
		var row []*hcell
		c := 0
		for _, d := range k.kids {
			if d.tag == "vr" {
				t.vrCols[c] = true
				continue
			}
			if d.tag != "td" && d.tag != "th" {
				continue
			}
			for occupied[[2]int{r, c}] {
				c++
			}
			cell := hb.cell(d, f, t)
			cell.r, cell.c = r, c
			for dr := 0; dr < cell.rowspan; dr++ {
				for dc := 0; dc < cell.colspan; dc++ {
					occupied[[2]int{r + dr, c + dc}] = true
				}
			}
			c += cell.colspan
			t.ncol = max(t.ncol, c)
			row = append(row, cell)
		}
		t.rows = append(t.rows, row)
		r++
	}
	t.nrow = len(t.rows)
	for _, row := range t.rows {
		for _, cell := range row {
			t.nrow = max(t.nrow, cell.r+cell.rowspan)
		}
	}
	hb.sizeTable(t)
	return t
}

func (hb *htmlBuilder) cell(d *hnode, f fontSpec, t *htable) *hcell {
	a := d.attr
	cell := &hcell{colspan: 1, rowspan: 1, border: t.cellborder, padding: t.padding}
	if v := int(attrNum(a, "colspan", 1)); v > 1 && v < 1000 {
		cell.colspan = v
	}
	if v := int(attrNum(a, "rowspan", 1)); v > 1 && v < 1000 {
		cell.rowspan = v
	}
	if _, ok := a["border"]; ok {
		cell.border = attrNum(a, "border", cell.border)
	}
	if _, ok := a["cellpadding"]; ok {
		cell.padding = attrNum(a, "cellpadding", cell.padding)
	}
	if v, ok := a["bgcolor"]; ok {
		cell.bg = hb.colorFor(v)
	}
	if v, ok := a["color"]; ok {
		cell.color = hb.colorFor(v)
	} else {
		cell.color = t.color
	}
	cell.align = strings.ToLower(a["align"])
	cell.valign = strings.ToLower(a["valign"])
	cell.balign = strings.ToLower(a["balign"])
	cell.port = a["port"]
	cell.fixedW, cell.fixedH = attrNum(a, "width", 0), attrNum(a, "height", 0)
	cell.fixed = isTrue(a["fixedsize"])
	if d.tag == "th" {
		f.bold = true
	}
	if tbl, ff := hb.findTable(d, f); tbl != nil {
		cell.content = hb.tableLabel(tbl, ff)
	} else {
		tb := hb.text(d.kids, f)
		if cell.balign == "left" || cell.balign == "right" {
			for i := range tb.lines {
				if tb.lines[i].just == 'n' {
					tb.lines[i].just = cell.balign[0]
				}
			}
		}
		tb.measure(hb.m)
		cell.content = &hlabel{text: tb, w: tb.w, h: tb.h}
	}
	cell.minW = cell.content.w + 2*cell.padding + 2*cell.border
	cell.minH = cell.content.h + 2*cell.padding + 2*cell.border
	if cell.fixed {
		if cell.fixedW > 0 {
			cell.minW = cell.fixedW
		}
		if cell.fixedH > 0 {
			cell.minH = cell.fixedH
		}
	} else {
		cell.minW = math.Max(cell.minW, cell.fixedW)
		cell.minH = math.Max(cell.minH, cell.fixedH)
	}
	return cell
}

// sizeTable 求列宽行高：先按单格的单元格定最小值，跨格的再把不够的部分平均摊到所跨的列（行）上。
func (hb *htmlBuilder) sizeTable(t *htable) {
	t.colW = make([]float64, t.ncol)
	t.rowH = make([]float64, t.nrow)
	var cells []*hcell
	for _, row := range t.rows {
		cells = append(cells, row...)
	}
	for pass := 0; pass < 2; pass++ {
		for _, c := range cells {
			if (pass == 0) != (c.colspan == 1) {
				continue
			}
			have := float64(c.colspan-1) * t.spacing
			for k := c.c; k < c.c+c.colspan && k < t.ncol; k++ {
				have += t.colW[k]
			}
			if need := c.minW - have; need > 0 {
				for k := c.c; k < c.c+c.colspan && k < t.ncol; k++ {
					t.colW[k] += need / float64(c.colspan)
				}
			}
		}
		for _, c := range cells {
			if (pass == 0) != (c.rowspan == 1) {
				continue
			}
			have := float64(c.rowspan-1) * t.spacing
			for k := c.r; k < c.r+c.rowspan && k < t.nrow; k++ {
				have += t.rowH[k]
			}
			if need := c.minH - have; need > 0 {
				for k := c.r; k < c.r+c.rowspan && k < t.nrow; k++ {
					t.rowH[k] += need / float64(c.rowspan)
				}
			}
		}
	}
	w := 2*t.border + float64(t.ncol+1)*t.spacing
	for _, v := range t.colW {
		w += v
	}
	h := 2*t.border + float64(t.nrow+1)*t.spacing
	for _, v := range t.rowH {
		h += v
	}
	if t.ncol == 0 {
		w = 2*t.border + 2*t.spacing
	}
	if t.nrow == 0 {
		h = 2*t.border + 2*t.spacing
	}
	// 表格指定了更大的宽高时平均分给各列（行）
	if t.fixedW > w && t.ncol > 0 {
		d := (t.fixedW - w) / float64(t.ncol)
		for i := range t.colW {
			t.colW[i] += d
		}
		w = t.fixedW
	}
	if t.fixedH > h && t.nrow > 0 {
		d := (t.fixedH - h) / float64(t.nrow)
		for i := range t.rowH {
			t.rowH[i] += d
		}
		h = t.fixedH
	}
	t.w, t.h = w, h
	// 单元格位置
	colX := make([]float64, t.ncol+1)
	x := t.border + t.spacing
	for i := 0; i < t.ncol; i++ {
		colX[i] = x
		x += t.colW[i] + t.spacing
	}
	colX[t.ncol] = x
	rowY := make([]float64, t.nrow+1)
	y := t.border + t.spacing
	for i := 0; i < t.nrow; i++ {
		rowY[i] = y
		y += t.rowH[i] + t.spacing
	}
	rowY[t.nrow] = y
	for _, c := range cells {
		ce := min(c.c+c.colspan, t.ncol)
		re := min(c.r+c.rowspan, t.nrow)
		c.x, c.y = colX[c.c], rowY[c.r]
		c.w = colX[ce] - t.spacing - c.x
		c.h = rowY[re] - t.spacing - c.y
	}
}

// htmlPorts 收集表格与单元格的端口（相对标签左上角）。
func htmlPorts(l *hlabel, ox, oy float64, out map[string][4]float64) {
	if l == nil || l.table == nil {
		return
	}
	t := l.table
	if t.port != "" {
		if _, dup := out[t.port]; !dup {
			out[t.port] = [4]float64{ox, oy, t.w, t.h}
		}
	}
	for _, row := range t.rows {
		for _, c := range row {
			if c.port != "" {
				if _, dup := out[c.port]; !dup {
					out[c.port] = [4]float64{ox + c.x, oy + c.y, c.w, c.h}
				}
			}
			if c.content != nil && c.content.table != nil {
				cx, cy := cellContentPos(c)
				htmlPorts(c.content, ox+cx, oy+cy, out)
			}
		}
	}
}

// cellContentPos 是单元格内容的左上角（相对表格左上角），按 align / valign 对齐。
func cellContentPos(c *hcell) (float64, float64) {
	in := c.border + c.padding
	x := c.x + in
	y := c.y + in
	aw := c.w - 2*in
	ah := c.h - 2*in
	switch c.align {
	case "left":
	case "right":
		x += aw - c.content.w
	default:
		x += (aw - c.content.w) / 2
	}
	switch c.valign {
	case "top":
	case "bottom":
		y += ah - c.content.h
	default:
		y += (ah - c.content.h) / 2
	}
	return x, y
}

// htmlPlain 取 HTML 标签的纯文字（提示用）。
func htmlPlain(l *hlabel) string {
	if l == nil {
		return ""
	}
	if l.text != nil {
		return strings.TrimSpace(l.text.plain())
	}
	var parts []string
	for _, row := range l.table.rows {
		var cs []string
		for _, c := range row {
			if s := htmlPlain(c.content); s != "" {
				cs = append(cs, s)
			}
		}
		if len(cs) > 0 {
			parts = append(parts, strings.Join(cs, " | "))
		}
	}
	return strings.Join(parts, "\n")
}
