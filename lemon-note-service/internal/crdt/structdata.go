package crdt

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/fracidx"
)

// 结构型数据（白板、思维导图的 attrs.data）拆成寄存器字段：
//
//	白板    w\0e\0<元素id>  元素 JSON（按 version、versionNonce、再按写入 id 决定胜负）
//	        w\0o\0<元素id>  顺序键（分数索引字符串）
//	        w\0a\0<键>      appState 逐键
//	        w\0f\0<文件id>  files 按 id 合并（只增不删）
//	        w\0x\0<键>      data 的其他顶层键
//	        w\0k\0<键>      顶层键 appState / files 是否出现过
//	思维导图 m\0n\0<节点id>\0p  父节点 id（根为空串）
//	        m\0n\0<节点id>\0o  兄弟间顺序键
//	        m\0n\0<节点id>\0d  删除标记（删除晚于该节点所有其他字段的写入才算删除）
//	        m\0n\0<节点id>\0f:<字段>  text、style、note、collapsed 等其他字段
//	        m\0x\0<键>      data 的其他顶层键（layout、theme…）

const (
	wbElem  = "w\x00e\x00"
	wbOrd   = "w\x00o\x00"
	wbApp   = "w\x00a\x00"
	wbFile  = "w\x00f\x00"
	wbOther = "w\x00x\x00"
	wbKey   = "w\x00k\x00"
	mmNode  = "m\x00n\x00"
	mmOther = "m\x00x\x00"
)

func isWBElemField(f string) bool { return strings.HasPrefix(f, wbElem) }

// wbVersion 解析白板元素写入的 version 与 versionNonce。
func wbVersion(w *write) (int64, int64) {
	if w.wparsed {
		return w.wv, w.wn
	}
	w.wparsed = true
	var m struct {
		Version      json.Number `json:"version"`
		VersionNonce json.Number `json:"versionNonce"`
	}
	if json.Unmarshal([]byte(w.val), &m) == nil {
		if f, err := m.Version.Float64(); err == nil {
			w.wv = int64(f)
		}
		if f, err := m.VersionNonce.Float64(); err == nil {
			w.wn = int64(f)
		}
	}
	return w.wv, w.wn
}

// structMode 返回节点类型对应的结构化前缀（"w" / "m"），不是结构型时返回空串。
func structMode(typ string) string {
	switch typ {
	case "whiteboard":
		return "w"
	case "mindmap":
		return "m"
	}
	return ""
}

// fieldsWithPrefix 返回拥有者在 cut 时刻以 prefix 开头的字段 → 胜出写入（排好序的字段名）。
func (d *Doc) fieldsWithPrefix(ownerID eid, prefix string, cut uint64) ([]string, map[string]*write) {
	o := d.owners[ownerID]
	if o == nil {
		return nil, nil
	}
	m := map[string]*write{}
	for f, r := range o.fields {
		if !strings.HasPrefix(f, prefix) {
			continue
		}
		if w := r.at(cut); w != nil {
			m[f] = w
		}
	}
	return sortedKeys(m), m
}

// structData 物化结构型数据；没有结构化字段时返回 false（由普通属性 data 决定）。
func (v *view) structData(typ string, lf *vleaf) (string, bool) {
	mode := structMode(typ)
	if mode == "" || (lf.mk == nil && lf.owner != rootOwner) {
		return "", false
	}
	if _, ok := lf.node.attrs["data"]; ok {
		return "", false
	}
	owner := lf.owner
	keys, ws := v.d.fieldsWithPrefix(owner, mode+"\x00", v.cut)
	if len(keys) == 0 {
		return "", false
	}
	if mode == "w" {
		return wbMaterialize(keys, ws), true
	}
	return mmMaterialize(keys, ws), true
}

// ---------- 白板 ----------

type wbState struct {
	elems  map[string]string // id → 元素 JSON（不含已删除）
	all    map[string]string // id → 元素 JSON（含已删除）
	order  map[string]string // id → 顺序键
	app    map[string]string
	files  map[string]string
	other  map[string]string
	hasKey map[string]bool
}

func wbRead(keys []string, ws map[string]*write) *wbState {
	st := &wbState{elems: map[string]string{}, all: map[string]string{}, order: map[string]string{}, app: map[string]string{},
		files: map[string]string{}, other: map[string]string{}, hasKey: map[string]bool{}}
	for _, k := range keys {
		w := ws[k]
		if w.isNull() || w.kind != vJSON {
			continue
		}
		switch {
		case strings.HasPrefix(k, wbElem):
			id := k[len(wbElem):]
			st.all[id] = w.val
			if !wbIsDeleted(w.val) {
				st.elems[id] = w.val
			}
		case strings.HasPrefix(k, wbOrd):
			if s, ok := decodeValue(w.val).(string); ok {
				st.order[k[len(wbOrd):]] = s
			}
		case strings.HasPrefix(k, wbApp):
			st.app[k[len(wbApp):]] = w.val
		case strings.HasPrefix(k, wbFile):
			st.files[k[len(wbFile):]] = w.val
		case strings.HasPrefix(k, wbOther):
			st.other[k[len(wbOther):]] = w.val
		case strings.HasPrefix(k, wbKey):
			st.hasKey[k[len(wbKey):]] = w.val == "true"
		}
	}
	return st
}

func wbIsDeleted(val string) bool {
	var m struct {
		IsDeleted bool `json:"isDeleted"`
	}
	_ = json.Unmarshal([]byte(val), &m)
	return m.IsDeleted
}

func (st *wbState) sortedIDs() []string {
	ids := make([]string, 0, len(st.elems))
	for id := range st.elems {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := st.order[ids[i]], st.order[ids[j]]
		if a != b {
			return a < b
		}
		return ids[i] < ids[j]
	})
	return ids
}

func wbMaterialize(keys []string, ws map[string]*write) string {
	st := wbRead(keys, ws)
	var b strings.Builder
	b.WriteByte('{')
	out := map[string]string{}
	for k, v := range st.other {
		out[k] = v
	}
	var eb strings.Builder
	eb.WriteByte('[')
	for i, id := range st.sortedIDs() {
		if i > 0 {
			eb.WriteByte(',')
		}
		eb.WriteString(st.elems[id])
	}
	eb.WriteByte(']')
	out["elements"] = eb.String()
	if len(st.app) > 0 || st.hasKey["appState"] {
		out["appState"] = attrsStringOrEmpty(st.app)
	}
	if len(st.files) > 0 || st.hasKey["files"] {
		out["files"] = attrsStringOrEmpty(st.files)
	}
	for i, k := range sortedKeys(out) {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(canonValue(k))
		b.WriteByte(':')
		b.WriteString(out[k])
	}
	b.WriteByte('}')
	return b.String()
}

func attrsStringOrEmpty(m map[string]string) string {
	if len(m) == 0 {
		return "{}"
	}
	return attrsString(m)
}

// fieldWrite 是一次待写入的寄存器值。
type fieldWrite struct {
	field string
	val   string
}

// wbDiff 计算白板数据从 base 到 newData 需要的写入。
func wbDiff(base *wbState, data map[string]json.RawMessage) []fieldWrite {
	var out []fieldWrite
	var rawElems []json.RawMessage
	_ = json.Unmarshal(data["elements"], &rawElems)
	newIDs := make([]string, 0, len(rawElems))
	seen := map[string]bool{}
	newVals := map[string]string{}
	for i, re := range rawElems {
		var e map[string]json.RawMessage
		if json.Unmarshal(re, &e) != nil || e == nil {
			continue
		}
		id := ""
		if raw, ok := e["id"]; ok {
			if s, ok := decodeValue(canonJSON(raw)).(string); ok {
				id = s
			}
		}
		if id == "" {
			id = "~" + strconv.Itoa(i)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		newIDs = append(newIDs, id)
		newVals[id] = canonJSON(re)
	}
	for _, id := range newIDs {
		if base.all[id] != newVals[id] {
			out = append(out, fieldWrite{wbElem + id, newVals[id]})
		}
	}
	// 新内容里没有的元素：写一个 isDeleted 版本（version + 1）。
	for _, id := range sortedKeys(base.elems) {
		if seen[id] {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(base.elems[id]), &m); err != nil || m == nil {
			m = map[string]any{"id": id}
		}
		ver := 0.0
		if f, ok := m["version"].(float64); ok {
			ver = f
		}
		m["version"] = ver + 1
		m["isDeleted"] = true
		raw, _ := json.Marshal(m)
		out = append(out, fieldWrite{wbElem + id, canonJSON(raw)})
	}
	// 顺序。
	baseKeys := make([]string, len(newIDs))
	for i, id := range newIDs {
		baseKeys[i] = base.order[id]
	}
	keys := orderKeys(baseKeys)
	for i, id := range newIDs {
		if keys[i] != base.order[id] {
			out = append(out, fieldWrite{wbOrd + id, canonValue(keys[i])})
		}
	}
	// appState、files、其他键。
	if raw, ok := data["appState"]; ok {
		if base.hasKey["appState"] != true {
			out = append(out, fieldWrite{wbKey + "appState", "true"})
		}
		var app map[string]json.RawMessage
		_ = json.Unmarshal(raw, &app)
		na := canonAttrs(app)
		for _, k := range sortedKeys(na) {
			if base.app[k] != na[k] {
				out = append(out, fieldWrite{wbApp + k, na[k]})
			}
		}
		for _, k := range sortedKeys(base.app) {
			if _, ok := na[k]; !ok {
				out = append(out, fieldWrite{wbApp + k, "null"})
			}
		}
	} else if base.hasKey["appState"] || len(base.app) > 0 {
		out = append(out, fieldWrite{wbKey + "appState", "null"})
		for _, k := range sortedKeys(base.app) {
			out = append(out, fieldWrite{wbApp + k, "null"})
		}
	}
	if raw, ok := data["files"]; ok {
		if !base.hasKey["files"] {
			out = append(out, fieldWrite{wbKey + "files", "true"})
		}
		var files map[string]json.RawMessage
		_ = json.Unmarshal(raw, &files)
		nf := canonAttrs(files)
		for _, k := range sortedKeys(nf) {
			if base.files[k] != nf[k] {
				out = append(out, fieldWrite{wbFile + k, nf[k]})
			}
		}
	}
	other := map[string]string{}
	for k, raw := range data {
		if k == "elements" || k == "appState" || k == "files" {
			continue
		}
		if c := canonJSON(raw); c != "null" {
			other[k] = c
		}
	}
	for _, k := range sortedKeys(other) {
		if base.other[k] != other[k] {
			out = append(out, fieldWrite{wbOther + k, other[k]})
		}
	}
	for _, k := range sortedKeys(base.other) {
		if _, ok := other[k]; !ok {
			out = append(out, fieldWrite{wbOther + k, "null"})
		}
	}
	return out
}

// orderKeys 给一列元素分配严格递增的顺序键：已有键里最长递增子序列保持不变，其余在相邻键之间生成。
func orderKeys(base []string) []string {
	n := len(base)
	out := make([]string, n)
	// 最长严格递增子序列（只考虑合法的非空键）。
	valid := make([]bool, n)
	for i, k := range base {
		valid[i] = k != "" && fracidx.Validate(k) == nil
	}
	tails := []int{}
	prev := make([]int, n)
	for i := 0; i < n; i++ {
		if !valid[i] {
			continue
		}
		lo, hi := 0, len(tails)
		for lo < hi {
			m := (lo + hi) / 2
			if base[tails[m]] < base[i] {
				lo = m + 1
			} else {
				hi = m
			}
		}
		if lo > 0 {
			prev[i] = tails[lo-1]
		} else {
			prev[i] = -1
		}
		if lo == len(tails) {
			tails = append(tails, i)
		} else {
			tails[lo] = i
		}
	}
	keep := make([]bool, n)
	if len(tails) > 0 {
		for i := tails[len(tails)-1]; i >= 0; i = prev[i] {
			keep[i] = true
			if prev[i] == -1 {
				break
			}
		}
	}
	for i := 0; i < n; i++ {
		if keep[i] {
			out[i] = base[i]
		}
	}
	for i := 0; i < n; {
		if keep[i] {
			i++
			continue
		}
		j := i
		for j < n && !keep[j] {
			j++
		}
		left, right := "", ""
		if i > 0 {
			left = out[i-1]
		}
		if j < n {
			right = out[j]
		}
		ks, err := fracidx.NBetween(left, right, j-i)
		if err != nil {
			ks, _ = fracidx.NBetween("", "", n)
			copy(out, ks)
			return out
		}
		copy(out[i:j], ks)
		i = j
	}
	return out
}

// ---------- 思维导图 ----------

type mmNodeState struct {
	id      string
	parent  string
	pWrite  *write
	order   string
	del     bool
	fields  map[string]string // 字段名 → JSON
	maxID   eid               // 除删除标记外最大的写入 id
	delID   eid
	visible bool
}

type mmState struct {
	nodes map[string]*mmNodeState
	other map[string]string
}

func mmRead(keys []string, ws map[string]*write) *mmState {
	st := &mmState{nodes: map[string]*mmNodeState{}, other: map[string]string{}}
	get := func(id string) *mmNodeState {
		n := st.nodes[id]
		if n == nil {
			n = &mmNodeState{id: id, fields: map[string]string{}}
			st.nodes[id] = n
		}
		return n
	}
	for _, k := range keys {
		w := ws[k]
		if strings.HasPrefix(k, mmOther) {
			if !w.isNull() && w.kind == vJSON {
				st.other[k[len(mmOther):]] = w.val
			}
			continue
		}
		if !strings.HasPrefix(k, mmNode) {
			continue
		}
		rest := k[len(mmNode):]
		i := strings.LastIndexByte(rest, 0)
		if i < 0 {
			continue
		}
		id, f := rest[:i], rest[i+1:]
		n := get(id)
		if f == "d" {
			n.del = w.val == "true"
			n.delID = w.id
			continue
		}
		if n.maxID.less(w.id) {
			n.maxID = w.id
		}
		switch {
		case f == "p":
			s, _ := decodeValue(w.val).(string)
			n.parent = s
			n.pWrite = w
		case f == "o":
			s, _ := decodeValue(w.val).(string)
			n.order = s
		case strings.HasPrefix(f, "f:"):
			if !w.isNull() {
				n.fields[f[2:]] = w.val
			}
		}
	}
	for _, n := range st.nodes {
		n.visible = !(n.del && n.maxID.less(n.delID))
		if n.pWrite == nil {
			n.visible = false // 没有父字段的节点不完整（只有删除标记）
		}
	}
	return st
}

// mmTree 组树：返回根 id 与 父 → 有序子节点。父节点不可见、缺失或成环时挂到根下。
func (st *mmState) tree() (string, map[string][]string) {
	var roots []*mmNodeState
	for _, n := range st.nodes {
		if n.visible && n.parent == "" {
			roots = append(roots, n)
		}
	}
	sort.Slice(roots, func(i, j int) bool {
		a, b := roots[i].pWrite.id, roots[j].pWrite.id
		if a != b {
			return b.less(a)
		}
		return roots[i].id < roots[j].id
	})
	root := ""
	if len(roots) > 0 {
		root = roots[0].id
	}
	kids := map[string][]string{}
	for _, id := range sortedKeys(st.nodes) {
		n := st.nodes[id]
		if !n.visible || id == root {
			continue
		}
		p := st.effParent(n, root)
		kids[p] = append(kids[p], id)
	}
	for p := range kids {
		ks := kids[p]
		sort.Slice(ks, func(i, j int) bool {
			a, b := st.nodes[ks[i]].order, st.nodes[ks[j]].order
			if a != b {
				return a < b
			}
			return ks[i] < ks[j]
		})
	}
	return root, kids
}

func (st *mmState) effParent(n *mmNodeState, root string) string {
	if n.parent == "" {
		return root
	}
	seen := map[string]bool{n.id: true}
	cur := n.parent
	for {
		if cur == root {
			return n.parent
		}
		if seen[cur] {
			return root
		}
		seen[cur] = true
		p := st.nodes[cur]
		if p == nil || !p.visible {
			return root
		}
		if p.parent == "" {
			return root // 另一个根：挂到胜出的根下
		}
		cur = p.parent
	}
}

func mmMaterialize(keys []string, ws map[string]*write) string {
	st := mmRead(keys, ws)
	out := map[string]string{}
	for k, v := range st.other {
		out[k] = v
	}
	root, kids := st.tree()
	if root == "" && len(kids[""]) > 0 {
		// 没有可见的根但还有节点：补一个空根，节点不丢。
		kids["\x00root"] = kids[""]
		root = "\x00root"
		st.nodes[root] = &mmNodeState{id: root, fields: map[string]string{"text": `""`}, visible: true}
	}
	if root != "" {
		out["root"] = st.nodeJSON(root, kids)
	}
	return attrsStringOrEmpty(out)
}

func (st *mmState) nodeJSON(id string, kids map[string][]string) string {
	n := st.nodes[id]
	m := map[string]string{}
	for k, v := range n.fields {
		m[k] = v
	}
	if !strings.HasPrefix(id, "~") && !strings.HasPrefix(id, "\x00") {
		m["id"] = canonValue(id)
	}
	var b strings.Builder
	b.WriteByte('[')
	for i, c := range kids[id] {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(st.nodeJSON(c, kids))
	}
	b.WriteByte(']')
	m["children"] = b.String()
	return attrsString(m)
}

type mmNewNode struct {
	parent string
	fields map[string]string
}

// mmDiff 计算思维导图数据从 base 到 newData 的写入。
func mmDiff(base *mmState, data map[string]json.RawMessage) []fieldWrite {
	var out []fieldWrite
	nodes := map[string]*mmNewNode{}
	var order []string
	children := map[string][]string{}
	var walk func(raw json.RawMessage, parent, autoKey string)
	walk = func(raw json.RawMessage, parent, autoKey string) {
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil || m == nil {
			return
		}
		id := ""
		if r, ok := m["id"]; ok {
			switch x := decodeValue(canonJSON(r)).(type) {
			case string:
				id = x
			case json.Number:
				id = x.String()
			}
		}
		if id == "" || strings.HasPrefix(id, "~") || strings.HasPrefix(id, "\x00") {
			id = autoKey
		}
		if _, dup := nodes[id]; dup {
			id = autoKey + "~dup"
			if _, dup := nodes[id]; dup {
				return
			}
		}
		nn := &mmNewNode{parent: parent, fields: map[string]string{}}
		for k, v := range m {
			if k == "id" || k == "children" {
				continue
			}
			if c := canonJSON(v); c != "null" {
				nn.fields[k] = c
			}
		}
		nodes[id] = nn
		order = append(order, id)
		children[parent] = append(children[parent], id)
		var cs []json.RawMessage
		_ = json.Unmarshal(m["children"], &cs)
		for i, c := range cs {
			walk(c, id, "~"+id+"/"+strconv.Itoa(i))
		}
	}
	if raw, ok := data["root"]; ok {
		walk(raw, "", "~root")
	}
	for _, id := range order {
		nn := nodes[id]
		bn := base.nodes[id]
		pre := mmNode + id + "\x00"
		if bn == nil || !bn.visible {
			if bn != nil && bn.del {
				out = append(out, fieldWrite{pre + "d", "false"})
			}
			out = append(out, fieldWrite{pre + "p", canonValue(nn.parent)})
			for _, k := range sortedKeys(nn.fields) {
				out = append(out, fieldWrite{pre + "f:" + k, nn.fields[k]})
			}
			if bn != nil {
				for _, k := range sortedKeys(bn.fields) {
					if _, ok := nn.fields[k]; !ok {
						out = append(out, fieldWrite{pre + "f:" + k, "null"})
					}
				}
			}
			continue
		}
		if bn.parent != nn.parent {
			out = append(out, fieldWrite{pre + "p", canonValue(nn.parent)})
		}
		for _, k := range sortedKeys(nn.fields) {
			if bn.fields[k] != nn.fields[k] {
				out = append(out, fieldWrite{pre + "f:" + k, nn.fields[k]})
			}
		}
		for _, k := range sortedKeys(bn.fields) {
			if _, ok := nn.fields[k]; !ok {
				out = append(out, fieldWrite{pre + "f:" + k, "null"})
			}
		}
	}
	// 兄弟顺序。
	for _, p := range sortedKeys(children) {
		ids := children[p]
		bk := make([]string, len(ids))
		for i, id := range ids {
			if bn := base.nodes[id]; bn != nil && bn.visible && bn.parent == p {
				bk[i] = bn.order
			}
		}
		ks := orderKeys(bk)
		for i, id := range ids {
			bn := base.nodes[id]
			if bn == nil || bn.order != ks[i] || !bn.visible {
				out = append(out, fieldWrite{mmNode + id + "\x00o", canonValue(ks[i])})
			}
		}
	}
	// 删除。
	for _, id := range sortedKeys(base.nodes) {
		bn := base.nodes[id]
		if bn.visible {
			if _, ok := nodes[id]; !ok {
				out = append(out, fieldWrite{mmNode + id + "\x00d", "true"})
			}
		}
	}
	other := map[string]string{}
	for k, raw := range data {
		if k == "root" {
			continue
		}
		if c := canonJSON(raw); c != "null" {
			other[k] = c
		}
	}
	for _, k := range sortedKeys(other) {
		if base.other[k] != other[k] {
			out = append(out, fieldWrite{mmOther + k, other[k]})
		}
	}
	for _, k := range sortedKeys(base.other) {
		if _, ok := other[k]; !ok {
			out = append(out, fieldWrite{mmOther + k, "null"})
		}
	}
	return out
}
