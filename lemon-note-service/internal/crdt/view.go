package crdt

import (
	"encoding/json"
	"strings"
	"unicode/utf16"
)

// 寄存器字段名。
const (
	fType  = "t"     // 节点类型
	fPath  = "p"     // 直接父容器（长度 0 或 1 的 key 列表；空 = 根）
	fModel = "c"     // 未知类型的内容模型：inline / atom
	fAttr  = "a\x00" // 前缀：逐键属性
)

// rootOwner 是根寄存器的拥有者 id。
var rootOwner = eid{}

// vitem 是叶子里的一个可见项：一个元素，或合并叶子时补的分隔符（proxy 为被合并掉的标记）。
type vitem struct {
	e     *elem
	proxy *elem
}

// vleaf 是物化后的叶子。
type vleaf struct {
	kind   int
	mk     *elem // 叶子标记；nil = 规范化补出来的叶子
	owner  eid   // 属性寄存器拥有者（根叶子为 rootOwner）；mk 为 nil 且非根时无意义
	items  []vitem
	node   *vnode
	simple bool // 内容与一个原始叶子一一对应（见 leafInfo.simple）
}

// vnode 是物化树的节点。
type vnode struct {
	typ       string
	attrs     map[string]string
	key       eid // 容器 key；零值表示根或规范化补出来的容器
	synthetic bool
	isRoot    bool
	leaf      *vleaf
	kids      []*vnode
	parent    *vnode
}

// view 是某个截止序号下的物化结果（树 + 元素映射）。
type view struct {
	d      *Doc
	cut    uint64
	root   *vnode
	leaves []*vleaf // 文档顺序
	edit   []*vleaf // §10.3 叶子编号
	marks  [][]markVal
	cpar   map[eid]eid   // 容器的有效父容器
	chains map[eid][]eid // 父容器 → 容器链缓存
}

// markVal 是某个字符上一种格式的胜出操作。
type markVal struct {
	key string
	op  *fmtOp
}

// rawLeaf 是按标记切出来的原始叶子。
type rawLeaf struct {
	mk    *elem
	items []vitem
}

func (d *Doc) strField(ownerID eid, field string, cut uint64) (string, bool) {
	w := d.get(ownerID, field, cut)
	if w == nil || w.isNull() || w.kind != vJSON {
		return "", false
	}
	if s, ok := decodeValue(w.val).(string); ok {
		return s, true
	}
	return "", false
}

// attrsAt 读拥有者的全部属性。
func (d *Doc) attrsAt(ownerID eid, cut uint64) map[string]string {
	o := d.owners[ownerID]
	out := map[string]string{}
	if o == nil {
		return out
	}
	for f, r := range o.fields {
		if !strings.HasPrefix(f, fAttr) {
			continue
		}
		w := r.at(cut)
		if w == nil || w.isNull() || w.kind != vJSON {
			continue
		}
		out[f[len(fAttr):]] = w.val
	}
	return out
}

func (d *Doc) pathAt(ownerID eid, cut uint64) []eid {
	w := d.get(ownerID, fPath, cut)
	if w == nil || w.kind != vPath {
		return nil
	}
	return w.path
}

// kindOfType 返回类型的叶子种类（未知类型读内容模型寄存器）。
func (d *Doc) kindOfType(typ string, ownerID eid, cut uint64) int {
	if k, ok := leafKindOf(typ); ok {
		return k
	}
	if m, _ := d.strField(ownerID, fModel, cut); m == "inline" {
		return lkInline
	}
	return lkAtom
}

// containerKnown 判断容器 key 在 cut 时是否存在且是容器类型。
func (d *Doc) containerType(key eid, cut uint64) (string, bool) {
	t, ok := d.strField(key, fType, cut)
	if !ok || t == "" {
		return "", false
	}
	return t, true
}

// buildView 构建物化视图。withMarks 为假时不计算格式。
func (d *Doc) buildView(cut uint64, withMarks bool) *view {
	v := &view{d: d, cut: cut}
	// 1. 按标记切叶子。
	var raws []*rawLeaf
	var cur *rawLeaf
	for i, e := range d.seq {
		e.pos = i
		if !e.visible(cut) {
			continue
		}
		if e.kind == kMk {
			cur = &rawLeaf{mk: e}
			raws = append(raws, cur)
			continue
		}
		if cur == nil {
			cur = &rawLeaf{}
			raws = append(raws, cur)
		}
		cur.items = append(cur.items, vitem{e: e})
	}
	if withMarks {
		v.marks = d.computeMarks(cut)
	}
	// 2. 根。
	rootType, ok := d.strField(rootOwner, fType, cut)
	if !ok || rootType == "" {
		rootType = "paragraph"
	}
	rootAttrs := d.attrsAt(rootOwner, cut)
	root := &vnode{typ: rootType, attrs: rootAttrs, isRoot: true}
	v.root = root
	if containerTypes[rootType] || d.rootIsUnknownContainer(rootType, cut) {
		v.buildContainerTree(root, raws)
		normalizeContainer(root)
	} else {
		v.buildLeafRoot(root, raws)
	}
	// 3. 收集叶子。
	var walk func(n *vnode)
	walk = func(n *vnode) {
		if n.leaf != nil {
			v.leaves = append(v.leaves, n.leaf)
			if isEditLeaf(n.leaf.kind) {
				v.edit = append(v.edit, n.leaf)
			}
			return
		}
		for _, k := range n.kids {
			k.parent = n
			walk(k)
		}
	}
	walk(root)
	return v
}

// rootIsUnknownContainer：未知根类型按内容模型判断（没有记录模型且有多个叶子时当容器）。
func (d *Doc) rootIsUnknownContainer(typ string, cut uint64) bool {
	if _, ok := leafKindOf(typ); ok {
		return false
	}
	m, _ := d.strField(rootOwner, fModel, cut)
	return m == "container"
}

// leafNode 由原始叶子生成叶子节点（可能附带一个补出来的段落承接原子叶子后面的字）。
func (v *view) leafNodes(r *rawLeaf) []*vnode {
	d := v.d
	if r.mk == nil {
		return []*vnode{synthParagraph(r.items)}
	}
	typ, ok := d.strField(r.mk.id, fType, v.cut)
	if !ok || typ == "" {
		typ = "paragraph"
	}
	kind := d.kindOfType(typ, r.mk.id, v.cut)
	if kind == lkAtom && containerTypes[typ] && typ != "syncedBlock" {
		// 标记的类型是中间容器（不可能由合法输入产生）：按空段落显示，字不丢。
		typ, kind = "paragraph", lkInline
	}
	n := &vnode{typ: typ, attrs: d.attrsAt(r.mk.id, v.cut)}
	lf := &vleaf{kind: kind, mk: r.mk, owner: r.mk.id, node: n}
	n.leaf = lf
	if kind == lkAtom {
		if len(r.items) > 0 {
			return []*vnode{n, synthParagraph(r.items)}
		}
		return []*vnode{n}
	}
	lf.items = r.items
	lf.simple = true
	return []*vnode{n}
}

func synthParagraph(items []vitem) *vnode {
	n := &vnode{typ: "paragraph", attrs: map[string]string{}, synthetic: true}
	n.leaf = &vleaf{kind: lkInline, node: n, items: items}
	return n
}

func synthContainer(typ string) *vnode {
	return &vnode{typ: typ, attrs: map[string]string{}, synthetic: true}
}

// parentOf 返回拥有者（标记或容器）寄存器里的直接父容器；零值表示根。
func (d *Doc) parentOf(ownerID eid, cut uint64) eid {
	p := d.pathAt(ownerID, cut)
	if len(p) == 0 {
		return eid{}
	}
	return p[len(p)-1]
}

// isContainerKey 判断 key 在 cut 时是不是一个容器（有类型寄存器、不是元素也不是根）。
func (d *Doc) isContainerKey(key eid, cut uint64) bool {
	if key.zero() {
		return false
	}
	if _, isElem := d.byID[key]; isElem {
		return false
	}
	_, ok := d.containerType(key, cut)
	return ok
}

// containerParents 计算所有容器的有效父容器：父容器不存在时挂到根；成环时环里最后一次
// 改父容器的那个（写入 id 最大）挂到根。结果与遍历顺序无关。
func (d *Doc) containerParents(cut uint64) map[eid]eid {
	par := map[eid]eid{}
	for id := range d.owners {
		if !d.isContainerKey(id, cut) {
			continue
		}
		p := d.parentOf(id, cut)
		if !d.isContainerKey(p, cut) || p == id {
			p = eid{}
		}
		par[id] = p
	}
	state := map[eid]int{} // 0 未访问 1 访问中 2 完成
	for _, start := range sortedEIDs(par) {
		if state[start] == 2 {
			continue
		}
		var stack []eid
		cur := start
		for !cur.zero() && state[cur] == 0 {
			state[cur] = 1
			stack = append(stack, cur)
			cur = par[cur]
		}
		if !cur.zero() && state[cur] == 1 {
			// 找到环：cur 到栈顶。
			i := len(stack) - 1
			for stack[i] != cur {
				i--
			}
			cycle := stack[i:]
			var victim eid
			var best *write
			for _, c := range cycle {
				w := d.get(c, fPath, cut)
				if best == nil || (w != nil && best.id.less(w.id)) || (w != nil && w.id == best.id && victim.less(c)) {
					best, victim = w, c
				}
			}
			par[victim] = eid{}
		}
		for _, c := range stack {
			state[c] = 2
		}
	}
	return par
}

// chainOf 返回叶子的容器链（从根往下，不含根）。
func (v *view) chainOf(mk *elem) []eid {
	p := v.d.parentOf(mk.id, v.cut)
	if _, ok := v.cpar[p]; !ok {
		return nil
	}
	if c, ok := v.chains[p]; ok {
		return c
	}
	var rev []eid
	for k := p; !k.zero(); k = v.cpar[k] {
		rev = append(rev, k)
	}
	out := make([]eid, len(rev))
	for i, k := range rev {
		out[len(rev)-1-i] = k
	}
	v.chains[p] = out
	return out
}

// buildContainerTree 按标记的父容器链把叶子放进容器。
func (v *view) buildContainerTree(root *vnode, raws []*rawLeaf) {
	d := v.d
	v.cpar = d.containerParents(v.cut)
	v.chains = map[eid][]eid{}
	stack := []*vnode{root}
	var keys []eid
	for _, r := range raws {
		var path []eid
		if r.mk != nil {
			path = v.chainOf(r.mk)
		}
		k := 0
		for k < len(keys) && k < len(path) && keys[k] == path[k] {
			k++
		}
		stack = stack[:k+1]
		keys = keys[:k]
		for _, key := range path[k:] {
			t, _ := d.containerType(key, v.cut)
			c := &vnode{typ: t, attrs: d.attrsAt(key, v.cut), key: key}
			top := stack[len(stack)-1]
			top.kids = append(top.kids, c)
			stack = append(stack, c)
			keys = append(keys, key)
		}
		top := stack[len(stack)-1]
		top.kids = append(top.kids, v.leafNodes(r)...)
	}
}

// buildLeafRoot 处理根是叶子类型的情况。
func (v *view) buildLeafRoot(root *vnode, raws []*rawLeaf) {
	d := v.d
	rootKind := d.kindOfType(root.typ, rootOwner, v.cut)
	if root.typ == "toggleTitle" {
		root.typ = "paragraph"
	}
	clean := true
	if isTextLeafKind(rootKind) {
		for _, r := range raws {
			if r.mk == nil {
				continue
			}
			t, _ := d.strField(r.mk.id, fType, v.cut)
			if !isTextLeafKind(d.kindOfType(t, r.mk.id, v.cut)) {
				clean = false
				break
			}
		}
	} else {
		// 原子根：只允许有一个没有内容的叶子。
		if len(raws) > 1 || (len(raws) == 1 && (len(raws[0].items) > 0 || raws[0].mk == nil)) {
			clean = false
		}
	}
	if clean {
		lf := &vleaf{kind: rootKind, owner: rootOwner, node: root, simple: len(raws) <= 1}
		root.leaf = lf
		for i, r := range raws {
			if i == 0 {
				lf.mk = r.mk
			} else {
				lf.items = append(lf.items, vitem{proxy: r.mk})
			}
			lf.items = append(lf.items, r.items...)
		}
		if rootKind == lkAtom {
			lf.items = nil
		}
		return
	}
	// 兜底：根变成两栏，第一栏放根类型的节点，第二栏放其余全部内容。
	first := &vnode{typ: root.typ, attrs: map[string]string{}}
	for k, val := range root.attrs {
		if k != "id" {
			first.attrs[k] = val
		}
	}
	lf := &vleaf{kind: rootKind, owner: rootOwner, node: first}
	first.leaf = lf
	// 找第一个与根同类（文本 / 原子）的原始叶子当作根节点本身。
	rest := raws
	for i, r := range raws {
		var k int
		if r.mk == nil {
			if i != 0 || !isTextLeafKind(rootKind) {
				continue
			}
			k = lkInline
		} else {
			t, _ := d.strField(r.mk.id, fType, v.cut)
			k = d.kindOfType(t, r.mk.id, v.cut)
		}
		if isTextLeafKind(k) != isTextLeafKind(rootKind) {
			continue
		}
		lf.mk = r.mk
		rest = append([]*rawLeaf{}, raws[:i]...)
		if rootKind != lkAtom {
			lf.items = r.items
			lf.simple = true
		} else if len(r.items) > 0 {
			rest = append(rest, &rawLeaf{items: r.items})
		}
		rest = append(rest, raws[i+1:]...)
		break
	}
	root.typ = "columns"
	id, hasID := root.attrs["id"]
	root.attrs = map[string]string{}
	if hasID {
		root.attrs["id"] = id
	}
	root.leaf = nil
	c1 := synthContainer("column")
	c1.kids = []*vnode{first}
	c2 := synthContainer("column")
	for _, r := range rest {
		c2.kids = append(c2.kids, v.leafNodes(r)...)
	}
	root.kids = []*vnode{c1, c2}
	normalizeContainer(root)
}

// ---------- 规范化 ----------

func isListType(t string) bool { return t == "bulletList" || t == "orderedList" || t == "taskList" }
func isItemType(t string) bool { return t == "listItem" || t == "taskItem" }
func isCellType(t string) bool { return t == "tableCell" || t == "tableHeader" }

// isBlockNode 判断节点能否直接放在块上下文（listItem、callout、column…）里。
func isBlockNode(n *vnode) bool {
	if n.leaf != nil {
		return true
	}
	switch {
	case isItemType(n.typ), n.typ == "tableRow", isCellType(n.typ), n.typ == "column", n.typ == "toggleBody":
		return false
	}
	return true
}

func isParagraphLeaf(n *vnode) bool { return n.leaf != nil && n.typ == "paragraph" }

// normalizeContainer 递归规范化容器（确定性规则，见 FORMAT.md「物化规范化」）。
func normalizeContainer(n *vnode) {
	switch {
	case isListType(n.typ):
		item := "listItem"
		if n.typ == "taskList" {
			item = "taskItem"
		}
		n.kids = wrapStrays(n.kids, func(c *vnode) bool {
			if isItemType(c.typ) && c.leaf == nil {
				if c.typ != item {
					c.typ = item
					if item == "listItem" {
						delete(c.attrs, "checked")
					}
				}
				return true
			}
			return false
		}, item)
		if len(n.kids) == 0 {
			n.kids = []*vnode{synthContainer(item)}
		}
		for _, c := range n.kids {
			normalizeContainer(c)
		}
	case isItemType(n.typ):
		normalizeBlockContext(n)
		if len(n.kids) == 0 || !isParagraphLeaf(n.kids[0]) {
			n.kids = append([]*vnode{synthParagraph(nil)}, n.kids...)
		}
	case n.typ == "table":
		n.kids = wrapStrays(n.kids, func(c *vnode) bool { return c.typ == "tableRow" && c.leaf == nil }, "tableRow")
		if len(n.kids) == 0 {
			n.kids = []*vnode{synthContainer("tableRow")}
		}
		for _, c := range n.kids {
			normalizeContainer(c)
		}
		padTable(n)
	case n.typ == "tableRow":
		n.kids = wrapStrays(n.kids, func(c *vnode) bool { return isCellType(c.typ) && c.leaf == nil }, "tableCell")
		if len(n.kids) == 0 {
			n.kids = []*vnode{synthContainer("tableCell")}
		}
		for _, c := range n.kids {
			normalizeContainer(c)
		}
	case isCellType(n.typ), n.typ == "blockquote", n.typ == "callout", n.typ == "column":
		normalizeBlockContext(n)
		if len(n.kids) == 0 {
			n.kids = []*vnode{synthParagraph(nil)}
		}
	case n.typ == "columns":
		n.kids = wrapStrays(n.kids, func(c *vnode) bool { return c.typ == "column" && c.leaf == nil }, "column")
		for len(n.kids) < 2 {
			n.kids = append(n.kids, synthContainer("column"))
		}
		for _, c := range n.kids {
			normalizeContainer(c)
		}
	case n.typ == "toggle":
		normalizeToggle(n)
	case n.typ == "toggleBody", n.typ == "syncedBlock":
		normalizeBlockContext(n)
	default:
		// 未知容器：只规范化子容器。
		for _, c := range n.kids {
			if c.leaf == nil {
				normalizeContainer(c)
			}
		}
	}
}

// wrapStrays 把不合格的连续子节点包进新建的 wrapType 容器。
func wrapStrays(kids []*vnode, ok func(*vnode) bool, wrapType string) []*vnode {
	var out []*vnode
	var cur *vnode
	for _, c := range kids {
		if ok(c) {
			cur = nil
			out = append(out, c)
			continue
		}
		if cur == nil {
			cur = synthContainer(wrapType)
			out = append(out, cur)
		}
		cur.kids = append(cur.kids, c)
	}
	return out
}

// normalizeBlockContext 规范化「块上下文」容器的子节点：
// toggleBody 拆开、toggleTitle 改段落、列表项 / 表格行 / 单元格 / 栏包进对应容器。
func normalizeBlockContext(n *vnode) {
	var out []*vnode
	var flat []*vnode
	for _, c := range n.kids {
		if c.leaf == nil && c.typ == "toggleBody" {
			flat = append(flat, c.kids...)
			continue
		}
		flat = append(flat, c)
	}
	for i := 0; i < len(flat); i++ {
		c := flat[i]
		if c.leaf != nil {
			if c.typ == "toggleTitle" {
				c.typ = "paragraph"
			}
			out = append(out, c)
			continue
		}
		if isBlockNode(c) {
			out = append(out, c)
			continue
		}
		// 收集同类的连续节点包起来。
		var wrapType string
		var same func(*vnode) bool
		switch {
		case isItemType(c.typ):
			wrapType = "bulletList"
			if c.typ == "taskItem" {
				wrapType = "taskList"
			}
			same = func(x *vnode) bool { return x.leaf == nil && isItemType(x.typ) }
		case c.typ == "tableRow" || isCellType(c.typ):
			wrapType = "table"
			same = func(x *vnode) bool { return x.leaf == nil && (x.typ == "tableRow" || isCellType(x.typ)) }
		case c.typ == "column":
			wrapType = "columns"
			same = func(x *vnode) bool { return x.leaf == nil && x.typ == "column" }
		}
		w := synthContainer(wrapType)
		j := i
		for j < len(flat) && same(flat[j]) {
			w.kids = append(w.kids, flat[j])
			j++
		}
		i = j - 1
		out = append(out, w)
	}
	n.kids = out
	for _, c := range n.kids {
		if c.leaf == nil {
			normalizeContainer(c)
		}
	}
}

// normalizeToggle：第一个子节点必须是 toggleTitle 叶子，其余内容全部进唯一的 toggleBody。
func normalizeToggle(n *vnode) {
	var title, body *vnode
	var rest []*vnode
	for i, c := range n.kids {
		if i == 0 && c.leaf != nil && c.typ == "toggleTitle" {
			title = c
			continue
		}
		if c.leaf == nil && c.typ == "toggleBody" {
			if body == nil {
				body = c
				rest = append(rest, c.kids...)
				body.kids = nil
			} else {
				rest = append(rest, c.kids...)
			}
			continue
		}
		rest = append(rest, c)
	}
	if title == nil {
		title = &vnode{typ: "toggleTitle", attrs: map[string]string{}, synthetic: true}
		title.leaf = &vleaf{kind: lkInline, node: title}
	}
	if body == nil {
		body = synthContainer("toggleBody")
	}
	body.kids = rest
	normalizeBlockContext(body)
	n.kids = []*vnode{title, body}
}

func cellSpan(c *vnode, k string) int {
	if v, ok := c.attrs[k]; ok {
		if f, ok := toInt(decodeValue(v)); ok && f >= 1 && f <= 1000 {
			return f
		}
	}
	return 1
}

func toInt(v any) (int, bool) {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return int(i), true
		}
		if f, err := x.Float64(); err == nil {
			return int(f), true
		}
	case float64:
		return int(x), true
	case string:
		n := 0
		for _, r := range x {
			if r < '0' || r > '9' {
				return 0, false
			}
			n = n*10 + int(r-'0')
			if n > 1<<20 {
				return 0, false
			}
		}
		return n, x != ""
	}
	return 0, false
}

// padTable 按占位（含 rowspan / colspan）把每行补齐到最宽行的列数。
func padTable(t *vnode) {
	rows := t.kids
	occ := make([]int, len(rows)) // 每行被占的列数
	for i, r := range rows {
		for _, c := range r.kids {
			cs, rs := cellSpan(c, "colspan"), cellSpan(c, "rowspan")
			for k := 0; k < rs && i+k < len(rows); k++ {
				occ[i+k] += cs
			}
		}
	}
	w := 0
	for _, o := range occ {
		if o > w {
			w = o
		}
	}
	for i, r := range rows {
		for k := occ[i]; k < w; k++ {
			cell := synthContainer("tableCell")
			cell.kids = []*vnode{synthParagraph(nil)}
			r.kids = append(r.kids, cell)
		}
	}
}

// ---------- 文本长度 ----------

// itemText 返回项在叶子里显示的文字（代码类叶子里行内节点的回退文字）。
func itemFallback(it vitem) string {
	if it.e == nil {
		return "\n"
	}
	if it.e.kind == kCh {
		return string(it.e.r)
	}
	return inlFallback(it.e.inl)
}

func inlFallback(v *inlVal) string {
	if v == nil {
		return ""
	}
	a, _ := decodeValue(v.attrs).(map[string]any)
	str := func(k string) string {
		if a == nil {
			return ""
		}
		if s, ok := a[k].(string); ok {
			return s
		}
		return ""
	}
	switch v.typ {
	case "hardBreak":
		return "\n"
	case "mathInline":
		return str("latex")
	case "mention":
		for _, k := range []string{"label", "title", "date", "id"} {
			if s := str(k); s != "" {
				return "@" + s
			}
		}
		return "@"
	}
	return ""
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		l := utf16.RuneLen(r)
		if l < 0 {
			l = 1
		}
		n += l
	}
	return n
}

// itemLen 返回项占的 UTF-16 长度。
func itemLen(kind int, it vitem) int {
	if kind == lkInline {
		if it.e != nil && it.e.kind == kCh {
			if it.e.r >= 0x10000 {
				return 2
			}
			return 1
		}
		return 1 // 行内节点与分隔符各占 1
	}
	if it.e != nil && it.e.kind == kCh {
		if it.e.r >= 0x10000 {
			return 2
		}
		return 1
	}
	return utf16Len(itemFallback(it))
}
