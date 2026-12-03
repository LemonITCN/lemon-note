package mindmap

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/ids"
)

// EditRequest 是 mindmap.edit 的参数。
//
// op 与 args（id 可以是真 id，也可以是 render.mindmap 给的路径 id "p:0/1"）：
//
//	add_child      {id, text?, index?}          在 id 下加孩子（index 缺省 = 末尾），返回的 selected 是新节点
//	add_sibling    {id, text?, before?: bool}   在 id 后（before 为真时在前）加兄弟；根不能加兄弟
//	add_parent     {id, text?}                  在 id 与它父节点之间插一个节点
//	delete         {ids}                        删除节点及其子树（根不能删），selected 是删除后应选中的节点
//	move           {id, parent, index?}         把 id 挪到 parent 下第 index 个（缺省末尾）；不能挪到自己的子树里
//	set_text       {id, text}
//	set_style      {ids, style: {键: 值 | null}}  值为 null 删除该键
//	toggle_collapse {id, collapsed?: bool}      缺省为取反
//	set_note       {id, note}                   空串删除备注
//	set_layout     {layout}                     logical / mind / org / tree（写回 simple-mind-map 的名字）
//
// 返回完整的新数据：未认识的字段原样保留，所有节点都补上 id。
type EditRequest struct {
	Data json.RawMessage `json:"data"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args"`
}

// EditResult 是编辑结果。
type EditResult struct {
	Data     json.RawMessage `json:"data"`
	Selected string          `json:"selected,omitempty"` // 编辑后建议选中的节点
}

type editArgs struct {
	ID        string         `json:"id"`
	IDs       []string       `json:"ids"`
	Text      *string        `json:"text"`
	Index     *int           `json:"index"`
	Before    bool           `json:"before"`
	Parent    string         `json:"parent"`
	Style     map[string]any `json:"style"`
	Collapsed *bool          `json:"collapsed"`
	Note      *string        `json:"note"`
	Layout    string         `json:"layout"`
}

type mnode = map[string]any

func kids(n mnode) []any {
	k, _ := n["children"].([]any)
	return k
}

// ensureIDs 给没有 id 的节点补上新 id，同时建立路径 id → 节点、id → 父节点的索引。
func ensureIDs(root mnode) (byID map[string]mnode, parent map[string]mnode, alias map[string]string) {
	byID, parent, alias = map[string]mnode{}, map[string]mnode{}, map[string]string{}
	var rec func(n mnode, p mnode, path string, depth int)
	rec = func(n mnode, p mnode, path string, depth int) {
		id, _ := n["id"].(string)
		if id == "" || byID[id] != nil {
			id = ids.New()
			n["id"] = id
		}
		byID[id] = n
		alias[path] = id
		if p != nil {
			parent[id] = p
		}
		if depth > 200 {
			return
		}
		var keep []any
		for i, k := range kids(n) {
			km, ok := k.(map[string]any)
			if !ok {
				continue
			}
			keep = append(keep, km)
			rec(km, n, childPath(path, i), depth+1)
		}
		if _, has := n["children"]; has {
			if keep == nil {
				keep = []any{}
			}
			n["children"] = keep
		}
	}
	rec(root, nil, "p:", 0)
	return
}

// Edit 执行一次编辑。
func Edit(req EditRequest) (*EditResult, error) {
	var data map[string]any
	if len(req.Data) == 0 || json.Unmarshal(req.Data, &data) != nil || data == nil {
		data = map[string]any{}
	}
	root, _ := data["root"].(map[string]any)
	if root == nil {
		root = mnode{"text": ""}
		data["root"] = root
	}
	var a editArgs
	if len(req.Args) > 0 && string(req.Args) != "null" {
		if err := json.Unmarshal(req.Args, &a); err != nil {
			return nil, fmt.Errorf("args 格式不对：%v", err)
		}
	}
	byID, parent, alias := ensureIDs(root)
	resolve := func(id string) (mnode, string, error) {
		if real, ok := alias[id]; ok {
			id = real
		}
		n := byID[id]
		if n == nil {
			return nil, "", fmt.Errorf("没有这个节点：%s", id)
		}
		return n, id, nil
	}
	text := func(def string) string {
		if a.Text != nil {
			return *a.Text
		}
		return def
	}
	newNode := func(t string) mnode { return mnode{"id": ids.New(), "text": t} }
	indexOf := func(p mnode, id string) int {
		for i, k := range kids(p) {
			if km, ok := k.(map[string]any); ok && km["id"] == id {
				return i
			}
		}
		return -1
	}
	insert := func(p mnode, at int, n mnode) {
		ks := kids(p)
		if at < 0 || at > len(ks) {
			at = len(ks)
		}
		ks = append(ks, nil)
		copy(ks[at+1:], ks[at:])
		ks[at] = n
		p["children"] = ks
	}
	remove := func(p mnode, id string) {
		ks := kids(p)
		if i := indexOf(p, id); i >= 0 {
			p["children"] = append(ks[:i:i], ks[i+1:]...)
		}
	}
	res := &EditResult{}
	switch req.Op {
	case "add_child":
		n, _, err := resolve(a.ID)
		if err != nil {
			return nil, err
		}
		c := newNode(text("分支主题"))
		at := -1
		if a.Index != nil {
			at = *a.Index
		}
		insert(n, at, c)
		delete(n, "collapsed")
		res.Selected = c["id"].(string)
	case "add_sibling":
		_, id, err := resolve(a.ID)
		if err != nil {
			return nil, err
		}
		p := parent[id]
		if p == nil {
			return nil, errors.New("中心主题不能添加同级主题")
		}
		c := newNode(text("分支主题"))
		at := indexOf(p, id) + 1
		if a.Before {
			at--
		}
		insert(p, at, c)
		res.Selected = c["id"].(string)
	case "add_parent":
		n, id, err := resolve(a.ID)
		if err != nil {
			return nil, err
		}
		p := parent[id]
		if p == nil {
			return nil, errors.New("中心主题不能添加上级主题")
		}
		at := indexOf(p, id)
		c := newNode(text("分支主题"))
		c["children"] = []any{n}
		ks := kids(p)
		ks[at] = c
		res.Selected = c["id"].(string)
	case "delete":
		list := a.IDs
		if len(list) == 0 && a.ID != "" {
			list = []string{a.ID}
		}
		for _, raw := range list {
			_, id, err := resolve(raw)
			if err != nil {
				continue // 已随祖先一起删掉
			}
			p := parent[id]
			if p == nil {
				return nil, errors.New("中心主题不能删除")
			}
			i := indexOf(p, id)
			remove(p, id)
			// 删除后选中：后一个兄弟 > 前一个兄弟 > 父节点
			ks := kids(p)
			switch {
			case i >= 0 && i < len(ks):
				res.Selected, _ = ks[i].(map[string]any)["id"].(string)
			case len(ks) > 0:
				res.Selected, _ = ks[len(ks)-1].(map[string]any)["id"].(string)
			default:
				res.Selected, _ = p["id"].(string)
			}
			// 被删的子树里的节点从索引里去掉（后面的 id 可能就在里面）
			var drop func(n mnode)
			drop = func(n mnode) {
				nid, _ := n["id"].(string)
				delete(byID, nid)
				for _, k := range kids(n) {
					if km, ok := k.(map[string]any); ok {
						drop(km)
					}
				}
			}
			if dn := findChildless(byID, id); dn != nil {
				drop(dn)
			}
		}
	case "move":
		n, id, err := resolve(a.ID)
		if err != nil {
			return nil, err
		}
		np, pid, err := resolve(a.Parent)
		if err != nil {
			return nil, err
		}
		if parent[id] == nil {
			return nil, errors.New("中心主题不能移动")
		}
		for q := np; q != nil; {
			qid, _ := q["id"].(string)
			if qid == id {
				return nil, errors.New("不能移到自己的子主题下")
			}
			q = parent[qid]
		}
		old := parent[id]
		oldIdx := indexOf(old, id)
		remove(old, id)
		at := -1
		if a.Index != nil {
			at = *a.Index
			if old["id"] == pid && oldIdx >= 0 && oldIdx < at {
				at-- // 同一父节点里往后挪：先删掉自己，目标位置前移一格
			}
		}
		insert(np, at, n)
		delete(np, "collapsed")
		res.Selected = id
	case "set_text":
		n, id, err := resolve(a.ID)
		if err != nil {
			return nil, err
		}
		n["text"] = strings.TrimRight(text(""), "\n")
		res.Selected = id
	case "set_style":
		list := a.IDs
		if len(list) == 0 && a.ID != "" {
			list = []string{a.ID}
		}
		for _, raw := range list {
			n, _, err := resolve(raw)
			if err != nil {
				return nil, err
			}
			st, _ := n["style"].(map[string]any)
			if st == nil {
				st = map[string]any{}
			}
			for k, v := range a.Style {
				if v == nil || v == "" {
					delete(st, k)
				} else {
					st[k] = v
				}
			}
			if len(st) == 0 {
				delete(n, "style")
			} else {
				n["style"] = st
			}
		}
	case "toggle_collapse":
		n, id, err := resolve(a.ID)
		if err != nil {
			return nil, err
		}
		c, _ := n["collapsed"].(bool)
		if a.Collapsed != nil {
			c = *a.Collapsed
		} else {
			c = !c
		}
		if c {
			n["collapsed"] = true
		} else {
			delete(n, "collapsed")
		}
		res.Selected = id
	case "set_note":
		n, id, err := resolve(a.ID)
		if err != nil {
			return nil, err
		}
		if a.Note == nil || strings.TrimSpace(*a.Note) == "" {
			delete(n, "note")
		} else {
			n["note"] = *a.Note
		}
		res.Selected = id
	case "set_layout":
		data["layout"] = SMMLayout(a.Layout)
	default:
		return nil, fmt.Errorf("不认识的操作：%s", req.Op)
	}
	b, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	res.Data = b
	return res, nil
}

func findChildless(byID map[string]mnode, id string) mnode { return byID[id] }

// Itoa 方便测试拼路径 id。
func pathID(parts ...int) string {
	s := make([]string, len(parts))
	for i, p := range parts {
		s[i] = strconv.Itoa(p)
	}
	return "p:" + strings.Join(s, "/")
}
