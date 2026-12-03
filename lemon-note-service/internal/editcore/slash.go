package editcore

import (
	"encoding/json"
	"strings"
	"time"
	"unicode"
)

// SlashItem 是斜杠菜单的一项（与网页版 extensions/slash.ts 同一份清单，见 docs/desktop.md §11.4）。
type SlashItem struct {
	Key      string `json:"key"`
	Icon     string `json:"icon"`
	Group    string `json:"group"` // basic | media | diagrams | advanced
	GroupZh  string `json:"group_zh"`
	GroupEn  string `json:"group_en"`
	NameZh   string `json:"name_zh"`
	NameEn   string `json:"name_en"`
	Keywords string `json:"keywords"`
	Shortcut string `json:"shortcut,omitempty"` // Markdown 快捷写法提示
	// Action：turn_into（把当前块转换过去）、insert（插入新块）、create（需要界面先建页面 / 数据库）、
	// picker（需要界面打开选择器）、inline（在光标处插入行内内容）。
	Action string `json:"action"`
	// Web 为假表示网页版斜杠菜单还没有这一项。2026-12 网页版（模块 E）已补齐折叠标题 1–3、同步块、提及、日期、行内公式，目前全部为真。
	Web bool `json:"web"`
}

var groupNames = map[string][2]string{
	"basic":    {"基础", "Basic"},
	"media":    {"媒体", "Media"},
	"diagrams": {"图", "Diagrams"},
	"advanced": {"高级", "Advanced"},
}

func si(key, icon, group, zh, en, kw, shortcut, action string, web bool) SlashItem {
	g := groupNames[group]
	return SlashItem{Key: key, Icon: icon, Group: group, GroupZh: g[0], GroupEn: g[1], NameZh: zh, NameEn: en,
		Keywords: kw, Shortcut: shortcut, Action: action, Web: web}
}

// slashItems 的顺序与网页版相同（新增项插在相近位置）。
var slashItems = []SlashItem{
	si("text", "text", "basic", "正文", "Text", "text paragraph zhengwen wenben", "", "turn_into", true),
	si("h1", "h1", "basic", "一级标题", "Heading 1", "h1 heading biaoti", "#", "turn_into", true),
	si("h2", "h2", "basic", "二级标题", "Heading 2", "h2 heading biaoti", "##", "turn_into", true),
	si("h3", "h3", "basic", "三级标题", "Heading 3", "h3 heading biaoti", "###", "turn_into", true),
	si("bullet", "list-bullet", "basic", "无序列表", "Bulleted list", "bullet list ul liebiao", "-", "turn_into", true),
	si("numbered", "list-number", "basic", "有序列表", "Numbered list", "number ordered ol youxu", "1.", "turn_into", true),
	si("todo", "list-check", "basic", "待办清单", "To-do list", "todo task check daiban", "[]", "turn_into", true),
	si("toggle", "toggle", "basic", "折叠块", "Toggle", "toggle details fold zhedie", ">>", "turn_into", true),
	si("toggle_h1", "toggle", "basic", "折叠标题 1", "Toggle heading 1", "toggle heading h1 zhedie biaoti", "", "turn_into", true),
	si("toggle_h2", "toggle", "basic", "折叠标题 2", "Toggle heading 2", "toggle heading h2 zhedie biaoti", "", "turn_into", true),
	si("toggle_h3", "toggle", "basic", "折叠标题 3", "Toggle heading 3", "toggle heading h3 zhedie biaoti", "", "turn_into", true),
	si("quote", "quote", "basic", "引用", "Quote", "quote blockquote yinyong", ">", "turn_into", true),
	si("callout", "callout", "basic", "标注框", "Callout", "callout note tip biaozhu", "", "turn_into", true),
	si("divider", "divider", "basic", "分隔线", "Divider", "divider hr line fenge", "---", "insert", true),
	si("page", "page", "basic", "子页面", "Page", "page subpage yemian", "", "create", true),
	si("link", "arrow-up-right", "basic", "页面链接", "Link to page", "link page lianjie", "", "picker", true),
	si("table", "table", "advanced", "表格", "Table", "table biaoge", "", "insert", true),
	si("columns2", "columns", "advanced", "分栏 2", "Columns 2", "columns fenlan", "", "insert", true),
	si("columns3", "columns", "advanced", "分栏 3", "Columns 3", "columns fenlan", "", "insert", true),
	si("code", "code", "advanced", "代码块", "Code", "code daima", "```", "turn_into", true),
	si("math", "math", "advanced", "公式", "Equation", "math equation latex gongshi", "$$", "insert", true),
	si("toc", "toc", "advanced", "目录", "Table of contents", "toc mulu", "", "insert", true),
	si("breadcrumb", "arrow-right", "advanced", "面包屑", "Breadcrumb", "breadcrumb", "", "insert", true),
	si("database", "database", "advanced", "数据库", "Database", "database table shujuku", "", "create", true),
	si("synced", "refresh", "advanced", "同步块", "Synced block", "synced sync tongbu", "", "insert", true),
	si("mention", "at", "advanced", "提及", "Mention", "mention person page tiji at", "@", "picker", true),
	si("date", "calendar", "advanced", "日期", "Date", "date today riqi jintian", "", "inline", true),
	si("inline_math", "math", "advanced", "行内公式", "Inline equation", "inline math equation latex hangnei gongshi", "$x$", "inline", true),
	si("image", "image", "media", "图片", "Image", "image picture tupian", "", "insert", true),
	si("file", "paperclip", "media", "文件", "File", "file attachment wenjian", "", "insert", true),
	si("video", "video", "media", "视频", "Video", "video shipin", "", "insert", true),
	si("audio", "audio", "media", "音频", "Audio", "audio yinpin", "", "insert", true),
	si("bookmark", "bookmark", "media", "网页书签", "Web bookmark", "bookmark url shuqian", "", "insert", true),
	si("embed", "globe", "media", "嵌入网页", "Embed", "embed iframe qianru", "", "insert", true),
	si("mermaid", "flowchart", "diagrams", "Mermaid 图", "Mermaid diagram", "mermaid flowchart sequence gantt liucheng", "", "insert", true),
	si("mindmap", "mindmap", "diagrams", "思维导图", "Mind map", "mindmap siwei daotu", "", "insert", true),
	si("whiteboard", "whiteboard", "diagrams", "白板", "Whiteboard", "whiteboard excalidraw draw baiban huatu", "", "insert", true),
	si("chart", "chart", "diagrams", "图表", "Chart", "chart echarts tubiao", "", "insert", true),
	si("graphviz", "graph", "diagrams", "Graphviz 图", "Graphviz diagram", "graphviz dot graph", "", "insert", true),
}

// SlashItems 返回全部斜杠菜单项。
func SlashItems() []SlashItem { return append([]SlashItem(nil), slashItems...) }

// FilterSlash 按查询过滤（与网页版相同：名称包含、关键词包含、key 包含，不区分大小写，最多 40 项）。
// 中英文名称都参与匹配。
func FilterSlash(query string) []SlashItem {
	q := strings.ToLower(strings.TrimSpace(query))
	var out []SlashItem
	for _, it := range slashItems {
		if q == "" || strings.Contains(strings.ToLower(it.NameZh), q) || strings.Contains(strings.ToLower(it.NameEn), q) ||
			strings.Contains(it.Keywords, q) || strings.Contains(it.Key, q) {
			out = append(out, it)
		}
		if len(out) >= 40 {
			break
		}
	}
	if out == nil {
		out = []SlashItem{}
	}
	return out
}

func slashByKey(k string) (SlashItem, bool) {
	for _, it := range slashItems {
		if it.Key == k {
			return it, true
		}
	}
	return SlashItem{}, false
}

// 与网页版相同的默认内容。
const (
	defaultMermaid  = "flowchart LR\n  A[开始] --> B{判断}\n  B -->|是| C[处理]\n  B -->|否| D[结束]"
	defaultMermaidE = "flowchart LR\n  A[Start] --> B{Check}\n  B -->|Yes| C[Process]\n  B -->|No| D[End]"
	defaultGraphviz = "digraph G {\n  rankdir=LR\n  A -> B -> C\n}"
)

// newSlashNode 构造斜杠菜单插入的块。
func (e *ed) newSlashNode(key string) Node {
	switch key {
	case "divider":
		return Node{Type: tHorizontalRule}
	case "table":
		var rows []Node
		for r := 0; r < 3; r++ {
			row := Node{Type: tTableRow}
			for c := 0; c < 3; c++ {
				ct := tTableCell
				if r == 0 {
					ct = tTableHeader
				}
				row.Content = append(row.Content, Node{Type: ct, Content: []Node{para()}})
			}
			rows = append(rows, row)
		}
		return Node{Type: tTable, Content: rows}
	case "columns2", "columns3":
		n := 2
		if key == "columns3" {
			n = 3
		}
		cols := Node{Type: tColumns}
		for i := 0; i < n; i++ {
			cols.Content = append(cols.Content, Node{Type: tColumn, Content: []Node{para()}})
		}
		return cols
	case "math":
		return Node{Type: tMathBlock, Attrs: map[string]any{"latex": ""}}
	case "toc":
		return Node{Type: tTOC}
	case "breadcrumb":
		return Node{Type: tBreadcrumb}
	case "synced":
		return Node{Type: tSyncedBlock, Content: []Node{para()}}
	case "image":
		return Node{Type: tImage, Attrs: map[string]any{"src": ""}}
	case "file":
		return Node{Type: tFileBlock}
	case "video":
		return Node{Type: tVideo}
	case "audio":
		return Node{Type: tAudio}
	case "bookmark":
		return Node{Type: tBookmark}
	case "embed":
		return Node{Type: tEmbed}
	case "mermaid":
		code := defaultMermaid
		if !e.zh() {
			code = defaultMermaidE
		}
		return Node{Type: tMermaid, Attrs: map[string]any{"code": code}}
	case "mindmap":
		return Node{Type: tMindmap}
	case "whiteboard":
		return Node{Type: tWhiteboard}
	case "chart":
		return Node{Type: tChart}
	case "graphviz":
		return Node{Type: tGraphviz, Attrs: map[string]any{"code": defaultGraphviz, "engine": "dot"}}
	}
	return Node{}
}

var turnKeys = map[string]string{
	"text": "text", "h1": "h1", "h2": "h2", "h3": "h3", "bullet": "bullet", "numbered": "numbered", "todo": "todo",
	"toggle": "toggle", "toggle_h1": "toggle_h1", "toggle_h2": "toggle_h2", "toggle_h3": "toggle_h3",
	"quote": "quote", "callout": "callout", "code": "code",
}

type slashArgs struct {
	Key   string `json:"key"`
	Range *Range `json:"range"`
	Date  string `json:"date"`
}

// cmdSlash 执行斜杠菜单项：先删掉「/查询」文字（range 缺省时自动识别光标前的 /），再按项处理：
//   - 转换类（正文、标题、列表、待办、折叠、引用、标注框、代码）：转换当前块，文字保留（Notion 行为）；
//   - 插入类：当前行为空段落时替换它，否则插在当前块下面；分隔线 / 目录 / 面包屑之后光标进入下一行，
//     表格 / 分栏 / 同步块光标进入第一格，其余选中新块并让界面打开编辑器或文件选择（side_effects）；
//   - 子页面 / 数据库：side_effects 里 create_page / create_database，界面建好后用 insert_block 插入；
//   - 页面链接 / 提及：side_effects 里 open_picker，界面选好后用 pick 插入；
//   - 日期、行内公式：在光标处插入。
func cmdSlash(e *ed, raw json.RawMessage) error {
	var args slashArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	item, ok := slashByKey(args.Key)
	if !ok {
		return badRequest("未知的斜杠菜单项：%s", args.Key)
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	k := a
	if h < k {
		k = h
	}
	if args.Range != nil {
		from, to := indexAt(cs, args.Range.From), indexAt(cs, args.Range.To)
		if from > to {
			from, to = to, from
		}
		cs = spliceCells(cs, from, to)
		k = from
	} else if tr := triggerAt(e.at(p), cs, max(a, h)); tr != nil && tr.Kind == "slash" {
		from, to := indexAt(cs, tr.Range.From), indexAt(cs, tr.Range.To)
		cs = spliceCells(cs, from, to)
		k = from
	}
	e.writeSel(p, cs, k, k)
	e.selSet = true
	if kind, ok := turnKeys[item.Key]; ok {
		u := turnUnitOf(e, p)
		e.turnUnit(u, kind)
		return nil
	}
	switch item.Key {
	case "page":
		e.res.SideEffects = append(e.res.SideEffects, SideEffect{Kind: "create_page", Then: "insert_block"})
		return nil
	case "database":
		e.res.SideEffects = append(e.res.SideEffects, SideEffect{Kind: "create_database", Then: "insert_block"})
		return nil
	case "link":
		e.res.SideEffects = append(e.res.SideEffects, SideEffect{Kind: "open_picker", Picker: "link_to_page", Then: "pick"})
		return nil
	case "mention":
		e.res.SideEffects = append(e.res.SideEffects, SideEffect{Kind: "open_picker", Picker: "mention", Then: "pick"})
		return nil
	case "date":
		d := args.Date
		if d == "" {
			d = time.Now().Format("2006-01-02")
		}
		return e.insertMention(p, Node{Type: tMention, Attrs: map[string]any{"kind": "date", "date": d}})
	case "inline_math":
		return cmdInlineMath(e, nil)
	}
	nn := e.withIDs(e.newSlashNode(item.Key))
	np := e.insertBlockAtLeaf(p, nn)
	e.afterInsert(np, item.Key)
	return nil
}

// insertBlockAtLeaf 在叶子 p 处插入块：p 是空段落（或只有一个空段落的列表项）时替换它，否则插在所在单元
// 后面。替换顶层空段落时新块沿用它的 id。返回第一个新块路径。
func (e *ed) insertBlockAtLeaf(p path, ns ...Node) path {
	n := e.at(p)
	u := unitOf(&e.doc, p)
	if n.Type == tParagraph && isEmptyLeaf(n) && nearestCell(&e.doc, p) == nil {
		if u.equal(p) {
			if len(p) == 1 {
				if id := nodeID(n); id != "" && len(ns) > 0 {
					setAttr(&ns[0], "id", id)
				}
			}
			replaceAt(&e.doc, p, ns...)
			return p
		}
		if isItem(e.at(u).Type) && len(e.at(u).Content) == 1 {
			return e.replaceUnit(u, ns...)
		}
	}
	if n.Type == tToggleTitle {
		tp := p.parent()
		if attrBool(e.at(tp), "open") {
			insertAt(&e.doc, tp.child(1), 0, ns...)
			return tp.child(1).child(0)
		}
	}
	return e.insertAfterUnit(u, ns...)
}

// afterInsert 插入块后放选区、加副作用。
func (e *ed) afterInsert(np path, key string) {
	n := e.at(np)
	switch n.Type {
	case tHorizontalRule, tTOC, tBreadcrumb:
		cp := np.parent()
		c := e.at(cp)
		next := np.last() + 1
		if next < len(c.Content) && c.Content[next].Type == tParagraph && isEmptyLeaf(&c.Content[next]) {
			e.caretAt(cp.child(next), 0)
			return
		}
		if acceptsBlocks(c.Type) {
			insertAt(&e.doc, cp, next, e.withIDs(para()))
			e.caretAt(cp.child(next), 0)
			return
		}
		e.selectNode(np)
	case tTable, tColumns, tSyncedBlock:
		if f := firstLeaf(&e.doc, np); f != nil {
			e.caretAt(f, 0)
		}
	case tImage, tVideo, tAudio, tFileBlock:
		e.selectNode(np)
		accept := map[string]string{tImage: "image", tVideo: "video", tAudio: "audio", tFileBlock: "file"}[n.Type]
		e.sideEffect(SideEffect{Kind: "choose_file", Accept: accept}, np)
	case tBookmark, tEmbed:
		e.selectNode(np)
		e.sideEffect(SideEffect{Kind: "edit_node", Attr: "url"}, np)
	case tMathBlock:
		e.selectNode(np)
		e.sideEffect(SideEffect{Kind: "edit_node", Attr: "latex"}, np)
	case tMermaid, tGraphviz:
		e.selectNode(np)
		e.sideEffect(SideEffect{Kind: "edit_node", Attr: "code"}, np)
	default:
		if isLeaf(n) {
			e.selectNode(np)
			if key != "" {
				e.sideEffect(SideEffect{Kind: "edit_node"}, np)
			}
		} else if f := firstLeaf(&e.doc, np); f != nil {
			e.caretAt(f, 0)
		}
	}
}

type insertBlockArgs struct {
	Node  *Node  `json:"node"`
	Nodes []Node `json:"nodes"`
}

// cmdInsertBlock 在选区处插入给定的块（界面建好子页面 / 数据库后插入 childPage / childDatabase，或插入模板
// 内容）：规则同斜杠菜单的插入类。块选择时插在最后一块后面；节点选区插在该块后面。
func cmdInsertBlock(e *ed, raw json.RawMessage) error {
	var args insertBlockArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	ns := args.Nodes
	if args.Node != nil {
		ns = append([]Node{*args.Node}, ns...)
	}
	if len(ns) == 0 {
		return badRequest("insert_block 需要 node 或 nodes")
	}
	for i := range ns {
		if !blockTypes[ns[i].Type] {
			return badRequest("不能插入 %s", ns[i].Type)
		}
		ns[i] = e.withIDs(clone(ns[i]))
	}
	var np path
	switch {
	case e.selBlocks != nil:
		tops := e.selectedTops()
		at := len(e.doc.Content)
		if len(tops) > 0 {
			at = tops[len(tops)-1] + 1
		}
		insertAt(&e.doc, nil, at, ns...)
		np = path{at}
	case e.nodeSel() != nil:
		q := e.nodeSel()
		np = e.insertAfterUnit(unitOf(&e.doc, q), ns...)
	default:
		p, cs, a, h := e.textSel()
		if p == nil {
			return e.noop()
		}
		e.writeSel(p, cs, a, h)
		np = e.insertBlockAtLeaf(p, ns...)
	}
	e.afterInsert(np, "")
	return nil
}

// ---------- 提及 / 链接选择器、日期 ----------

type pickArgs struct {
	Kind  string `json:"kind"` // page | user | date | link_to_page | new_page
	ID    string `json:"id"`
	Date  string `json:"date"`
	End   string `json:"end"`
	Title string `json:"title"`
	Range *Range `json:"range"`
}

// cmdPick 插入 `@` / `[[` 选择器的结果：先删掉 range（触发文字，缺省时自动识别光标前的 @ 或 [[），再插入
// 页面提及（[[ 的结果也是页面提及，与仓库文件里的 [[路径|标题]] 对应）、用户提及、日期提及（后面跟一个空格，
// 与网页版相同）；link_to_page 插入页面链接块；new_page 让界面新建页面（create_page，标题为 title），建好后
// 再用 kind=page 调一次。
func cmdPick(e *ed, raw json.RawMessage) error {
	var args pickArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		if args.Kind == "link_to_page" {
			if q := e.nodeSel(); q != nil {
				np := e.insertAfterUnit(unitOf(&e.doc, q), e.withIDs(Node{Type: tLinkToPage, Attrs: map[string]any{"pageId": args.ID}}))
				e.selectNode(np)
				return nil
			}
		}
		return e.noop()
	}
	lo, hi := a, h
	if lo > hi {
		lo, hi = hi, lo
	}
	if args.Range != nil {
		lo, hi = indexAt(cs, args.Range.From), indexAt(cs, args.Range.To)
		if lo > hi {
			lo, hi = hi, lo
		}
	} else if tr := triggerAt(e.at(p), cs, hi); tr != nil && lo == hi && (tr.Kind == "mention" || tr.Kind == "link") {
		lo, hi = indexAt(cs, tr.Range.From), indexAt(cs, tr.Range.To)
	}
	cs = spliceCells(cs, lo, hi)
	e.writeSel(p, cs, lo, lo)
	e.selSet = true
	switch args.Kind {
	case "page", "user":
		if args.ID == "" {
			return badRequest("pick 缺少 id")
		}
		return e.insertMention(p, Node{Type: tMention, Attrs: map[string]any{"kind": args.Kind, "id": args.ID}})
	case "date":
		if args.Date == "" {
			return badRequest("pick 缺少 date")
		}
		attrs := map[string]any{"kind": "date", "date": args.Date}
		if args.End != "" {
			attrs["endDate"] = args.End
		}
		return e.insertMention(p, Node{Type: tMention, Attrs: attrs})
	case "link_to_page":
		if args.ID == "" {
			return badRequest("pick 缺少 id")
		}
		np := e.insertBlockAtLeaf(p, e.withIDs(Node{Type: tLinkToPage, Attrs: map[string]any{"pageId": args.ID}}))
		e.selectNode(np)
		return nil
	case "new_page":
		e.res.SideEffects = append(e.res.SideEffects, SideEffect{Kind: "create_page", Title: args.Title, Then: "pick"})
		return nil
	}
	return badRequest("未知的选择结果类型：%s", args.Kind)
}

// insertMention 在光标处插入行内提及与一个空格。
func (e *ed) insertMention(p path, m Node) error {
	_, cs, a, _ := e.textSel()
	ms := withoutMark(marksBefore(cs, a), mCode)
	m.Marks = sortMarks(cloneMarks(ms))
	ins := []cell{{node: &m}, {r: ' ', marks: ms}}
	cs = spliceCells(cs, a, a, ins...)
	e.writeSel(p, cs, a+2, a+2)
	e.selSet = true
	return nil
}

type dateArgs struct {
	Date string `json:"date"`
	End  string `json:"end"`
}

// cmdInsertDate 在光标处插入日期提及（`/日期`）；date 缺省为今天（核心所在时区）。
func cmdInsertDate(e *ed, raw json.RawMessage) error {
	var args dateArgs
	if err := decodeArgs(raw, &args); err != nil {
		return err
	}
	p, cs, a, h := e.textSel()
	if p == nil {
		return e.noop()
	}
	cs, k := deleteRange(cs, a, h)
	e.writeSel(p, cs, k, k)
	d := args.Date
	if d == "" {
		d = time.Now().Format("2006-01-02")
	}
	attrs := map[string]any{"kind": "date", "date": d}
	if args.End != "" {
		attrs["endDate"] = args.End
	}
	return e.insertMention(p, Node{Type: tMention, Attrs: attrs})
}

// ---------- 触发识别 ----------

// Trigger 是光标前正在输入的选择器触发：slash（/）、mention（@）、link（[[）。
type Trigger struct {
	Kind  string `json:"kind"`
	Query string `json:"query"`
	Range Range  `json:"range"` // 触发文字（含触发符）在叶子里的 UTF-16 区间
}

// triggerAt 识别光标 k 前的触发（规则同网页版 TipTap suggestion：触发符前是行首或空白，查询里没有空白；
// [[ 的查询可以有空格，遇到 ]] 结束）。斜杠只在段落与标题里有效；代码块、行内代码里都不触发。
func triggerAt(n *Node, cs []cell, k int) *Trigger {
	if n == nil || !isTextblock(n.Type) || n.Type == tCodeBlock {
		return nil
	}
	cs = stripSentinels(cs)
	if k > len(cs) {
		k = len(cs)
	}
	if k > 0 && hasMark(cs[k-1].cellMarks(), mCode) {
		return nil
	}
	// [[：往前找最近的 [[，中间不能有 ]]、原子、换行
	for i := k - 2; i >= 0; i-- {
		c := cs[i]
		if c.node != nil {
			break
		}
		if c.r == ']' && i+1 < k && cs[i+1].node == nil && cs[i+1].r == ']' {
			break
		}
		if c.r == '[' && cs[i+1].node == nil && cs[i+1].r == '[' {
			q := plainOf(cs[i+2 : k])
			if strings.Contains(q, "]]") {
				break
			}
			return &Trigger{Kind: "link", Query: q, Range: Range{From: offsetAt(cs, i), To: offsetAt(cs, k)}}
		}
	}
	// / 与 @：往前到空白为止
	i := k
	for i > 0 {
		c := cs[i-1]
		if c.node != nil || unicode.IsSpace(c.r) {
			break
		}
		if c.r == '/' || c.r == '@' {
			break
		}
		i--
	}
	if i == 0 {
		return nil
	}
	t := cs[i-1]
	if t.node != nil || (t.r != '/' && t.r != '@') {
		return nil
	}
	start := i - 1
	if start > 0 {
		prev := cs[start-1]
		if prev.node == nil && !unicode.IsSpace(prev.r) {
			return nil
		}
		if prev.node != nil && prev.node.Type != tHardBreak {
			return nil
		}
	}
	kind := "mention"
	if t.r == '/' {
		if n.Type != tParagraph && n.Type != tHeading {
			return nil
		}
		kind = "slash"
	}
	return &Trigger{Kind: kind, Query: plainOf(cs[i:k]), Range: Range{From: offsetAt(cs, start), To: offsetAt(cs, k)}}
}
