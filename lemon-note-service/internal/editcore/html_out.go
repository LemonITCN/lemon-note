package editcore

import (
	"encoding/json"
	"html"
	"strconv"
	"strings"
)

// BlocksToHTML 把块渲染成剪贴板 HTML：外部程序（邮件、Word、浏览器）按普通标签显示；结构与网页版 TipTap 的
// renderHTML 一致（div[data-type]、data-* 属性），粘贴回网页版或本程序时无损。
//
// titles / users 用于给页面提及、子页面、页面链接显示标题（可为 nil）。
func BlocksToHTML(blocks []Node, titles, users map[string]string) string {
	w := &htmlWriter{titles: titles, users: users}
	for i := range blocks {
		w.block(&blocks[i])
	}
	return w.b.String()
}

// InlineToHTML 渲染一段行内内容（复制一个文本块里的一段文字时用）。
func InlineToHTML(content []Node, titles, users map[string]string) string {
	w := &htmlWriter{titles: titles, users: users}
	w.inline(content)
	return w.b.String()
}

type htmlWriter struct {
	b      strings.Builder
	titles map[string]string
	users  map[string]string
}

// colorCSS 是命名颜色在外部程序里的近似颜色（与网页版浅色主题一致）。
var colorCSS = map[string][2]string{
	"gray":   {"#787774", "#f1f1ef"},
	"brown":  {"#9f6b53", "#f4eeee"},
	"orange": {"#d9730d", "#fbecdd"},
	"yellow": {"#cb912f", "#fbf3db"},
	"green":  {"#448361", "#edf3ec"},
	"blue":   {"#337ea9", "#e7f3f8"},
	"purple": {"#9065b0", "#f6f3f9"},
	"pink":   {"#c14c8a", "#faf1f5"},
	"red":    {"#d44c47", "#fdebec"},
}

func esc(s string) string { return html.EscapeString(s) }

func (w *htmlWriter) attr(k, v string) {
	w.b.WriteString(" " + k + `="` + esc(v) + `"`)
}

// dataAttr 按网页版 atoms.ts 的 encode：字符串原样，其他值写 JSON。
func dataValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func blockStyle(n *Node) (string, string) {
	var style []string
	col := attrStr(n, "color")
	if a := attrStr(n, "textAlign"); a != "" {
		style = append(style, "text-align: "+a)
	}
	if col != "" {
		if strings.HasSuffix(col, "_background") {
			if c, ok := colorCSS[strings.TrimSuffix(col, "_background")]; ok {
				style = append(style, "background-color: "+c[1])
			}
		} else if c, ok := colorCSS[col]; ok {
			style = append(style, "color: "+c[0])
		}
	}
	return col, strings.Join(style, "; ")
}

func (w *htmlWriter) open(tag string, n *Node, extra ...string) {
	w.b.WriteString("<" + tag)
	for i := 0; i+1 < len(extra); i += 2 {
		w.attr(extra[i], extra[i+1])
	}
	if n != nil {
		col, style := blockStyle(n)
		if col != "" {
			w.attr("data-block-color", col)
		}
		if style != "" {
			w.attr("style", style)
		}
	}
	w.b.WriteString(">")
}

func (w *htmlWriter) children(n *Node) {
	for i := range n.Content {
		w.block(&n.Content[i])
	}
}

func (w *htmlWriter) block(n *Node) {
	switch n.Type {
	case tParagraph:
		w.open("p", n)
		w.inline(n.Content)
		w.b.WriteString("</p>")
	case tHeading:
		tag := "h" + strconv.Itoa(int(attrNum(n, "level", 1)))
		w.open(tag, n)
		w.inline(n.Content)
		w.b.WriteString("</" + tag + ">")
	case tBulletList:
		w.open("ul", n)
		w.children(n)
		w.b.WriteString("</ul>")
	case tOrderedList:
		if s := attrNum(n, "start", 1); s != 1 {
			w.open("ol", n, "start", strconv.Itoa(int(s)))
		} else {
			w.open("ol", n)
		}
		w.children(n)
		w.b.WriteString("</ol>")
	case tTaskList:
		w.open("ul", n, "data-type", "taskList")
		w.children(n)
		w.b.WriteString("</ul>")
	case tListItem:
		w.b.WriteString("<li>")
		w.children(n)
		w.b.WriteString("</li>")
	case tTaskItem:
		checked := "false"
		box := `<input type="checkbox" disabled>`
		if attrBool(n, "checked") {
			checked = "true"
			box = `<input type="checkbox" disabled checked>`
		}
		w.b.WriteString(`<li data-type="taskItem" data-checked="` + checked + `">` + box)
		w.children(n)
		w.b.WriteString("</li>")
	case tBlockquote:
		w.open("blockquote", n)
		w.children(n)
		w.b.WriteString("</blockquote>")
	case tCallout:
		w.open("div", n, "data-type", "callout", "icon", attrStr(n, "icon"))
		w.children(n)
		w.b.WriteString("</div>")
	case tToggle:
		lv := strconv.Itoa(int(attrNum(n, "level", 0)))
		open := "false"
		if attrBool(n, "open") {
			open = "true"
		}
		w.open("div", n, "data-type", "toggle", "open", open, "level", lv)
		if len(n.Content) > 0 {
			w.b.WriteString(`<div data-type="toggleTitle">`)
			w.inline(n.Content[0].Content)
			w.b.WriteString("</div>")
		}
		w.b.WriteString(`<div data-type="toggleBody">`)
		if len(n.Content) > 1 {
			w.children(&n.Content[1])
		}
		w.b.WriteString("</div></div>")
	case tCodeBlock:
		w.b.WriteString("<pre><code")
		if l := attrStr(n, "language"); l != "" {
			w.attr("class", "language-"+l)
		}
		w.b.WriteString(">")
		var s strings.Builder
		for _, c := range n.Content {
			s.WriteString(c.Text)
		}
		w.b.WriteString(esc(s.String()))
		w.b.WriteString("</code></pre>")
	case tHorizontalRule:
		w.b.WriteString("<hr>")
	case tTable:
		w.b.WriteString("<table><tbody>")
		for _, r := range n.Content {
			w.b.WriteString("<tr>")
			for _, c := range r.Content {
				tag := "td"
				if c.Type == tTableHeader {
					tag = "th"
				}
				var ex []string
				if cs := attrNum(&c, "colspan", 1); cs > 1 {
					ex = append(ex, "colspan", strconv.Itoa(int(cs)))
				}
				if rs := attrNum(&c, "rowspan", 1); rs > 1 {
					ex = append(ex, "rowspan", strconv.Itoa(int(rs)))
				}
				w.open(tag, nil, ex...)
				w.children(&c)
				w.b.WriteString("</" + tag + ">")
			}
			w.b.WriteString("</tr>")
		}
		w.b.WriteString("</tbody></table>")
	case tColumns:
		w.b.WriteString(`<div data-type="columns">`)
		for _, c := range n.Content {
			if wd := attrNum(&c, "width", 0); wd > 0 {
				w.b.WriteString(`<div data-type="column" width="` + strconv.FormatFloat(wd, 'f', -1, 64) + `">`)
			} else {
				w.b.WriteString(`<div data-type="column">`)
			}
			w.children(&c)
			w.b.WriteString("</div>")
		}
		w.b.WriteString("</div>")
	case tSyncedBlock:
		if s := attrStr(n, "sourceId"); s != "" {
			w.b.WriteString(`<div data-type="syncedBlock" sourceId="` + esc(s) + `"></div>`)
			return
		}
		w.b.WriteString(`<div data-type="syncedBlock">`)
		w.children(n)
		w.b.WriteString("</div>")
	default:
		if isAtom(n) {
			w.atom(n)
		}
	}
}

// atom 渲染原子块：外层 div[data-type] 带全部属性（网页版据此解析），里面放外部程序能看的替代内容。
func (w *htmlWriter) atom(n *Node) {
	w.b.WriteString(`<div data-type="` + n.Type + `"`)
	keys := make([]string, 0, len(n.Attrs))
	for k := range n.Attrs {
		if k == "id" || strings.HasPrefix(k, "\x00") {
			continue
		}
		keys = append(keys, k)
	}
	sortStrings(keys)
	for _, k := range keys {
		w.attr("data-"+strings.ToLower(k), dataValue(n.Attrs[k]))
	}
	w.b.WriteString(">")
	switch n.Type {
	case tImage:
		w.b.WriteString(`<img src="` + esc(attrStr(n, "src")) + `" alt="` + esc(attrStr(n, "alt")) + `"`)
		if wd := attrNum(n, "width", 0); wd > 0 {
			w.attr("width", strconv.Itoa(int(wd)))
		}
		w.b.WriteString(">")
	case tMathBlock:
		w.b.WriteString("$$" + esc(attrStr(n, "latex")) + "$$")
	case tMermaid, tGraphviz:
		w.b.WriteString("<pre>" + esc(attrStr(n, "code")) + "</pre>")
	case tBookmark, tEmbed:
		u := attrStr(n, "url")
		t := attrStr(n, "title")
		if t == "" {
			t = u
		}
		w.b.WriteString(`<a href="` + esc(u) + `">` + esc(t) + "</a>")
	case tFileBlock, tVideo, tAudio:
		src := attrStr(n, "src")
		name := attrStr(n, "name")
		if name == "" {
			name = attrStr(n, "title")
		}
		if name == "" {
			name = src
		}
		w.b.WriteString(`<a href="` + esc(src) + `">` + esc(name) + "</a>")
	case tChildPage, tLinkToPage, tChildDatabase:
		id := attrStr(n, "pageId")
		t := w.titles[id]
		if t == "" {
			t = id
		}
		w.b.WriteString(`<a href="lemon://page/` + esc(id) + `">` + esc(t) + "</a>")
	case tWhiteboard:
		w.b.WriteString(esc(attrStr(n, "title")))
	}
	w.b.WriteString("</div>")
}

func (w *htmlWriter) inline(content []Node) {
	for i := range content {
		n := &content[i]
		var open, close strings.Builder
		for _, m := range sortMarks(n.Marks) {
			o, c := markTags(m)
			open.WriteString(o)
			close.WriteString(c)
		}
		w.b.WriteString(open.String())
		switch n.Type {
		case tText:
			w.b.WriteString(esc(n.Text))
		case tHardBreak:
			w.b.WriteString("<br>")
		case tMention:
			kind := attrStr(n, "kind")
			w.b.WriteString(`<span data-type="mention" data-kind="` + esc(kind) + `"`)
			label := ""
			switch kind {
			case "date":
				w.attr("data-date", attrStr(n, "date"))
				if e := attrStr(n, "endDate"); e != "" {
					w.attr("data-end", e)
				}
				label = inlineAtomText(n)
			case "user":
				w.attr("data-id", attrStr(n, "id"))
				label = "@" + w.users[attrStr(n, "id")]
			default:
				w.attr("data-id", attrStr(n, "id"))
				label = w.titles[attrStr(n, "id")]
				if label == "" {
					label = attrStr(n, "id")
				}
			}
			w.b.WriteString(">" + esc(label) + "</span>")
		case tMathInline:
			w.b.WriteString(`<span data-type="mathInline" data-latex="` + esc(attrStr(n, "latex")) + `">$` + esc(attrStr(n, "latex")) + "$</span>")
		}
		w.b.WriteString(close.String())
	}
}

func markTags(m Mark) (string, string) {
	switch m.Type {
	case mBold:
		return "<strong>", "</strong>"
	case mItalic:
		return "<em>", "</em>"
	case mUnderline:
		return "<u>", "</u>"
	case mStrike:
		return "<s>", "</s>"
	case mCode:
		return "<code>", "</code>"
	case mSubscript:
		return "<sub>", "</sub>"
	case mSuperscript:
		return "<sup>", "</sup>"
	case mLink:
		return `<a href="` + esc(attrStrMark(m, "href")) + `">`, "</a>"
	case mTextColor:
		c := attrStrMark(m, "color")
		style := ""
		if v, ok := colorCSS[c]; ok {
			style = ` style="color: ` + v[0] + `"`
		}
		return `<span data-color="` + esc(c) + `"` + style + ">", "</span>"
	case mHighlight:
		c := attrStrMark(m, "color")
		if c == "" {
			c = "yellow"
		}
		style := ""
		if v, ok := colorCSS[c]; ok {
			style = ` style="background-color: ` + v[1] + `"`
		}
		return `<mark data-bg="` + esc(c) + `"` + style + ">", "</mark>"
	}
	return "", ""
}
