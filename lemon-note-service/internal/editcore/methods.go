package editcore

import (
	"context"
	"encoding/json"
	"fmt"
)

// Method 是 RPC 方法处理函数（与核心 desktop 包的 Handler 签名相同）。返回的错误是 *Error 时，
// 核心用 RPCCode() 作为错误码（bad_request / internal）。
type Method func(ctx context.Context, p json.RawMessage) (any, error)

// Methods 返回编辑语义的全部 RPC 方法（docs/desktop.md §11），由核心注入方法表。
func Methods() map[string]Method {
	m := map[string]Method{
		"edit.apply":          mApply,
		"edit.paste":          mPaste,
		"edit.copy":           mCopy,
		"edit.slash_items":    mSlashItems,
		"edit.trigger":        mTrigger,
		"edit.offsets":        mOffsets,
		"edit.leaves":         mLeaves,
		"edit.config":         mConfig,
		"edit.html_to_blocks": mHTMLToBlocks,
		"edit.merge3":         mMerge3,
	}
	for k, fn := range m {
		m[k] = guard(fn)
	}
	return m
}

func guard(fn Method) Method {
	return func(ctx context.Context, p json.RawMessage) (res any, err error) {
		if ctx != nil {
			if e := ctx.Err(); e != nil {
				return nil, &Error{Code: "canceled", Message: "已取消"}
			}
		}
		defer func() {
			if r := recover(); r != nil {
				res, err = nil, &Error{Code: "internal", Message: fmt.Sprintf("编辑语义出错：%v", r)}
			}
		}()
		if len(p) == 0 || string(p) == "null" {
			p = json.RawMessage("{}")
		}
		return fn(ctx, p)
	}
}

func decodeParams(p json.RawMessage, v any) error {
	if err := json.Unmarshal(p, v); err != nil {
		return badRequest("参数不正确：%v", err)
	}
	return nil
}

func mApply(_ context.Context, p json.RawMessage) (any, error) {
	var req Request
	if err := decodeParams(p, &req); err != nil {
		return nil, err
	}
	return Apply(req)
}

func mPaste(_ context.Context, p json.RawMessage) (any, error) {
	var req Request
	if err := decodeParams(p, &req); err != nil {
		return nil, err
	}
	req.Cmd = "paste"
	return Apply(req)
}

func mCopy(_ context.Context, p json.RawMessage) (any, error) {
	var req CopyRequest
	if err := decodeParams(p, &req); err != nil {
		return nil, err
	}
	return Copy(req)
}

func mSlashItems(_ context.Context, p json.RawMessage) (any, error) {
	var req struct {
		Query string `json:"query"`
	}
	if err := decodeParams(p, &req); err != nil {
		return nil, err
	}
	return map[string]any{"items": FilterSlash(req.Query)}, nil
}

// TriggerRequest 是 edit.trigger 的参数：一个顶层块与文本选区。
type TriggerRequest struct {
	Block Node      `json:"block"`
	Sel   Selection `json:"sel"`
}

// DetectTrigger 识别选区光标前正在输入的选择器触发（/、@、[[），没有时返回 nil。
func DetectTrigger(req TriggerRequest) (*Trigger, error) {
	if req.Sel.Kind != "text" && req.Sel.Kind != "" {
		return nil, nil
	}
	top := clone(req.Block)
	p := textLeafPathOf(&Node{Type: tDoc, Content: []Node{top}}, 0, req.Sel.Leaf)
	if p == nil {
		return nil, badRequest("选区的叶子序号超出范围：%d", req.Sel.Leaf)
	}
	doc := &Node{Type: tDoc, Content: []Node{top}}
	n := nodeAt(doc, p)
	cs := leafCells(n)
	k := indexAt(cs, req.Sel.Head)
	if req.Sel.Anchor != req.Sel.Head {
		return nil, nil
	}
	return triggerAt(n, cs, k), nil
}

func mTrigger(_ context.Context, p json.RawMessage) (any, error) {
	var req TriggerRequest
	if err := decodeParams(p, &req); err != nil {
		return nil, err
	}
	t, err := DetectTrigger(req)
	if err != nil {
		return nil, err
	}
	return map[string]any{"trigger": t}, nil
}

func mOffsets(_ context.Context, p json.RawMessage) (any, error) {
	var req struct {
		Text    string `json:"text"`
		From    Unit   `json:"from"`
		To      Unit   `json:"to"`
		Offsets []int  `json:"offsets"`
	}
	if err := decodeParams(p, &req); err != nil {
		return nil, err
	}
	for _, u := range []Unit{req.From, req.To} {
		if u != UnitUTF16 && u != UnitCodepoint && u != UnitUTF8 {
			return nil, badRequest("偏移单位只能是 utf16、cp、utf8")
		}
	}
	return map[string]any{"offsets": ConvertOffsets(req.Text, req.From, req.To, req.Offsets)}, nil
}

func mLeaves(_ context.Context, p json.RawMessage) (any, error) {
	var req struct {
		Block Node `json:"block"`
	}
	if err := decodeParams(p, &req); err != nil {
		return nil, err
	}
	return map[string]any{"leaves": Leaves(req.Block)}, nil
}

func mHTMLToBlocks(_ context.Context, p json.RawMessage) (any, error) {
	var req struct {
		HTML string `json:"html"`
	}
	if err := decodeParams(p, &req); err != nil {
		return nil, err
	}
	bs := HTMLToBlocks(req.HTML)
	if bs == nil {
		bs = []Node{}
	}
	return map[string]any{"blocks": bs}, nil
}

func mMerge3(_ context.Context, p json.RawMessage) (any, error) {
	var req struct {
		Base   Node `json:"base"`
		Ours   Node `json:"ours"`
		Theirs Node `json:"theirs"`
	}
	if err := decodeParams(p, &req); err != nil {
		return nil, err
	}
	n, clean := Merge3(req.Base, req.Ours, req.Theirs)
	return map[string]any{"block": n, "clean": clean}, nil
}

// Config 是 edit.config 的返回：三端需要的静态信息。
type Config struct {
	Commands      []string    `json:"commands"`
	InputTriggers []string    `json:"input_triggers"`
	TurnInto      []string    `json:"turn_into"`
	Colors        []string    `json:"colors"`
	ToggleMarks   []string    `json:"toggle_marks"`
	TableOps      []string    `json:"table_ops"`
	Slash         []SlashItem `json:"slash"`
	// LeafTypes 是叶子类型：文本块与原子块（选区的 leaf 按文档顺序数这些节点）。
	TextblockTypes []string `json:"textblock_types"`
	AtomTypes      []string `json:"atom_types"`
	BlockTypes     []string `json:"block_types"`
}

// GetConfig 返回编辑语义的静态配置。
func GetConfig() Config {
	return Config{
		Commands:       CommandNames(),
		InputTriggers:  InputTriggers,
		TurnInto:       TurnIntoKinds,
		Colors:         COLORS,
		ToggleMarks:    ToggleMarks,
		TableOps:       TableOps,
		Slash:          SlashItems(),
		TextblockTypes: sortedKeys(textblockTypes),
		AtomTypes:      sortedKeys(atomTypes),
		BlockTypes:     sortedKeys(blockTypes),
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}

func mConfig(_ context.Context, _ json.RawMessage) (any, error) { return GetConfig(), nil }

// ---------- 叶子展开 ----------

// LeafInfo 描述顶层块里的一个叶子，供界面直接建原生文本视图（三端展开规则一致）。
type LeafInfo struct {
	// Index 是文本叶子编号（= 选区 leaf = CRDT 叶子编号）；原子块为 -1（用 Path 定位）。
	Index int    `json:"index"`
	Path  []int  `json:"path"` // 在顶层块里的子节点下标路径（顶层块本身是叶子时为空）
	Type  string `json:"type"`
	// Attrs 是叶子节点自己的属性（不含 id）。
	Attrs map[string]any `json:"attrs,omitempty"`
	// Text 是纯文本：行内原子（hardBreak、提及、行内公式）各是一个 U+FFFC；代码块原样。
	Text string `json:"text"`
	// Length 是 Text 的 UTF-16 长度。
	Length int `json:"length"`
	// Runs 是带标记的区间（UTF-16，按顺序、互不重叠，没有标记的文字不列出）。
	Runs []LeafRun `json:"runs,omitempty"`
	// Atoms 是行内原子：位置（UTF-16）与节点。
	Atoms []LeafAtom `json:"atoms,omitempty"`
	// Ancestors 是从顶层块到父节点的祖先（含顶层块本身，顶层块是叶子时为空）：类型、属性、在父节点里的序号。
	Ancestors []LeafAncestor `json:"ancestors"`
}

// LeafRun 是一段带标记的文字。
type LeafRun struct {
	From  int    `json:"from"`
	To    int    `json:"to"`
	Marks []Mark `json:"marks"`
}

// LeafAtom 是一个行内原子。
type LeafAtom struct {
	At   int  `json:"at"`
	Node Node `json:"node"`
}

// LeafAncestor 是叶子的一个祖先。
type LeafAncestor struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
	Index int            `json:"index"`
	Count int            `json:"count"` // 父节点的子节点数
}

// Leaves 展开顶层块的全部叶子。
func Leaves(block Node) []LeafInfo {
	doc := &Node{Type: tDoc, Content: []Node{clone(block)}}
	var out []LeafInfo
	tls := textLeafPaths(&doc.Content[0], path{0})
	for _, lp := range leafPaths(&doc.Content[0], path{0}) {
		n := nodeAt(doc, lp)
		info := LeafInfo{Index: indexOfPath(tls, lp), Path: append([]int{}, lp[1:]...), Type: n.Type, Attrs: copyAttrsNoID(n.Attrs), Ancestors: []LeafAncestor{}}
		if info.Path == nil {
			info.Path = []int{}
		}
		for d := 1; d < len(lp); d++ {
			a := nodeAt(doc, lp[:d])
			par := nodeAt(doc, lp[:d-1])
			info.Ancestors = append(info.Ancestors, LeafAncestor{Type: a.Type, Attrs: copyAttrsNoID(a.Attrs), Index: lp[d-1], Count: len(par.Content)})
		}
		if isTextblock(n.Type) {
			cs := stripSentinels(leafCells(n))
			info.Text = plainOf(cs)
			off := 0
			var cur *LeafRun
			for _, c := range cs {
				w := c.width()
				if c.isAtom() {
					info.Atoms = append(info.Atoms, LeafAtom{At: off, Node: *c.node})
				}
				ms := c.cellMarks()
				if len(ms) > 0 {
					if cur != nil && cur.To == off && marksEqual(cur.Marks, sortMarks(ms)) {
						cur.To += w
					} else {
						info.Runs = append(info.Runs, LeafRun{From: off, To: off + w, Marks: sortMarks(cloneMarks(ms))})
						cur = &info.Runs[len(info.Runs)-1]
					}
				} else {
					cur = nil
				}
				off += w
			}
			info.Length = off
		}
		out = append(out, info)
	}
	if out == nil {
		out = []LeafInfo{}
	}
	return out
}
