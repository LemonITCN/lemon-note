package whiteboard

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"sort"
	"time"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/fracidx"
)

// 本文件是白板编辑（whiteboard.edit）。每次改动的元素 version+1、换新的 versionNonce、updated 记为当前毫秒，
// 返回完整的新数据（appState、files 与其他顶层字段原样）与改动过的元素 id。新元素的字段与默认值与 Excalidraw 0.18
// 的 newElement 一致（id 21 位、seed 与 versionNonce 为 31 位随机整数，写法同 internal/whiteboard）。

// 可在测试里替换，得到确定的结果。
var (
	randInt = func() int64 {
		var b [4]byte
		_, _ = rand.Read(b[:])
		return int64(binary.BigEndian.Uint32(b[:]) & 0x7fffffff)
	}
	newID = func() string {
		const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-"
		b := make([]byte, 21)
		_, _ = rand.Read(b)
		for i := range b {
			b[i] = chars[int(b[i])%len(chars)]
		}
		return string(b)
	}
	nowMillis = func() int64 { return time.Now().UnixMilli() }
)

type editor struct {
	d       *Doc
	s       *scn
	g       *geom
	changed []string
	seen    map[string]bool
}

func (ed *editor) refresh() {
	ed.s = newScn(ed.d)
	ed.g = newGeom(ed.s, gstr(ed.d.AppState, "viewBackgroundColor", "#ffffff"))
}

// touch 记一次改动：重新解析元素、版本加一。
func (ed *editor) touch(e *Elem) {
	e.M["version"] = gnum(e.M, "version", 0) + 1
	e.M["versionNonce"] = randInt()
	e.M["updated"] = nowMillis()
	*e = *parseElem(e.M)
	delete(ed.g.cache, e)
	if !ed.seen[e.ID] {
		ed.seen[e.ID] = true
		ed.changed = append(ed.changed, e.ID)
	}
}

func (ed *editor) set(e *Elem, kv ...any) {
	for i := 0; i+1 < len(kv); i += 2 {
		e.M[kv[i].(string)] = kv[i+1]
	}
	*e = *parseElem(e.M)
	delete(ed.g.cache, e)
}

// Edit 编辑白板。
func Edit(req EditRequest) (*EditResult, error) {
	d, err := ParseDoc(req.Data)
	if err != nil {
		return nil, err
	}
	ed := &editor{d: d, seen: map[string]bool{}}
	ed.refresh()
	args := map[string]any{}
	if len(req.Args) > 0 && string(req.Args) != "null" {
		if err := json.Unmarshal(req.Args, &args); err != nil {
			return nil, fmt.Errorf("参数不是 JSON 对象：%v", err)
		}
	}
	switch req.Op {
	case "add":
		err = ed.add(args)
	case "move":
		err = ed.move(args)
	case "resize":
		err = ed.resize(args)
	case "rotate":
		err = ed.rotate(args)
	case "style":
		err = ed.style(args)
	case "text":
		err = ed.text(args)
	case "bind":
		err = ed.bind(args)
	case "align":
		err = ed.align(args)
	case "distribute":
		err = ed.distribute(args)
	case "order":
		err = ed.order(args)
	case "group":
		err = ed.group(args)
	case "ungroup":
		err = ed.ungroup(args)
	case "delete":
		err = ed.del(args)
	case "duplicate":
		err = ed.duplicate(args)
	default:
		err = fmt.Errorf("不认识的操作 %q", req.Op)
	}
	if err != nil {
		return nil, err
	}
	ed.fixIndices()
	data, err := d.Marshal()
	if err != nil {
		return nil, err
	}
	if ed.changed == nil {
		ed.changed = []string{}
	}
	return &EditResult{Data: data, Changed: ed.changed}, nil
}

// ---- 参数 ----

func argStrings(args map[string]any, k string) []string {
	var out []string
	switch v := args[k].(type) {
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case string:
		if v != "" {
			out = []string{v}
		}
	}
	return out
}

func argNum(args map[string]any, def float64, keys ...string) (float64, bool) {
	for _, k := range keys {
		if f, ok := toNum(args[k]); ok {
			return f, true
		}
	}
	return def, false
}

// targets 取 ids 对应的元素（不存在、已删除的忽略）；绑定文字换成它的容器。
func (ed *editor) targets(args map[string]any, allowLocked bool) ([]*Elem, error) {
	ids := argStrings(args, "ids")
	if len(ids) == 0 {
		ids = argStrings(args, "id")
	}
	if len(ids) == 0 {
		return nil, errors.New("缺少 ids")
	}
	var out []*Elem
	seen := map[*Elem]bool{}
	for _, id := range ids {
		e := ed.s.ix[id]
		if e == nil {
			continue
		}
		if c := ed.s.container(e); c != nil {
			e = c
		}
		if seen[e] || (e.Locked && !allowLocked) {
			continue
		}
		seen[e] = true
		out = append(out, e)
	}
	if len(out) == 0 {
		return nil, errors.New("ids 里没有可操作的元素")
	}
	return out, nil
}

// ---- 新建 ----

func (ed *editor) usesIndex() bool {
	for _, e := range ed.d.Elements {
		if e != nil {
			if _, ok := e.M["index"].(string); ok {
				return true
			}
		}
	}
	return false
}

func newBase(typ string, x, y, w, h float64) map[string]any {
	var round any
	switch typ {
	case "rectangle", "diamond", "embeddable", "iframe":
		round = map[string]any{"type": 3}
	case "arrow", "line":
		round = map[string]any{"type": 2}
	}
	return map[string]any{
		"id": newID(), "type": typ, "x": x, "y": y, "width": w, "height": h, "angle": 0,
		"strokeColor": "#1e1e1e", "backgroundColor": "transparent", "fillStyle": "solid", "strokeWidth": 2, "strokeStyle": "solid",
		"roughness": 1, "opacity": 100, "groupIds": []any{}, "frameId": nil, "roundness": round, "seed": randInt(), "version": 1,
		"versionNonce": randInt(), "isDeleted": false, "boundElements": nil, "updated": nowMillis(), "link": nil, "locked": false,
	}
}

var styleKeys = []string{"strokeColor", "backgroundColor", "fillStyle", "strokeWidth", "strokeStyle", "roughness", "opacity",
	"roundness", "fontSize", "fontFamily", "textAlign", "verticalAlign", "lineHeight", "startArrowhead", "endArrowhead",
	"link", "locked", "name", "angle", "frameId", "groupIds", "arrowType"}

var textKeys = map[string]bool{"fontSize": true, "fontFamily": true, "textAlign": true, "verticalAlign": true, "lineHeight": true, "strokeColor": true, "opacity": true}

func validStyle(typ, k string, v any) (any, bool) {
	switch k {
	case "strokeColor", "backgroundColor", "fillStyle", "strokeStyle", "textAlign", "verticalAlign":
		s, ok := v.(string)
		return s, ok
	case "strokeWidth", "roughness", "opacity", "fontSize", "lineHeight", "angle":
		f, ok := toNum(v)
		if !ok || (k != "angle" && f < 0) || (k == "fontSize" && f <= 0) || (k == "lineHeight" && f <= 0) {
			return nil, false
		}
		if k == "opacity" {
			f = math.Min(100, f)
		}
		return f, true
	case "fontFamily":
		f, ok := toNum(v)
		return math.Round(f), ok && f > 0
	case "startArrowhead", "endArrowhead", "link", "name", "frameId":
		if v == nil {
			return nil, true
		}
		s, ok := v.(string)
		if ok && s == "" && k != "name" {
			return nil, true
		}
		return s, ok
	case "locked":
		b, ok := v.(bool)
		return b, ok
	case "groupIds":
		list, ok := v.([]any)
		if !ok {
			return nil, false
		}
		out := []any{}
		for _, x := range list {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out, true
	case "roundness":
		switch x := v.(type) {
		case nil:
			return nil, true
		case bool:
			if !x {
				return nil, true
			}
			v = "round"
		case map[string]any:
			if _, ok := toNum(x["type"]); ok {
				return x, true
			}
			return nil, false
		}
		if s, ok := v.(string); ok {
			if s == "sharp" {
				return nil, true
			}
			if s == "round" {
				if typ == "arrow" || typ == "line" {
					return map[string]any{"type": 2}, true
				}
				return map[string]any{"type": 3}, true
			}
		}
		return nil, false
	}
	return nil, false
}

// applyStyle 把样式字段写进元素（只认 styleKeys，类型不对的忽略）；返回是否有改动。
func (ed *editor) applyStyle(e *Elem, args map[string]any, only map[string]bool) bool {
	changed := false
	for _, k := range styleKeys {
		v, present := args[k]
		if !present || (only != nil && !only[k]) {
			continue
		}
		if k == "arrowType" {
			if e.Type != "arrow" {
				continue
			}
			switch v {
			case "sharp":
				e.M["roundness"], e.M["elbowed"] = nil, false
			case "round":
				e.M["roundness"], e.M["elbowed"] = map[string]any{"type": 2}, false
			case "elbow":
				e.M["roundness"], e.M["elbowed"] = nil, true
			default:
				continue
			}
			changed = true
			continue
		}
		val, ok := validStyle(e.Type, k, v)
		if !ok {
			continue
		}
		if (k == "fontSize" || k == "fontFamily" || k == "textAlign" || k == "verticalAlign" || k == "lineHeight") && e.Type != "text" {
			continue
		}
		if (k == "startArrowhead" || k == "endArrowhead") && e.Type != "arrow" {
			continue
		}
		if k == "name" && !isFrame(e) {
			continue
		}
		e.M[k] = val
		if k == "fontFamily" {
			if _, has := args["lineHeight"]; !has {
				e.M["lineHeight"] = lineHeightOf(int(val.(float64)))
			}
		}
		changed = true
	}
	if changed {
		ed.set(e)
	}
	return changed
}

func (ed *editor) add(args map[string]any) error {
	typ, _ := args["type"].(string)
	switch typ {
	case "rectangle", "diamond", "ellipse", "arrow", "line", "freedraw", "text", "image", "frame", "magicframe", "embeddable", "iframe":
	default:
		return fmt.Errorf("不支持的元素类型 %q", typ)
	}
	x, _ := argNum(args, 0, "x")
	y, _ := argNum(args, 0, "y")
	w, _ := argNum(args, 100, "w", "width")
	h, _ := argNum(args, 100, "h", "height")
	w, h = math.Abs(w), math.Abs(h)
	m := newBase(typ, x, y, w, h)
	if id, ok := args["id"].(string); ok && id != "" && ed.s.ix[id] == nil {
		m["id"] = id
	}
	switch typ {
	case "arrow", "line", "freedraw":
		pts := gpoints(args["points"])
		if len(pts) == 0 {
			pts = [][2]float64{{0, 0}, {w, h}}
		}
		// 第一个点放在原点（Excalidraw 的约定）
		x += pts[0][0]
		y += pts[0][1]
		var list []any
		for _, p := range pts {
			list = append(list, []any{p[0] - pts[0][0], p[1] - pts[0][1]})
		}
		m["x"], m["y"], m["points"] = x, y, list
		x0, y0, x1, y1 := pointsBounds(gpoints(list))
		m["width"], m["height"] = x1-x0, y1-y0
		m["lastCommittedPoint"] = nil
		if typ == "freedraw" {
			m["pressures"] = []any{}
			if ps, ok := args["pressures"].([]any); ok {
				m["pressures"] = ps
			}
			m["simulatePressure"] = true
			if v, ok := args["simulatePressure"].(bool); ok {
				m["simulatePressure"] = v
			}
		} else {
			m["startBinding"], m["endBinding"] = nil, nil
			m["startArrowhead"] = nil
			if typ == "arrow" {
				m["endArrowhead"] = "arrow"
				m["elbowed"] = false
				if v, ok := args["elbowed"].(bool); ok && v {
					m["elbowed"] = true
					m["roundness"] = nil
				}
			} else {
				m["endArrowhead"] = nil
			}
		}
	case "text":
		m["roundness"] = nil
		m["strokeWidth"] = 2
		m["fontSize"], m["fontFamily"], m["lineHeight"] = 20.0, 5.0, 1.25
		m["textAlign"], m["verticalAlign"] = "left", "top"
		m["containerId"] = nil
		m["autoResize"] = true
		m["text"], m["originalText"] = "", ""
	case "image":
		m["fileId"] = nil
		if f, ok := args["fileId"].(string); ok && f != "" {
			m["fileId"] = f
			m["status"] = "saved"
		} else {
			m["status"] = "pending"
		}
		m["scale"] = []any{1.0, 1.0}
		m["crop"] = nil
	case "frame", "magicframe":
		m["name"] = nil
		m["roughness"] = 0
		m["strokeColor"] = "#bbb"
		m["roundness"] = nil
	}
	e := parseElem(m)
	ed.applyStyle(e, args, nil)
	if typ == "text" {
		e.M["text"] = ""
	}
	ed.d.Elements = append(ed.d.Elements, e)
	ed.d.raws = append(ed.d.raws, nil)
	ed.refresh()
	ed.seen[e.ID] = true
	ed.changed = append(ed.changed, e.ID)
	if typ == "text" {
		txt, _ := args["text"].(string)
		cid, _ := args["containerId"].(string)
		if c := ed.s.ix[cid]; c != nil && c.Type != "text" && !isFrame(c) && c.Type != "line" && c.Type != "freedraw" && c.Type != "image" {
			if old := ed.s.textOf[c.ID]; old != nil {
				ed.set(old, "isDeleted", true)
				ed.touch(old)
			}
			ed.set(e, "containerId", c.ID, "textAlign", "center", "verticalAlign", "middle", "angle", c.Angle)
			if c.Type != "arrow" {
				ed.applyStyle(e, args, map[string]bool{"textAlign": true, "verticalAlign": true})
			}
			ed.addBound(c, "text", e.ID)
			ed.refresh()
		}
		ed.setText(e, txt)
	}
	return nil
}

func (ed *editor) addBound(c *Elem, typ, id string) {
	list, _ := c.M["boundElements"].([]any)
	for _, x := range list {
		if m, ok := x.(map[string]any); ok && gstr(m, "id", "") == id {
			return
		}
	}
	c.M["boundElements"] = append(list, map[string]any{"type": typ, "id": id})
	ed.set(c)
	ed.touch(c)
}

func (ed *editor) removeBound(c *Elem, id string) {
	list, _ := c.M["boundElements"].([]any)
	out := []any{}
	found := false
	for _, x := range list {
		if m, ok := x.(map[string]any); ok && gstr(m, "id", "") == id {
			found = true
			continue
		}
		out = append(out, x)
	}
	if found {
		c.M["boundElements"] = out
		ed.set(c)
		ed.touch(c)
	}
}

// ---- 文字 ----

// setText 改文字（自动算宽高）；空文字删掉文字元素（与 Excalidraw 一致）。
func (ed *editor) setText(t *Elem, text string) {
	if text == "" {
		ed.set(t, "isDeleted", true)
		if c := ed.s.ix[t.ContainerID]; c != nil {
			ed.removeBound(c, t.ID)
		}
		ed.touch(t)
		ed.refresh()
		return
	}
	ed.set(t, "originalText", text, "text", text)
	ed.fitText(t)
	ed.touch(t)
}

// fitText 与 redrawTextBoundingBox 相同：容器里的文字按容器宽度折行，放不下时撑大容器，再按对齐方式摆好位置。
func (ed *editor) fitText(t *Elem) {
	c := ed.s.container(t)
	if c == nil && t.ContainerID != "" {
		c = ed.s.ix[t.ContainerID]
	}
	text := t.Text
	maxW := 0.0
	if c != nil {
		maxW = boundTextMaxWidth(c, t)
	} else if !t.AutoResize {
		maxW = t.W
	}
	if maxW > 0 {
		text = wrapText(t.OriginalText, t.FontSize, t.FontFamily, maxW)
	} else {
		text = t.OriginalText
	}
	w, h := measureText(text, t.FontSize, t.FontFamily, t.LineHeight)
	kv := []any{"text", text, "height", h}
	if t.AutoResize {
		kv = append(kv, "width", w)
	} else {
		w = t.W
	}
	ed.set(t, kv...)
	if c == nil {
		return
	}
	ed.set(t, "angle", c.Angle)
	if c.Type != "arrow" {
		if h > boundTextMaxHeight(c, t) {
			ed.set(c, "height", containerDim(h, c.Type))
			ed.touch(c)
		}
		if w > boundTextMaxWidth(c, t) {
			ed.set(c, "width", containerDim(w, c.Type))
			ed.touch(c)
		}
	}
	x, y := ed.boundTextPos(c, t)
	ed.set(t, "x", x, "y", y)
}

func boundTextMaxWidth(c, t *Elem) float64 {
	switch c.Type {
	case "arrow":
		fs := 20.0
		if t != nil {
			fs = t.FontSize
		}
		return math.Max(float64(0.7*c.W), float64(fs*11))
	case "ellipse":
		return math.Round(float64((c.W/2)*math.Sqrt2)) - boundTextPadding*2
	case "diamond":
		return math.Round(c.W/2) - boundTextPadding*2
	}
	return c.W - boundTextPadding*2
}

func boundTextMaxHeight(c, t *Elem) float64 {
	switch c.Type {
	case "arrow":
		if c.H-boundTextPadding*8*2 <= 0 {
			return t.H
		}
		return c.H
	case "ellipse":
		return math.Round(float64((c.H/2)*math.Sqrt2)) - boundTextPadding*2
	case "diamond":
		return math.Round(c.H/2) - boundTextPadding*2
	}
	return c.H - boundTextPadding*2
}

func containerDim(d float64, typ string) float64 {
	d = math.Ceil(d)
	pad := boundTextPadding * 2
	switch typ {
	case "ellipse":
		return math.Round(float64(((d + pad) / math.Sqrt2) * 2))
	case "arrow":
		return d + float64(pad*8)
	case "diamond":
		return float64(2 * (d + pad))
	}
	return d + pad
}

// boundTextPos 与 computeBoundTextPosition 相同。
func (ed *editor) boundTextPos(c, t *Elem) (float64, float64) {
	if c.Type == "arrow" {
		return ed.g.arrowLabelPos(c, t)
	}
	ox, oy := boundTextPadding, boundTextPadding
	if c.Type == "ellipse" {
		ox += float64((c.W / 2) * (1 - math.Sqrt2/2))
		oy += float64((c.H / 2) * (1 - math.Sqrt2/2))
	}
	if c.Type == "diamond" {
		ox += c.W / 4
		oy += c.H / 4
	}
	cx, cy := c.X+ox, c.Y+oy
	mh, mw := boundTextMaxHeight(c, t), boundTextMaxWidth(c, t)
	var x, y float64
	switch t.VerticalAlign {
	case "top":
		y = cy
	case "bottom":
		y = cy + (mh - t.H)
	default:
		y = cy + (mh/2 - t.H/2)
	}
	switch t.TextAlign {
	case "left":
		x = cx
	case "right":
		x = cx + (mw - t.W)
	default:
		x = cx + (mw/2 - t.W/2)
	}
	return x, y
}

// refitBound 容器变化后重新摆放其中的文字。
func (ed *editor) refitBound(c *Elem) {
	if t := ed.s.textOf[c.ID]; t != nil {
		ed.fitText(t)
		ed.touch(t)
	}
}

func (ed *editor) text(args map[string]any) error {
	id, _ := args["id"].(string)
	text, ok := args["text"].(string)
	if !ok {
		return errors.New("缺少 text")
	}
	e := ed.s.ix[id]
	if e == nil {
		return fmt.Errorf("元素 %s 不存在", id)
	}
	if e.Type == "text" {
		ed.setText(e, text)
		return nil
	}
	if t := ed.s.textOf[e.ID]; t != nil {
		ed.setText(t, text)
		return nil
	}
	if text == "" {
		return nil
	}
	switch e.Type {
	case "rectangle", "diamond", "ellipse", "arrow", "embeddable", "iframe":
	default:
		return fmt.Errorf("%s 不能放文字", e.Type)
	}
	add := map[string]any{"type": "text", "x": e.X, "y": e.Y, "text": text, "containerId": e.ID}
	for k := range textKeys {
		if v, ok := args[k]; ok {
			add[k] = v
		}
	}
	if _, ok := add["strokeColor"]; !ok && e.Type != "arrow" {
		add["strokeColor"] = e.StrokeColor
	}
	return ed.add(add)
}

// ---- 移动、缩放、旋转 ----

// frameBox 是元素的「盒子」：画布坐标原点、尺寸、旋转角（连线与自由绘制用点的外框）。
type frameBox struct {
	ox, oy, w, h, angle float64 // ox、oy 是未旋转盒子左上角的画布坐标
}

func (ed *editor) boxOf(e *Elem) frameBox {
	if isLinear(e) || e.Type == "freedraw" {
		x0, y0, x1, y1 := pointsBounds(e.Points)
		return frameBox{e.X + x0, e.Y + y0, x1 - x0, y1 - y0, e.Angle}
	}
	return frameBox{e.X, e.Y, e.W, e.H, e.Angle}
}

func (b frameBox) center() [2]float64 { return [2]float64{b.ox + b.w/2, b.oy + b.h/2} }

// toUnit 把画布坐标点换成盒子里的相对位置（0~1，可超出）。
func (b frameBox) toUnit(p [2]float64) [2]float64 {
	q := rotPt(p, b.center(), -b.angle)
	u, v := 0.5, 0.5
	if b.w != 0 {
		u = (q[0] - b.ox) / b.w
	}
	if b.h != 0 {
		v = (q[1] - b.oy) / b.h
	}
	return [2]float64{u, v}
}

func (b frameBox) fromUnit(uv [2]float64) [2]float64 {
	return rotPt([2]float64{b.ox + float64(uv[0]*b.w), b.oy + float64(uv[1]*b.h)}, b.center(), b.angle)
}

// worldPoints 是连线 / 自由绘制各点的画布坐标（按点外框的中心旋转）。
func (ed *editor) worldPoints(e *Elem) [][2]float64 {
	c := ed.boxOf(e).center()
	out := make([][2]float64, len(e.Points))
	for i, p := range e.Points {
		out[i] = rotPt([2]float64{e.X + p[0], e.Y + p[1]}, c, e.Angle)
	}
	return out
}

// setWorldPoints 用画布坐标的点重设连线（旋转角归零，首点放在元素原点）。
func (ed *editor) setWorldPoints(e *Elem, pts [][2]float64) {
	if len(pts) == 0 {
		return
	}
	var list []any
	for _, p := range pts {
		list = append(list, []any{p[0] - pts[0][0], p[1] - pts[0][1]})
	}
	x0, y0, x1, y1 := pointsBounds(gpoints(list))
	ed.set(e, "x", pts[0][0], "y", pts[0][1], "points", list, "width", x1-x0, "height", y1-y0, "angle", 0)
}

// elbowRoute 是肘形箭头两端之间的简单直角走线。
func elbowRoute(s, t [2]float64) [][2]float64 {
	if s[0] == t[0] || s[1] == t[1] {
		return [][2]float64{s, t}
	}
	mx := (s[0] + t[0]) / 2
	return [][2]float64{s, {mx, s[1]}, {mx, t[1]}, t}
}

// followBindings 让绑定到 moved 里元素的连线端点跟着动（before 是改动前的盒子）。
func (ed *editor) followBindings(before map[*Elem]frameBox, moved map[string]bool) {
	for _, a := range ed.d.Elements {
		if a == nil || a.IsDeleted || !isLinear(a) || moved[a.ID] || len(a.Points) < 2 {
			continue
		}
		ts, te := ed.s.ix[a.StartBinding], ed.s.ix[a.EndBinding]
		var bs, be frameBox
		var okS, okE bool
		if ts != nil {
			bs, okS = before[ts]
		}
		if te != nil {
			be, okE = before[te]
		}
		if !okS && !okE {
			continue
		}
		pts := ed.worldPoints(a)
		if okS {
			pts[0] = ed.boxOf(ts).fromUnit(bs.toUnit(pts[0]))
		}
		if okE {
			pts[len(pts)-1] = ed.boxOf(te).fromUnit(be.toUnit(pts[len(pts)-1]))
		}
		if a.Elbowed {
			pts = elbowRoute(pts[0], pts[len(pts)-1])
		}
		ed.setWorldPoints(a, pts)
		ed.touch(a)
		if t := ed.s.textOf[a.ID]; t != nil {
			x, y := ed.boundTextPos(a, t)
			ed.set(t, "x", x, "y", y)
			ed.touch(t)
		}
	}
}

func (ed *editor) snapshot(els []*Elem) map[*Elem]frameBox {
	m := map[*Elem]frameBox{}
	for _, e := range els {
		m[e] = ed.boxOf(e)
	}
	return m
}

func (ed *editor) move(args map[string]any) error {
	els, err := ed.targets(args, false)
	if err != nil {
		return err
	}
	dx, _ := argNum(args, 0, "dx")
	dy, _ := argNum(args, 0, "dy")
	set := map[string]bool{}
	var list []*Elem
	addEl := func(e *Elem) {
		if e != nil && !set[e.ID] {
			set[e.ID] = true
			list = append(list, e)
		}
	}
	for _, e := range els {
		addEl(e)
		if isFrame(e) {
			for _, c := range ed.d.Elements {
				if c != nil && !c.IsDeleted && c.FrameID == e.ID && !c.Locked {
					addEl(c)
				}
			}
		}
	}
	for _, e := range append([]*Elem(nil), list...) {
		addEl(ed.s.textOf[e.ID])
	}
	before := ed.snapshot(list)
	for _, e := range list {
		ed.set(e, "x", e.X+dx, "y", e.Y+dy)
		ed.touch(e)
	}
	ed.followBindings(before, set)
	return nil
}

var handleDirs = map[string][2]int{
	"n": {0, -1}, "s": {0, 1}, "e": {1, 0}, "w": {-1, 0},
	"ne": {1, -1}, "nw": {-1, -1}, "se": {1, 1}, "sw": {-1, 1},
}

// newLocalBox 按控制点被拖到 p（盒子未旋转坐标系，原点在盒子左上角）算出新盒子 [x0, y0, x1, y1]。
func newLocalBox(w, h float64, dir [2]int, p [2]float64, keep bool) [4]float64 {
	x0, y0, x1, y1 := 0.0, 0.0, w, h
	switch dir[0] {
	case 1:
		x1 = math.Max(p[0], x0+1)
	case -1:
		x0 = math.Min(p[0], x1-1)
	}
	switch dir[1] {
	case 1:
		y1 = math.Max(p[1], y0+1)
	case -1:
		y0 = math.Min(p[1], y1-1)
	}
	if keep && w > 0 && h > 0 {
		sx, sy := (x1-x0)/w, (y1-y0)/h
		var s float64
		switch {
		case dir[0] != 0 && dir[1] != 0:
			s = math.Max(sx, sy)
		case dir[0] != 0:
			s = sx
		default:
			s = sy
		}
		nw, nh := float64(w*s), float64(h*s)
		switch dir[0] {
		case 1:
			x1 = x0 + nw
		case -1:
			x0 = x1 - nw
		default:
			x0, x1 = (w-nw)/2, (w+nw)/2
		}
		switch dir[1] {
		case 1:
			y1 = y0 + nh
		case -1:
			y0 = y1 - nh
		default:
			y0, y1 = (h-nh)/2, (h+nh)/2
		}
	}
	return [4]float64{x0, y0, x1, y1}
}

// placeBox 把元素放成新盒子：盒子中心在画布坐标 wc、尺寸 nw × nh，旋转角不变（old 是改动前的盒子）。
// 连线与自由绘制按比例缩放各点；scaleFont 为真时文字按宽度比例缩放字号。
func (ed *editor) placeBox(e *Elem, old frameBox, wc [2]float64, nw, nh float64, scaleFont bool) {
	switch {
	case isLinear(e) || e.Type == "freedraw":
		sx, sy := 1.0, 1.0
		if old.w > 0 {
			sx = nw / old.w
		}
		if old.h > 0 {
			sy = nh / old.h
		}
		x0, y0, _, _ := pointsBounds(e.Points)
		var pts []any
		var first [2]float64
		for i, p := range e.Points {
			q := [2]float64{float64((p[0] - x0) * sx), float64((p[1] - y0) * sy)}
			if i == 0 {
				first = q
			}
			pts = append(pts, []any{q[0] - first[0], q[1] - first[1]})
		}
		bx0, by0, bx1, by1 := pointsBounds(gpoints(pts))
		ed.set(e, "points", pts, "width", bx1-bx0, "height", by1-by0,
			"x", wc[0]-(bx0+bx1)/2, "y", wc[1]-(by0+by1)/2)
	case e.Type == "text" && scaleFont && old.w > 0:
		s := nw / old.w
		ed.set(e, "fontSize", math.Max(1, float64(e.FontSize*s)))
		w, h := measureText(e.Text, e.FontSize, e.FontFamily, e.LineHeight)
		if !e.AutoResize {
			w = float64(e.W * s)
		}
		ed.set(e, "width", w, "height", h, "x", wc[0]-w/2, "y", wc[1]-h/2)
	default:
		ed.set(e, "width", nw, "height", nh, "x", wc[0]-nw/2, "y", wc[1]-nh/2)
	}
}

// localToWorld 把旧盒子未旋转坐标系（原点在盒子左上角）里的新盒子 nb 换成画布坐标的中心与尺寸。
func localToWorld(old frameBox, nb [4]float64) ([2]float64, float64, float64) {
	nc := [2]float64{old.ox + (nb[0]+nb[2])/2, old.oy + (nb[1]+nb[3])/2}
	return rotPt(nc, old.center(), old.angle), nb[2] - nb[0], nb[3] - nb[1]
}

func (ed *editor) resize(args map[string]any) error {
	els, err := ed.targets(args, false)
	if err != nil {
		return err
	}
	keep, _ := args["keepRatio"].(bool)
	if v, ok := args["keep_ratio"].(bool); ok {
		keep = v
	}
	handle, _ := args["handle"].(string)
	px, okX := argNum(args, 0, "x")
	py, okY := argNum(args, 0, "y")
	if len(els) > 1 {
		// 多选缩放一律等比（里面可能有文字、旋转过的元素）
		return ed.resizeMany(els, handle, px, py)
	}
	e := els[0]
	old := ed.boxOf(e)
	var nb [4]float64
	scaleFont := false
	if dir, ok := handleDirs[handle]; ok {
		if !okX || !okY {
			return errors.New("缺少 x、y")
		}
		if e.Type == "image" {
			if _, given := args["keepRatio"]; !given {
				keep = true
			}
		}
		if e.Type == "text" && (dir[0] == 0 || dir[1] != 0) {
			keep, scaleFont = true, true // 文字拖角与上下边：等比缩放字号
		}
		local := rotPt([2]float64{px, py}, old.center(), -old.angle)
		nb = newLocalBox(old.w, old.h, dir, [2]float64{local[0] - old.ox, local[1] - old.oy}, keep)
		if e.Type == "text" && !scaleFont {
			// 文字拖左右边：改宽度并按新宽度折行
			nw := nb[2] - nb[0]
			ed.set(e, "autoResize", false, "width", nw)
			ed.fitText(e)
			wc, _, _ := localToWorld(old, [4]float64{nb[0], 0, nb[2], e.H})
			ed.set(e, "x", wc[0]-nw/2, "y", wc[1]-e.H/2)
			ed.touch(e)
			ed.followBindings(map[*Elem]frameBox{e: old}, map[string]bool{e.ID: true})
			return nil
		}
	} else {
		// 直接给新外框（未旋转的盒子：左上角 x、y 与 w、h，旋转角不变、绕新中心）
		bw, _ := argNum(args, old.w, "w", "width")
		bh, _ := argNum(args, old.h, "h", "height")
		if !okX {
			px = old.ox
		}
		if !okY {
			py = old.oy
		}
		bw, bh = math.Max(1, bw), math.Max(1, bh)
		ed.placeBox(e, old, [2]float64{px + bw/2, py + bh/2}, bw, bh, e.Type == "text")
		ed.touch(e)
		ed.refitBound(e)
		ed.followBindings(map[*Elem]frameBox{e: old}, map[string]bool{e.ID: true})
		return nil
	}
	wc, nw, nh := localToWorld(old, nb)
	ed.placeBox(e, old, wc, nw, nh, scaleFont)
	ed.touch(e)
	ed.refitBound(e)
	ed.followBindings(map[*Elem]frameBox{e: old}, map[string]bool{e.ID: true})
	return nil
}

// resizeMany 多选缩放：按公共外框等比缩放每个元素的中心位置与大小（文字缩放字号）。
func (ed *editor) resizeMany(els []*Elem, handle string, px, py float64) error {
	dir, ok := handleDirs[handle]
	if !ok {
		return errors.New("多选缩放要给 handle 与 x、y")
	}
	x0, y0, x1, y1 := ed.g.commonBox(els)
	w, h := x1-x0, y1-y0
	nb := newLocalBox(w, h, dir, [2]float64{px - x0, py - y0}, true)
	s := 1.0
	if w > 0 {
		s = (nb[2] - nb[0]) / w
	} else if h > 0 {
		s = (nb[3] - nb[1]) / h
	}
	nx0, ny0 := x0+nb[0], y0+nb[1]
	before := ed.snapshot(els)
	set := map[string]bool{}
	for _, e := range els {
		set[e.ID] = true
		old := before[e]
		c := old.center()
		nc := [2]float64{nx0 + float64((c[0]-x0)*s), ny0 + float64((c[1]-y0)*s)}
		ed.placeBox(e, old, nc, float64(old.w*s), float64(old.h*s), true)
		ed.touch(e)
		ed.refitBound(e)
	}
	ed.followBindings(before, set)
	return nil
}

func normAngle(a float64) float64 {
	a = math.Mod(a, 2*math.Pi)
	if a < 0 {
		a += 2 * math.Pi
	}
	if math.Abs(a-2*math.Pi) < 1e-9 || math.Abs(a) < 1e-9 {
		return 0
	}
	return a
}

func (ed *editor) rotate(args map[string]any) error {
	els, err := ed.targets(args, false)
	if err != nil {
		return err
	}
	angle, ok := argNum(args, 0, "angle")
	if !ok {
		return errors.New("缺少 angle（弧度）")
	}
	abs, _ := args["absolute"].(bool)
	var keep []*Elem
	for _, e := range els {
		if !isFrame(e) {
			keep = append(keep, e)
		}
	}
	if len(keep) == 0 {
		return errors.New("框架不能旋转")
	}
	before := ed.snapshot(keep)
	set := map[string]bool{}
	x0, y0, x1, y1 := ed.g.commonBox(keep)
	cx, _ := argNum(args, (x0+x1)/2, "cx")
	cy, _ := argNum(args, (y0+y1)/2, "cy")
	for _, e := range keep {
		set[e.ID] = true
		if abs {
			ed.set(e, "angle", normAngle(angle))
		} else {
			c := before[e].center()
			nc := rotPt(c, [2]float64{cx, cy}, angle)
			ed.set(e, "x", e.X+nc[0]-c[0], "y", e.Y+nc[1]-c[1], "angle", normAngle(e.Angle+angle))
		}
		ed.touch(e)
		ed.refitBound(e)
	}
	ed.followBindings(before, set)
	return nil
}

// ---- 样式 ----

func (ed *editor) style(args map[string]any) error {
	els, err := ed.targets(args, true)
	if err != nil {
		return err
	}
	for _, e := range els {
		if e.Locked {
			// 锁定的元素只允许改 locked 本身
			if _, ok := args["locked"]; ok {
				if ed.applyStyle(e, args, map[string]bool{"locked": true}) {
					ed.touch(e)
				}
			}
			continue
		}
		if ed.applyStyle(e, args, nil) {
			if e.Type == "text" {
				ed.fitText(e)
			}
			ed.touch(e)
		}
		if t := ed.s.textOf[e.ID]; t != nil {
			if ed.applyStyle(t, args, textKeys) {
				ed.fitText(t)
				ed.touch(t)
			}
		}
		if e.Type != "text" {
			ed.refitBound(e)
		}
	}
	return nil
}

// ---- 绑定 ----

func (ed *editor) bind(args map[string]any) error {
	id, _ := args["id"].(string)
	a := ed.s.ix[id]
	if a == nil || a.Type != "arrow" {
		return fmt.Errorf("%s 不是箭头", id)
	}
	if len(a.Points) < 2 {
		return errors.New("箭头至少要有两个点")
	}
	pts := ed.worldPoints(a)
	for _, side := range []string{"start", "end"} {
		v, present := args[side]
		if !present {
			continue
		}
		key := side + "Binding"
		oldID := a.StartBinding
		if side == "end" {
			oldID = a.EndBinding
		}
		target, _ := v.(string)
		if oldID != "" && oldID != target {
			if o := ed.s.ix[oldID]; o != nil {
				ed.removeBound(o, a.ID)
			}
		}
		if target == "" {
			ed.set(a, key, nil)
			continue
		}
		t := ed.s.ix[target]
		if t == nil || t.ID == a.ID || isLinear(t) || t.Type == "freedraw" || (t.Type == "text" && t.ContainerID != "") {
			return fmt.Errorf("不能绑定到 %s", target)
		}
		binding := map[string]any{"elementId": t.ID, "focus": 0, "gap": 5}
		if a.Elbowed {
			binding["fixedPoint"] = []any{0.5001, 0.5001}
		}
		ed.set(a, key, binding)
		ed.addBound(t, "arrow", a.ID)
		// 端点吸附到图形边上（沿相邻点到图形中心的方向，留 5 像素空隙）
		i, j := 0, 1
		if side == "end" {
			i, j = len(pts)-1, len(pts)-2
		}
		other := pts[j]
		if a.Elbowed {
			if side == "start" {
				other = pts[len(pts)-1]
			} else {
				other = pts[0]
			}
		}
		if p, ok := ed.snapToOutline(t, other, 5); ok {
			pts[i] = p
		}
	}
	if a.Elbowed {
		pts = elbowRoute(pts[0], pts[len(pts)-1])
	}
	ed.setWorldPoints(a, pts)
	ed.touch(a)
	if t := ed.s.textOf[a.ID]; t != nil {
		x, y := ed.boundTextPos(a, t)
		ed.set(t, "x", x, "y", y)
		ed.touch(t)
	}
	return nil
}

// snapToOutline 求从 from 指向图形中心的线段与图形轮廓的交点，再往回退 gap。
func (ed *editor) snapToOutline(t *Elem, from [2]float64, gap float64) ([2]float64, bool) {
	poly, _ := ed.g.outline(t)
	if len(poly) < 3 {
		return [2]float64{}, false
	}
	m := ed.g.local(t)
	world := make([][2]float64, len(poly))
	for i, p := range poly {
		world[i][0], world[i][1] = m.Apply(p[0], p[1])
	}
	cx, cy := ed.g.center(t)
	c := [2]float64{cx, cy}
	best, bestT := [2]float64{}, math.Inf(1)
	for i := range world {
		a, b := world[i], world[(i+1)%len(world)]
		if tt, ok := segIntersect(from, c, a, b); ok && tt < bestT {
			bestT = tt
			best = [2]float64{from[0] + float64((c[0]-from[0])*tt), from[1] + float64((c[1]-from[1])*tt)}
		}
	}
	if math.IsInf(bestT, 1) {
		return [2]float64{}, false
	}
	d := fmath.Hypot(c[0]-from[0], c[1]-from[1])
	if d > 0 {
		best[0] -= float64((c[0] - from[0]) / d * gap)
		best[1] -= float64((c[1] - from[1]) / d * gap)
	}
	return best, true
}

// segIntersect 求线段 p→q 与 a→b 的交点在 p→q 上的参数 t（0~1）。
func segIntersect(p, q, a, b [2]float64) (float64, bool) {
	r := [2]float64{q[0] - p[0], q[1] - p[1]}
	s := [2]float64{b[0] - a[0], b[1] - a[1]}
	den := float64(r[0]*s[1]) - float64(r[1]*s[0])
	if den == 0 {
		return 0, false
	}
	t := (float64((a[0]-p[0])*s[1]) - float64((a[1]-p[1])*s[0])) / den
	u := (float64((a[0]-p[0])*r[1]) - float64((a[1]-p[1])*r[0])) / den
	if t < 0 || t > 1 || u < 0 || u > 1 {
		return 0, false
	}
	return t, true
}

// ---- 对齐、分布 ----

// unit 是对齐分布的单位：同一个最外层编组的元素一起动。
type unit struct {
	els            []*Elem
	x0, y0, x1, y1 float64
}

func (ed *editor) units(els []*Elem) []*unit {
	var out []*unit
	byGroup := map[string]*unit{}
	for _, e := range els {
		var u *unit
		if n := len(e.GroupIDs); n > 0 {
			g := e.GroupIDs[n-1]
			u = byGroup[g]
			if u == nil {
				u = &unit{}
				byGroup[g] = u
				out = append(out, u)
			}
		} else {
			u = &unit{}
			out = append(out, u)
		}
		u.els = append(u.els, e)
	}
	for _, u := range out {
		u.x0, u.y0, u.x1, u.y1 = ed.g.commonBox(u.els)
	}
	return out
}

func (ed *editor) shiftUnits(moves map[*unit][2]float64) {
	set := map[string]bool{}
	var all []*Elem
	for u := range moves {
		for _, e := range u.els {
			all = append(all, e)
			if t := ed.s.textOf[e.ID]; t != nil {
				all = append(all, t)
			}
		}
	}
	before := ed.snapshot(all)
	for u, d := range moves {
		if d[0] == 0 && d[1] == 0 {
			continue
		}
		for _, e := range u.els {
			for _, x := range []*Elem{e, ed.s.textOf[e.ID]} {
				if x == nil {
					continue
				}
				set[x.ID] = true
				ed.set(x, "x", x.X+d[0], "y", x.Y+d[1])
				ed.touch(x)
			}
		}
	}
	ed.followBindings(before, set)
}

func (ed *editor) align(args map[string]any) error {
	els, err := ed.targets(args, false)
	if err != nil {
		return err
	}
	mode, _ := args["align"].(string)
	if mode == "" {
		mode, _ = args["mode"].(string)
	}
	us := ed.units(els)
	x0, y0, x1, y1 := ed.g.commonBox(els)
	moves := map[*unit][2]float64{}
	for _, u := range us {
		var dx, dy float64
		switch mode {
		case "left":
			dx = x0 - u.x0
		case "right":
			dx = x1 - u.x1
		case "center":
			dx = (x0+x1)/2 - (u.x0+u.x1)/2
		case "top":
			dy = y0 - u.y0
		case "bottom":
			dy = y1 - u.y1
		case "middle":
			dy = (y0+y1)/2 - (u.y0+u.y1)/2
		default:
			return fmt.Errorf("不认识的对齐方式 %q（left / center / right / top / middle / bottom）", mode)
		}
		moves[u] = [2]float64{dx, dy}
	}
	ed.shiftUnits(moves)
	return nil
}

func (ed *editor) distribute(args map[string]any) error {
	els, err := ed.targets(args, false)
	if err != nil {
		return err
	}
	dir, _ := args["direction"].(string)
	if dir == "" {
		dir, _ = args["mode"].(string)
	}
	us := ed.units(els)
	if len(us) < 3 {
		return nil
	}
	h := dir == "horizontal"
	if !h && dir != "vertical" {
		return fmt.Errorf("不认识的分布方向 %q（horizontal / vertical）", dir)
	}
	lo := func(u *unit) float64 {
		if h {
			return u.x0
		}
		return u.y0
	}
	hi := func(u *unit) float64 {
		if h {
			return u.x1
		}
		return u.y1
	}
	sort.SliceStable(us, func(i, j int) bool { return (lo(us[i])+hi(us[i]))/2 < (lo(us[j])+hi(us[j]))/2 })
	start, end := math.Inf(1), math.Inf(-1)
	total := 0.0
	for _, u := range us {
		start, end = math.Min(start, lo(u)), math.Max(end, hi(u))
		total += hi(u) - lo(u)
	}
	gap := (end - start - total) / float64(len(us)-1)
	pos := start
	moves := map[*unit][2]float64{}
	for _, u := range us {
		d := pos - lo(u)
		if h {
			moves[u] = [2]float64{d, 0}
		} else {
			moves[u] = [2]float64{0, d}
		}
		pos += hi(u) - lo(u) + gap
	}
	ed.shiftUnits(moves)
	return nil
}

// ---- 层级 ----

func (ed *editor) order(args map[string]any) error {
	els, err := ed.targets(args, true)
	if err != nil {
		return err
	}
	mode, _ := args["order"].(string)
	if mode == "" {
		mode, _ = args["mode"].(string)
	}
	sel := map[*Elem]bool{}
	for _, e := range els {
		sel[e] = true
	}
	// 把元素分成块：容器后面跟着它的绑定文字
	type block struct {
		items []int
		sel   bool
	}
	attached := map[int]bool{}
	pos := map[*Elem]int{}
	for i, e := range ed.d.Elements {
		if e != nil {
			pos[e] = i
		}
	}
	var blocks []*block
	for i, e := range ed.d.Elements {
		if attached[i] {
			continue
		}
		if e != nil && ed.s.container(e) != nil {
			continue // 随容器
		}
		b := &block{items: []int{i}, sel: e != nil && sel[e]}
		if e != nil {
			if t := ed.s.textOf[e.ID]; t != nil {
				if j, ok := pos[t]; ok {
					b.items = append(b.items, j)
					attached[j] = true
				}
			}
		}
		blocks = append(blocks, b)
	}
	// 绑定文字的容器不存在（不会发生，防御）：单独成块
	inBlock := map[int]bool{}
	for _, b := range blocks {
		for _, i := range b.items {
			inBlock[i] = true
		}
	}
	for i := range ed.d.Elements {
		if !inBlock[i] {
			blocks = append(blocks, &block{items: []int{i}})
		}
	}
	switch mode {
	case "front":
		var a, b []*block
		for _, x := range blocks {
			if x.sel {
				b = append(b, x)
			} else {
				a = append(a, x)
			}
		}
		blocks = append(a, b...)
	case "back":
		var a, b []*block
		for _, x := range blocks {
			if x.sel {
				a = append(a, x)
			} else {
				b = append(b, x)
			}
		}
		blocks = append(a, b...)
	case "forward":
		for i := len(blocks) - 2; i >= 0; i-- {
			if blocks[i].sel && !blocks[i+1].sel {
				blocks[i], blocks[i+1] = blocks[i+1], blocks[i]
			}
		}
	case "backward":
		for i := 1; i < len(blocks); i++ {
			if blocks[i].sel && !blocks[i-1].sel {
				blocks[i], blocks[i-1] = blocks[i-1], blocks[i]
			}
		}
	default:
		return fmt.Errorf("不认识的层级操作 %q（front / back / forward / backward）", mode)
	}
	var nel []*Elem
	var nraw []json.RawMessage
	for _, b := range blocks {
		for _, i := range b.items {
			nel = append(nel, ed.d.Elements[i])
			nraw = append(nraw, ed.d.raws[i])
		}
	}
	moved := false
	for i := range nel {
		if nel[i] != ed.d.Elements[i] {
			moved = true
			break
		}
	}
	ed.d.Elements, ed.d.raws = nel, nraw
	if moved {
		for _, e := range els {
			ed.touch(e)
			if t := ed.s.textOf[e.ID]; t != nil {
				ed.touch(t)
			}
		}
	}
	ed.refresh()
	return nil
}

// fixIndices 维护 Excalidraw 的分数索引 index：数组顺序是准，不递增的重新生成（文档里没人用 index 时不动）。
func (ed *editor) fixIndices() {
	if !ed.usesIndex() {
		return
	}
	valid := func(e *Elem) string {
		if e == nil {
			return ""
		}
		s, _ := e.M["index"].(string)
		if s == "" || fracidx.Validate(s) != nil {
			return ""
		}
		return s
	}
	prev := ""
	for i, e := range ed.d.Elements {
		if e == nil {
			continue
		}
		cur := valid(e)
		if cur != "" && cur > prev {
			prev = cur
			continue
		}
		next := ""
		for j := i + 1; j < len(ed.d.Elements); j++ {
			if v := valid(ed.d.Elements[j]); v != "" && v > prev {
				next = v
				break
			}
		}
		k, err := fracidx.Between(prev, next)
		if err != nil {
			k, err = fracidx.Between(prev, "")
			if err != nil {
				continue
			}
		}
		e.M["index"] = k
		prev = k
		if !ed.seen[e.ID] {
			ed.touch(e)
		}
	}
}

// ---- 编组 ----

func (ed *editor) withTexts(els []*Elem) []*Elem {
	out := append([]*Elem(nil), els...)
	for _, e := range els {
		if t := ed.s.textOf[e.ID]; t != nil {
			out = append(out, t)
		}
	}
	return out
}

func (ed *editor) group(args map[string]any) error {
	els, err := ed.targets(args, false)
	if err != nil {
		return err
	}
	if len(els) < 2 {
		return errors.New("至少选两个元素才能编组")
	}
	gid := newID()
	for _, e := range ed.withTexts(els) {
		list, _ := e.M["groupIds"].([]any)
		e.M["groupIds"] = append(append([]any{}, list...), gid)
		ed.set(e)
		ed.touch(e)
	}
	return nil
}

func (ed *editor) ungroup(args map[string]any) error {
	els, err := ed.targets(args, false)
	if err != nil {
		return err
	}
	for _, e := range ed.withTexts(els) {
		list, _ := e.M["groupIds"].([]any)
		if len(list) == 0 {
			continue
		}
		e.M["groupIds"] = append([]any{}, list[:len(list)-1]...)
		ed.set(e)
		ed.touch(e)
	}
	return nil
}

// ---- 删除 ----

func (ed *editor) del(args map[string]any) error {
	els, err := ed.targets(args, true)
	if err != nil {
		return err
	}
	hard, _ := args["hard"].(bool)
	kill := map[string]bool{}
	for _, e := range els {
		kill[e.ID] = true
		if t := ed.s.textOf[e.ID]; t != nil {
			kill[t.ID] = true
		}
		if isFrame(e) {
			for _, c := range ed.d.Elements {
				if c != nil && !c.IsDeleted && c.FrameID == e.ID {
					kill[c.ID] = true
					if t := ed.s.textOf[c.ID]; t != nil {
						kill[t.ID] = true
					}
				}
			}
		}
	}
	// 文字删掉后容器里的登记去掉；连线解除绑定；被删的框架里的元素 frameId 清空
	for _, e := range ed.d.Elements {
		if e == nil || e.IsDeleted || kill[e.ID] {
			continue
		}
		touched := false
		if list, ok := e.M["boundElements"].([]any); ok {
			out := []any{}
			for _, x := range list {
				if m, ok := x.(map[string]any); ok && kill[gstr(m, "id", "")] {
					continue
				}
				out = append(out, x)
			}
			if len(out) != len(list) {
				e.M["boundElements"] = out
				touched = true
			}
		}
		if kill[e.StartBinding] {
			e.M["startBinding"] = nil
			touched = true
		}
		if kill[e.EndBinding] {
			e.M["endBinding"] = nil
			touched = true
		}
		if e.FrameID != "" && kill[e.FrameID] {
			e.M["frameId"] = nil
			touched = true
		}
		if touched {
			ed.set(e)
			ed.touch(e)
		}
	}
	if hard {
		var nel []*Elem
		var nraw []json.RawMessage
		for i, e := range ed.d.Elements {
			if e != nil && kill[e.ID] {
				if !ed.seen[e.ID] {
					ed.seen[e.ID] = true
					ed.changed = append(ed.changed, e.ID)
				}
				continue
			}
			nel = append(nel, e)
			nraw = append(nraw, ed.d.raws[i])
		}
		ed.d.Elements, ed.d.raws = nel, nraw
	} else {
		for _, e := range ed.d.Elements {
			if e != nil && kill[e.ID] && !e.IsDeleted {
				ed.set(e, "isDeleted", true)
				ed.touch(e)
			}
		}
	}
	ed.refresh()
	return nil
}

// ---- 复制 ----

func deepCopy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, vv := range x {
			m[k] = deepCopy(vv)
		}
		return m
	case []any:
		l := make([]any, len(x))
		for i, vv := range x {
			l[i] = deepCopy(vv)
		}
		return l
	}
	return v
}

func (ed *editor) duplicate(args map[string]any) error {
	els, err := ed.targets(args, true)
	if err != nil {
		return err
	}
	dx, _ := argNum(args, 10, "dx")
	dy, _ := argNum(args, 10, "dy")
	src := map[*Elem]bool{}
	for _, e := range els {
		src[e] = true
		if isFrame(e) {
			for _, c := range ed.d.Elements {
				if c != nil && !c.IsDeleted && c.FrameID == e.ID {
					src[c] = true
				}
			}
		}
	}
	for e := range src {
		if t := ed.s.textOf[e.ID]; t != nil {
			src[t] = true
		}
	}
	idMap := map[string]string{}
	groupMap := map[string]string{}
	var order []*Elem
	last := -1
	for i, e := range ed.d.Elements {
		if e != nil && src[e] {
			order = append(order, e)
			idMap[e.ID] = newID()
			last = i
		}
	}
	var copies []*Elem
	for _, e := range order {
		m := deepCopy(e.M).(map[string]any)
		m["id"] = idMap[e.ID]
		m["seed"] = randInt()
		m["version"] = 0.0
		m["x"], m["y"] = e.X+dx, e.Y+dy
		if gs, ok := m["groupIds"].([]any); ok {
			for i, g := range gs {
				if s, ok := g.(string); ok {
					if groupMap[s] == "" {
						groupMap[s] = newID()
					}
					gs[i] = groupMap[s]
				}
			}
		}
		if f := e.FrameID; f != "" {
			if nf, ok := idMap[f]; ok {
				m["frameId"] = nf
			}
		}
		if c := e.ContainerID; c != "" {
			if nc, ok := idMap[c]; ok {
				m["containerId"] = nc
			} else {
				m["containerId"] = nil
			}
		}
		for _, k := range []string{"startBinding", "endBinding"} {
			if b, ok := m[k].(map[string]any); ok {
				if nb, ok := idMap[gstr(b, "elementId", "")]; ok {
					b["elementId"] = nb
				} else {
					m[k] = nil
				}
			}
		}
		if list, ok := m["boundElements"].([]any); ok {
			out := []any{}
			for _, x := range list {
				if bm, ok := x.(map[string]any); ok {
					if nid, ok := idMap[gstr(bm, "id", "")]; ok {
						bm["id"] = nid
						out = append(out, bm)
					}
				}
			}
			m["boundElements"] = out
		}
		delete(m, "index")
		ne := parseElem(m)
		copies = append(copies, ne)
	}
	// 复制品放在原件里最上面那个之后
	var nel []*Elem
	var nraw []json.RawMessage
	for i, e := range ed.d.Elements {
		nel = append(nel, e)
		nraw = append(nraw, ed.d.raws[i])
		if i == last {
			for _, c := range copies {
				nel = append(nel, c)
				nraw = append(nraw, nil)
			}
		}
	}
	ed.d.Elements, ed.d.raws = nel, nraw
	ed.refresh()
	for _, c := range copies {
		ed.touch(c)
	}
	return nil
}
