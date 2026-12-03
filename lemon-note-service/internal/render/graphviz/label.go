package graphviz

import (
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// fontSpec 是一段文字的字体。
type fontSpec struct {
	size                float64
	bold, italic, mono  bool
	under, strike, over bool
	color               string // 已解析好的颜色；空 = 用所在对象的文字色
}

// span 是一行里字体相同的一段文字。
type span struct {
	s string
	f fontSpec
}

// tline 是一行文字。just：'n' 居中、'l' 靠左、'r' 靠右。
type tline struct {
	spans []span
	just  byte
	w, h  float64 // 排版后的宽高
	asc   float64
}

// textBlock 是多行文字。
type textBlock struct {
	lines []tline
	w, h  float64
}

func (t *textBlock) empty() bool {
	if t == nil {
		return true
	}
	for _, l := range t.lines {
		for _, s := range l.spans {
			if s.s != "" {
				return false
			}
		}
	}
	return true
}

// plain 返回纯文本（行之间用 \n）。
func (t *textBlock) plain() string {
	if t == nil {
		return ""
	}
	var b strings.Builder
	for i, l := range t.lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		for _, s := range l.spans {
			b.WriteString(s.s)
		}
	}
	return b.String()
}

// measure 用界面度量排版：每行宽为各段之和，行高取该行最大字号的行高。
func (t *textBlock) measure(m *scene.Metrics) {
	t.w, t.h = 0, 0
	for i := range t.lines {
		l := &t.lines[i]
		l.w, l.h, l.asc = 0, 0, 0
		for _, s := range l.spans {
			l.w += m.Width(s.s, scene.Font{Size: s.f.size, Bold: s.f.bold, Mono: s.f.mono})
			l.h = max(l.h, m.LineH(s.f.size))
			l.asc = max(l.asc, m.AscentAt(s.f.size))
		}
		if len(l.spans) == 0 {
			l.h = 0
		}
		t.w = max(t.w, l.w)
		t.h += l.h
	}
}

// escContext 是 \N、\G 等转义要替换成的名字。
type escContext struct {
	node, graph, tail, head, edge, label string
}

// escText 处理 Graphviz 的转义字符串：\n 居中换行、\l 靠左、\r 靠右，\N \G \E \T \H \L 替换成名字，
// 其余 \x 变成 x。真实的换行也算居中换行。返回带对齐方式的行。
func escText(s string, ctx escContext, f fontSpec) *textBlock {
	tb := &textBlock{}
	var cur strings.Builder
	flush := func(just byte) {
		tb.lines = append(tb.lines, tline{spans: []span{{s: cur.String(), f: f}}, just: just})
		cur.Reset()
	}
	rs := []rune(s)
	ended := false
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		ended = false
		if c == '\n' {
			flush('n')
			ended = true
			continue
		}
		if c == '\r' {
			continue
		}
		if c != '\\' || i+1 >= len(rs) {
			cur.WriteRune(c)
			continue
		}
		i++
		switch rs[i] {
		case 'n':
			flush('n')
			ended = true
		case 'l':
			flush('l')
			ended = true
		case 'r':
			flush('r')
			ended = true
		case 'N':
			cur.WriteString(ctx.node)
		case 'G':
			cur.WriteString(ctx.graph)
		case 'E':
			cur.WriteString(ctx.edge)
		case 'T':
			cur.WriteString(ctx.tail)
		case 'H':
			cur.WriteString(ctx.head)
		case 'L':
			cur.WriteString(ctx.label)
		default:
			cur.WriteRune(rs[i])
		}
	}
	if !ended || len(tb.lines) == 0 {
		flush('n')
	}
	return tb
}

// ---------- record ----------

// rfield 是 record 标签的一个字段：叶子有文字，否则是一组子字段（horiz 为真时横排）。
type rfield struct {
	text   *textBlock
	port   string
	kids   []*rfield
	horiz  bool
	w, h   float64 // 最小尺寸
	x, y   float64 // 排版后左上角（相对节点左上角）
	fw, fh float64 // 排版后尺寸
}

// parseRecord 解析 record 标签 "{a|{b|c}|<p>d}"。horiz 是最外层的方向（rankdir 为 TB/BT 时横排）。
// 写法不合法时返回 nil（调用方按普通文字处理）。
func parseRecord(s string, horiz bool, ctx escContext, f fontSpec) *rfield {
	rs := []rune(s)
	p := 0
	var parse func(horiz bool, top bool) *rfield
	parse = func(horiz bool, top bool) *rfield {
		fld := &rfield{horiz: horiz}
		var text strings.Builder
		port := ""
		inPort := false
		hasText := false
		var sub *rfield
		finish := func() {
			if sub != nil {
				fld.kids = append(fld.kids, sub)
			} else {
				t := strings.TrimSpace(text.String())
				leaf := &rfield{port: strings.TrimSpace(port)}
				leaf.text = escText(t, ctx, f)
				_ = hasText
				fld.kids = append(fld.kids, leaf)
			}
			text.Reset()
			port = ""
			sub = nil
			hasText = false
		}
		for p < len(rs) {
			c := rs[p]
			switch {
			case c == '\\' && p+1 < len(rs):
				n := rs[p+1]
				switch n {
				case '{', '}', '|', '<', '>', ' ':
					if inPort {
						port += string(n)
					} else {
						text.WriteRune(n)
					}
				default:
					// 其余转义留给 escText
					if inPort {
						port += string(n)
					} else {
						text.WriteRune('\\')
						text.WriteRune(n)
					}
				}
				hasText = true
				p += 2
				continue
			case c == '<' && !inPort:
				inPort = true
			case c == '>' && inPort:
				inPort = false
			case c == '{' && !inPort:
				p++
				sub = parse(!horiz, false)
				if sub == nil {
					return nil
				}
				if p >= len(rs) || rs[p] != '}' {
					return nil
				}
			case c == '}' && !inPort:
				if top {
					return nil
				}
				finish()
				return fld
			case c == '|' && !inPort:
				finish()
			default:
				if inPort {
					port += string(c)
				} else {
					text.WriteRune(c)
					hasText = true
				}
			}
			p++
		}
		if !top {
			return nil
		}
		finish()
		return fld
	}
	root := parse(horiz, true)
	return root
}

// sizeRecord 求字段的最小尺寸（文字加 16×8 的留白，空字段也有最小尺寸）。
func sizeRecord(f *rfield, m *scene.Metrics) {
	if f.text != nil {
		f.text.measure(m)
		w, h := f.text.w, f.text.h
		if w > 0 || h > 0 {
			w += 16
			h += 8
		}
		f.w, f.h = w, h
		return
	}
	f.w, f.h = 0, 0
	for _, k := range f.kids {
		sizeRecord(k, m)
		if f.horiz {
			f.w += k.w
			f.h = max(f.h, k.h)
		} else {
			f.h += k.h
			f.w = max(f.w, k.w)
		}
	}
}

// placeRecord 把字段放进 (x, y, w, h)：多出来的空间平均分给各子字段。
func placeRecord(f *rfield, x, y, w, h float64) {
	f.x, f.y, f.fw, f.fh = x, y, w, h
	if len(f.kids) == 0 {
		return
	}
	if f.horiz {
		extra := (w - f.w) / float64(len(f.kids))
		xx := x
		for i, k := range f.kids {
			kw := k.w + extra
			if i == len(f.kids)-1 {
				kw = x + w - xx
			}
			placeRecord(k, xx, y, kw, h)
			xx += kw
		}
		return
	}
	extra := (h - f.h) / float64(len(f.kids))
	yy := y
	for i, k := range f.kids {
		kh := k.h + extra
		if i == len(f.kids)-1 {
			kh = y + h - yy
		}
		placeRecord(k, x, yy, w, kh)
		yy += kh
	}
}

// recordPorts 收集字段端口（相对节点左上角的矩形）。
func recordPorts(f *rfield, out map[string][4]float64) {
	if f.port != "" {
		if _, dup := out[f.port]; !dup {
			out[f.port] = [4]float64{f.x, f.y, f.fw, f.fh}
		}
	}
	for _, k := range f.kids {
		recordPorts(k, out)
	}
}

// recordText 拼出 record 的纯文字（提示用）。
func recordText(f *rfield) []string {
	if f.text != nil {
		if s := strings.TrimSpace(f.text.plain()); s != "" {
			return []string{s}
		}
		return nil
	}
	var out []string
	for _, k := range f.kids {
		out = append(out, recordText(k)...)
	}
	return out
}
