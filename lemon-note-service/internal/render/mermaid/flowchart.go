package mermaid

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/layout"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

type fnode struct {
	id, label string
	md        bool   // label 是 Markdown 字符串（保留了 * _ 标记）
	shape     string // rect round stadium sub cyl circle dcircle diamond hexagon para paraAlt trap trapAlt flag
	classes   []string
	style     map[string]string
	cluster   string
	order     int
}

type flink struct {
	line       string // solid dotted thick invis
	head, tail string // 终点、起点的标记
	length     int
	label      string
	md         bool
}

type fedge struct {
	from, to string
	flink
	style map[string]string
	no    int
}

type fcluster struct {
	id, title, parent string
}

type flowchart struct {
	dir      string
	nodes    map[string]*fnode
	order    []string
	edges    []*fedge
	clusters []*fcluster
	clIdx    map[string]*fcluster
	stack    []string
	classDef map[string]map[string]string
	linkSt   map[int]map[string]string
	linkDef  map[string]string
	autoID   int
	edgeIDs  map[string]bool   // 连线 ID（e1@-->），单独一行的 e1@{ … } 是给连线的，忽略
	dirOf    map[string]string // 子图里写的 direction
}

func renderFlowchart(c *ctx, lines []srcLine) (*scene.Scene, *Error) {
	f := &flowchart{dir: "TB", nodes: map[string]*fnode{}, clIdx: map[string]*fcluster{}, classDef: map[string]map[string]string{},
		linkSt: map[int]map[string]string{}}
	head := strings.Fields(lines[0].s)
	if len(head) > 1 {
		d := strings.ToUpper(strings.TrimSuffix(head[1], ";"))
		switch d {
		case "TB", "TD", "BT", "LR", "RL":
			f.dir = d
		default:
			return nil, &Error{Line: lines[0].no, Message: "不认识的方向 " + head[1] + "（可用 TB、TD、BT、LR、RL）"}
		}
	}
	// 头一行后面可能跟着语句（graph TD; A-->B）
	rest := ""
	if i := strings.IndexByte(lines[0].s, ';'); i >= 0 {
		rest = lines[0].s[i+1:]
	}
	if strings.TrimSpace(rest) != "" {
		if err := f.parseLine(rest, lines[0].no); err != nil {
			return nil, err
		}
	}
	for _, l := range lines[1:] {
		if err := f.parseLine(l.s, l.no); err != nil {
			return nil, err
		}
	}
	if len(f.stack) > 0 {
		return nil, &Error{Line: lines[len(lines)-1].no, Message: "子图 " + f.stack[len(f.stack)-1] + " 缺少 end"}
	}
	return f.render(c), nil
}

// splitStatements 按不在引号、括号里的分号切开一行里的多条语句。
func splitStatements(s string) []string {
	var out []string
	depth := 0
	inQ := false
	start := 0
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case ch == '"':
			inQ = !inQ
		case inQ:
		case ch == '[' || ch == '(' || ch == '{':
			depth++
		case ch == ']' || ch == ')' || ch == '}':
			if depth > 0 {
				depth--
			}
		case ch == ';' && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func (f *flowchart) parseLine(s string, no int) *Error {
	for _, st := range splitStatements(s) {
		st = strings.TrimSpace(st)
		if st == "" {
			continue
		}
		if err := f.statement(st, no); err != nil {
			return err
		}
	}
	return nil
}

func hasKeyword(s, kw string) (string, bool) {
	if len(s) < len(kw) || !strings.EqualFold(s[:len(kw)], kw) {
		return "", false
	}
	if len(s) == len(kw) {
		return "", true
	}
	if r := s[len(kw)]; r == ' ' || r == '\t' {
		return strings.TrimSpace(s[len(kw):]), true
	}
	return "", false
}

func (f *flowchart) current() string {
	if len(f.stack) == 0 {
		return ""
	}
	return f.stack[len(f.stack)-1]
}

func (f *flowchart) statement(s string, no int) *Error {
	if rest, ok := hasKeyword(s, "subgraph"); ok {
		id, title := "", ""
		switch {
		case rest == "":
			f.autoID++
			id = fmt.Sprintf("subGraph%d", f.autoID)
		case strings.HasPrefix(rest, `"`):
			f.autoID++
			id = fmt.Sprintf("subGraph%d", f.autoID)
			title = cleanLabel(rest)
		default:
			if i := strings.IndexAny(rest, "[("); i > 0 && (strings.HasSuffix(rest, "]") || strings.HasSuffix(rest, ")")) {
				id = strings.TrimSpace(rest[:i])
				title = cleanLabel(rest[i+1 : len(rest)-1])
			} else if strings.ContainsAny(rest, " \t") {
				f.autoID++
				id = fmt.Sprintf("subGraph%d", f.autoID)
				title = cleanLabel(rest)
			} else {
				id = rest
			}
		}
		if title == "" {
			title = id
		}
		if _, dup := f.clIdx[id]; dup {
			return &Error{Line: no, Message: "子图 " + id + " 重复定义"}
		}
		cl := &fcluster{id: id, title: title, parent: f.current()}
		f.clusters = append(f.clusters, cl)
		f.clIdx[id] = cl
		f.stack = append(f.stack, id)
		return nil
	}
	if strings.EqualFold(s, "end") {
		if len(f.stack) == 0 {
			return &Error{Line: no, Message: "多余的 end（没有对应的 subgraph）"}
		}
		f.stack = f.stack[:len(f.stack)-1]
		return nil
	}
	if rest, ok := hasKeyword(s, "direction"); ok {
		// 子图里的方向：子图与外面没有连线时单独按它排（同 mermaid），否则跟随整张图
		if cur := f.current(); cur != "" {
			switch d := strings.ToUpper(strings.TrimSuffix(rest, ";")); d {
			case "TB", "TD", "BT", "LR", "RL":
				if d == "TD" {
					d = "TB"
				}
				if f.dirOf == nil {
					f.dirOf = map[string]string{}
				}
				f.dirOf[cur] = d
			}
		}
		return nil
	}
	if i := strings.Index(s, "@{"); i > 0 && strings.HasSuffix(s, "}") && f.edgeIDs[strings.TrimSpace(s[:i])] {
		return nil // 连线的属性（动画等）：忽略
	}
	if rest, ok := hasKeyword(s, "classDef"); ok {
		names, body, _ := strings.Cut(rest, " ")
		st := parseStyle(body)
		for _, n := range strings.Split(names, ",") {
			if n = strings.TrimSpace(n); n != "" {
				f.classDef[n] = st
			}
		}
		return nil
	}
	if rest, ok := hasKeyword(s, "class"); ok {
		ids, cls, _ := strings.Cut(rest, " ")
		cls = strings.TrimSpace(strings.TrimSuffix(cls, ";"))
		for _, id := range strings.Split(ids, ",") {
			if id = strings.TrimSpace(id); id != "" {
				n := f.node(id)
				n.classes = append(n.classes, cls)
			}
		}
		return nil
	}
	if rest, ok := hasKeyword(s, "style"); ok {
		id, body, _ := strings.Cut(rest, " ")
		n := f.node(strings.TrimSpace(id))
		if n.style == nil {
			n.style = map[string]string{}
		}
		for k, v := range parseStyle(body) {
			n.style[k] = v
		}
		return nil
	}
	if rest, ok := hasKeyword(s, "linkStyle"); ok {
		which, body, _ := strings.Cut(rest, " ")
		st := parseStyle(body)
		if which == "default" {
			f.linkDef = st
			return nil
		}
		for _, p := range strings.Split(which, ",") {
			if k, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
				f.linkSt[k] = st
			}
		}
		return nil
	}
	for _, kw := range []string{"click", "accTitle", "accDescr", "callback", "link"} {
		if strings.HasPrefix(s, kw+" ") || strings.HasPrefix(s, kw+":") {
			return nil
		}
	}
	return f.chain(s, no)
}

func (f *flowchart) node(id string) *fnode {
	n := f.nodes[id]
	if n == nil {
		n = &fnode{id: id, label: id, shape: "rect", order: len(f.order)}
		f.nodes[id] = n
		f.order = append(f.order, id)
	}
	return n
}

// mention 记录节点在当前子图里出现（第一次在某个子图里出现就归属该子图）。
func (f *flowchart) mention(id string) {
	if _, isCl := f.clIdx[id]; isCl {
		return
	}
	n := f.node(id)
	if cur := f.current(); cur != "" && n.cluster == "" && cur != id {
		n.cluster = cur
	}
}

// ---------- 链式语句：节点组 连线 节点组 … ----------

type cursor struct {
	s string
	p int
}

func (c *cursor) ws() {
	for c.p < len(c.s) && (c.s[c.p] == ' ' || c.s[c.p] == '\t') {
		c.p++
	}
}

func (c *cursor) eof() bool { return c.p >= len(c.s) }

func (c *cursor) peek(k int) byte {
	if c.p+k < len(c.s) {
		return c.s[c.p+k]
	}
	return 0
}

func (c *cursor) has(prefix string) bool { return strings.HasPrefix(c.s[c.p:], prefix) }

func isIDRune(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func (f *flowchart) chain(s string, no int) *Error {
	cur := &cursor{s: s}
	left, err := f.nodeGroup(cur, no)
	if err != nil {
		return err
	}
	for {
		cur.ws()
		if cur.eof() {
			return nil
		}
		f.skipEdgeID(cur)
		lk, ok := parseLink(cur)
		if !ok {
			return &Error{Line: no, Message: "无法识别：" + strings.TrimSpace(cur.s[cur.p:])}
		}
		cur.ws()
		if cur.has("|") {
			end := strings.IndexByte(cur.s[cur.p+1:], '|')
			if end < 0 {
				return &Error{Line: no, Message: "连线文字缺少结尾的 |"}
			}
			lk.label, lk.md = labelOf(cur.s[cur.p+1 : cur.p+1+end])
			cur.p += end + 2
		}
		right, err := f.nodeGroup(cur, no)
		if err != nil {
			return err
		}
		for _, a := range left {
			for _, b := range right {
				f.edges = append(f.edges, &fedge{from: a, to: b, flink: lk, no: no})
			}
		}
		left = right
	}
}

// skipEdgeID 跳过连线前的 ID（A e1@--> B 里的 e1@），记下来供单独一行的 e1@{ … } 识别。
func (f *flowchart) skipEdgeID(cur *cursor) {
	i := cur.p
	for i < len(cur.s) {
		r, size := utf8.DecodeRuneInString(cur.s[i:])
		if !isIDRune(r) && r != '-' {
			break
		}
		i += size
	}
	if i == cur.p || i >= len(cur.s)-1 || cur.s[i] != '@' {
		return
	}
	switch cur.s[i+1] {
	case '-', '=', '.', '~', '<', 'o', 'x':
		if f.edgeIDs == nil {
			f.edgeIDs = map[string]bool{}
		}
		f.edgeIDs[cur.s[cur.p:i]] = true
		cur.p = i + 1
	}
}

func (f *flowchart) nodeGroup(cur *cursor, no int) ([]string, *Error) {
	var ids []string
	for {
		cur.ws()
		id, err := f.nodeRef(cur, no)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
		cur.ws()
		if cur.has("&") {
			cur.p++
			continue
		}
		return ids, nil
	}
}

// 形状的开口与收口（按长的在前匹配）。
var shapeOpen = []struct{ open, kind string }{
	{"(((", "dcircle"}, {"((", "circle"}, {"([", "stadium"}, {"(", "round"},
	{"[[", "sub"}, {"[(", "cyl"}, {"[/", "slash"}, {`[\`, "bslash"}, {"[", "rect"},
	{"{{", "hexagon"}, {"{", "diamond"}, {">", "flag"},
}

var shapeClose = map[string]string{"dcircle": ")))", "circle": "))", "stadium": "])", "round": ")", "sub": "]]", "cyl": ")]",
	"rect": "]", "hexagon": "}}", "diamond": "}", "flag": "]"}

func (f *flowchart) nodeRef(cur *cursor, no int) (string, *Error) {
	start := cur.p
	for cur.p < len(cur.s) {
		r, size := utf8.DecodeRuneInString(cur.s[cur.p:])
		if isIDRune(r) {
			cur.p += size
			continue
		}
		// 节点 ID 里可以有单个连字符（node-1），连字符后面跟 - . > = 时是连线
		if r == '-' && cur.p > start {
			n := cur.peek(1)
			if n != 0 && n != '-' && n != '.' && n != '>' && n != '=' && n != ' ' && n != '\t' {
				cur.p++
				continue
			}
		}
		break
	}
	id := cur.s[start:cur.p]
	if id == "" {
		if cur.eof() {
			return "", &Error{Line: no, Message: "连线后面缺少节点"}
		}
		return "", &Error{Line: no, Message: "无法识别：" + strings.TrimSpace(cur.s[cur.p:])}
	}
	f.mention(id)
	// 新写法：A@{ shape: rect, label: "文字" }
	if body, n, ok := readBraces(cur.s[cur.p:]); ok {
		cur.p += n
		props := parseProps(body)
		nd := f.node(id)
		if v, ok := props["shape"]; ok {
			if k, ok := shapeNames[strings.ToLower(unquote(v))]; ok {
				nd.shape = k
			} else {
				nd.shape = "rect"
			}
		}
		if v, ok := props["label"]; ok {
			nd.label, nd.md = labelOf(v)
		}
	}
	// 形状与文字
	for _, so := range shapeOpen {
		if !cur.has(so.open) {
			continue
		}
		body := cur.s[cur.p+len(so.open):]
		var label, kind string
		consumed := 0
		if so.kind == "slash" || so.kind == "bslash" {
			t, rest, ok := readQuoted(body)
			i1, i2 := strings.Index(rest, "/]"), strings.Index(rest, `\]`)
			if !ok {
				t = ""
				rest = body
				i1, i2 = strings.Index(body, "/]"), strings.Index(body, `\]`)
			}
			end := -1
			closeSlash := false
			switch {
			case i1 >= 0 && (i2 < 0 || i1 < i2):
				end, closeSlash = i1, true
			case i2 >= 0:
				end = i2
			}
			if end < 0 {
				return "", &Error{Line: no, Message: "节点 " + id + " 的形状没有闭合"}
			}
			if ok {
				label = t
			} else {
				label = rest[:end]
			}
			consumed = len(body) - len(rest) + end + 2
			switch {
			case so.kind == "slash" && closeSlash:
				kind = "para"
			case so.kind == "slash":
				kind = "trap"
			case closeSlash:
				kind = "trapAlt"
			default:
				kind = "paraAlt"
			}
		} else {
			cl := shapeClose[so.kind]
			t, rest, ok := readQuoted(body)
			if ok {
				i := strings.Index(rest, cl)
				if i < 0 || strings.TrimSpace(rest[:i]) != "" {
					return "", &Error{Line: no, Message: "节点 " + id + " 的形状没有闭合"}
				}
				label = t
				consumed = len(body) - len(rest) + i + len(cl)
			} else {
				i := strings.Index(body, cl)
				if i < 0 {
					return "", &Error{Line: no, Message: "节点 " + id + " 的形状没有闭合（缺少 " + cl + "）"}
				}
				label = body[:i]
				consumed = i + len(cl)
			}
			kind = so.kind
		}
		cur.p += len(so.open) + consumed
		n := f.node(id)
		n.shape = kind
		if so.kind != "slash" && so.kind != "bslash" && strings.HasPrefix(strings.TrimSpace(body), `"`) {
			label = `"` + label + `"`
		}
		n.label, n.md = labelOf(label)
		break
	}
	if cur.has(":::") {
		cur.p += 3
		s := cur.p
		for cur.p < len(cur.s) {
			r, size := utf8.DecodeRuneInString(cur.s[cur.p:])
			if !isIDRune(r) && r != '-' {
				break
			}
			cur.p += size
		}
		if cls := cur.s[s:cur.p]; cls != "" {
			n := f.node(id)
			n.classes = append(n.classes, cls)
		}
	}
	return id, nil
}

// labelOf 把标签原文转成显示文字；Markdown 字符串里有强调标记时保留标记并返回 md = true。
func labelOf(raw string) (string, bool) {
	if t, ok := mdLabel(raw); ok && isMD(t) {
		return t, true
	}
	return cleanLabel(raw), false
}

// 新写法 A@{ shape: …, label: … } 的形状名 → 已有形状（mermaid 11 的形状名与别名）。
var shapeNames = map[string]string{
	"rect": "rect", "rectangle": "rect", "proc": "rect", "process": "rect", "doc": "doc", "document": "doc", "docs": "doc", "documents": "doc",
	"st-doc": "doc", "stacked-document": "doc", "tag-doc": "doc", "tagged-document": "doc", "lin-doc": "doc", "lined-document": "doc",
	"rounded": "round", "event": "round", "stadium": "stadium", "terminal": "stadium", "pill": "stadium",
	"subproc": "sub", "subprocess": "sub", "subroutine": "sub", "fr-rect": "sub", "framed-rectangle": "sub",
	"cyl": "cyl", "cylinder": "cyl", "database": "cyl", "db": "cyl", "h-cyl": "cyl", "das": "cyl", "horizontal-cylinder": "cyl",
	"lin-cyl": "cyl", "disk": "cyl", "lined-cylinder": "cyl",
	"circle": "circle", "circ": "circle", "dbl-circ": "dcircle", "double-circle": "dcircle",
	"diam": "diamond", "diamond": "diamond", "decision": "diamond", "question": "diamond",
	"hex": "hexagon", "hexagon": "hexagon", "prepare": "hexagon",
	"lean-r": "para", "lean-right": "para", "in-out": "para", "lean-l": "paraAlt", "lean-left": "paraAlt", "out-in": "paraAlt",
	"trap-b": "trap", "trapezoid-bottom": "trap", "priority": "trap", "trapezoid": "trap",
	"trap-t": "trapAlt", "trapezoid-top": "trapAlt", "manual": "trapAlt", "inv-trapezoid": "trapAlt",
	"odd": "flag", "flag": "flag", "paper-tape": "flag",
	"sm-circ": "start", "small-circle": "start", "start": "start", "f-circ": "start", "filled-circle": "start", "junction": "start",
	"fr-circ": "stop", "framed-circle": "stop", "stop": "stop",
	"tri": "tri", "triangle": "tri", "extract": "tri", "flip-tri": "flipTri", "flipped-triangle": "flipTri", "manual-file": "flipTri",
	"fork": "fork", "join": "fork", "text": "text",
	"notch-rect": "card", "card": "card", "notched-rectangle": "card",
	"lin-rect": "sub", "lined-rectangle": "sub", "lined-process": "sub", "shaded-process": "sub", "div-rect": "sub", "div-proc": "sub",
	"divided-rectangle": "sub", "divided-process": "sub", "win-pane": "sub", "window-pane": "sub", "internal-storage": "sub",
	"bow-rect": "stadium", "bow-tie-rectangle": "stadium", "stored-data": "stadium",
	"curv-trap": "round", "curved-trapezoid": "round", "display": "round", "delay": "stadium", "half-rounded-rectangle": "stadium",
	"hourglass": "rect", "collate": "rect", "bolt": "rect", "com-link": "rect", "lightning-bolt": "rect",
	"brace": "text", "brace-l": "text", "brace-r": "text", "braces": "text", "comment": "text",
	"flag-shape": "flag", "notch-pent": "hexagon", "loop-limit": "hexagon", "cross-circ": "circle", "summary": "circle",
	"sl-rect": "trapAlt", "sloped-rectangle": "trapAlt", "manual-input": "trapAlt",
}

// readBraces 读 @{ … } 的内容（引号里的 } 不算），返回内容与消耗的字节数（含 @{ 与 }）。
func readBraces(s string) (string, int, bool) {
	if !strings.HasPrefix(s, "@{") {
		return "", 0, false
	}
	inQ := byte(0)
	for i := 2; i < len(s); i++ {
		ch := s[i]
		switch {
		case inQ != 0:
			if ch == inQ {
				inQ = 0
			}
		case ch == '"' || ch == '\'':
			inQ = ch
		case ch == '}':
			return s[2:i], i + 1, true
		}
	}
	return "", 0, false
}

// parseProps 解析 key: value, key: "value" 这样的属性表（逗号或换行分隔，引号里的不算）。
func parseProps(s string) map[string]string {
	out := map[string]string{}
	var parts []string
	inQ := byte(0)
	start := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case inQ != 0:
			if ch == inQ {
				inQ = 0
			}
		case ch == '"' || ch == '\'':
			inQ = ch
		case ch == ',' || ch == '\n':
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	parts = append(parts, s[start:])
	for _, p := range parts {
		k, v, ok := strings.Cut(p, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
			v = `"` + v[1:len(v)-1] + `"`
		}
		out[strings.ToLower(strings.TrimSpace(k))] = v
	}
	return out
}

// readQuoted 读开头的 "…"：返回引号里的文字与剩下的部分。
func readQuoted(s string) (string, string, bool) {
	t := strings.TrimLeft(s, " \t")
	if !strings.HasPrefix(t, `"`) {
		return "", s, false
	}
	end := strings.IndexByte(t[1:], '"')
	if end < 0 {
		return "", s, false
	}
	return t[1 : 1+end], t[end+2:], true
}

// parseLink 识别一条连线：--> --- -.-> -.- ==> === ~~~ <--> o--o x--x --o --x，以及带文字的 -- 文字 --> 等写法。
func parseLink(cur *cursor) (flink, bool) {
	save := cur.p
	lk := flink{line: "solid", length: 1}
	// 起点标记
	switch {
	case cur.has("<") && (cur.peek(1) == '-' || cur.peek(1) == '='):
		lk.tail = headArrow
		cur.p++
	case (cur.has("o") || cur.has("x")) && (cur.peek(1) == '-' || cur.peek(1) == '=') && (cur.peek(2) == '-' || cur.peek(2) == '=' || cur.peek(2) == '.'):
		if cur.has("o") {
			lk.tail = headCircle
		} else {
			lk.tail = headCross
		}
		cur.p++
	}
	count := func(ch byte) int {
		n := 0
		for cur.p < len(cur.s) && cur.s[cur.p] == ch {
			n++
			cur.p++
		}
		return n
	}
	endHead := func() string {
		if cur.eof() {
			return ""
		}
		switch cur.s[cur.p] {
		case '>':
			cur.p++
			return headArrow
		case 'o', 'x':
			// o / x 后面紧跟字母数字时是下一个节点的名字
			n := cur.peek(1)
			if n != 0 && (n == '_' || n >= '0' && n <= '9' || n >= 'a' && n <= 'z' || n >= 'A' && n <= 'Z') {
				return ""
			}
			h := headCircle
			if cur.s[cur.p] == 'x' {
				h = headCross
			}
			cur.p++
			return h
		}
		return ""
	}
	switch {
	case cur.has("~~~"):
		n := count('~')
		lk.line = "invis"
		lk.length = max(1, n-2)
		return lk, true
	case cur.has("-."):
		cur.p++
		dots := count('.')
		if cur.has("-") {
			cur.p++
			lk.line = "dotted"
			lk.length = dots
			lk.head = endHead()
			return lk, true
		}
		// -. 文字 .->
		cur.ws()
		rest := cur.s[cur.p:]
		i := strings.Index(rest, ".-")
		if i < 0 {
			cur.p = save
			return lk, false
		}
		lk.label, lk.md = labelOf(rest[:i])
		cur.p += i
		dots = count('.')
		count('-')
		lk.line = "dotted"
		lk.length = max(1, dots)
		lk.head = endHead()
		return lk, true
	case cur.has("--") || cur.has("=="):
		ch := cur.s[cur.p]
		if ch == '=' {
			lk.line = "thick"
		}
		n := count(ch)
		h := endHead()
		if n == 2 && h == "" && (cur.has(" ") || cur.has("\t")) {
			// -- 文字 --> / == 文字 ==>
			rest := cur.s[cur.p:]
			pat := string([]byte{ch, ch})
			i := strings.Index(rest, pat)
			if i < 0 {
				cur.p = save
				return lk, false
			}
			lk.label, lk.md = labelOf(rest[:i])
			cur.p += i
			n = count(ch)
			h = endHead()
			if h != "" {
				lk.length = max(1, n-1)
			} else {
				lk.length = max(1, n-2)
			}
			lk.head = h
			return lk, true
		}
		if h != "" {
			lk.length = max(1, n-1)
		} else {
			if n < 3 {
				cur.p = save
				return lk, false
			}
			lk.length = max(1, n-2)
		}
		lk.head = h
		return lk, true
	}
	cur.p = save
	return lk, false
}

// ---------- 排版与绘制 ----------

type fstyled struct {
	style
	fontSize float64
}

func (f *flowchart) nodeStyle(c *ctx, n *fnode) fstyled {
	d := c.th.Diagram
	st := fstyled{style: style{fill: d.NodeFill, stroke: d.NodeStroke, color: d.NodeText, sw: 1}, fontSize: 14}
	if def, ok := f.classDef["default"]; ok {
		st.apply(def)
	}
	for _, cl := range n.classes {
		if m, ok := f.classDef[cl]; ok {
			st.apply(m)
		}
	}
	if n.style != nil {
		st.apply(n.style)
	}
	return st
}

// nodeSize 按形状算节点尺寸（文字已折好行）。
func (c *ctx) nodeSize(kind string, tw, th float64) (float64, float64) {
	padX, padY := 15.0, 9.0
	w, h := tw+float64(2*padX), th+float64(2*padY)
	h = math.Max(h, 36)
	switch kind {
	case "circle":
		d := math.Max(tw, th) + 2*12
		return d, d
	case "dcircle":
		d := math.Max(tw, th) + 2*12 + 10
		return d, d
	case "diamond":
		s := (tw + 20) + (th + 16)
		s = math.Max(s, 60)
		return s, s
	case "hexagon":
		return w + h/2, h
	case "para", "paraAlt", "trap", "trapAlt":
		return w + h/3, h
	case "flag":
		return w + h/3, h
	case "stadium":
		return tw + h + 10, h
	case "sub":
		return w + 16, h
	case "cyl":
		ry := math.Max(4, math.Min(10, w/2/(2.5+w/50)))
		return w, h + float64(2*ry)
	case "doc":
		return w, h + 10
	case "start", "stop":
		return 16, 16
	case "fork":
		return 70, 10
	case "tri", "flipTri":
		hh := th + float64(2*padY) + 24
		return math.Max(float64(tw*2)+20, float64(hh*1.6)), hh
	case "card":
		return w + 12, h
	case "text":
		return tw + 8, th + 8
	}
	return w, h
}

func (f *flowchart) render(c *ctx) *scene.Scene {
	items, w, h := f.renderScope(c, "", f.dir)
	return c.finish(items, w, h, nil)
}

// inScope 节点（或子图）id 是否在子图 scope 里（scope 为空 = 整张图）。
func (f *flowchart) inScope(cl, scope string) bool {
	if scope == "" {
		return true
	}
	for p := cl; p != ""; p = f.clIdx[p].parent {
		if p == scope {
			return true
		}
		if f.clIdx[p] == nil {
			return false
		}
	}
	return false
}

// endpointCluster 连线端点所在的子图：节点取它的子图，子图取它自己。
func (f *flowchart) endpointCluster(id string) (string, bool) {
	if _, ok := f.clIdx[id]; ok {
		return id, true
	}
	if n := f.nodes[id]; n != nil {
		return n.cluster, false
	}
	return "", false
}

// isolated 子图 id 里的节点是否都不与子图外面的节点相连（连到子图本身的线不算）。
func (f *flowchart) isolated(id string) bool {
	for _, e := range f.edges {
		ca, aCl := f.endpointCluster(e.from)
		cb, bCl := f.endpointCluster(e.to)
		ina := f.inScope(ca, id) && !(aCl && e.from == id)
		inb := f.inScope(cb, id) && !(bCl && e.to == id)
		if ina != inb {
			return false
		}
	}
	return true
}

// clusterStyle 子图框的样式：classDef / class / style 写在子图 id 上时生效。
func (f *flowchart) clusterStyle(c *ctx, id string) style {
	d := c.th.Diagram
	st := style{fill: d.ClusterFill, stroke: d.ClusterStroke, color: d.ClusterText, sw: 1}
	if n := f.nodes[id]; n != nil {
		for _, cl := range n.classes {
			if m, ok := f.classDef[cl]; ok {
				st.apply(m)
			}
		}
		if n.style != nil {
			st.apply(n.style)
		}
	}
	return st
}

const flowTitleSize = 13.0

// renderScope 排版子图 scope 里的内容（scope 为空 = 整张图），方向 dir；返回元素（从 0,0 起）与尺寸。
// 写了 direction 且与外面没有连线的子图先单独排好，在这一层当作一个大节点。
func (f *flowchart) renderScope(c *ctx, scope, dir string) ([]scene.Item, float64, float64) {
	th := c.th
	d := th.Diagram
	// 单独排版的子图（取最外层）
	collapsed := map[string]bool{}
	inCollapsed := func(cl string) bool {
		for p := cl; p != "" && p != scope; p = f.clIdx[p].parent {
			if collapsed[p] {
				return true
			}
			if f.clIdx[p] == nil {
				break
			}
		}
		return false
	}
	for _, cl := range f.clusters {
		if cl.id == scope || !f.inScope(cl.id, scope) || f.dirOf[cl.id] == "" {
			continue
		}
		if inCollapsed(cl.parent) || !f.isolated(cl.id) {
			continue
		}
		collapsed[cl.id] = true
	}
	local := func(cl string) string { // 子图 id 在这一层布局里的名字（scope 本身 = 顶层）
		if cl == scope {
			return ""
		}
		return cl
	}
	g := &layout.Graph{Dir: dir, NodeSep: 50, RankSep: 50, EdgeSep: 20, ClusterPad: 12}
	type nodeInfo struct {
		n      *fnode
		label  string
		md     *mdBlock
		st     fstyled
		w, h   float64
		sub    []scene.Item // 单独排版的子图内容
		subW   float64
		subH   float64
		titleH float64
		kind   string
	}
	infos := map[string]*nodeInfo{}
	var order []string
	for _, id := range f.order {
		n := f.nodes[id]
		if _, isCl := f.clIdx[id]; isCl {
			continue
		}
		if !f.inScope(n.cluster, scope) || inCollapsed(n.cluster) {
			continue
		}
		st := f.nodeStyle(c, n)
		font := scene.Font{Size: st.fontSize, Bold: st.bold}
		in := &nodeInfo{n: n, st: st, kind: n.shape}
		var tw, tht float64
		if n.md {
			in.md = c.layoutMD(n.label, st.fontSize, math.Min(200, c.labelWrapW(font.Size)))
			tw, tht = in.md.w, in.md.h
		} else {
			in.label = c.wrapText(n.label, font, c.labelWrapW(font.Size))
			tw, tht = c.textBox(in.label, font)
		}
		in.w, in.h = c.nodeSize(n.shape, tw, tht)
		infos[id] = in
		order = append(order, id)
		g.Nodes = append(g.Nodes, layout.Node{ID: id, W: in.w, H: in.h, Cluster: local(n.cluster)})
	}
	clTitle := map[string]string{}
	for _, cl := range f.clusters {
		if cl.id == scope || !f.inScope(cl.id, scope) || inCollapsed(cl.parent) {
			continue
		}
		tw, tht := c.textBox(cl.title, scene.Font{Size: flowTitleSize})
		if collapsed[cl.id] {
			items, sw, sh := f.renderScope(c, cl.id, f.dirOf[cl.id])
			in := &nodeInfo{kind: "cluster", sub: items, subW: sw, subH: sh, titleH: tht + 8}
			in.w = math.Max(sw+24, tw+24)
			in.h = sh + in.titleH + 12 + 6
			infos[cl.id] = in
			order = append(order, cl.id)
			g.Nodes = append(g.Nodes, layout.Node{ID: cl.id, W: in.w, H: in.h, Cluster: local(cl.parent)})
			continue
		}
		clTitle[cl.id] = cl.title
		g.Clusters = append(g.Clusters, layout.Cluster{ID: cl.id, Parent: local(cl.parent), LabelW: tw + 8, LabelH: tht + 6})
	}
	// 这一层的连线（两端都在 scope 里、且不是 scope 本身）
	var eidx []int
	edgeLabel := map[int]string{}
	edgeMD := map[int]*mdBlock{}
	for i, e := range f.edges {
		ca, _ := f.endpointCluster(e.from)
		cb, _ := f.endpointCluster(e.to)
		if e.from == scope || e.to == scope || !f.inScope(ca, scope) || !f.inScope(cb, scope) {
			continue
		}
		if scope != "" && (ca == scope && e.from == scope || cb == scope && e.to == scope) {
			continue
		}
		if (inCollapsed(ca) && !collapsed[e.from]) || (inCollapsed(cb) && !collapsed[e.to]) {
			continue
		}
		le := layout.Edge{From: e.from, To: e.to, MinLen: e.length}
		if e.label != "" {
			var w, h float64
			if e.md {
				edgeMD[i] = c.layoutMD(e.label, 12, math.Min(200, c.labelWrapW(12)))
				w, h = edgeMD[i].w, edgeMD[i].h
			} else {
				edgeLabel[i] = c.wrapText(e.label, scene.Font{Size: 12}, c.labelWrapW(12))
				w, h = c.textBox(edgeLabel[i], scene.Font{Size: 12})
			}
			le.LabelW, le.LabelH = w+8, h+4
		}
		g.Edges = append(g.Edges, le)
		eidx = append(eidx, i)
	}
	res := layout.Layout(g)
	if compactSpacing(g, res) {
		res = layout.Layout(g)
	}
	b := scene.New(0, 0, "")
	eb := scene.New(0, 0, "") // 连线先排在这里，子图标题要避开它们
	var paths [][]scene.Seg
	shapes := map[string]*shape{}
	for id, in := range infos {
		rc, ok := res.Nodes[id]
		if !ok {
			continue
		}
		k := in.kind
		if k == "cluster" {
			k = "rect"
		}
		shapes[id] = &shape{kind: k, cx: rc.CX(), cy: rc.CY(), w: in.w, h: in.h}
	}
	type lbl struct {
		x, y   float64
		ox, oy float64
		s      string
		md     *mdBlock
		col    string
	}
	var labels []lbl
	for k, i := range eidx {
		e := f.edges[i]
		r := res.Edges[k]
		if len(r.Points) < 2 || e.line == "invis" {
			continue
		}
		col, sw := d.Line, 1.6
		var dash []float64
		switch e.line {
		case "dotted":
			dash = []float64{3, 3}
		case "thick":
			sw = 3.5
		}
		lst := map[string]string{}
		for k2, v := range f.linkDef {
			lst[k2] = v
		}
		for k2, v := range f.linkSt[i] {
			lst[k2] = v
		}
		stc := style{stroke: col, sw: sw, dash: dash, color: d.EdgeText}
		stc.apply(lst)
		col, sw, dash = stc.stroke, stc.sw, stc.dash
		pts := r.Points
		if !r.Loop {
			var a, bb *shape
			if !r.FromCluster {
				a = shapes[e.from]
			}
			if !r.ToCluster {
				bb = shapes[e.to]
			}
			pts = clipRoute(pts, a, bb)
		}
		if len(pts) < 2 {
			continue
		}
		tipEnd, fromEnd := pts[len(pts)-1], pts[len(pts)-2]
		tipStart, fromStart := pts[0], pts[1]
		line := pts
		if e.head != "" {
			line = shortenEnd(line, headInset(e.head, sw))
		}
		if e.tail != "" {
			line = shortenStart(line, headInset(e.tail, sw))
		}
		pd := basis(line)
		paths = append(paths, pd)
		eb.Add(&scene.Path{D: pd, Stroke: col, SW: sw, Dash: dash, Cap: "round", Join: "round"})
		if e.head != "" {
			drawHead(eb, e.head, tipEnd, fromEnd, col, th.Bg, sw)
		}
		if e.tail != "" {
			drawHead(eb, e.tail, tipStart, fromStart, col, th.Bg, sw)
		}
		if r.HasLabel && (edgeLabel[i] != "" || edgeMD[i] != nil) {
			p := nearestOnPath(pd, r.Label)
			labels = append(labels, lbl{p[0], p[1], r.Label[0], r.Label[1], edgeLabel[i], edgeMD[i], stc.color})
		}
	}
	// 子图（外层先画），标题避开穿过的连线
	depth := func(id string) int {
		n := 0
		for p := f.clIdx[id].parent; p != ""; p = f.clIdx[p].parent {
			n++
		}
		return n
	}
	var cls []*fcluster
	for _, cl := range f.clusters {
		if _, ok := clTitle[cl.id]; ok {
			cls = append(cls, cl)
		}
	}
	sortStable(len(cls), func(i, j int) bool { return depth(cls[i].id) < depth(cls[j].id) }, func(i, j int) { cls[i], cls[j] = cls[j], cls[i] })
	var late []*scene.Text // 躲不开连线的标题：画在连线上面
	lateBg := map[*scene.Text]string{}
	for _, cl := range cls {
		rc, ok := res.Clusters[cl.id]
		if !ok {
			continue
		}
		cs := f.clusterStyle(c, cl.id)
		b.Add(&scene.Rect{X: rc.X, Y: rc.Y, W: rc.W, H: rc.H, R: 4, Fill: cs.fill, Stroke: cs.stroke, SW: math.Max(cs.sw, 0.5), Dash: cs.dash})
		tw, tht := c.textBox(clTitle[cl.id], scene.Font{Size: flowTitleSize})
		tx, anchor, free := titleSpot(rc, tht+8, math.Min(tw, rc.W-16), paths)
		t := &scene.Text{X: tx, Y: rc.Y + 6, S: clTitle[cl.id], Size: flowTitleSize, Color: cs.color, Anchor: anchor, Baseline: "top", MaxW: rc.W - 16}
		if free {
			b.Add(t)
		} else {
			late = append(late, t)
			lateBg[t] = cs.fill
		}
	}
	// 单独排版的子图：框、标题与内容（在连线下面）
	for _, id := range order {
		in := infos[id]
		sh := shapes[id]
		if in == nil || sh == nil || in.kind != "cluster" {
			continue
		}
		cs := f.clusterStyle(c, id)
		x0, y0 := sh.cx-sh.w/2, sh.cy-sh.h/2
		b.Add(&scene.Rect{X: x0, Y: y0, W: sh.w, H: sh.h, R: 4, Fill: cs.fill, Stroke: cs.stroke, SW: math.Max(cs.sw, 0.5), Dash: cs.dash})
		b.Add(&scene.Text{X: sh.cx, Y: y0 + 6, S: f.clIdx[id].title, Size: flowTitleSize, Color: cs.color, Anchor: "middle", Baseline: "top", MaxW: sh.w - 16})
		b.Add(&scene.Group{Items: in.sub, TX: sh.cx - in.subW/2, TY: y0 + in.titleH + 6})
	}
	b.Add(eb.Items...)
	for _, t := range late {
		c.haloText(b, t, lateBg[t])
	}
	{
		pos, orig, size := make([]pt, len(labels)), make([]pt, len(labels)), make([]pt, len(labels))
		for i, l := range labels {
			pos[i], orig[i] = pt{l.x, l.y}, pt{l.ox, l.oy}
			if l.md != nil {
				size[i] = pt{l.md.w + 6, l.md.h + 2}
			} else {
				w, h := c.textBox(l.s, scene.Font{Size: 12})
				size[i] = pt{w + 6, h + 2}
			}
		}
		declutter(pos, orig, size)
		for i := range labels {
			labels[i].x, labels[i].y = pos[i][0], pos[i][1]
		}
	}
	for _, l := range labels {
		if l.md != nil {
			b.Add(&scene.Rect{X: l.x - l.md.w/2 - 3, Y: l.y - l.md.h/2 - 1, W: l.md.w + 6, H: l.md.h + 2, R: 2, Fill: d.EdgeLabelBg})
			c.drawMD(b, l.md, l.x, l.y, l.col)
			continue
		}
		c.labelBox(b, l.x, l.y, l.s, 12, l.col, d.EdgeLabelBg)
	}
	// 节点
	for _, id := range order {
		in := infos[id]
		sh := shapes[id]
		if in == nil || sh == nil || in.kind == "cluster" {
			continue
		}
		drawNode(b, sh, in.st)
		ty := sh.cy
		switch sh.kind {
		case "tri":
			ty = sh.cy + sh.h/6
		case "flipTri":
			ty = sh.cy - sh.h/6
		case "doc":
			ty = sh.cy - 3
		case "start", "stop", "fork":
			continue
		}
		if in.md != nil {
			c.drawMD(b, in.md, sh.cx, ty, in.st.color)
			continue
		}
		b.Add(&scene.Text{X: sh.cx, Y: ty, S: in.label, Size: in.st.fontSize, Color: in.st.color, Anchor: "middle", Baseline: "middle", Weight: boolWeight(in.st.bold)})
	}
	return b.Items, res.W, res.H
}

func boolWeight(b bool) int {
	if b {
		return 700
	}
	return 0
}

// drawNode 按形状画节点外框。
func drawNode(b *scene.Scene, sh *shape, st fstyled) {
	x0, y0 := sh.cx-sh.w/2, sh.cy-sh.h/2
	fill, stroke, sw, dash := st.fill, st.stroke, st.sw, st.dash
	if sw <= 0 {
		sw = 1
	}
	switch sh.kind {
	case "round":
		b.Add(&scene.Rect{X: x0, Y: y0, W: sh.w, H: sh.h, R: 5, Fill: fill, Stroke: stroke, SW: sw, Dash: dash})
	case "stadium":
		b.Add(&scene.Rect{X: x0, Y: y0, W: sh.w, H: sh.h, R: sh.h / 2, Fill: fill, Stroke: stroke, SW: sw, Dash: dash})
	case "circle":
		b.Add(&scene.Circle{CX: sh.cx, CY: sh.cy, R: sh.w / 2, Fill: fill, Stroke: stroke, SW: sw})
	case "dcircle":
		b.Add(&scene.Circle{CX: sh.cx, CY: sh.cy, R: sh.w / 2, Fill: fill, Stroke: stroke, SW: sw})
		b.Add(&scene.Circle{CX: sh.cx, CY: sh.cy, R: sh.w/2 - 5, Fill: fill, Stroke: stroke, SW: sw})
	case "start":
		b.Add(&scene.Circle{CX: sh.cx, CY: sh.cy, R: sh.w / 2, Fill: stroke, Stroke: stroke, SW: sw})
	case "stop":
		b.Add(&scene.Circle{CX: sh.cx, CY: sh.cy, R: sh.w / 2, Fill: fill, Stroke: stroke, SW: sw})
		b.Add(&scene.Circle{CX: sh.cx, CY: sh.cy, R: sh.w/2 - 3.5, Fill: stroke})
	case "fork":
		b.Add(&scene.Rect{X: x0, Y: y0, W: sh.w, H: sh.h, R: 2, Fill: stroke})
	case "text":
		// 纯文字：不画框
	case "doc":
		// 文档：底边是一道波浪
		wv := 8.0
		yb := y0 + sh.h - wv
		p := scene.P().M(x0, y0).L(x0+sh.w, y0).L(x0+sh.w, yb).
			C(x0+float64(sh.w*0.75), yb-float64(wv*1.2), x0+float64(sh.w*0.55), yb-float64(wv*1.2), x0+sh.w/2, yb).
			C(x0+float64(sh.w*0.45), yb+float64(wv*1.2), x0+float64(sh.w*0.25), yb+float64(wv*1.2), x0, yb).Z()
		b.Add(&scene.Path{D: p.D, Fill: fill, Stroke: stroke, SW: sw, Dash: dash})
	case "sub":
		b.Add(&scene.Rect{X: x0, Y: y0, W: sh.w, H: sh.h, Fill: fill, Stroke: stroke, SW: sw, Dash: dash})
		b.Add(&scene.Line{X1: x0 + 8, Y1: y0, X2: x0 + 8, Y2: y0 + sh.h, Stroke: stroke, SW: sw})
		b.Add(&scene.Line{X1: x0 + sh.w - 8, Y1: y0, X2: x0 + sh.w - 8, Y2: y0 + sh.h, Stroke: stroke, SW: sw})
	case "cyl":
		w := sh.w
		ry := math.Max(4, math.Min(10, w/2/(2.5+w/50)))
		rx := w / 2
		top := y0 + ry
		bot := y0 + sh.h - ry
		k := 0.5523
		body := scene.P().M(x0, top).
			C(x0, top-float64(ry*k), sh.cx-float64(rx*k), top-ry, sh.cx, top-ry).
			C(sh.cx+float64(rx*k), top-ry, x0+w, top-float64(ry*k), x0+w, top).
			L(x0+w, bot).
			C(x0+w, bot+float64(ry*k), sh.cx+float64(rx*k), bot+ry, sh.cx, bot+ry).
			C(sh.cx-float64(rx*k), bot+ry, x0, bot+float64(ry*k), x0, bot).Z()
		b.Add(&scene.Path{D: body.D, Fill: fill, Stroke: stroke, SW: sw, Dash: dash})
		front := scene.P().M(x0, top).
			C(x0, top+float64(ry*k), sh.cx-float64(rx*k), top+ry, sh.cx, top+ry).
			C(sh.cx+float64(rx*k), top+ry, x0+w, top+float64(ry*k), x0+w, top)
		b.Add(&scene.Path{D: front.D, Stroke: stroke, SW: sw})
	default:
		if poly := sh.polygon(); poly != nil {
			b.Add(&scene.Path{D: scene.P().Poly(poly, true).D, Fill: fill, Stroke: stroke, SW: sw, Dash: dash, Join: "round"})
			return
		}
		b.Add(&scene.Rect{X: x0, Y: y0, W: sh.w, H: sh.h, Fill: fill, Stroke: stroke, SW: sw, Dash: dash})
	}
}

// sortStable 稳定插入排序（数量很少的子图等用，避免引入 sort 的闭包开销）。
func sortStable(n int, less func(i, j int) bool, swap func(i, j int)) {
	for i := 1; i < n; i++ {
		for j := i; j > 0 && less(j, j-1); j-- {
			swap(j, j-1)
		}
	}
}
