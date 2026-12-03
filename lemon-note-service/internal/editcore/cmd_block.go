package editcore

import (
	"encoding/json"
	"strings"
)

// ---------- Tab / Shift+Tab ----------

type indentArgs struct {
	// Unit 是代码块里缩进用的字符串，缺省为制表符。
	Unit string `json:"unit"`
}

// cmdIndent 缩进（Tab）：列表项移进上一项的子列表；非列表块成为上一块的子块（上一块是列表、折叠块、引用、
// 标注框、同步块原件时）；表格单元格里跳到下一个单元格（最后一格时在末尾加一行）；代码块里插入缩进。
// 块选择时逐块缩进。
func cmdIndent(e *ed, raw json.RawMessage) error { return e.indent(raw, false) }

// cmdOutdent 取消缩进（Shift+Tab）：嵌套列表项移到外层（后面的兄弟项成为它的子项），顶层列表项变成段落；
// 容器里的子块移出容器；表格单元格里跳到上一个单元格；代码块里去掉行首缩进。
func cmdOutdent(e *ed, raw json.RawMessage) error { return e.indent(raw, true) }

func (e *ed) indent(raw json.RawMessage, out bool) error {
	var args indentArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	if args.Unit == "" {
		args.Unit = "\t"
	}
	if e.selBlocks != nil {
		return e.indentBlocks(out)
	}
	if np := e.nodeSel(); np != nil {
		u := unitOf(&e.doc, np)
		if out {
			if _, ok := e.unnest(u); !ok {
				return e.noop()
			}
		} else if _, ok := e.nestUnder(u); !ok {
			return e.noop()
		}
		e.selSet = true
		return nil
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	n := e.at(p)
	if cellP := nearestCell(&e.doc, p); cellP != nil {
		e.writeSel(p, cs, a, h)
		dir := 1
		if out {
			dir = -1
		}
		return e.cellNav(cellP, dir)
	}
	if n.Type == tCodeBlock {
		return e.codeIndent(p, cs, a, h, args.Unit, out)
	}
	// 选区跟着块走
	e.writeSel(p, cs, a, h)
	e.selSet = true
	u := unitOf(&e.doc, p)
	if isItem(e.at(u).Type) {
		if out {
			np := e.outdentItem(u)
			if !isItem(e.at(np).Type) {
				e.joinAdjacentLists(np.parent(), np.last())
			}
			return nil
		}
		if _, ok := e.indentItem(u); !ok {
			e.res.Noop = true
		}
		return nil
	}
	if out {
		if _, ok := e.unnest(u); !ok {
			e.res.Noop = true
		}
		return nil
	}
	if _, ok := e.nestUnder(u); !ok {
		e.res.Noop = true
	}
	return nil
}

func (e *ed) indentBlocks(out bool) error {
	if out {
		return e.noop()
	}
	sel := append([]string(nil), e.selBlocks...)
	var result []string
	moved := false
	for _, id := range sel {
		i := topIndexOf(&e.doc, id)
		if i < 0 {
			continue
		}
		np, ok := e.nestUnder(path{i})
		if !ok {
			result = append(result, id)
			continue
		}
		moved = true
		result = append(result, nodeID(&e.doc.Content[np[0]]))
	}
	if !moved {
		return e.noop()
	}
	e.selectBlocks(dedupe(result))
	return nil
}

func dedupe(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// codeIndent 代码块里的缩进：没有选中多行时在光标处插入缩进；选中多行时给每行行首加 / 去缩进。
func (e *ed) codeIndent(p path, cs []cell, a, h int, unit string, out bool) error {
	lo, hi := a, h
	if lo > hi {
		lo, hi = hi, lo
	}
	txt := []rune(plainOf(cs))
	multi := false
	for i := lo; i < hi; i++ {
		if txt[i] == '\n' {
			multi = true
		}
	}
	if !out && !multi {
		cs, k := deleteRange(cs, a, h)
		ins := textCells(unit, nil)
		cs = spliceCells(cs, k, k, ins...)
		e.writeSel(p, cs, k+len(ins), k+len(ins))
		e.selSet = true
		return nil
	}
	// 选区覆盖的每一行的行首（选区恰好停在下一行行首时不算那一行）
	start := lo
	for start > 0 && txt[start-1] != '\n' {
		start--
	}
	lines := []int{start}
	for i := start; i < hi; i++ {
		if txt[i] == '\n' && i+1 < hi {
			lines = append(lines, i+1)
		}
	}
	na, nh := a, h
	for i := len(lines) - 1; i >= 0; i-- {
		at := lines[i]
		if out {
			cur := []rune(plainOf(cs))
			rm := 0
			if at < len(cur) && cur[at] == '\t' {
				rm = 1
			} else {
				for rm < 4 && at+rm < len(cur) && cur[at+rm] == ' ' {
					rm++
				}
			}
			if rm == 0 {
				continue
			}
			cs = spliceCells(cs, at, at+rm)
			if na > at {
				na = max(at, na-rm)
			}
			if nh > at {
				nh = max(at, nh-rm)
			}
			continue
		}
		ins := textCells(unit, nil)
		cs = spliceCells(cs, at, at, ins...)
		if na >= at {
			na += len(ins)
		}
		if nh >= at {
			nh += len(ins)
		}
	}
	e.writeSel(p, cs, na, nh)
	e.selSet = true
	return nil
}

// cellNav 在表格单元格之间移动（dir = 1 下一格，-1 上一格），最后一格再往后时加一行。移到的单元格内容全选
// （与网页版 goToNextCell 一致）。
func (e *ed) cellNav(cellP path, dir int) error {
	tblP := cellP.parent().parent()
	var cells []path
	tbl := e.at(tblP)
	for r := range tbl.Content {
		for c := range tbl.Content[r].Content {
			cells = append(cells, tblP.child(r).child(c))
		}
	}
	i := indexOfPath(cells, cellP)
	j := i + dir
	if j < 0 {
		e.res.Noop = true
		e.selSet = true
		return nil
	}
	if j >= len(cells) {
		last := tbl.Content[len(tbl.Content)-1]
		row := Node{Type: tTableRow}
		for _, c := range last.Content {
			nc := Node{Type: tTableCell, Content: []Node{e.withIDs(para())}}
			if cs := attrNum(&c, "colspan", 1); cs > 1 {
				setAttr(&nc, "colspan", cs)
			}
			row.Content = append(row.Content, nc)
		}
		tbl.Content = append(tbl.Content, row)
		j = len(cells)
		cells = append(cells, tblP.child(len(tbl.Content)-1).child(0))
	}
	target := firstLeaf(&e.doc, cells[j])
	n := e.at(target)
	e.rangeAt(target, 0, len(stripSentinels(leafCells(n))))
	return nil
}

// ---------- 转换为 ----------

type turnArgs struct {
	Type string `json:"type"`
}

// TurnIntoKinds 是「转换为」的目标（与网页版块菜单的转换项相同，另加折叠块、折叠标题、标注框）。
var TurnIntoKinds = []string{"text", "h1", "h2", "h3", "bullet", "numbered", "todo", "toggle", "toggle_h1", "toggle_h2", "toggle_h3", "quote", "callout", "code"}

// cmdTurnInto 把选区所在的块（或块选择里的每一块）转换成别的类型，文字、颜色与子块保留：
// 列表项只转换这一项（列表在此拆开），整个列表被块选择时整体换类型；转成列表、折叠块、引用、标注框时
// 原来的子块成为新块的子块，转成正文、标题、代码时子块提到后面。顶层块转换后沿用原来的 id。
func cmdTurnInto(e *ed, raw json.RawMessage) error {
	var args turnArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	if !validTurn(args.Type) {
		return badRequest("不支持转换为 %s", args.Type)
	}
	if e.selBlocks != nil {
		return e.turnBlocks(args.Type)
	}
	if np := e.nodeSel(); np != nil {
		return e.noop()
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	e.writeSel(p, cs, a, h)
	e.selSet = true
	u := turnUnitOf(e, p)
	if _, ok := e.turnUnit(u, args.Type); !ok {
		e.res.Noop = true
	}
	return nil
}

func validTurn(k string) bool {
	for _, x := range TurnIntoKinds {
		if x == k {
			return true
		}
	}
	return false
}

// turnUnitOf 是「转换为」作用的单元：引用 / 标注框的第一块代表整个容器（Notion 里引用、标注框是一个块）。
func turnUnitOf(e *ed, p path) path {
	u := unitOf(&e.doc, p)
	if u.equal(p) && len(p) >= 2 && p.last() == 0 {
		ct := e.at(p.parent()).Type
		if ct == tBlockquote || ct == tCallout {
			return p.parent()
		}
	}
	return u
}

func (e *ed) turnBlocks(kind string) error {
	sel := append([]string(nil), e.selBlocks...)
	var out []string
	changed := false
	for _, id := range sel {
		i := topIndexOf(&e.doc, id)
		if i < 0 {
			continue
		}
		n := e.at(path{i})
		if isList(n.Type) && listKind(kind) != "" {
			lt := listKind(kind)
			if n.Type != lt {
				n.Type = lt
				delAttr(n, "start")
				for j := range n.Content {
					n.Content[j] = convertItem(n.Content[j], lt)
				}
				changed = true
			}
			out = append(out, id)
			continue
		}
		if isList(n.Type) {
			// 整个列表转成别的：每一项分别转换
			var built []Node
			for j := range n.Content {
				it := n.Content[j]
				cells, attrs, kids := extractItem(&it)
				built = append(built, e.build(kind, cells, attrs, kids, false, false)...)
			}
			if len(built) > 0 {
				setAttr(&built[0], "id", id)
			}
			replaceAt(&e.doc, path{i}, built...)
			for k := range built {
				out = append(out, nodeID(&e.doc.Content[i+k]))
			}
			changed = true
			continue
		}
		np, ok := e.turnUnit(path{i}, kind)
		if ok {
			changed = true
			// 转成列表时可能已与前一个列表合并
			k := min(np[0], len(e.doc.Content)-1)
			out = append(out, nodeID(&e.doc.Content[k]))
		} else {
			out = append(out, id)
		}
	}
	// 相邻的同类型列表合并
	for i := len(e.doc.Content) - 2; i >= 0; i-- {
		e.joinAdjacentLists(nil, i)
	}
	if !changed {
		return e.noop()
	}
	present := map[string]bool{}
	for i := range e.doc.Content {
		present[nodeID(&e.doc.Content[i])] = true
	}
	var keep []string
	for _, id := range dedupe(out) {
		if present[id] {
			keep = append(keep, id)
		}
	}
	e.selectBlocks(keep)
	return nil
}

func listKind(kind string) string {
	switch kind {
	case "bullet":
		return tBulletList
	case "numbered":
		return tOrderedList
	case "todo":
		return tTaskList
	}
	return ""
}

// extractItem 取出列表项的文字、段落属性与子块。
func extractItem(it *Node) ([]cell, map[string]any, []Node) {
	if len(it.Content) == 0 {
		return nil, nil, nil
	}
	first := it.Content[0]
	return toCells(first.Content), copyAttrsNoID(first.Attrs), cloneAll(it.Content[1:])
}

// turnUnit 转换单元 u，返回第一个新节点路径。目标与现状相同时不动。
func (e *ed) turnUnit(u path, kind string) (path, bool) {
	n := e.at(u)
	var cells []cell
	var attrs map[string]any
	var kids []Node
	wasToggle := false
	switch {
	case n.Type == tParagraph || n.Type == tHeading:
		if (kind == "text" && n.Type == tParagraph) || (n.Type == tHeading && kind == headingKind(n)) {
			return u, false
		}
		cells, attrs = toCells(n.Content), copyAttrsNoID(n.Attrs)
		delete(attrs, "level")
	case n.Type == tCodeBlock:
		if kind == "code" {
			return u, false
		}
		cells = inlineFromCode(toCells(n.Content))
	case isItem(n.Type):
		l := e.at(u.parent())
		if listKind(kind) == l.Type {
			return u, false
		}
		cells, attrs, kids = extractItem(n)
	case n.Type == tToggle:
		if kind == toggleKind(n) {
			return u, false
		}
		cells = toCells(n.Content[0].Content)
		attrs = textAttrsForSplit(n)
		kids = cloneAll(n.Content[1].Content)
		wasToggle = true
	case n.Type == tBlockquote || n.Type == tCallout:
		if (kind == "quote" && n.Type == tBlockquote) || (kind == "callout" && n.Type == tCallout) {
			return u, false
		}
		if kind == "quote" || kind == "callout" {
			// 引用与标注框互换：内容不动
			if kind == "quote" {
				n.Type = tBlockquote
				delAttr(n, "icon")
			} else {
				n.Type = tCallout
				setAttr(n, "icon", "icon:info")
				if attrStr(n, "color") == "" {
					setAttr(n, "color", "gray_background")
				}
			}
			return u, true
		}
		if len(n.Content) > 0 && n.Content[0].Type == tParagraph {
			cells, attrs = toCells(n.Content[0].Content), copyAttrsNoID(n.Content[0].Attrs)
			kids = cloneAll(n.Content[1:])
		} else {
			kids = cloneAll(n.Content)
		}
	default:
		return u, false
	}
	built := e.build(kind, cells, attrs, kids, wasToggle, attrBool(n, "open"))
	if len(u) == 1 {
		if id := nodeID(n); id != "" {
			setAttr(&built[0], "id", id)
		}
	}
	isItemUnit := isItem(n.Type)
	lt := listKind(kind)
	if isItemUnit && lt != "" {
		// 列表项换列表类型：这一项单独成一个新类型的列表
		np := e.replaceUnit(u, built...)
		e.joinAdjacentLists(np.parent(), np.last())
		return np, true
	}
	np := e.replaceUnit(u, built...)
	if lt != "" {
		e.joinAdjacentLists(np.parent(), np.last())
	}
	return np, true
}

func headingKind(n *Node) string {
	switch int(attrNum(n, "level", 1)) {
	case 2:
		return "h2"
	case 3:
		return "h3"
	}
	return "h1"
}

func toggleKind(n *Node) string {
	switch int(attrNum(n, "level", 0)) {
	case 1:
		return "toggle_h1"
	case 2:
		return "toggle_h2"
	case 3:
		return "toggle_h3"
	}
	return "toggle"
}

// build 按目标类型用文字、属性与子块构造新节点。
func (e *ed) build(kind string, cells []cell, attrs map[string]any, kids []Node, wasToggle, wasOpen bool) []Node {
	textAttrs := func() map[string]any {
		a := map[string]any{}
		for _, k := range []string{"color", "textAlign"} {
			if attrs != nil && attrs[k] != nil {
				a[k] = attrs[k]
			}
		}
		if len(a) == 0 {
			return nil
		}
		return a
	}
	mk := func(t string, a map[string]any) Node {
		n := Node{Type: t, Attrs: a}
		setLeafCells(&n, cells)
		return n
	}
	switch kind {
	case "text":
		return append([]Node{e.withIDs(mk(tParagraph, textAttrs()))}, kids...)
	case "h1", "h2", "h3":
		a := textAttrs()
		if a == nil {
			a = map[string]any{}
		}
		a["level"] = float64(kind[1] - '0')
		return append([]Node{e.withIDs(mk(tHeading, a))}, kids...)
	case "code":
		n := Node{Type: tCodeBlock}
		setLeafCells(&n, codeCells(cells))
		return append([]Node{e.withIDs(n)}, kids...)
	case "bullet", "numbered", "todo":
		lt := listKind(kind)
		p := e.withIDs(mk(tParagraph, textAttrs()))
		it := Node{Type: tListItem, Content: append([]Node{p}, kids...)}
		it = convertItem(it, lt)
		return []Node{e.withIDs(Node{Type: lt, Content: []Node{it}})}
	case "toggle", "toggle_h1", "toggle_h2", "toggle_h3":
		title := Node{Type: tToggleTitle}
		setLeafCells(&title, cells)
		body := kids
		if len(body) == 0 {
			body = []Node{e.withIDs(para())}
		}
		a := map[string]any{"open": true}
		if wasToggle {
			a["open"] = wasOpen
		}
		if c := textAttrs(); c != nil && c["color"] != nil {
			a["color"] = c["color"]
		}
		if kind != "toggle" {
			a["level"] = float64(kind[len(kind)-1] - '0')
		}
		return []Node{e.withIDs(Node{Type: tToggle, Attrs: a, Content: []Node{title, {Type: tToggleBody, Content: body}}})}
	case "quote":
		p := e.withIDs(mk(tParagraph, textAttrs()))
		return []Node{e.withIDs(Node{Type: tBlockquote, Content: append([]Node{p}, kids...)})}
	case "callout":
		p := e.withIDs(mk(tParagraph, textAttrs()))
		return []Node{e.withIDs(Node{Type: tCallout, Attrs: map[string]any{"icon": "icon:info", "color": "gray_background"}, Content: append([]Node{p}, kids...)})}
	}
	return nil
}

// ---------- 颜色、对齐、属性 ----------

type colorArgs struct {
	Color *string `json:"color"`
}

// cmdSetColor 设置块颜色（文字色 red… 或背景色 red_background…，null / "" 清除）：作用于选区所在叶子往上第一个
// 可以带颜色的块（与网页版 setBlockColor 相同）；块选择时作用于每个可着色的顶层块。
func cmdSetColor(e *ed, raw json.RawMessage) error {
	var args colorArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	var color any
	if args.Color != nil && *args.Color != "" && *args.Color != "default" {
		if !validColor(*args.Color, true) {
			return badRequest("不支持的颜色：%s", *args.Color)
		}
		color = *args.Color
	}
	if e.selBlocks != nil {
		changed := false
		for _, i := range e.selectedTops() {
			n := e.at(path{i})
			if colorTypes[n.Type] {
				setAttr(n, "color", color)
				changed = true
			}
		}
		if !changed {
			return e.noop()
		}
		e.selSet = true
		return nil
	}
	var p path
	if np := e.nodeSel(); np != nil {
		p = np
	} else {
		var cs []cell
		var a, h int
		p, cs, a, h = e.textSel()
		if p == nil {
			return e.noop()
		}
		e.writeSel(p, cs, a, h)
	}
	e.selSet = true
	for q := p; len(q) > 0; q = q.parent() {
		n := e.at(q)
		if colorTypes[n.Type] {
			setAttr(n, "color", color)
			return nil
		}
	}
	e.res.Noop = true
	return nil
}

func validColor(c string, allowBg bool) bool {
	base := c
	if allowBg && strings.HasSuffix(c, "_background") {
		base = strings.TrimSuffix(c, "_background")
	}
	for _, x := range COLORS {
		if x == base {
			return true
		}
	}
	return false
}

type alignArgs struct {
	Align *string `json:"align"`
}

// cmdSetAlign 设置对齐（left / center / right，null 清除）：段落与标题设 textAlign，图片设 align。
func cmdSetAlign(e *ed, raw json.RawMessage) error {
	var args alignArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	var v any
	if args.Align != nil && *args.Align != "" {
		switch *args.Align {
		case "left", "center", "right":
			v = *args.Align
		default:
			return badRequest("不支持的对齐方式：%s", *args.Align)
		}
	}
	apply := func(n *Node) bool {
		switch n.Type {
		case tParagraph, tHeading:
			setAttr(n, "textAlign", v)
			return true
		case tImage:
			if v == nil {
				v = "center"
			}
			setAttr(n, "align", v)
			return true
		}
		return false
	}
	if e.selBlocks != nil {
		ok := false
		for _, i := range e.selectedTops() {
			if apply(e.at(path{i})) {
				ok = true
			}
		}
		if !ok {
			return e.noop()
		}
		e.selSet = true
		return nil
	}
	if np := e.nodeSel(); np != nil {
		if !apply(e.at(np)) {
			return e.noop()
		}
		e.selSet = true
		return nil
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	e.writeSel(p, cs, a, h)
	e.selSet = true
	if !apply(e.at(p)) {
		e.res.Noop = true
	}
	return nil
}

// settableAttrs 是 set_attrs 允许修改的属性（按节点类型）。
var settableAttrs = map[string][]string{
	tImage:         {"src", "alt", "title", "width", "align"},
	tFileBlock:     {"src", "name", "size", "mime"},
	tVideo:         {"src", "title"},
	tAudio:         {"src", "title"},
	tBookmark:      {"url", "title", "description", "image"},
	tEmbed:         {"url", "height"},
	tMathBlock:     {"latex"},
	tMermaid:       {"code"},
	tGraphviz:      {"code", "engine"},
	tMindmap:       {"data"},
	tWhiteboard:    {"data", "title"},
	tChart:         {"data"},
	tChildPage:     {"pageId"},
	tChildDatabase: {"pageId", "viewId"},
	tLinkToPage:    {"pageId"},
	tCodeBlock:     {"language"},
	tCallout:       {"icon", "color"},
	tToggle:        {"level", "open"},
	tHeading:       {"level"},
	tSyncedBlock:   {"sourceId"},
	tOrderedList:   {"start"},
	tTaskItem:      {"checked"},
	tColumn:        {"width"},
	tTableCell:     {"colwidth", "colspan", "rowspan"},
	tTableHeader:   {"colwidth", "colspan", "rowspan"},
}

type setAttrsArgs struct {
	Attrs map[string]any `json:"attrs"`
}

// cmdSetAttrs 修改选中节点的属性（上传完成写回 src、改代码语言、改公式、改标注框图标等）：节点选区作用于
// 该节点；文本选区作用于叶子或往上第一个有这些属性的祖先。值为 null 时删除该属性。
func cmdSetAttrs(e *ed, raw json.RawMessage) error {
	var args setAttrsArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	if len(args.Attrs) == 0 {
		return e.noop()
	}
	var start path
	if np := e.nodeSel(); np != nil {
		start = np
	} else if e.selBlocks != nil && len(e.selBlocks) == 1 {
		start = path{topIndexOf(&e.doc, e.selBlocks[0])}
	} else {
		p, cs, a, h := e.textSel()
		if p == nil {
			return e.noop()
		}
		e.writeSel(p, cs, a, h)
		start = p
	}
	e.selSet = true
	if e.selBlocks != nil {
		e.selectBlocks(e.selBlocks)
	}
	for q := start; len(q) > 0; q = q.parent() {
		n := e.at(q)
		allowed := settableAttrs[n.Type]
		if len(allowed) == 0 {
			continue
		}
		ok := true
		for k := range args.Attrs {
			if !contains(allowed, k) {
				ok = false
			}
		}
		if !ok {
			continue
		}
		for k, v := range args.Attrs {
			if k == "color" && v != nil {
				s, _ := v.(string)
				if !validColor(s, true) {
					return badRequest("不支持的颜色：%v", v)
				}
			}
			setAttr(n, k, cloneValue(v))
		}
		return nil
	}
	return badRequest("选中的节点没有这些属性")
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

type checkArgs struct {
	Checked *bool `json:"checked"`
}

// cmdToggleTask 勾选 / 取消待办（点复选框、Cmd/Ctrl+回车）：文本选区作用于所在待办项；块选择作用于选中的待办
// 列表全部项（全部已勾选则全部取消，否则全部勾选）。
func cmdToggleTask(e *ed, raw json.RawMessage) error {
	var args checkArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	if e.selBlocks != nil {
		var items []*Node
		for _, i := range e.selectedTops() {
			n := e.at(path{i})
			walkNodes(n, nil, func(x *Node, _ path) bool {
				if x.Type == tTaskItem {
					items = append(items, x)
				}
				return !isTextblock(x.Type)
			})
		}
		if len(items) == 0 {
			return e.noop()
		}
		all := true
		for _, it := range items {
			if !attrBool(it, "checked") {
				all = false
			}
		}
		v := !all
		if args.Checked != nil {
			v = *args.Checked
		}
		for _, it := range items {
			setAttr(it, "checked", v)
		}
		e.selSet = true
		return nil
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	e.writeSel(p, cs, a, h)
	e.selSet = true
	for q := p.parent(); len(q) > 0; q = q.parent() {
		n := e.at(q)
		if n.Type == tTaskItem {
			v := !attrBool(n, "checked")
			if args.Checked != nil {
				v = *args.Checked
			}
			setAttr(n, "checked", v)
			return nil
		}
	}
	e.res.Noop = true
	return nil
}

type openArgs struct {
	Open *bool `json:"open"`
}

// cmdToggleOpen 展开 / 收起折叠块：作用于选区所在（最近的）折叠块；收起时光标在内容里则移到标题末尾。
func cmdToggleOpen(e *ed, raw json.RawMessage) error {
	var args openArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	if e.selBlocks != nil {
		ok := false
		for _, i := range e.selectedTops() {
			n := e.at(path{i})
			if n.Type == tToggle {
				v := !attrBool(n, "open")
				if args.Open != nil {
					v = *args.Open
				}
				setAttr(n, "open", v)
				ok = true
			}
		}
		if !ok {
			return e.noop()
		}
		e.selSet = true
		return nil
	}
	var p path
	var cs []cell
	var a, h int
	if np := e.nodeSel(); np != nil {
		p = np
	} else {
		p, cs, a, h = e.textSel()
		if p == nil {
			return e.noop()
		}
		e.writeSel(p, cs, a, h)
	}
	e.selSet = true
	for q := p; len(q) > 0; q = q.parent() {
		n := e.at(q)
		if n.Type == tToggle {
			v := !attrBool(n, "open")
			if args.Open != nil {
				v = *args.Open
			}
			setAttr(n, "open", v)
			if !v && len(p) > len(q) && p[len(q)] == 1 {
				e.caretAtEnd(q.child(0))
			}
			return nil
		}
	}
	e.res.Noop = true
	return nil
}

// ---------- 复制块、删除块、上移下移 ----------

// cmdDuplicate 复制块（Cmd/Ctrl+D）：文本选区复制所在单元（列表项复制为同级项），光标进入副本同一位置；
// 节点选区复制该原子块；块选择复制全部选中块，放在最后一块后面并选中副本。副本里的块全部换新 id；
// 子页面 / 内嵌数据库产生 duplicate_page 副作用（界面复制页面后把新页面 id 写回）。
func cmdDuplicate(e *ed, raw json.RawMessage) error {
	if e.selBlocks != nil {
		tops := e.selectedTops()
		if len(tops) == 0 {
			return e.noop()
		}
		var copies []Node
		for _, i := range tops {
			copies = append(copies, e.freshIDs(clone(*e.at(path{i}))))
		}
		last := tops[len(tops)-1]
		insertAt(&e.doc, nil, last+1, copies...)
		var idsOut []string
		for k := range copies {
			idsOut = append(idsOut, nodeID(&copies[k]))
			e.pageCopyEffects(path{last + 1 + k})
		}
		e.selectBlocks(idsOut)
		return nil
	}
	if np := e.nodeSel(); np != nil {
		u := unitOf(&e.doc, np)
		c := e.freshIDs(clone(*e.at(u)))
		delAttr(&c, aSel)
		insertAt(&e.doc, u.parent(), u.last()+1, c)
		cp := u.sibling(u.last() + 1)
		e.selectNode(cp)
		e.pageCopyEffects(cp)
		return nil
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	u := unitOf(&e.doc, p)
	e.writeSel(p, cs, a, h)
	c := e.freshIDs(clone(*e.at(u)))
	stripSelMarkers(e.at(u))
	e.selSet = true
	insertAt(&e.doc, u.parent(), u.last()+1, c)
	e.pageCopyEffects(u.sibling(u.last() + 1))
	return nil
}

// pageCopyEffects 给副本里的子页面 / 内嵌数据库加 duplicate_page 副作用。
func (e *ed) pageCopyEffects(p path) {
	var found []path
	walkNodes(e.at(p), p, func(n *Node, q path) bool {
		if n.Type == tChildPage || n.Type == tChildDatabase {
			found = append(found, append(path(nil), q...))
		}
		return !isTextblock(n.Type)
	})
	for _, q := range found {
		e.sideEffect(SideEffect{Kind: "duplicate_page", PageID: attrStr(e.at(q), "pageId")}, q)
	}
}

// cmdDeleteBlocks 删除块：块选择删除全部选中块；节点选区删除该原子块；文本选区删除所在单元。删除后光标放在
// 前一个可见叶子末尾（没有时放在后一个叶子开头；页面删空时留一个空段落）。
func cmdDeleteBlocks(e *ed, raw json.RawMessage) error {
	if e.selBlocks != nil {
		tops := e.selectedTops()
		if len(tops) == 0 {
			return e.noop()
		}
		first := tops[0]
		for k := len(tops) - 1; k >= 0; k-- {
			removeAt(&e.doc, path{tops[k]})
		}
		e.selBlocks = nil
		e.caretNear(nil, first)
		return nil
	}
	var u path
	if np := e.nodeSel(); np != nil {
		u = unitOf(&e.doc, np)
	} else {
		p, _, _, _ := e.textSel()
		if p == nil {
			return e.noop()
		}
		u = unitOf(&e.doc, p)
	}
	cp := u.parent()
	idx := u.last()
	e.clearSel()
	e.removeCleanup(u)
	// 容器可能被清理掉了：往上找还存在的位置
	for len(cp) > 0 && (e.at(cp) == nil) {
		idx = cp.last()
		cp = cp.parent()
	}
	e.caretNear(cp, idx)
	return nil
}

// caretNear 删除后放光标：容器 cp 里原位置 idx 之前的最后一个可见叶子末尾，没有时之后的第一个叶子开头；
// 都没有时在原处补一个空段落。
func (e *ed) caretNear(cp path, idx int) {
	c := e.at(cp)
	if c == nil {
		cp, c = nil, &e.doc
	}
	all := visibleLeaves(&e.doc, nil)
	anchor := cp.child(idx)
	var prev, next path
	for _, l := range all {
		if l.before(anchor) && !l.hasPrefix(anchor) {
			prev = l
		} else if next == nil {
			next = l
		}
	}
	e.selSet = true
	switch {
	case prev != nil:
		if isTextblock(e.at(prev).Type) {
			e.caretAtEnd(prev)
		} else {
			e.selectNode(prev)
		}
	case next != nil:
		if isTextblock(e.at(next).Type) {
			e.caretAt(next, 0)
		} else {
			e.selectNode(next)
		}
	default:
		if acceptsBlocks(c.Type) {
			if idx > len(c.Content) {
				idx = len(c.Content)
			}
			insertAt(&e.doc, cp, idx, e.withIDs(para()))
			e.caretAt(cp.child(idx), 0)
		}
	}
}

// cmdMoveUp 上移（Cmd/Ctrl+Shift+↑）：单元与上一个兄弟交换；是容器（折叠内容、引用、标注框）的第一块时移到
// 容器前面；列表的第一项移到列表前一块的前面。块选择整体上移一格。
func cmdMoveUp(e *ed, raw json.RawMessage) error { return e.move(-1) }

// cmdMoveDown 下移（Cmd/Ctrl+Shift+↓），规则与上移对称。
func cmdMoveDown(e *ed, raw json.RawMessage) error { return e.move(1) }

func (e *ed) move(dir int) error {
	if e.selBlocks != nil {
		tops := e.selectedTops()
		if len(tops) == 0 {
			return e.noop()
		}
		s, t := tops[0], tops[len(tops)-1]
		if t-s+1 != len(tops) {
			return badRequest("块选择不连续，不能整体移动")
		}
		if dir < 0 {
			if s == 0 {
				return e.noop()
			}
			n := removeAt(&e.doc, path{s - 1})
			insertAt(&e.doc, nil, t, n)
		} else {
			if t+1 >= len(e.doc.Content) {
				return e.noop()
			}
			n := removeAt(&e.doc, path{t + 1})
			insertAt(&e.doc, nil, s, n)
		}
		e.selSet = true
		return nil
	}
	var u path
	if np := e.nodeSel(); np != nil {
		u = unitOf(&e.doc, np)
	} else {
		p, cs, a, h := e.textSel()
		if p == nil {
			return e.noop()
		}
		e.writeSel(p, cs, a, h)
		u = unitOf(&e.doc, p)
	}
	e.selSet = true
	cp := u.parent()
	c := e.at(cp)
	i := u.last()
	j := i + dir
	minIdx := 0
	if isItem(c.Type) {
		minIdx = 1
	}
	if j >= minIdx && j < len(c.Content) {
		n := removeAt(&e.doc, u)
		insertAt(&e.doc, cp, j, n)
		return nil
	}
	// 越过容器边界
	if len(cp) == 0 {
		e.res.Noop = true
		return nil
	}
	if isList(c.Type) {
		// 列表的首 / 末项：与列表前 / 后一块交换位置
		lp := cp
		gp := lp.parent()
		g := e.at(gp)
		k := lp.last() + dir
		gmin := 0
		if isItem(g.Type) {
			gmin = 1
		}
		if k < gmin || k >= len(g.Content) || g.Type == tToggle {
			e.res.Noop = true
			return nil
		}
		it := removeAt(&e.doc, u)
		single := e.newListLike(c, []Node{it})
		if len(e.at(lp).Content) == 0 {
			removeAt(&e.doc, lp)
			if dir < 0 {
				insertAt(&e.doc, gp, k, single)
			} else {
				insertAt(&e.doc, gp, k, single)
			}
			return nil
		}
		if dir < 0 {
			insertAt(&e.doc, gp, k, single)
		} else {
			insertAt(&e.doc, gp, k+1, single)
		}
		return nil
	}
	switch c.Type {
	case tToggleBody, tBlockquote, tCallout, tSyncedBlock:
		box := cp
		if c.Type == tToggleBody {
			box = cp.parent()
		}
		n := removeAt(&e.doc, u)
		bp := box.parent()
		at := box.last()
		if dir > 0 {
			at++
		}
		if len(e.at(cp).Content) == 0 && c.Type != tToggleBody {
			e.at(cp).Content = []Node{e.withIDs(para())}
		}
		insertAt(&e.doc, bp, at, n)
		return nil
	}
	e.res.Noop = true
	return nil
}

// ---------- 加号 ----------

// cmdAddBelow 块左侧的加号（与网页版 addBelow 相同）：在所在顶层块下面插入一个内容为「/」的段落，光标放在
// 「/」后面，并让界面打开斜杠菜单（open_slash）。
func cmdAddBelow(e *ed, raw json.RawMessage) error {
	top := -1
	switch {
	case e.selBlocks != nil:
		tops := e.selectedTops()
		if len(tops) > 0 {
			top = tops[len(tops)-1]
		}
	default:
		if np := e.nodeSel(); np != nil {
			top = np[0]
		} else if p, _, _, _ := e.textSel(); p != nil {
			top = p[0]
		}
	}
	if top < 0 {
		return e.noop()
	}
	np := e.withIDs(Node{Type: tParagraph, Content: []Node{textNode("/")}})
	insertAt(&e.doc, nil, top+1, np)
	e.caretAt(path{top + 1}, 1)
	e.sideEffect(SideEffect{Kind: "open_slash", Range: &Range{From: 0, To: 1}}, path{top + 1})
	return nil
}
