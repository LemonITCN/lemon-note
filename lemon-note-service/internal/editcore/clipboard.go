package editcore

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/lnmd"
)

// ---------- 复制 ----------

// CopyRequest 是 edit.copy 的参数：窗口与选区同 edit.apply，titles / users 给提及与页面块显示标题。
type CopyRequest struct {
	Blocks []Node            `json:"blocks"`
	Before *Node             `json:"before,omitempty"`
	After  *Node             `json:"after,omitempty"`
	Sel    Selection         `json:"sel"`
	Titles map[string]string `json:"titles,omitempty"`
	Users  map[string]string `json:"users,omitempty"`
}

// Copy 生成选区的剪贴板内容（Markdown、纯文本、HTML、内部块 JSON）。光标折叠时返回空内容。
func Copy(req CopyRequest) (*Clipboard, error) {
	r := Request{Blocks: req.Blocks, Before: req.Before, After: req.After, Sel: req.Sel, Cmd: "select_all"}
	e := &ed{req: &r, inJSON: map[string]string{}}
	var win []Node
	if req.Before != nil {
		win = append(win, clone(*req.Before))
	}
	for i := range req.Blocks {
		win = append(win, clone(req.Blocks[i]))
	}
	if req.After != nil {
		win = append(win, clone(*req.After))
	}
	e.doc = Node{Type: tDoc, Content: win}
	if err := e.placeSel(req.Sel); err != nil {
		return nil, err
	}
	cb := e.clipboard(req.Titles, req.Users)
	return cb, nil
}

func renderOpts(titles, users map[string]string) lnmd.RenderOptions {
	return lnmd.RenderOptions{
		PageTitle: func(id string) (string, bool) { t, ok := titles[id]; return t, ok },
		UserName:  func(id string) (string, bool) { t, ok := users[id]; return t, ok },
	}
}

// clipboard 按当前选区生成剪贴板内容（不改树）。
func (e *ed) clipboard(titles, users map[string]string) *Clipboard {
	empty := &Clipboard{Blocks: []Node{}}
	if e.selBlocks != nil {
		var bs []Node
		for _, i := range e.selectedTops() {
			c := clone(e.doc.Content[i])
			stripSelMarkers(&c)
			bs = append(bs, c)
		}
		return blocksClipboard(bs, titles, users)
	}
	if np := e.nodeSel(); np != nil {
		c := clone(*e.at(unitOf(&e.doc, np)))
		stripSelMarkers(&c)
		return blocksClipboard([]Node{c}, titles, users)
	}
	var p path
	walkNodes(&e.doc, nil, func(n *Node, q path) bool {
		if p != nil {
			return false
		}
		if isTextblock(n.Type) {
			for _, c := range n.Content {
				if c.Type == tSel {
					p = append(path(nil), q...)
				}
			}
			return false
		}
		return true
	})
	if p == nil {
		return empty
	}
	cs, a, h := takeSentinels(leafCells(e.at(p)))
	if h < 0 {
		h = a
	}
	lo, hi := a, h
	if lo > hi {
		lo, hi = hi, lo
	}
	if lo == hi {
		return empty
	}
	part := cs[lo:hi]
	n := e.at(p)
	if n.Type == tCodeBlock {
		txt := plainOf(part)
		para := Node{Type: tParagraph, Content: fromCells(textCellsInline(txt, nil))}
		return &Clipboard{Markdown: txt, Text: txt, HTML: "<pre><code>" + esc(txt) + "</code></pre>", Blocks: []Node{para}, Inline: true}
	}
	content := fromCells(part)
	para := Node{Type: tParagraph, Content: content}
	md := strings.TrimSpace(lnmd.RenderBlock(para, renderOpts(titles, users)))
	return &Clipboard{
		Markdown: md,
		Text:     textOf(part),
		HTML:     InlineToHTML(content, titles, users),
		Blocks:   []Node{para},
		Inline:   true,
	}
}

func blocksClipboard(bs []Node, titles, users map[string]string) *Clipboard {
	var text []string
	for i := range bs {
		text = append(text, plainTextOf(&bs[i]))
	}
	return &Clipboard{
		Markdown: strings.TrimSpace(lnmd.Render(bs, renderOpts(titles, users))),
		Text:     strings.Join(text, "\n"),
		HTML:     BlocksToHTML(bs, titles, users),
		Blocks:   bs,
	}
}

type cutArgs struct {
	Titles map[string]string `json:"titles"`
	Users  map[string]string `json:"users"`
}

// cmdCut 剪切：结果的 clipboard 是被剪掉的内容，同时把它从文档里删掉（文字删选中部分，块与原子块整块删除）。
func cmdCut(e *ed, raw json.RawMessage) error {
	var args cutArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	cb := e.clipboard(args.Titles, args.Users)
	e.res.Clipboard = cb
	if e.selBlocks != nil || e.nodeSel() != nil {
		return cmdDeleteBlocks(e, raw)
	}
	p, cs, a, h := e.textSel()
	if p == nil || a == h {
		if p != nil {
			e.writeSel(p, cs, a, h)
		}
		return e.noop()
	}
	cs, k := deleteRange(cs, a, h)
	e.writeSel(p, cs, k, k)
	e.selSet = true
	return nil
}

// ---------- 粘贴 ----------

type pasteArgs struct {
	Text   string    `json:"text"`
	HTML   string    `json:"html"`
	Blocks []Node    `json:"blocks"` // 本程序复制出来的内部块 JSON（Clipboard.blocks）
	Inline bool      `json:"inline"` // Clipboard.inline
	Mode   string    `json:"mode"`   // auto（默认）| plain（Cmd+Shift+V 粘贴为纯文本）| markdown
	Files  []FileRef `json:"files"`
}

var reSingleURL = regexp.MustCompile(`(?i)^(https?://\S+|www\.\S+\.\S+)$`)

// cmdPaste 粘贴。优先级：文件（插入图片 / 视频 / 音频 / 附件占位块并产生 upload 副作用）> 代码块里一律按纯文本 >
// 内部块 JSON > plain 模式 > HTML（清洗后转换）> 文本（像 Markdown 就按增强 Markdown 解析，否则按行成段落）。
// 选中文字时粘贴一个网址 = 给选中文字加链接；光标处粘贴单个网址 = 插入带链接的网址。
//
// 插入规则（与网页版 ProseMirror 一致）：只有一个段落时并进当前行；多个块时当前行在光标处拆开，第一段并进
// 前半、最后一段并进后半，中间的块插在中间；当前行是空段落时整体替换。列表项里粘贴的段落成为同级新项；
// 表格单元格里只粘贴文字（块之间换成软换行）；块选择时替换选中的块。
func cmdPaste(e *ed, raw json.RawMessage) error {
	var args pasteArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	if len(args.Files) > 0 {
		return e.pasteFiles(args.Files)
	}
	// 块选择 / 节点选区：在后面插入（块选择时替换）
	if e.selBlocks != nil || e.nodeSel() != nil {
		frag, _ := e.pasteFragment(args, false)
		if len(frag) == 0 {
			return e.noop()
		}
		return e.pasteReplacingSelection(frag)
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	n := e.at(p)
	lo, hi := a, h
	if lo > hi {
		lo, hi = hi, lo
	}
	if n.Type == tCodeBlock {
		txt := args.Text
		if txt == "" && args.HTML != "" {
			var parts []string
			for _, b := range HTMLToBlocks(args.HTML) {
				parts = append(parts, plainTextOf(&b))
			}
			txt = strings.Join(parts, "\n")
		}
		if txt == "" && len(args.Blocks) > 0 {
			var parts []string
			for i := range args.Blocks {
				parts = append(parts, plainTextOf(&args.Blocks[i]))
			}
			txt = strings.Join(parts, "\n")
		}
		txt = strings.ReplaceAll(strings.ReplaceAll(txt, "\r\n", "\n"), "\r", "\n")
		cs = spliceCells(cs, lo, hi)
		ins := textCells(txt, nil)
		cs = spliceCells(cs, lo, lo, ins...)
		e.writeSel(p, cs, lo+len(ins), lo+len(ins))
		e.selSet = true
		return nil
	}
	// 选中文字时粘贴网址：加链接
	if t := strings.TrimSpace(args.Text); lo != hi && len(args.Blocks) == 0 && reSingleURL.MatchString(t) && args.Mode != "plain" {
		href := NormalizeHref(t)
		if href != "" {
			cs = removeMarkRange(cs, lo, hi, mLink)
			cs = addMarkRange(cs, lo, hi, Mark{Type: mLink, Attrs: map[string]any{"href": href}})
			e.writeSel(p, cs, a, h)
			e.selSet = true
			e.res.Rule = "link"
			return nil
		}
	}
	frag, inline := e.pasteFragment(args, true)
	e.insertFragment(p, cs, lo, hi, frag, inline)
	return nil
}

// pasteFragment 把剪贴板内容转换成块片段。inlineOK 为真时单行纯文本当作行内内容。
func (e *ed) pasteFragment(args pasteArgs, inlineOK bool) ([]Node, bool) {
	text := strings.ReplaceAll(strings.ReplaceAll(args.Text, "\r\n", "\n"), "\r", "\n")
	switch {
	case len(args.Blocks) > 0:
		var out []Node
		for i := range args.Blocks {
			out = append(out, e.freshIDs(clone(args.Blocks[i])))
		}
		return out, args.Inline && len(out) == 1 && out[0].Type == tParagraph
	case args.Mode == "plain":
		return e.plainFragment(text), inlineOK && !strings.Contains(strings.TrimRight(text, "\n"), "\n")
	case args.HTML != "" && args.Mode != "markdown":
		bs := HTMLToBlocks(args.HTML)
		if len(bs) == 0 && text != "" {
			return e.plainFragment(text), inlineOK && !strings.Contains(strings.TrimRight(text, "\n"), "\n")
		}
		var out []Node
		for i := range bs {
			n := e.freshIDs(bs[i])
			walkNodes(&n, nil, func(x *Node, _ path) bool {
				if x.Type == tImage && x.Attrs != nil {
					if d, ok := x.Attrs["\x00data"].(string); ok {
						delete(x.Attrs, "\x00data")
						mime := "image/png"
						if semi := strings.IndexAny(d, ";,"); semi > 5 {
							mime = d[5:semi]
						}
						e.tagEffect(x, SideEffect{Kind: "upload", File: &FileRef{Mime: mime}, Data: d})
					}
				}
				return !isTextblock(x.Type)
			})
			out = append(out, n)
		}
		return out, false
	}
	if text == "" {
		return nil, false
	}
	if reSingleURL.MatchString(strings.TrimSpace(text)) {
		t := strings.TrimSpace(text)
		href := NormalizeHref(t)
		p := Node{Type: tParagraph, Content: []Node{{Type: tText, Text: t, Marks: []Mark{{Type: mLink, Attrs: map[string]any{"href": href}}}}}}
		return []Node{p}, true
	}
	if args.Mode == "markdown" || looksLikeMarkdown(text) {
		bs, err := lnmd.Parse(text)
		if err == nil && len(bs) > 0 {
			var out []Node
			for i := range bs {
				out = append(out, e.freshIDs(bs[i]))
			}
			return out, false
		}
	}
	return e.plainFragment(text), inlineOK && !strings.Contains(strings.TrimRight(text, "\n"), "\n")
}

// plainFragment 纯文本按行成段落（与 ProseMirror 的纯文本粘贴相同）；只有一行时是一个段落。
func (e *ed) plainFragment(text string) []Node {
	text = strings.TrimRight(text, "\n")
	var out []Node
	for _, line := range strings.Split(text, "\n") {
		p := Node{Type: tParagraph}
		setLeafCells(&p, textCells(strings.ReplaceAll(line, "\t", "    "), nil))
		out = append(out, e.withIDs(p))
	}
	return out
}

var mdSignals = []*regexp.Regexp{
	regexp.MustCompile(`(?m)^#{1,6}\s+\S`),
	regexp.MustCompile(`(?m)^\s*[-*+]\s+\S`),
	regexp.MustCompile(`(?m)^\s*\d+[.)]\s+\S`),
	regexp.MustCompile(`(?m)^\s*[-*+]\s+\[[ xX]\]\s`),
	regexp.MustCompile(`(?m)^>\s?\S`),
	regexp.MustCompile("(?m)^```"),
	regexp.MustCompile(`(?m)^\|.*\|\s*$`),
	regexp.MustCompile(`\*\*[^*\n]+\*\*`),
	regexp.MustCompile(`\[[^\]\n]+\]\([^)\s]+\)`),
	regexp.MustCompile("`[^`\n]+`"),
	regexp.MustCompile(`(?m)^(?:---|\*\*\*|___)\s*$`),
	regexp.MustCompile(`(?m)^\$\$\s*$`),
	regexp.MustCompile(`<(?:callout|details|columns|mention-page|mention-user|mention-date|empty-block)\b`),
}

// looksLikeMarkdown 判断纯文本像不像 Markdown（Notion 同样会把粘贴的 Markdown 转成块）。
func looksLikeMarkdown(s string) bool {
	for _, re := range mdSignals {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// insertFragment 把片段插入叶子 p 的 [lo, hi) 处。
func (e *ed) insertFragment(p path, cs []cell, lo, hi int, frag []Node, inline bool) {
	cs = spliceCells(cs, lo, hi)
	k := lo
	n := e.at(p)
	e.selSet = true
	if len(frag) == 0 {
		e.writeSel(p, cs, k, k)
		return
	}
	// 单元格里只粘文字
	if nearestCell(&e.doc, p) != nil || n.Type == tToggleTitle && len(frag) == 1 {
		var ins []cell
		for i := range frag {
			if i > 0 {
				ins = append(ins, cell{node: &Node{Type: tHardBreak}})
			}
			ins = append(ins, fragCells(&frag[i])...)
		}
		cs = spliceCells(cs, k, k, ins...)
		e.writeSel(p, cs, k+len(ins), k+len(ins))
		return
	}
	if inline || (len(frag) == 1 && frag[0].Type == tParagraph) {
		ins := fragCells(&frag[0])
		cs = spliceCells(cs, k, k, ins...)
		e.writeSel(p, cs, k+len(ins), k+len(ins))
		return
	}
	left := append([]cell(nil), cs[:k]...)
	right := append([]cell(nil), cs[k:]...)
	u := unitOf(&e.doc, p)
	plainUnit := u.equal(p) && n.Type == tParagraph
	// 空段落：整体替换
	if plainUnit && len(left) == 0 && len(right) == 0 {
		last := len(frag) - 1
		setCaretAtEndOfNode(&frag[last])
		if len(p) == 1 {
			if id := nodeID(n); id != "" {
				setAttr(&frag[0], "id", id)
			}
		}
		replaceAt(&e.doc, p, frag...)
		e.fixListJoin(p, len(frag))
		return
	}
	rest := frag
	if rest[0].Type == tParagraph {
		left = append(left, fragCells(&rest[0])...)
		rest = rest[1:]
	}
	var tail []Node
	if len(rest) > 0 && rest[len(rest)-1].Type == tParagraph {
		last := &rest[len(rest)-1]
		lc := fragCells(last)
		all := append(append(lc, sentinelCell("a"), sentinelCell("h")), right...)
		setLeafCells(last, all)
	} else if len(right) > 0 || len(rest) == 0 {
		np := Node{Type: tParagraph, Attrs: textAttrsForSplit(n)}
		setLeafCells(&np, append([]cell{sentinelCell("a"), sentinelCell("h")}, right...))
		tail = []Node{e.withIDs(np)}
	} else {
		setCaretAtEndOfNode(&rest[len(rest)-1])
	}
	setLeafCells(n, left)
	ins := append(append([]Node(nil), rest...), tail...)
	if len(ins) == 0 {
		return
	}
	switch {
	case n.Type == tToggleTitle:
		tp := p.parent()
		if attrBool(e.at(tp), "open") {
			insertAt(&e.doc, tp.child(1), 0, ins...)
		} else {
			insertAt(&e.doc, tp.parent(), tp.last()+1, ins...)
		}
	case isItem(e.at(u).Type):
		lt := e.at(u.parent()).Type
		var items []Node
		for _, b := range ins {
			switch {
			case b.Type == tParagraph:
				items = append(items, convertItem(e.withIDs(Node{Type: tListItem, Content: []Node{b}}), lt))
			case isList(b.Type):
				for _, it := range b.Content {
					items = append(items, convertItem(it, lt))
				}
			default:
				if len(items) > 0 {
					items[len(items)-1].Content = append(items[len(items)-1].Content, b)
				} else {
					it := e.at(u)
					it.Content = append(it.Content, b)
				}
			}
		}
		insertAt(&e.doc, u.parent(), u.last()+1, items...)
	default:
		insertAt(&e.doc, p.parent(), p.last()+1, ins...)
		e.fixListJoin(p.sibling(p.last()+1), len(ins))
	}
}

// fixListJoin 粘贴进来的列表与紧挨着的同类型列表合并。
func (e *ed) fixListJoin(first path, count int) {
	cp := first.parent()
	for i := first.last() + count; i >= first.last()-1; i-- {
		e.joinAdjacentLists(cp, i)
	}
}

// fragCells 取片段里一个块的行内内容（不是文本块时取文字）。
func fragCells(n *Node) []cell {
	if isTextblock(n.Type) {
		cs := toCells(n.Content)
		if n.Type == tCodeBlock {
			cs = inlineFromCode(cs)
		}
		return cs
	}
	return textCellsInline(plainTextOf(n), nil)
}

// setCaretAtEndOfNode 在节点最后一个叶子末尾放哨兵（原子块则选中它）。
func setCaretAtEndOfNode(n *Node) {
	lp := lastLeaf(n, nil)
	if lp == nil {
		setAttr(n, aSel, true)
		return
	}
	leaf := nodeAt(n, lp)
	if !isTextblock(leaf.Type) {
		setAttr(leaf, aSel, true)
		return
	}
	cs := toCells(leaf.Content)
	cs = append(cs, sentinelCell("a"), sentinelCell("h"))
	setLeafCells(leaf, cs)
}

// pasteReplacingSelection 块选择时替换选中块；节点选区时插在原子块后面。
func (e *ed) pasteReplacingSelection(frag []Node) error {
	setCaretAtEndOfNode(&frag[len(frag)-1])
	if e.selBlocks != nil {
		tops := e.selectedTops()
		if len(tops) == 0 {
			return e.noop()
		}
		e.clearSel()
		at := tops[0]
		for k := len(tops) - 1; k >= 0; k-- {
			removeAt(&e.doc, path{tops[k]})
		}
		insertAt(&e.doc, nil, at, frag...)
		e.selSet = true
		e.fixListJoin(path{at}, len(frag))
		return nil
	}
	q := e.nodeSel()
	u := unitOf(&e.doc, q)
	delAttr(e.at(q), aSel)
	e.insertAfterUnit(u, frag...)
	e.selSet = true
	return nil
}

// pasteFiles 粘贴 / 拖入文件：按类型插入图片、视频、音频、附件占位块（与网页版 filedrop 相同），每个文件一个
// upload 副作用；界面上传完成后用 set_attrs 把 src 等写回。
func (e *ed) pasteFiles(files []FileRef) error {
	var ns []Node
	for _, f := range files {
		mime := strings.ToLower(f.Mime)
		var n Node
		switch {
		case strings.HasPrefix(mime, "image/"):
			n = Node{Type: tImage, Attrs: map[string]any{"src": ""}}
		case strings.HasPrefix(mime, "video/"):
			n = Node{Type: tVideo}
		case strings.HasPrefix(mime, "audio/"):
			n = Node{Type: tAudio}
		default:
			n = Node{Type: tFileBlock, Attrs: map[string]any{}}
			if f.Name != "" {
				n.Attrs["name"] = f.Name
			}
			if f.Size > 0 {
				n.Attrs["size"] = float64(f.Size)
			}
			if f.Mime != "" {
				n.Attrs["mime"] = f.Mime
			}
			if len(n.Attrs) == 0 {
				n.Attrs = nil
			}
		}
		n = e.withIDs(n)
		f := f
		e.tagEffect(&n, SideEffect{Kind: "upload", File: &f})
		ns = append(ns, n)
	}
	setAttr(&ns[len(ns)-1], aSel, true)
	switch {
	case e.selBlocks != nil:
		tops := e.selectedTops()
		at := len(e.doc.Content)
		if len(tops) > 0 {
			at = tops[len(tops)-1] + 1
		}
		e.selBlocks = nil
		insertAt(&e.doc, nil, at, ns...)
	case e.nodeSel() != nil:
		q := e.nodeSel()
		delAttr(e.at(q), aSel)
		e.insertAfterUnit(unitOf(&e.doc, q), ns...)
	default:
		p, _, _, _ := e.textSel()
		if p == nil {
			return e.noop()
		}
		e.insertBlockAtLeaf(p, ns...)
	}
	e.selSet = true
	return nil
}
