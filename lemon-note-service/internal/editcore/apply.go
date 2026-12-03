package editcore

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
)

// Selection 是选区（§11）。偏移一律是叶子里的 UTF-16 偏移。
//
//	{kind:"text", block, leaf, anchor, head}  文本选区（只在一个叶子里；跨块拖选由界面转成块选择）
//	{kind:"node", block, leaf}                选中一个原子叶子（图片、分隔线、公式块……）
//	{kind:"blocks", ids:[…]}                  块选择（顶层块，按页面顺序）
type Selection struct {
	Kind   string   `json:"kind"`
	Block  string   `json:"block,omitempty"`
	Leaf   int      `json:"leaf"`
	Anchor int      `json:"anchor"`
	Head   int      `json:"head"`
	IDs    []string `json:"ids,omitempty"`
}

// MarshalJSON 只输出该类选区用到的字段。
func (s Selection) MarshalJSON() ([]byte, error) {
	switch s.Kind {
	case "blocks":
		ids := s.IDs
		if ids == nil {
			ids = []string{}
		}
		return json.Marshal(struct {
			Kind string   `json:"kind"`
			IDs  []string `json:"ids"`
		}{s.Kind, ids})
	case "node":
		return json.Marshal(struct {
			Kind  string `json:"kind"`
			Block string `json:"block"`
			Leaf  int    `json:"leaf"`
		}{s.Kind, s.Block, s.Leaf})
	}
	return json.Marshal(struct {
		Kind   string `json:"kind"`
		Block  string `json:"block"`
		Leaf   int    `json:"leaf"`
		Anchor int    `json:"anchor"`
		Head   int    `json:"head"`
	}{s.Kind, s.Block, s.Leaf, s.Anchor, s.Head})
}

func (s Selection) collapsed() bool { return s.Anchor == s.Head }

// Request 是 edit.apply 的参数。
//
// blocks 是一段在页面里连续的顶层块（受影响的块，通常是选区所在的块）；before / after 是紧挨着这段的
// 上一块 / 下一块（页面里有就要带，合并、移动、缩进会用到）。结果的 blocks 整体替换 before + blocks + after
// 这一段窗口。
type Request struct {
	Blocks []Node          `json:"blocks"`
	Before *Node           `json:"before,omitempty"`
	After  *Node           `json:"after,omitempty"`
	Sel    Selection       `json:"sel"`
	Cmd    string          `json:"cmd"`
	Args   json.RawMessage `json:"args,omitempty"`
	// Marks 是界面当前的输入属性（例如按了 Cmd+B 但还没打字），input / split 用它代替默认继承规则。
	Marks *[]Mark `json:"marks,omitempty"`
	// NewIDs 是预先给定的新块 id（测试向量用，保证结果确定）；用完后用 ULID。
	NewIDs []string `json:"new_ids,omitempty"`
	// Lang 是界面语言（zh-CN / en），只影响插入的默认文字。
	Lang string `json:"lang,omitempty"`
}

// SideEffect 是命令需要界面配合完成的事情（§11）。
type SideEffect struct {
	// Kind：create_page（新建子页面，建好后把 block 的 pageId 设上）、create_database、open_picker（打开选择器：
	// picker = mention | link_to_page | page_link）、open_slash（在 block/leaf 处打开斜杠菜单）、choose_file（让用户选
	// 文件后上传，结果写回 block）、upload（粘贴 / 拖入的文件：上传 file 后写回 block）、edit_node（打开原子块的
	// 编辑器）、move_to_page（把 blocks 追加到 page_id 页面末尾）、duplicate_page（复制 page_id 页面，新页面 id 写回
	// block 的 pageId）。
	Kind   string    `json:"kind"`
	Block  string    `json:"block,omitempty"`
	Leaf   *int      `json:"leaf,omitempty"`
	PageID string    `json:"page_id,omitempty"`
	Title  string    `json:"title,omitempty"`
	Accept string    `json:"accept,omitempty"`
	Picker string    `json:"picker,omitempty"`
	File   *FileRef  `json:"file,omitempty"`
	Blocks []Node    `json:"blocks,omitempty"`
	Range  *Range    `json:"range,omitempty"`
	Attr   string    `json:"attr,omitempty"`
	Then   string    `json:"then,omitempty"`
	// Data 是粘贴 HTML 里的 data: 图片地址（upload 时由界面解码上传）。
	Data string `json:"data,omitempty"`
}

// FileRef 描述粘贴 / 拖入的一个文件。
type FileRef struct {
	Name string `json:"name,omitempty"`
	Mime string `json:"mime,omitempty"`
	Size int64  `json:"size,omitempty"`
	Path string `json:"path,omitempty"`
	// Token 是界面自己的文件句柄（原样带回，界面据此找到要上传的数据）。
	Token string `json:"token,omitempty"`
}

// Range 是叶子里的 UTF-16 区间。
type Range struct {
	From int `json:"from"`
	To   int `json:"to"`
}

// Clipboard 是复制 / 剪切的结果：同时给出三种格式与内部块 JSON（在本程序里粘贴时无损）。
type Clipboard struct {
	Markdown string `json:"markdown"`
	Text     string `json:"text"`
	HTML     string `json:"html"`
	Blocks   []Node `json:"blocks"`
	// Inline 为真表示复制的是一个文本块里的一段文字（blocks 只有一个段落，粘贴时并入当前行）。
	Inline bool `json:"inline,omitempty"`
}

// Result 是 edit.apply 的返回。
type Result struct {
	// Blocks 是替换窗口（before + blocks + after）的新块序列（含没有变化的块）。
	Blocks []Node `json:"blocks"`
	// Changed 是结果里内容有变化或新建的块 id（按结果顺序）；顺序变化由界面比较 id 序列得出。
	Changed []string `json:"changed"`
	// Removed 是窗口里被删掉的块 id。
	Removed []string `json:"removed"`
	Sel     Selection `json:"sel"`
	// Marks 不为空时是光标处继续输入应使用的标记（例如切换了加粗、拆块后延续格式）。
	Marks *[]Mark `json:"marks,omitempty"`
	// Rule 是 input 命令触发的快捷输入规则名（heading、bullet_list、bold……），没有触发时为空。
	Rule        string       `json:"rule,omitempty"`
	SideEffects []SideEffect `json:"side_effects,omitempty"`
	Clipboard   *Clipboard   `json:"clipboard,omitempty"`
	// Noop 为真表示命令在当前位置不适用，内容与选区都没变（界面可以交给系统默认行为，例如列表第一项按 Tab）。
	Noop bool `json:"noop,omitempty"`
}

// Error 是参数错误。Code 固定为 bad_request（核心转成 RPC 错误时用）。
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// RPCCode 返回 RPC 错误码。
func (e *Error) RPCCode() string { return e.Code }

func badRequest(format string, a ...any) *Error {
	return &Error{Code: "bad_request", Message: fmt.Sprintf(format, a...)}
}

// ---------- 编辑状态 ----------

type ed struct {
	doc       Node
	req       *Request
	hasBefore bool
	hasAfter  bool
	inJSON    map[string]string
	inOrder   []string
	newIDs    []string
	res       Result
	selBlocks []string // 结果是块选择时
	selSet    bool     // 命令显式设置了选区
	origSel   Selection
	lang      string
}

func (e *ed) newID() string {
	if len(e.newIDs) > 0 {
		id := e.newIDs[0]
		e.newIDs = e.newIDs[1:]
		return id
	}
	return ids.New()
}

// withIDs 给新建的节点（及其子孙里网页版要求带 id 的块）分配 id；已有 id 的保留。
func (e *ed) withIDs(n Node) Node {
	e.assignIDs(&n, false)
	return n
}

// freshIDs 给复制出来的节点重新分配全部 id。
func (e *ed) freshIDs(n Node) Node {
	e.assignIDs(&n, true)
	return n
}

func (e *ed) assignIDs(n *Node, fresh bool) {
	if blockTypes[n.Type] {
		if fresh || nodeID(n) == "" {
			setAttr(n, "id", e.newID())
		}
	} else if fresh && n.Attrs != nil {
		delete(n.Attrs, "id")
		if len(n.Attrs) == 0 {
			n.Attrs = nil
		}
	}
	if isTextblock(n.Type) || inlineTypes[n.Type] {
		return
	}
	for i := range n.Content {
		e.assignIDs(&n.Content[i], fresh)
	}
}

func (e *ed) top(i int) *Node { return &e.doc.Content[i] }

func (e *ed) at(p path) *Node { return nodeAt(&e.doc, p) }

func (e *ed) zh() bool { return !strings.HasPrefix(strings.ToLower(e.lang), "en") }

// Apply 执行一个编辑命令。
func Apply(req Request) (res *Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			res, err = nil, &Error{Code: "internal", Message: fmt.Sprintf("编辑命令执行失败：%v", r)}
		}
	}()
	e := &ed{req: &req, newIDs: append([]string(nil), req.NewIDs...), lang: req.Lang, inJSON: map[string]string{}}
	var win []Node
	if req.Before != nil {
		win = append(win, clone(*req.Before))
		e.hasBefore = true
	}
	for i := range req.Blocks {
		win = append(win, clone(req.Blocks[i]))
	}
	if req.After != nil {
		win = append(win, clone(*req.After))
		e.hasAfter = true
	}
	for i := range win {
		id := nodeID(&win[i])
		if id == "" {
			return nil, badRequest("第 %d 个块缺少 attrs.id", i+1)
		}
		if _, dup := e.inJSON[id]; dup {
			return nil, badRequest("块 id 重复：%s", id)
		}
		e.inJSON[id] = canonJSON(win[i])
		e.inOrder = append(e.inOrder, id)
	}
	e.doc = Node{Type: tDoc, Content: win}
	e.origSel = req.Sel
	if err := e.placeSel(req.Sel); err != nil {
		return nil, err
	}
	h, ok := commands[req.Cmd]
	if !ok {
		return nil, badRequest("未知的编辑命令：%s", req.Cmd)
	}
	args := req.Args
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage("{}")
	}
	if err := h(e, args); err != nil {
		return nil, err
	}
	return e.finish(), nil
}

// args 解析命令参数。
func decodeArgs(raw json.RawMessage, v any) error {
	if err := json.Unmarshal(raw, v); err != nil {
		return badRequest("命令参数不正确：%v", err)
	}
	return nil
}

// ---------- 选区放置与取回 ----------

// placeSel 把请求里的选区变成树里的哨兵。
func (e *ed) placeSel(s Selection) error {
	switch s.Kind {
	case "text", "":
		if s.Block == "" {
			return nil
		}
		top := topIndexOf(&e.doc, s.Block)
		if top < 0 {
			return badRequest("选区所在的块不在请求里：%s", s.Block)
		}
		p := leafPathOf(&e.doc, top, s.Leaf)
		if p == nil {
			return badRequest("选区的叶子序号超出范围：%d", s.Leaf)
		}
		n := e.at(p)
		if !isTextblock(n.Type) {
			// 文本选区落在原子叶子上：当作节点选区
			setAttr(n, aSel, true)
			return nil
		}
		cs := leafCells(n)
		a := indexAt(cs, s.Anchor)
		h := indexAt(cs, s.Head)
		e.writeSel(p, cs, a, h)
	case "node":
		top := topIndexOf(&e.doc, s.Block)
		if top < 0 {
			return badRequest("选区所在的块不在请求里：%s", s.Block)
		}
		p := leafPathOf(&e.doc, top, s.Leaf)
		if p == nil {
			return badRequest("选区的叶子序号超出范围：%d", s.Leaf)
		}
		setAttr(e.at(p), aSel, true)
	case "blocks":
		for _, id := range s.IDs {
			if topIndexOf(&e.doc, id) < 0 {
				return badRequest("块选择里的块不在请求里：%s", id)
			}
		}
		e.selBlocks = append([]string(nil), s.IDs...)
	default:
		return badRequest("未知的选区类型：%s", s.Kind)
	}
	return nil
}

// writeSel 把叶子内容写回并在 a、h 处放哨兵（a < 0 表示折叠在 h）。
func (e *ed) writeSel(p path, cs []cell, a, h int) {
	if a < 0 {
		a = h
	}
	cs = stripSentinels(cs)
	if a > len(cs) {
		a = len(cs)
	}
	if h > len(cs) {
		h = len(cs)
	}
	out := make([]cell, 0, len(cs)+2)
	for i := 0; i <= len(cs); i++ {
		if i == a {
			out = append(out, sentinelCell("a"))
		}
		if i == h {
			out = append(out, sentinelCell("h"))
		}
		if i < len(cs) {
			out = append(out, cs[i])
		}
	}
	setLeafCells(e.at(p), out)
}

// clearSel 去掉树里全部选区哨兵。
func (e *ed) clearSel() {
	walkNodes(&e.doc, nil, func(n *Node, p path) bool {
		if n.Attrs != nil {
			if _, ok := n.Attrs[aSel]; ok {
				delAttr(n, aSel)
			}
		}
		if isTextblock(n.Type) {
			has := false
			for _, c := range n.Content {
				if c.Type == tSel {
					has = true
					break
				}
			}
			if has {
				var out []Node
				for _, c := range n.Content {
					if c.Type != tSel {
						out = append(out, c)
					}
				}
				n.Content = fromCells(toCells(out))
			}
			return false
		}
		return true
	})
	e.selBlocks = nil
}

// caretAt 清掉旧选区，把光标放在叶子 p 的 cell 下标 idx 处。
func (e *ed) caretAt(p path, idx int) {
	e.clearSel()
	e.selSet = true
	n := e.at(p)
	if !isTextblock(n.Type) {
		setAttr(n, aSel, true)
		return
	}
	e.writeSel(p, leafCells(n), idx, idx)
}

// caretAtEnd 把光标放在叶子末尾。
func (e *ed) caretAtEnd(p path) {
	n := e.at(p)
	e.caretAt(p, len(stripSentinels(leafCells(n))))
}

// rangeAt 清掉旧选区，在叶子 p 里选中 [a, h)。
func (e *ed) rangeAt(p path, a, h int) {
	e.clearSel()
	e.selSet = true
	e.writeSel(p, leafCells(e.at(p)), a, h)
}

// selectNode 清掉旧选区，选中 p 处的节点。
func (e *ed) selectNode(p path) {
	e.clearSel()
	e.selSet = true
	setAttr(e.at(p), aSel, true)
}

// selectBlocks 清掉旧选区，选中顶层块。
func (e *ed) selectBlocks(idsList []string) {
	e.clearSel()
	e.selSet = true
	e.selBlocks = append([]string(nil), idsList...)
}

// textSel 取出当前文本选区：叶子路径、去掉哨兵的 cell、锚点与焦点下标。没有文本选区时 p 为 nil。
// 叶子里的哨兵会被去掉（命令负责重新放选区；什么都不改的命令最后会恢复原选区）。
func (e *ed) textSel() (path, []cell, int, int) {
	var found path
	walkNodes(&e.doc, nil, func(n *Node, p path) bool {
		if found != nil {
			return false
		}
		if isTextblock(n.Type) {
			for _, c := range n.Content {
				if c.Type == tSel {
					found = append(path(nil), p...)
					break
				}
			}
			return false
		}
		return true
	})
	if found == nil {
		return nil, nil, 0, 0
	}
	cs, a, h := takeSentinels(leafCells(e.at(found)))
	if h < 0 {
		h = a
	}
	if a < 0 {
		a = h
	}
	setLeafCells(e.at(found), cs)
	return found, cs, a, h
}

// nodeSel 返回节点选区所在路径。
func (e *ed) nodeSel() path {
	var found path
	walkNodes(&e.doc, nil, func(n *Node, p path) bool {
		if found != nil {
			return false
		}
		if n.Attrs != nil {
			if _, ok := n.Attrs[aSel]; ok {
				found = append(path(nil), p...)
				return false
			}
		}
		return !isTextblock(n.Type)
	})
	return found
}

// selectedTopPaths 返回块选择对应的顶层路径（按窗口顺序）。
func (e *ed) selectedTops() []int {
	var out []int
	want := map[string]bool{}
	for _, id := range e.selBlocks {
		want[id] = true
	}
	for i := range e.doc.Content {
		if want[nodeID(&e.doc.Content[i])] {
			out = append(out, i)
		}
	}
	return out
}

// noop 标记命令不适用。
func (e *ed) noop() error {
	e.res.Noop = true
	return nil
}

// ---------- 结束：规范化、取回选区、比较变化 ----------

func (e *ed) finish() *Result {
	e.normalize()
	e.resolveSideEffects()
	if len(e.doc.Content) == 0 && !e.hasBefore && !e.hasAfter {
		// 整页都被删空：留一个空段落
		e.doc.Content = append(e.doc.Content, e.withIDs(para()))
		e.caretAt(path{0}, 0)
	}
	res := e.res
	res.Sel = e.extractSel()
	res.Blocks = e.doc.Content
	if res.Blocks == nil {
		res.Blocks = []Node{}
	}
	out := map[string]bool{}
	res.Changed = []string{}
	for i := range res.Blocks {
		id := nodeID(&res.Blocks[i])
		out[id] = true
		if old, ok := e.inJSON[id]; !ok || old != canonJSON(res.Blocks[i]) {
			res.Changed = append(res.Changed, id)
		}
	}
	res.Removed = []string{}
	for _, id := range e.inOrder {
		if !out[id] {
			res.Removed = append(res.Removed, id)
		}
	}
	if res.Noop && len(res.Changed) == 0 && len(res.Removed) == 0 {
		res.Sel = e.origSel
	}
	return &res
}

// extractSel 从树里找出哨兵，换成 Selection，并去掉哨兵。
func (e *ed) extractSel() Selection {
	var sel Selection
	found := false
	for ti := range e.doc.Content {
		top := &e.doc.Content[ti]
		for li, lp := range leafPaths(top, path{ti}) {
			n := e.at(lp)
			if n.Attrs != nil {
				if _, ok := n.Attrs[aSel]; ok {
					delAttr(n, aSel)
					if !found {
						sel = Selection{Kind: "node", Block: nodeID(top), Leaf: li}
						found = true
					}
				}
			}
			if !isTextblock(n.Type) {
				continue
			}
			has := false
			for _, c := range n.Content {
				if c.Type == tSel {
					has = true
					break
				}
			}
			if !has {
				continue
			}
			cs, a, h := takeSentinels(toCells(n.Content))
			setLeafCells(n, cs)
			if h < 0 {
				h = a
			}
			if a < 0 {
				a = h
			}
			if !found || sel.Kind == "node" {
				sel = Selection{Kind: "text", Block: nodeID(top), Leaf: li, Anchor: offsetAt(cs, a), Head: offsetAt(cs, h)}
				found = true
			}
		}
		// 非叶子的顶层节点被选中（例如表格、分栏）：转为块选择
		if top.Attrs != nil {
			if _, ok := top.Attrs[aSel]; ok {
				delAttr(top, aSel)
				if !found {
					sel = Selection{Kind: "blocks", IDs: []string{nodeID(top)}}
					found = true
				}
			}
		}
		walkNodes(top, path{ti}, func(n *Node, p path) bool {
			if n.Attrs != nil {
				if _, ok := n.Attrs[aSel]; ok {
					delAttr(n, aSel)
					if !found {
						sel = Selection{Kind: "blocks", IDs: []string{nodeID(top)}}
						found = true
					}
				}
			}
			return !isTextblock(n.Type)
		})
	}
	if found {
		return sel
	}
	if e.selBlocks != nil {
		var keep []string
		present := map[string]bool{}
		for i := range e.doc.Content {
			present[nodeID(&e.doc.Content[i])] = true
		}
		for _, id := range e.selBlocks {
			if present[id] {
				keep = append(keep, id)
			}
		}
		if len(keep) > 0 {
			return Selection{Kind: "blocks", IDs: keep}
		}
	}
	if !e.selSet {
		return e.origSel
	}
	if len(e.doc.Content) > 0 {
		return Selection{Kind: "blocks", IDs: []string{nodeID(&e.doc.Content[0])}}
	}
	return Selection{Kind: "blocks", IDs: []string{}}
}

// ---------- 命令表 ----------

type cmdFunc func(e *ed, args json.RawMessage) error

var commands map[string]cmdFunc

func init() {
	commands = map[string]cmdFunc{
		"split":         cmdSplit,
		"soft_break":    cmdSoftBreak,
		"backspace":     cmdBackspace,
		"delete":        cmdDelete,
		"indent":        cmdIndent,
		"outdent":       cmdOutdent,
		"input":         cmdInput,
		"replace_text":  cmdReplaceText,
		"slash":         cmdSlash,
		"add_below":     cmdAddBelow,
		"turn_into":     cmdTurnInto,
		"set_color":     cmdSetColor,
		"set_align":     cmdSetAlign,
		"set_attrs":     cmdSetAttrs,
		"toggle_task":   cmdToggleTask,
		"toggle_open":   cmdToggleOpen,
		"duplicate":     cmdDuplicate,
		"delete_blocks": cmdDeleteBlocks,
		"move_up":       cmdMoveUp,
		"move_down":     cmdMoveDown,
		"move_to":       cmdMoveTo,
		"toggle_mark":   cmdToggleMark,
		"set_mark":      cmdSetMark,
		"set_link":      cmdSetLink,
		"clear_format":  cmdClearFormat,
		"inline_math":   cmdInlineMath,
		"pick":          cmdPick,
		"insert_date":   cmdInsertDate,
		"paste":         cmdPaste,
		"cut":           cmdCut,
		"table":         cmdTable,
		"select_all":    cmdSelectAll,
		"insert_block":  cmdInsertBlock,
	}
}

// CommandNames 返回全部命令名（排序）。
func CommandNames() []string {
	out := make([]string, 0, len(commands))
	for k := range commands {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}
