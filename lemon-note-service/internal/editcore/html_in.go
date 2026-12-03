package editcore

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// HTMLToBlocks 把剪贴板 HTML 清洗并转换成块（粘贴用；导入也可以复用）。
//
// 认得：段落与标题、列表（含 GitHub / 网页版的待办写法）、引用、代码块（class="language-x"）、分隔线、表格、
// 图片、视频、音频、iframe（转嵌入）、<details>（转折叠块）、行内的粗斜体下划线删除线代码上下标链接与
// 高亮，以及网页版 / 本程序复制出来的 div[data-type]（标注框、折叠块、分栏、同步块、全部原子块、提及、行内
// 公式）。脚本、样式、注释、表单控件等一律丢掉；链接只保留 http(s)、mailto、站内路径与 lemon:// 地址；
// data: 图片转成待上传的图片块（附带 data 地址，由界面上传）。Google 文档的 font-weight:normal 包裹、
// Word 的 o:p 等都按普通文字处理。
func HTMLToBlocks(src string) []Node {
	ctx := &xhtml.Node{Type: xhtml.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := xhtml.ParseFragment(strings.NewReader(src), ctx)
	if err != nil {
		return nil
	}
	root := &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	c := &hconv{}
	return c.blocks(root, false)
}

// HTMLDataImages 返回 HTMLToBlocks 结果里待上传的 data: 图片（按出现顺序，与 src 为空、带 data-pending 的图片块对应）。
type hconv struct {
	pending []string
}

var ignoredTags = map[string]bool{
	"script": true, "style": true, "head": true, "meta": true, "link": true, "title": true, "template": true,
	"noscript": true, "object": true, "button": true, "select": true, "textarea": true, "form": true, "svg": true,
	"canvas": true, "colgroup": true, "col": true, "o:p": true, "input": true,
}

var blockTags = map[string]bool{
	"p": true, "div": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "ul": true,
	"ol": true, "li": true, "blockquote": true, "pre": true, "hr": true, "table": true, "details": true,
	"summary": true, "section": true, "article": true, "header": true, "footer": true, "main": true, "aside": true,
	"nav": true, "figure": true, "figcaption": true, "dl": true, "dt": true, "dd": true, "address": true,
	"iframe": true, "video": true, "audio": true, "thead": true, "tbody": true, "tfoot": true, "tr": true,
	"td": true, "th": true, "body": true, "html": true, "center": true, "fieldset": true, "legend": true,
}

func getAttr(n *xhtml.Node, k string) (string, bool) {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, k) {
			return a.Val, true
		}
	}
	return "", false
}

func attrOr(n *xhtml.Node, k string) string {
	v, _ := getAttr(n, k)
	return v
}

// run 收集块容器里的一串块：行内内容先攒着，遇到块元素时收成段落。
type run struct {
	c   *hconv
	out []Node
	inl []cell
	pre bool
}

func (r *run) flush() {
	cs := trimCells(r.inl)
	r.inl = nil
	if len(cs) == 0 {
		return
	}
	n := Node{Type: tParagraph}
	setLeafCells(&n, cs)
	r.out = append(r.out, n)
}

// trimCells 去掉首尾空白，内部连续空白合并为一个空格（hardBreak 两侧的空格也去掉）。
func trimCells(cs []cell) []cell {
	var out []cell
	for _, c := range cs {
		if c.node == nil && (c.r == ' ' || c.r == '\t' || c.r == '\n' || c.r == '\r' || c.r == '\f') {
			if len(out) == 0 {
				continue
			}
			last := out[len(out)-1]
			if last.node == nil && last.r == ' ' {
				continue
			}
			if last.node != nil && last.node.Type == tHardBreak {
				continue
			}
			c.r = ' '
		}
		if c.node != nil && c.node.Type == tHardBreak && len(out) > 0 {
			if l := out[len(out)-1]; l.node == nil && l.r == ' ' {
				out = out[:len(out)-1]
			}
		}
		out = append(out, c)
	}
	for len(out) > 0 {
		l := out[len(out)-1]
		if l.node == nil && l.r == ' ' {
			out = out[:len(out)-1]
			continue
		}
		break
	}
	return out
}

// blocks 把元素的子节点转换成块序列。
func (c *hconv) blocks(n *xhtml.Node, pre bool) []Node {
	r := &run{c: c, pre: pre}
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		c.node(r, ch, nil)
	}
	r.flush()
	return r.out
}

// node 处理一个 DOM 节点：行内内容进 r.inl，块元素收成块进 r.out。
func (c *hconv) node(r *run, n *xhtml.Node, marks []Mark) {
	switch n.Type {
	case xhtml.TextNode:
		s := n.Data
		if !r.pre {
			s = strings.Map(func(x rune) rune {
				if x == '\n' || x == '\r' || x == '\t' || x == '\f' {
					return ' '
				}
				if x == ' ' {
					return ' '
				}
				return x
			}, s)
			r.inl = append(r.inl, textCells(s, marks)...)
		} else {
			r.inl = append(r.inl, textCellsInline(s, marks)...)
		}
		return
	case xhtml.ElementNode:
	default:
		if n.Type == xhtml.DocumentNode {
			for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
				c.node(r, ch, marks)
			}
		}
		return
	}
	tag := strings.ToLower(n.Data)
	if ignoredTags[tag] {
		if tag == "input" && strings.EqualFold(attrOr(n, "type"), "checkbox") {
			// 列表项里的复选框由 li 处理
		}
		return
	}
	if dt := attrOr(n, "data-type"); dt != "" {
		if c.dataType(r, n, dt, marks) {
			return
		}
	}
	switch tag {
	case "br":
		r.inl = append(r.inl, cell{node: &Node{Type: tHardBreak}})
		return
	case "img":
		if b := c.image(n); b != nil {
			r.flush()
			r.out = append(r.out, *b)
		}
		return
	}
	if blockTags[tag] {
		r.flush()
		r.out = append(r.out, c.block(n, tag)...)
		return
	}
	// 行内元素
	ms := inlineMarks(n, tag, marks)
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		c.node(r, ch, ms)
	}
}

var reLangClass = regexp.MustCompile(`(?:^|\s)(?:language|lang)-([A-Za-z0-9_+#.-]+)`)

// block 转换块元素。
func (c *hconv) block(n *xhtml.Node, tag string) []Node {
	switch tag {
	case "p", "dt", "dd", "figcaption", "address", "legend", "summary":
		bs := c.blocks(n, false)
		applyBlockStyle(n, bs)
		return bs
	case "h1", "h2", "h3", "h4", "h5", "h6":
		lv := int(tag[1] - '0')
		if lv > 3 {
			lv = 3
		}
		bs := c.blocks(n, false)
		for i := range bs {
			if bs[i].Type == tParagraph {
				bs[i].Type = tHeading
				setAttr(&bs[i], "level", float64(lv))
			}
		}
		applyBlockStyle(n, bs)
		return bs
	case "ul", "ol":
		return c.list(n, tag)
	case "li":
		// 散落的 li：当作无序列表
		return c.list(&xhtml.Node{Type: xhtml.ElementNode, Data: "ul", FirstChild: nil}, "ul", n)
	case "blockquote":
		kids := c.blocks(n, false)
		if len(kids) == 0 {
			return nil
		}
		return []Node{{Type: tBlockquote, Content: kids}}
	case "pre":
		lang := ""
		var text strings.Builder
		var walk func(x *xhtml.Node)
		walk = func(x *xhtml.Node) {
			if x.Type == xhtml.TextNode {
				text.WriteString(x.Data)
				return
			}
			if x.Type == xhtml.ElementNode {
				t := strings.ToLower(x.Data)
				if t == "br" {
					text.WriteString("\n")
					return
				}
				if lang == "" {
					if m := reLangClass.FindStringSubmatch(attrOr(x, "class")); m != nil {
						lang = strings.ToLower(m[1])
					} else if l := attrOr(x, "data-language"); l != "" {
						lang = strings.ToLower(l)
					}
				}
			}
			for ch := x.FirstChild; ch != nil; ch = ch.NextSibling {
				walk(ch)
			}
			if x.Type == xhtml.ElementNode && (strings.EqualFold(x.Data, "div") || strings.EqualFold(x.Data, "p")) && x.NextSibling != nil {
				text.WriteString("\n")
			}
		}
		walk(n)
		code := strings.TrimSuffix(strings.ReplaceAll(text.String(), "\r\n", "\n"), "\n")
		cb := Node{Type: tCodeBlock}
		if lang != "" {
			cb.Attrs = map[string]any{"language": lang}
		}
		if code != "" {
			cb.Content = []Node{{Type: tText, Text: code}}
		}
		return []Node{cb}
	case "hr":
		return []Node{{Type: tHorizontalRule}}
	case "table":
		return c.table(n)
	case "details":
		var title []cell
		var body []Node
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type == xhtml.ElementNode && strings.EqualFold(ch.Data, "summary") {
				r := &run{c: c}
				for x := ch.FirstChild; x != nil; x = x.NextSibling {
					c.node(r, x, nil)
				}
				title = trimCells(r.inl)
				continue
			}
			r := &run{c: c}
			c.node(r, ch, nil)
			r.flush()
			body = append(body, r.out...)
		}
		t := Node{Type: tToggleTitle}
		setLeafCells(&t, title)
		attrs := map[string]any{"open": false}
		if _, ok := getAttr(n, "open"); ok {
			attrs["open"] = true
		}
		return []Node{{Type: tToggle, Attrs: attrs, Content: []Node{t, {Type: tToggleBody, Content: body}}}}
	case "iframe":
		u := safeURL(attrOr(n, "src"))
		if u == "" {
			return nil
		}
		e := Node{Type: tEmbed, Attrs: map[string]any{"url": u}}
		if h, err := strconv.Atoi(attrOr(n, "height")); err == nil && h > 0 {
			e.Attrs["height"] = float64(h)
		}
		return []Node{e}
	case "video", "audio":
		src := attrOr(n, "src")
		if src == "" {
			for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
				if ch.Type == xhtml.ElementNode && strings.EqualFold(ch.Data, "source") {
					src = attrOr(ch, "src")
					break
				}
			}
		}
		src = safeURL(src)
		if src == "" {
			return nil
		}
		t := tVideo
		if tag == "audio" {
			t = tAudio
		}
		return []Node{{Type: t, Attrs: map[string]any{"src": src}}}
	case "thead", "tbody", "tfoot", "tr", "td", "th":
		return c.blocks(n, false)
	}
	// div、section 等通用容器
	bs := c.blocks(n, false)
	applyBlockStyle(n, bs)
	return bs
}

// applyBlockStyle 把元素上的对齐与网页版块颜色带到转换出的文本块上。
func applyBlockStyle(n *xhtml.Node, bs []Node) {
	style := strings.ToLower(attrOr(n, "style"))
	align := ""
	if m := regexp.MustCompile(`text-align\s*:\s*(left|center|right)`).FindStringSubmatch(style); m != nil && m[1] != "left" {
		align = m[1]
	}
	if a := strings.ToLower(attrOr(n, "align")); a == "center" || a == "right" {
		align = a
	}
	col := attrOr(n, "data-block-color")
	if col != "" && !validColor(col, true) {
		col = ""
	}
	for i := range bs {
		if bs[i].Type != tParagraph && bs[i].Type != tHeading {
			continue
		}
		if align != "" {
			setAttr(&bs[i], "textAlign", align)
		}
		if col != "" {
			setAttr(&bs[i], "color", col)
		}
	}
}

// list 转换 ul / ol（extra 是散落 li 的情形）。
func (c *hconv) list(n *xhtml.Node, tag string, extra ...*xhtml.Node) []Node {
	var lis []*xhtml.Node
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if ch.Type == xhtml.ElementNode {
			lis = append(lis, ch)
		}
	}
	lis = append(lis, extra...)
	lt := tBulletList
	if tag == "ol" {
		lt = tOrderedList
	}
	if strings.EqualFold(attrOr(n, "data-type"), "taskList") {
		lt = tTaskList
	}
	var items []Node
	anyBox := false
	for _, li := range lis {
		if !strings.EqualFold(li.Data, "li") {
			// 列表里直接放了别的元素：并进上一项
			r := &run{c: c}
			c.node(r, li, nil)
			r.flush()
			if len(items) > 0 {
				items[len(items)-1].Content = append(items[len(items)-1].Content, r.out...)
			} else if len(r.out) > 0 {
				items = append(items, Node{Type: tListItem, Content: r.out})
			}
			continue
		}
		checked, hasBox := taskBox(li)
		if dt := attrOr(li, "data-type"); strings.EqualFold(dt, "taskItem") {
			hasBox = true
			checked = attrOr(li, "data-checked") == "true"
		}
		if hasBox {
			anyBox = true
		}
		kids := c.blocks(li, false)
		it := Node{Type: tListItem, Content: kids}
		if hasBox {
			it.Attrs = map[string]any{"checked": checked}
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		return nil
	}
	if anyBox && lt == tBulletList {
		lt = tTaskList
	}
	for i := range items {
		items[i] = convertItem(items[i], lt)
		if lt == tTaskList && items[i].Attrs["checked"] == nil {
			setAttr(&items[i], "checked", false)
		}
		if len(items[i].Content) == 0 || items[i].Content[0].Type != tParagraph {
			items[i].Content = append([]Node{para()}, items[i].Content...)
		}
	}
	l := Node{Type: lt, Content: items}
	if lt == tOrderedList {
		if s, err := strconv.Atoi(attrOr(n, "start")); err == nil && s != 1 {
			l.Attrs = map[string]any{"start": float64(s)}
		}
	}
	return []Node{l}
}

// taskBox 找列表项开头的复选框（GitHub 写法 <li><input type="checkbox" checked> …）。
func taskBox(li *xhtml.Node) (bool, bool) {
	var found, checked bool
	var walk func(x *xhtml.Node, depth int)
	walk = func(x *xhtml.Node, depth int) {
		if found || depth > 3 {
			return
		}
		for ch := x.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type == xhtml.ElementNode {
				t := strings.ToLower(ch.Data)
				if t == "input" && strings.EqualFold(attrOr(ch, "type"), "checkbox") {
					found = true
					_, checked = getAttr(ch, "checked")
					return
				}
				if t == "ul" || t == "ol" {
					continue
				}
				walk(ch, depth+1)
				if found {
					return
				}
			} else if ch.Type == xhtml.TextNode && strings.TrimSpace(ch.Data) != "" {
				return
			}
		}
	}
	walk(li, 0)
	return checked, found
}

func (c *hconv) table(n *xhtml.Node) []Node {
	var rows []Node
	var walk func(x *xhtml.Node)
	walk = func(x *xhtml.Node) {
		for ch := x.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type != xhtml.ElementNode {
				continue
			}
			switch strings.ToLower(ch.Data) {
			case "thead", "tbody", "tfoot":
				walk(ch)
			case "tr":
				row := Node{Type: tTableRow}
				for td := ch.FirstChild; td != nil; td = td.NextSibling {
					if td.Type != xhtml.ElementNode {
						continue
					}
					t := strings.ToLower(td.Data)
					if t != "td" && t != "th" {
						continue
					}
					ct := tTableCell
					if t == "th" {
						ct = tTableHeader
					}
					cell := Node{Type: ct, Content: c.blocks(td, false)}
					if v, err := strconv.Atoi(attrOr(td, "colspan")); err == nil && v > 1 {
						setAttr(&cell, "colspan", float64(v))
					}
					if v, err := strconv.Atoi(attrOr(td, "rowspan")); err == nil && v > 1 {
						setAttr(&cell, "rowspan", float64(v))
					}
					row.Content = append(row.Content, cell)
				}
				if len(row.Content) > 0 {
					rows = append(rows, row)
				}
			}
		}
	}
	walk(n)
	if len(rows) == 0 {
		return nil
	}
	return []Node{{Type: tTable, Content: rows}}
}

// image 转换 <img>。data: 图片转成待上传的图片块。
func (c *hconv) image(n *xhtml.Node) *Node {
	src := strings.TrimSpace(attrOr(n, "src"))
	img := Node{Type: tImage, Attrs: map[string]any{"src": ""}}
	if strings.HasPrefix(strings.ToLower(src), "data:image/") {
		c.pending = append(c.pending, src)
		img.Attrs["\x00data"] = src
	} else if u := safeURL(src); u != "" {
		img.Attrs["src"] = u
	} else {
		return nil
	}
	if a := attrOr(n, "alt"); a != "" {
		img.Attrs["alt"] = a
	}
	if t := attrOr(n, "title"); t != "" {
		img.Attrs["title"] = t
	}
	if w, err := strconv.Atoi(strings.TrimSuffix(attrOr(n, "width"), "px")); err == nil && w > 0 {
		img.Attrs["width"] = float64(w)
	}
	return &img
}

// safeURL 只保留安全的地址：http(s)、mailto、站内路径、lemon://。
func safeURL(u string) string {
	u = strings.TrimSpace(u)
	low := strings.ToLower(u)
	switch {
	case strings.HasPrefix(low, "http://"), strings.HasPrefix(low, "https://"), strings.HasPrefix(low, "mailto:"),
		strings.HasPrefix(low, "lemon://"), strings.HasPrefix(low, "tel:"):
		return u
	case strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//"), strings.HasPrefix(u, "#"):
		return u
	}
	return ""
}

var (
	reFontWeight = regexp.MustCompile(`font-weight\s*:\s*(bold|bolder|[6-9]00)`)
	reFontNormal = regexp.MustCompile(`font-weight\s*:\s*(normal|[1-4]00)`)
	reItalic     = regexp.MustCompile(`font-style\s*:\s*italic`)
	reUnderline  = regexp.MustCompile(`text-decoration[^;]*underline`)
	reStrike     = regexp.MustCompile(`text-decoration[^;]*line-through`)
	reSuper      = regexp.MustCompile(`vertical-align\s*:\s*super`)
	reSub        = regexp.MustCompile(`vertical-align\s*:\s*sub`)
)

// inlineMarks 计算行内元素带来的标记。
func inlineMarks(n *xhtml.Node, tag string, marks []Mark) []Mark {
	ms := cloneMarks(marks)
	style := strings.ToLower(attrOr(n, "style"))
	add := func(m Mark) { ms = addToSet(ms, m) }
	switch tag {
	case "b", "strong":
		if !reFontNormal.MatchString(style) {
			add(Mark{Type: mBold})
		}
	case "i", "em", "cite", "var", "dfn":
		add(Mark{Type: mItalic})
	case "u", "ins":
		add(Mark{Type: mUnderline})
	case "s", "strike", "del":
		add(Mark{Type: mStrike})
	case "code", "kbd", "samp", "tt":
		add(Mark{Type: mCode})
	case "sub":
		add(Mark{Type: mSubscript})
	case "sup":
		add(Mark{Type: mSuperscript})
	case "mark":
		c := attrOr(n, "data-bg")
		if !validColor(c, false) {
			c = "yellow"
		}
		add(Mark{Type: mHighlight, Attrs: map[string]any{"color": c}})
	case "a":
		if h := safeURL(attrOr(n, "href")); h != "" {
			add(Mark{Type: mLink, Attrs: map[string]any{"href": h}})
		}
	case "span", "font":
		if c := attrOr(n, "data-color"); validColor(c, false) {
			add(Mark{Type: mTextColor, Attrs: map[string]any{"color": c}})
		}
	}
	if style != "" {
		if reFontWeight.MatchString(style) {
			add(Mark{Type: mBold})
		}
		if reItalic.MatchString(style) {
			add(Mark{Type: mItalic})
		}
		if reUnderline.MatchString(style) {
			add(Mark{Type: mUnderline})
		}
		if reStrike.MatchString(style) {
			add(Mark{Type: mStrike})
		}
		if reSuper.MatchString(style) {
			add(Mark{Type: mSuperscript})
		}
		if reSub.MatchString(style) {
			add(Mark{Type: mSubscript})
		}
	}
	return ms
}

// atomAttrNames 是网页版原子块的属性（HTML 里写成小写的 data-*）。
var atomAttrNames = map[string][]string{
	tMathBlock: {"latex"}, tMermaid: {"code"}, tGraphviz: {"code", "engine"}, tMindmap: {"data"},
	tWhiteboard: {"data", "title"}, tChart: {"data"}, tChildPage: {"pageId"}, tChildDatabase: {"pageId", "viewId"},
	tLinkToPage: {"pageId"}, tImage: {"src", "alt", "title", "width", "align"}, tFileBlock: {"src", "name", "size", "mime"},
	tVideo: {"src", "title"}, tAudio: {"src", "title"}, tBookmark: {"url", "title", "description", "image"},
	tEmbed: {"url", "height"}, tTOC: {}, tBreadcrumb: {}, tHorizontalRule: {},
}

// dataType 处理网页版 / 本程序复制出来的 data-type 元素，处理了返回真。
func (c *hconv) dataType(r *run, n *xhtml.Node, dt string, marks []Mark) bool {
	switch dt {
	case "mention":
		m := Node{Type: tMention, Attrs: map[string]any{}, Marks: cloneMarks(marks)}
		kind := attrOr(n, "data-kind")
		switch kind {
		case "date":
			m.Attrs["kind"] = "date"
			m.Attrs["date"] = attrOr(n, "data-date")
			if e := attrOr(n, "data-end"); e != "" {
				m.Attrs["endDate"] = e
			}
		case "user":
			m.Attrs["kind"] = "user"
			m.Attrs["id"] = attrOr(n, "data-id")
		default:
			m.Attrs["kind"] = "page"
			m.Attrs["id"] = attrOr(n, "data-id")
		}
		r.inl = append(r.inl, cell{node: &m})
		return true
	case "mathInline":
		r.inl = append(r.inl, cell{node: &Node{Type: tMathInline, Attrs: map[string]any{"latex": attrOr(n, "data-latex")}, Marks: cloneMarks(marks)}})
		return true
	case "callout":
		r.flush()
		kids := c.blocks(n, false)
		cl := Node{Type: tCallout, Attrs: map[string]any{}, Content: kids}
		if ic := attrOr(n, "icon"); ic != "" {
			cl.Attrs["icon"] = ic
		} else {
			cl.Attrs["icon"] = "icon:info"
		}
		if col := attrOr(n, "data-block-color"); validColor(col, true) {
			cl.Attrs["color"] = col
		}
		r.out = append(r.out, cl)
		return true
	case "toggle":
		r.flush()
		var title []cell
		var body []Node
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type != xhtml.ElementNode {
				continue
			}
			switch attrOr(ch, "data-type") {
			case "toggleTitle":
				rr := &run{c: c}
				for x := ch.FirstChild; x != nil; x = x.NextSibling {
					c.node(rr, x, nil)
				}
				title = trimCells(rr.inl)
			case "toggleBody":
				body = append(body, c.blocks(ch, false)...)
			}
		}
		t := Node{Type: tToggleTitle}
		setLeafCells(&t, title)
		attrs := map[string]any{"open": attrOr(n, "open") != "false"}
		if lv, err := strconv.Atoi(attrOr(n, "level")); err == nil && lv > 0 && lv <= 3 {
			attrs["level"] = float64(lv)
		}
		if col := attrOr(n, "data-block-color"); validColor(col, true) {
			attrs["color"] = col
		}
		r.out = append(r.out, Node{Type: tToggle, Attrs: attrs, Content: []Node{t, {Type: tToggleBody, Content: body}}})
		return true
	case "columns":
		r.flush()
		cols := Node{Type: tColumns}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type == xhtml.ElementNode && attrOr(ch, "data-type") == "column" {
				col := Node{Type: tColumn, Content: c.blocks(ch, false)}
				if w, err := strconv.ParseFloat(attrOr(ch, "width"), 64); err == nil && w > 0 {
					col.Attrs = map[string]any{"width": w}
				}
				cols.Content = append(cols.Content, col)
			}
		}
		r.out = append(r.out, cols)
		return true
	case "syncedBlock":
		r.flush()
		sb := Node{Type: tSyncedBlock}
		if s := attrOr(n, "sourceId"); s != "" {
			sb.Attrs = map[string]any{"sourceId": s}
		} else {
			sb.Content = c.blocks(n, false)
		}
		r.out = append(r.out, sb)
		return true
	case "taskList":
		return false
	}
	names, ok := atomAttrNames[dt]
	if !ok {
		return false
	}
	r.flush()
	a := Node{Type: dt, Attrs: map[string]any{}}
	for _, k := range names {
		v, has := getAttr(n, "data-"+strings.ToLower(k))
		if !has {
			continue
		}
		a.Attrs[k] = decodeDataValue(k, v)
	}
	if dt == tImage {
		if s, _ := a.Attrs["src"].(string); s != "" && safeURL(s) == "" {
			a.Attrs["src"] = ""
		}
		if a.Attrs["src"] == nil {
			a.Attrs["src"] = ""
		}
	}
	if len(a.Attrs) == 0 {
		a.Attrs = nil
	}
	r.out = append(r.out, a)
	return true
}

// decodeDataValue 按网页版 atoms.ts 的 decode：数字与 JSON 对象还原，其余是字符串。
func decodeDataValue(k, v string) any {
	switch k {
	case "width", "height", "size":
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
		return nil
	case "data":
		var x any
		if json.Unmarshal([]byte(v), &x) == nil {
			return x
		}
		return nil
	}
	return v
}
