package whiteboard

import (
	"math"
	"strings"
	"unicode"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// 本文件是编辑时的文字测量与折行（Excalidraw 用浏览器量真实字体；核心没有字体，按内置度量估算）：
// 无衬线按 Helvetica 字宽，手写体（Excalifont / Virgil）西文按 Helvetica 的 1.1 倍，等宽按 0.6 em，中日韩全宽字一律 1 em。

var defMetrics = scene.DefaultMetrics()

func runeWidth(r rune, size float64, family int) float64 {
	if scene.IsWide(r) {
		return size
	}
	switch fontKind(family) {
	case "mono":
		return float64(0.6 * size)
	case "hand":
		return float64(defMetrics.Width(string(r), scene.Font{Size: size}) * 1.1)
	}
	return defMetrics.Width(string(r), scene.Font{Size: size})
}

func lineWidth(s string, size float64, family int) float64 {
	w := 0.0
	for _, r := range s {
		w += runeWidth(r, size, family)
	}
	return w
}

// measureText 返回文字的宽高（与 Excalidraw 的 measureText 相同：高 = 行数 × 字号 × 行高）。
func measureText(text string, size float64, family int, lh float64) (float64, float64) {
	lines := strings.Split(normText(text), "\n")
	w := 0.0
	for _, l := range lines {
		w = math.Max(w, lineWidth(l, size, family))
	}
	return math.Ceil(float64(w*100)) / 100, float64(float64(float64(len(lines))*size) * lh)
}

// wrapText 按最大宽度折行：西文按词（空格处断），中日韩字逐字可断，单个词超宽时按字断。
func wrapText(text string, size float64, family int, maxW float64) string {
	if !(maxW > 0) {
		return text
	}
	var out []string
	for _, line := range strings.Split(normText(text), "\n") {
		out = append(out, wrapLine(line, size, family, maxW)...)
	}
	return strings.Join(out, "\n")
}

func wrapLine(line string, size float64, family int, maxW float64) []string {
	if lineWidth(line, size, family) <= maxW {
		return []string{line}
	}
	// 切成词：连续的非空白西文为一个词，空白单独成词，全宽字单独成词
	var tokens []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, string(cur))
			cur = nil
		}
	}
	for _, r := range line {
		switch {
		case unicode.IsSpace(r):
			flush()
			tokens = append(tokens, string(r))
		case scene.IsWide(r):
			flush()
			tokens = append(tokens, string(r))
		default:
			cur = append(cur, r)
		}
	}
	flush()
	var lines []string
	var b strings.Builder
	w := 0.0
	push := func() {
		lines = append(lines, strings.TrimRight(b.String(), " "))
		b.Reset()
		w = 0
	}
	for _, tok := range tokens {
		tw := lineWidth(tok, size, family)
		if w+tw <= maxW || (b.Len() == 0 && tw <= maxW) {
			if b.Len() == 0 && strings.TrimSpace(tok) == "" && len(lines) > 0 {
				continue // 新行开头的空格丢掉
			}
			b.WriteString(tok)
			w += tw
			continue
		}
		if strings.TrimSpace(tok) == "" {
			push()
			continue
		}
		if b.Len() > 0 {
			push()
		}
		if tw <= maxW {
			b.WriteString(tok)
			w = tw
			continue
		}
		// 单个词超宽：按字断
		for _, r := range tok {
			rw := runeWidth(r, size, family)
			if w+rw > maxW && b.Len() > 0 {
				push()
			}
			b.WriteRune(r)
			w += rw
		}
	}
	if b.Len() > 0 || len(lines) == 0 {
		push()
	}
	return lines
}
