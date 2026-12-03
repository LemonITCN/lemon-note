package mermaid

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// Mermaid 的 Markdown 字符串（"`…`"）：**粗体** / __粗体__、*斜体* / _斜体_，可以混排；按词折行（中日韩文字逐字），
// 每一段文字单独一个 text 元素（粗体用 700，斜体用 Italic）。

type mdRun struct {
	s            string
	bold, italic bool
}

// mdLabel 判断标签是不是 Markdown 字符串，是的话返回去掉引号与反引号、处理过换行与实体的原文（保留 * 与 _ 标记）。
func mdLabel(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	if len(s) < 2 || s[0] != '`' || s[len(s)-1] != '`' {
		return "", false
	}
	s = s[1 : len(s)-1]
	// 与 cleanLabel 相同的换行、实体处理，但保留强调标记
	s = brRe.ReplaceAllString(s, "\n")
	s = strings.ReplaceAll(s, `\n`, "\n")
	s = cleanLabel(`"` + protectMD(s) + `"`)
	return unprotectMD(s), true
}

// 用私用区字符临时替换 * 与 _，避免被 cleanLabel 的 Markdown 处理去掉。
func protectMD(s string) string {
	return strings.NewReplacer("*", "", "_", "").Replace(s)
}

func unprotectMD(s string) string {
	return strings.NewReplacer("", "*", "", "_").Replace(s)
}

// parseMD 把一行 Markdown 拆成带样式的片段。
func parseMD(line string) []mdRun {
	var out []mdRun
	bold, italic := false, false
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, mdRun{s: cur.String(), bold: bold, italic: italic})
			cur.Reset()
		}
	}
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if (r == '*' || r == '_') && i+1 < len(rs) && rs[i+1] == r {
			flush()
			bold = !bold
			i++
			continue
		}
		if r == '*' || r == '_' {
			// 单个 _ 夹在字母数字中间时（snake_case）不算强调
			if r == '_' && i > 0 && i+1 < len(rs) && isWordRune(rs[i-1]) && isWordRune(rs[i+1]) {
				cur.WriteRune(r)
				continue
			}
			flush()
			italic = !italic
			continue
		}
		cur.WriteRune(r)
	}
	flush()
	return out
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// mdBlock 是排好行的 Markdown 文字。
type mdBlock struct {
	lines  [][]mdRun
	widths []float64
	w, h   float64
	size   float64
}

func mdFont(r mdRun, size float64) scene.Font { return scene.Font{Size: size, Bold: r.bold} }

// layoutMD 按 maxW 折行（maxW <= 0 不折）。
func (c *ctx) layoutMD(text string, size, maxW float64) *mdBlock {
	m := c.th.M
	blk := &mdBlock{size: size}
	type tok struct {
		r     mdRun
		space bool
	}
	for _, para := range strings.Split(text, "\n") {
		runs := parseMD(para)
		// 拆成词：空白、拉丁词、单个宽字符
		var toks []tok
		for _, r := range runs {
			s := r.s
			for len(s) > 0 {
				ch, n := utf8.DecodeRuneInString(s)
				switch {
				case ch == ' ' || ch == '\t':
					toks = append(toks, tok{mdRun{" ", r.bold, r.italic}, true})
					s = s[n:]
				case scene.IsWide(ch):
					toks = append(toks, tok{mdRun{s[:n], r.bold, r.italic}, false})
					s = s[n:]
				default:
					e := 0
					for e < len(s) {
						c2, n2 := utf8.DecodeRuneInString(s[e:])
						if c2 == ' ' || c2 == '\t' || scene.IsWide(c2) {
							break
						}
						e += n2
					}
					toks = append(toks, tok{mdRun{s[:e], r.bold, r.italic}, false})
					s = s[e:]
				}
			}
		}
		var line []mdRun
		lw := 0.0
		push := func() {
			// 去掉行尾空白
			for len(line) > 0 && strings.TrimSpace(line[len(line)-1].s) == "" {
				lw -= m.Width(line[len(line)-1].s, mdFont(line[len(line)-1], size))
				line = line[:len(line)-1]
			}
			blk.lines = append(blk.lines, mergeRuns(line))
			blk.widths = append(blk.widths, math.Max(lw, 0))
			line, lw = nil, 0
		}
		for _, t := range toks {
			w := m.Width(t.r.s, mdFont(t.r, size))
			if t.space && len(line) == 0 {
				continue
			}
			if maxW > 0 && lw+w > maxW && len(line) > 0 && !t.space {
				push()
			}
			line = append(line, t.r)
			lw += w
		}
		push()
	}
	for _, w := range blk.widths {
		blk.w = math.Max(blk.w, w)
	}
	blk.h = float64(float64(len(blk.lines)) * m.LineH(size))
	return blk
}

// mergeRuns 合并样式相同的相邻片段。
func mergeRuns(rs []mdRun) []mdRun {
	var out []mdRun
	for _, r := range rs {
		if n := len(out); n > 0 && out[n-1].bold == r.bold && out[n-1].italic == r.italic {
			out[n-1].s += r.s
			continue
		}
		out = append(out, r)
	}
	return out
}

// plain 去掉样式的纯文本（每行一行）。
func (blk *mdBlock) plain() string {
	var ls []string
	for _, l := range blk.lines {
		var b strings.Builder
		for _, r := range l {
			b.WriteString(r.s)
		}
		ls = append(ls, b.String())
	}
	return strings.Join(ls, "\n")
}

// draw 以 (cx, cy) 为中心画出各行（每行居中）。
func (c *ctx) drawMD(b *scene.Scene, blk *mdBlock, cx, cy float64, color string) {
	m := c.th.M
	lh := m.LineH(blk.size)
	y := cy - blk.h/2 + lh/2
	for i, line := range blk.lines {
		x := cx - blk.widths[i]/2
		for _, r := range line {
			t := &scene.Text{X: x, Y: y, S: r.s, Size: blk.size, Color: color, Baseline: "middle", Italic: r.italic}
			if r.bold {
				t.Weight = 700
			}
			b.Add(t)
			x += m.Width(r.s, mdFont(r, blk.size))
		}
		y += lh
	}
}

// isMD 标签里是否真有强调标记（没有的话按普通文字处理，结果与原来一致）。
func isMD(s string) bool { return strings.ContainsAny(s, "*_") }
