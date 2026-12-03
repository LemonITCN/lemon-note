package whiteboard

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
)

// 本文件解析白板数据（docs/spec.md §8.3：Excalidraw 的 {elements, appState, files}）。
// 解析是宽松的：字段缺失、类型不对、非有限数一律按 Excalidraw restore 的默认值补齐，不报错；
// 编辑时保留每个元素的原始字段（不认识的也原样写回），顶层的 appState、files 等原样保留。

// Roundness 是圆角设置：Type 1（旧版）、2（按比例）、3（自适应，Value 为固定半径）。
type Roundness struct {
	Type  int
	Value *float64
}

// Crop 是图片取景框（原图像素）。
type Crop struct {
	X, Y, W, H, NaturalW, NaturalH float64
}

// Elem 是解析后的一个元素（只读视图，编辑改 M）。
type Elem struct {
	M map[string]any

	ID, Type                     string
	X, Y, W, H, Angle            float64
	StrokeColor, BackgroundColor string
	FillStyle, StrokeStyle       string
	StrokeWidth, Roughness       float64
	Opacity                      float64 // 0~100
	Seed                         int64
	GroupIDs                     []string
	FrameID                      string
	Roundness                    *Roundness
	IsDeleted, Locked            bool
	BoundElements                []BoundRef
	Link                         string
	Text, OriginalText           string
	FontSize                     float64
	FontFamily                   int
	TextAlign, VerticalAlign     string
	ContainerID                  string
	LineHeight                   float64
	AutoResize                   bool
	Points                       [][2]float64
	StartBinding, EndBinding     string // 绑定的元素 id
	StartArrowhead, EndArrowhead string // 空 = 无
	Elbowed                      bool
	Pressures                    []float64
	SimulatePressure             bool
	LastCommitted                bool
	FileID, Status               string
	Scale                        [2]float64
	Crop                         *Crop
	Name                         *string
}

// BoundRef 是 boundElements 的一项。
type BoundRef struct{ ID, Type string }

// Doc 是白板数据。
type Doc struct {
	top      map[string]json.RawMessage // 顶层字段原样保留（elements 之外）
	order    []string                   // 顶层字段顺序
	raws     []json.RawMessage          // elements 里不是对象的项（原样保留，位置不变）
	Elements []*Elem                    // 与 elements 一一对应；不是对象的项为 nil
	AppState map[string]any
	Files    map[string]any
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// toNum 宽松地取数：数、数字字符串都算；其他返回 ok=false。
func toNum(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, finite(x)
	case json.Number:
		f, err := x.Float64()
		return f, err == nil && finite(f)
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil && finite(f)
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

func gnum(m map[string]any, k string, def float64) float64 {
	if f, ok := toNum(m[k]); ok {
		return f
	}
	return def
}

func gstr(m map[string]any, k, def string) string {
	if s, ok := m[k].(string); ok {
		return s
	}
	return def
}

func gbool(m map[string]any, k string) bool {
	b, _ := m[k].(bool)
	return b
}

func gpoints(v any) [][2]float64 {
	list, _ := v.([]any)
	out := make([][2]float64, 0, len(list))
	for _, p := range list {
		a, _ := p.([]any)
		if len(a) < 2 {
			continue
		}
		x, ok1 := toNum(a[0])
		y, ok2 := toNum(a[1])
		if !ok1 || !ok2 || math.Abs(x) > 1e7 || math.Abs(y) > 1e7 {
			continue
		}
		out = append(out, [2]float64{x, y})
	}
	return out
}

func bindingID(v any) string {
	if m, ok := v.(map[string]any); ok {
		return gstr(m, "elementId", "")
	}
	return ""
}

// lineHeightOf 是 Excalidraw 各字体的默认行高（fonts/FontMetadata.ts）。
func lineHeightOf(family int) float64 {
	switch family {
	case 2, 7, 9:
		return 1.15
	case 3:
		return 1.2
	case 6:
		return 1.35
	}
	return 1.25
}

// parseElem 把一个元素对象转成只读视图，缺省值与 Excalidraw restore 一致。
func parseElem(m map[string]any) *Elem {
	e := &Elem{M: m}
	e.ID = gstr(m, "id", "")
	e.Type = gstr(m, "type", "")
	e.X = gnum(m, "x", 0)
	e.Y = gnum(m, "y", 0)
	e.W = gnum(m, "width", 0)
	e.H = gnum(m, "height", 0)
	e.Angle = gnum(m, "angle", 0)
	e.StrokeColor = gstr(m, "strokeColor", "#1e1e1e")
	e.BackgroundColor = gstr(m, "backgroundColor", "transparent")
	e.FillStyle = gstr(m, "fillStyle", "solid")
	e.StrokeStyle = gstr(m, "strokeStyle", "solid")
	e.StrokeWidth = math.Max(0, gnum(m, "strokeWidth", 2))
	e.Roughness = math.Max(0, gnum(m, "roughness", 1))
	e.Opacity = math.Max(0, math.Min(100, gnum(m, "opacity", 100)))
	if s, ok := toNum(m["seed"]); ok {
		e.Seed = int64(s)
	} else {
		e.Seed = int64(hashID(e.ID))
	}
	if gs, ok := m["groupIds"].([]any); ok {
		for _, g := range gs {
			if s, ok := g.(string); ok {
				e.GroupIDs = append(e.GroupIDs, s)
			}
		}
	}
	e.FrameID = gstr(m, "frameId", "")
	if r, ok := m["roundness"].(map[string]any); ok {
		rt := int(gnum(r, "type", 0))
		if rt > 0 {
			e.Roundness = &Roundness{Type: rt}
			if v, ok := toNum(r["value"]); ok {
				e.Roundness.Value = &v
			}
		}
	}
	e.IsDeleted = gbool(m, "isDeleted")
	e.Locked = gbool(m, "locked")
	if be, ok := m["boundElements"].([]any); ok {
		for _, b := range be {
			if bm, ok := b.(map[string]any); ok {
				e.BoundElements = append(e.BoundElements, BoundRef{ID: gstr(bm, "id", ""), Type: gstr(bm, "type", "")})
			}
		}
	}
	e.Link = gstr(m, "link", "")
	switch e.Type {
	case "text":
		e.Text = gstr(m, "text", "")
		e.OriginalText = gstr(m, "originalText", e.Text)
		e.FontSize = gnum(m, "fontSize", 20)
		if e.FontSize <= 0 {
			e.FontSize = 20
		}
		e.FontFamily = int(gnum(m, "fontFamily", 5))
		e.TextAlign = gstr(m, "textAlign", "left")
		e.VerticalAlign = gstr(m, "verticalAlign", "top")
		e.ContainerID = gstr(m, "containerId", "")
		e.LineHeight = gnum(m, "lineHeight", lineHeightOf(e.FontFamily))
		if e.LineHeight <= 0 {
			e.LineHeight = lineHeightOf(e.FontFamily)
		}
		e.AutoResize = true
		if v, ok := m["autoResize"].(bool); ok {
			e.AutoResize = v
		}
	case "line", "arrow":
		e.Points = gpoints(m["points"])
		e.StartBinding = bindingID(m["startBinding"])
		e.EndBinding = bindingID(m["endBinding"])
		e.StartArrowhead = gstr(m, "startArrowhead", "")
		if v, present := m["endArrowhead"]; present {
			e.EndArrowhead, _ = v.(string)
		} else if e.Type == "arrow" {
			e.EndArrowhead = "arrow"
		}
		e.Elbowed = gbool(m, "elbowed")
	case "freedraw":
		e.Points = gpoints(m["points"])
		if ps, ok := m["pressures"].([]any); ok {
			for _, p := range ps {
				f, _ := toNum(p)
				e.Pressures = append(e.Pressures, f)
			}
		}
		e.SimulatePressure = true
		if v, ok := m["simulatePressure"].(bool); ok {
			e.SimulatePressure = v
		}
		e.LastCommitted = m["lastCommittedPoint"] != nil
	case "image":
		e.FileID = gstr(m, "fileId", "")
		e.Status = gstr(m, "status", "pending")
		e.Scale = [2]float64{1, 1}
		if s, ok := m["scale"].([]any); ok && len(s) == 2 {
			if a, ok := toNum(s[0]); ok && a != 0 {
				e.Scale[0] = a
			}
			if b, ok := toNum(s[1]); ok && b != 0 {
				e.Scale[1] = b
			}
		}
		if c, ok := m["crop"].(map[string]any); ok {
			cr := &Crop{X: gnum(c, "x", 0), Y: gnum(c, "y", 0), W: gnum(c, "width", 0), H: gnum(c, "height", 0),
				NaturalW: gnum(c, "naturalWidth", 0), NaturalH: gnum(c, "naturalHeight", 0)}
			if cr.W > 0 && cr.H > 0 {
				e.Crop = cr
			}
		}
	case "frame", "magicframe":
		if s, ok := m["name"].(string); ok {
			e.Name = &s
		}
	}
	return e
}

func hashID(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h & 0x7fffffff
}

// ParseDoc 解析白板数据；空数据得到空白板。数据不是 JSON 对象时报错。
func ParseDoc(raw json.RawMessage) (*Doc, error) {
	d := &Doc{top: map[string]json.RawMessage{}, AppState: map[string]any{}, Files: map[string]any{}}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return d, nil
	}
	// 数据可能是一层 JSON 字符串（块属性里转义存放）
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			raw = json.RawMessage(s)
		}
	}
	if err := json.Unmarshal(raw, &d.top); err != nil {
		return nil, err
	}
	d.order = topOrder(raw)
	if r, ok := d.top["elements"]; ok {
		var list []json.RawMessage
		if err := json.Unmarshal(r, &list); err == nil {
			for _, item := range list {
				var m map[string]any
				if err := json.Unmarshal(item, &m); err == nil && m != nil {
					d.Elements = append(d.Elements, parseElem(m))
					d.raws = append(d.raws, nil)
				} else {
					d.Elements = append(d.Elements, nil)
					d.raws = append(d.raws, item)
				}
			}
		}
	}
	if r, ok := d.top["appState"]; ok {
		_ = json.Unmarshal(r, &d.AppState)
		if d.AppState == nil {
			d.AppState = map[string]any{}
		}
	}
	if r, ok := d.top["files"]; ok {
		_ = json.Unmarshal(r, &d.Files)
		if d.Files == nil {
			d.Files = map[string]any{}
		}
	}
	return d, nil
}

// topOrder 取顶层字段的出现顺序（写回时保持原顺序）。
func topOrder(raw []byte) []string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	t, err := dec.Token()
	if err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return keys
		}
		ks, _ := k.(string)
		keys = append(keys, ks)
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return keys
		}
	}
	return keys
}

// Marshal 写回完整数据：elements 用当前元素（原始字段加改动），其余顶层字段原样。
func (d *Doc) Marshal() (json.RawMessage, error) {
	var els bytes.Buffer
	els.WriteByte('[')
	for i, e := range d.Elements {
		if i > 0 {
			els.WriteByte(',')
		}
		if e == nil {
			els.Write(d.raws[i])
			continue
		}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false) // 文字里的 < > & 原样写出
		if err := enc.Encode(e.M); err != nil {
			return nil, err
		}
		els.Write(bytes.TrimRight(b.Bytes(), "\n"))
	}
	els.WriteByte(']')
	keys := d.order
	if _, ok := d.top["elements"]; !ok {
		keys = append([]string{"elements"}, keys...)
	}
	var out bytes.Buffer
	out.WriteByte('{')
	seen := map[string]bool{}
	first := true
	for _, k := range keys {
		if seen[k] {
			continue
		}
		seen[k] = true
		if !first {
			out.WriteByte(',')
		}
		first = false
		kb, _ := json.Marshal(k)
		out.Write(kb)
		out.WriteByte(':')
		if k == "elements" {
			out.Write(els.Bytes())
		} else {
			out.Write(d.top[k])
		}
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// scn 是一次处理用的索引：按 id 找元素、容器 → 绑定文字。
type scn struct {
	d      *Doc
	ix     map[string]*Elem
	textOf map[string]*Elem
}

func newScn(d *Doc) *scn {
	s := &scn{d: d, ix: map[string]*Elem{}, textOf: map[string]*Elem{}}
	for _, e := range d.Elements {
		if e != nil && !e.IsDeleted && e.ID != "" {
			if _, dup := s.ix[e.ID]; !dup {
				s.ix[e.ID] = e
			}
		}
	}
	// 优先用容器 boundElements 里登记的文字，其次按 containerId 反查（旧数据）
	for _, e := range d.Elements {
		if e == nil || e.IsDeleted || e.Type == "text" {
			continue
		}
		for _, b := range e.BoundElements {
			if t := s.ix[b.ID]; t != nil && t.Type == "text" && t.ContainerID == e.ID {
				s.textOf[e.ID] = t
				break
			}
		}
	}
	for _, e := range d.Elements {
		if e == nil || e.IsDeleted || e.Type != "text" || e.ContainerID == "" {
			continue
		}
		if c := s.ix[e.ContainerID]; c != nil && c.Type != "text" {
			if _, ok := s.textOf[c.ID]; !ok {
				s.textOf[c.ID] = e
			}
		}
	}
	return s
}

// container 返回文字绑定的容器（没有或文字不是该容器的绑定文字时返回 nil）。
func (s *scn) container(t *Elem) *Elem {
	if t.Type != "text" || t.ContainerID == "" {
		return nil
	}
	c := s.ix[t.ContainerID]
	if c == nil || s.textOf[c.ID] != t {
		return nil
	}
	return c
}

func isLinear(e *Elem) bool { return e.Type == "line" || e.Type == "arrow" }

func isFrame(e *Elem) bool { return e.Type == "frame" || e.Type == "magicframe" }

func isIframeLike(e *Elem) bool { return e.Type == "embeddable" || e.Type == "iframe" }

// isTransparent 与 Excalidraw 的 isTransparent 相同（另外把空串也当透明）。
func isTransparent(c string) bool {
	switch {
	case c == "" || c == "transparent":
		return true
	case len(c) == 5 && c[4] == '0':
		return true
	case len(c) == 9 && c[7:9] == "00":
		return true
	}
	return false
}
