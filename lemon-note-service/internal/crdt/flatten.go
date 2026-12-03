package crdt

import (
	"encoding/json"
	"sort"
)

// 展平：把一个块 JSON 拆成「根寄存器 + 容器树 + 叶子序列」，叶子内容拆成字符与行内节点。

type tMark struct {
	key, mtype, attrs string
}

type tTok struct {
	r     rune
	inl   *inlVal // nil 表示字符
	marks []tMark // 按格式种类排序
}

type tLeaf struct {
	typ    string
	kind   int
	model  string // 未知类型的内容模型
	attrs  map[string]string
	data   map[string]json.RawMessage // 结构型数据（白板 / 思维导图）
	isRoot bool
	parent *tCont
	toks   []tTok

	// 应用时填写
	base  *vleaf
	owner eid
	mk    *elem
}

type tCont struct {
	typ    string
	attrs  map[string]string
	parent *tCont
	leaves []*tLeaf // 子孙叶子（文档顺序）
	depth  int
	key    eid
	fresh  bool   // 新建的容器
	kids   []tKid // 直接子节点（按顺序）
}

// tKid 是容器的一个直接子节点：叶子或容器。
type tKid struct {
	leaf *tLeaf
	cont *tCont
}

type target struct {
	rootType  string
	rootAttrs map[string]string
	rootModel string
	rootData  map[string]json.RawMessage
	rootLeaf  bool
	leaves    []*tLeaf
	conts     []*tCont // 先序
	rootKids  []tKid   // 根是容器时的直接子节点
}

func (t *target) addKid(parent *tCont, k tKid) {
	if parent == nil {
		t.rootKids = append(t.rootKids, k)
	} else {
		parent.kids = append(parent.kids, k)
	}
}

func flattenPM(n *pmNode) *target {
	t := &target{rootType: n.Type}
	ck := classify(n)
	if ck == ckLeaf && !containerTypes[n.Type] { // 根是中间容器类型时（如空的引用型同步块）一律当容器根
		t.rootLeaf = true
		lf := t.leafOf(n, nil)
		lf.isRoot = true
		t.rootAttrs = lf.attrs
		lf.attrs = map[string]string{}
		t.rootData = lf.data
		t.rootModel = lf.model
		return t
	}
	t.rootAttrs = canonAttrs(n.Attrs)
	if _, known := leafKindOf(n.Type); !known && !containerTypes[n.Type] {
		t.rootModel = "container"
	}
	t.children(n.Content, nil)
	return t
}

// children 展平容器的子节点；连续的行内节点（不合法的输入）收进一个隐含段落。
func (t *target) children(content []*pmNode, parent *tCont) {
	var inl []*pmNode
	flushInl := func() {
		if len(inl) == 0 {
			return
		}
		t.leafOf(&pmNode{Type: "paragraph", Content: inl}, parent)
		inl = nil
	}
	for _, c := range content {
		if c == nil {
			continue
		}
		if isInlineNode(c) {
			inl = append(inl, c)
			continue
		}
		flushInl()
		switch classify(c) {
		case ckLeaf:
			t.leafOf(c, parent)
		case ckContainer:
			ct := &tCont{typ: c.Type, attrs: canonAttrs(c.Attrs), parent: parent}
			if parent != nil {
				ct.depth = parent.depth + 1
			}
			t.conts = append(t.conts, ct)
			t.addKid(parent, tKid{cont: ct})
			t.children(c.Content, ct)
		}
	}
	flushInl()
}

func (t *target) leafOf(n *pmNode, parent *tCont) *tLeaf {
	kind, model := leafKindForNode(n)
	lf := &tLeaf{typ: n.Type, kind: kind, model: model, attrs: canonAttrs(n.Attrs), parent: parent}
	switch kind {
	case lkTextAttr:
		name := textAttrOf[n.Type]
		if raw, ok := n.Attrs[name]; ok {
			if s, ok := decodeValue(canonJSON(raw)).(string); ok {
				delete(lf.attrs, name)
				for _, r := range s {
					lf.toks = append(lf.toks, tTok{r: r})
				}
			}
		} else {
			delete(lf.attrs, name)
		}
	case lkAtom:
		if structMode(n.Type) != "" {
			if raw, ok := n.Attrs["data"]; ok {
				var m map[string]json.RawMessage
				if json.Unmarshal(raw, &m) == nil && m != nil {
					delete(lf.attrs, "data")
					lf.data = m
				}
			}
		}
	case lkInline:
		lf.toks = inlineToks(n.Content, nil, lf.toks)
	case lkCode:
		lf.toks = codeToks(n.Content, lf.toks)
	}
	t.leaves = append(t.leaves, lf)
	t.addKid(parent, tKid{leaf: lf})
	for p := parent; p != nil; p = p.parent {
		p.leaves = append(p.leaves, lf)
	}
	return lf
}

func marksOf(ms []pmMark) []tMark {
	if len(ms) == 0 {
		return nil
	}
	out := make([]tMark, 0, len(ms))
	seen := map[string]bool{}
	for _, m := range ms {
		if m.Type == "" {
			continue
		}
		k, a := markKey(m)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, tMark{key: k, mtype: m.Type, attrs: a})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

func inlineToks(content []*pmNode, outer []pmMark, out []tTok) []tTok {
	for _, c := range content {
		if c == nil {
			continue
		}
		if c.Type == "text" {
			ms := marksOf(c.Marks)
			for _, r := range c.Text {
				out = append(out, tTok{r: r, marks: ms})
			}
			continue
		}
		if len(c.Content) > 0 && !knownInlineTypes[c.Type] {
			// 不合法的嵌套：拆开取里面的内容，字不丢。
			out = inlineToks(c.Content, nil, out)
			continue
		}
		out = append(out, tTok{inl: &inlVal{typ: c.Type, attrs: attrsString(canonAttrs(c.Attrs))}, marks: marksOf(c.Marks)})
	}
	return out
}

func codeToks(content []*pmNode, out []tTok) []tTok {
	for _, c := range content {
		if c == nil {
			continue
		}
		s := c.Text
		if c.Type != "text" {
			if len(c.Content) > 0 {
				out = codeToks(c.Content, out)
				continue
			}
			s = inlFallback(&inlVal{typ: c.Type, attrs: attrsString(canonAttrs(c.Attrs))})
		}
		for _, r := range s {
			out = append(out, tTok{r: r})
		}
	}
	return out
}
