// Package pinyin 给快速切换（desktop.md §13.5）提供汉字的拼音首字母与模糊匹配。
//
// 首字母用 GB2312 一级汉字（3755 个常用字）按拼音排序的编码区间换算，不需要内嵌拼音表；
// 二级汉字与生僻字没有首字母（只能按原字匹配）。多音字取 GB2312 排序所在的读音。
package pinyin

import (
	"strings"
	"unicode"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// GB2312 一级汉字按拼音排序：每个首字母的起始编码。
var bounds = []struct {
	code   int
	letter byte
}{
	{0xB0A1, 'a'}, {0xB0C5, 'b'}, {0xB2C1, 'c'}, {0xB4EE, 'd'}, {0xB6EA, 'e'}, {0xB7A2, 'f'}, {0xB8C1, 'g'}, {0xB9FE, 'h'},
	{0xBBF7, 'j'}, {0xBFA6, 'k'}, {0xC0AC, 'l'}, {0xC2E8, 'm'}, {0xC4C3, 'n'}, {0xC5B6, 'o'}, {0xC5BE, 'p'}, {0xC6DA, 'q'},
	{0xC8BB, 'r'}, {0xC8F6, 's'}, {0xCBFA, 't'}, {0xCDDA, 'w'}, {0xCEF4, 'x'}, {0xD1B9, 'y'}, {0xD4D1, 'z'},
}

const level1End = 0xD7F9

var enc = simplifiedchinese.GBK.NewEncoder()

// Initial 返回一个汉字的拼音首字母（小写）；不是一级汉字返回 0。
func Initial(r rune) byte {
	if r < 0x4E00 || r > 0x9FFF {
		return 0
	}
	b, err := enc.Bytes([]byte(string(r)))
	if err != nil || len(b) != 2 {
		return 0
	}
	code := int(b[0])<<8 | int(b[1])
	if code < bounds[0].code || code > level1End {
		return 0
	}
	var letter byte
	for _, bd := range bounds {
		if code >= bd.code {
			letter = bd.letter
		} else {
			break
		}
	}
	return letter
}

// Initials 把文字转成首字母串：汉字取拼音首字母，字母数字转小写保留，其余去掉。
func Initials(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(unicode.ToLower(r))
		default:
			if c := Initial(r); c != 0 {
				b.WriteByte(c)
			} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
				b.WriteRune(unicode.ToLower(r))
			}
		}
	}
	return b.String()
}

// Score 模糊匹配打分（越大越好，0 表示不匹配）：完全相等 > 前缀 > 连续子串 > 按顺序出现（子序列，间隔越少越好）。
// 比较前都转小写并去掉空白。
func Score(text, query string) int {
	t := squash(text)
	q := squash(query)
	if q == "" || t == "" {
		return 0
	}
	switch {
	case t == q:
		return 1000
	case strings.HasPrefix(t, q):
		return 800 - min(len([]rune(t))-len([]rune(q)), 100)
	case strings.Contains(t, q):
		return 600 - min(strings.Index(t, q), 100)
	}
	tr, qr := []rune(t), []rune(q)
	j, gaps, last := 0, 0, -1
	for i := 0; i < len(tr) && j < len(qr); i++ {
		if tr[i] == qr[j] {
			if last >= 0 && i != last+1 {
				gaps++
			}
			last = i
			j++
		}
	}
	if j < len(qr) {
		return 0
	}
	s := 400 - gaps*20 - min(len(tr)-len(qr), 100)
	if s < 1 {
		s = 1
	}
	return s
}

func squash(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
