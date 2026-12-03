// Package daily 实现日记与模板（docs/desktop.md §13.6）：moment 风格的日期格式化 / 解析、
// 「打开今天的日记」（不存在则按模板建）、上一篇 / 下一篇、模板列表与插入模板（替换 {{title}} 等占位符）。
package daily

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	monthsZh    = []string{"一月", "二月", "三月", "四月", "五月", "六月", "七月", "八月", "九月", "十月", "十一月", "十二月"}
	weekdaysZh  = []string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}
	weekShortZh = []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
	weekMinZh   = []string{"日", "一", "二", "三", "四", "五", "六"}
)

// tokens 按长度从长到短排，保证 YYYY 先于 YY、MMMM 先于 MMM。
var tokens = []string{"YYYY", "MMMM", "dddd", "MMM", "ddd", "DDDD", "YY", "MM", "DD", "Do", "dd", "HH", "hh", "kk", "mm", "ss", "ww", "WW",
	"gggg", "GGGG", "ZZ", "SSS", "Q", "M", "D", "d", "E", "e", "H", "h", "k", "m", "s", "w", "W", "A", "a", "Z", "X", "x"}

// Format 按 moment.js 的格式串格式化（Obsidian 日记、模板用的写法）；[文字] 原样输出。locale 为 "en" 时月份、星期用英文。
func Format(t time.Time, layout, locale string) string {
	en := strings.HasPrefix(locale, "en")
	var b strings.Builder
	for i := 0; i < len(layout); {
		if layout[i] == '[' {
			if j := strings.IndexByte(layout[i:], ']'); j > 0 {
				b.WriteString(layout[i+1 : i+j])
				i += j + 1
				continue
			}
		}
		tok := ""
		for _, tk := range tokens {
			if strings.HasPrefix(layout[i:], tk) {
				tok = tk
				break
			}
		}
		if tok == "" {
			b.WriteByte(layout[i])
			i++
			continue
		}
		b.WriteString(formatToken(t, tok, en))
		i += len(tok)
	}
	return b.String()
}

func pad(n, w int) string { return fmt.Sprintf("%0*d", w, n) }

func formatToken(t time.Time, tok string, en bool) string {
	_, isoWeek := t.ISOWeek()
	isoYear, _ := t.ISOWeek()
	wd := int(t.Weekday())
	switch tok {
	case "YYYY", "gggg", "GGGG":
		if tok == "GGGG" {
			return pad(isoYear, 4)
		}
		return pad(t.Year(), 4)
	case "YY":
		return pad(t.Year()%100, 2)
	case "Q":
		return strconv.Itoa((int(t.Month())-1)/3 + 1)
	case "M":
		return strconv.Itoa(int(t.Month()))
	case "MM":
		return pad(int(t.Month()), 2)
	case "MMM":
		if en {
			return t.Month().String()[:3]
		}
		return strconv.Itoa(int(t.Month())) + "月"
	case "MMMM":
		if en {
			return t.Month().String()
		}
		return monthsZh[t.Month()-1]
	case "D":
		return strconv.Itoa(t.Day())
	case "DD":
		return pad(t.Day(), 2)
	case "DDDD":
		return pad(t.YearDay(), 3)
	case "Do":
		if en {
			return ordinal(t.Day())
		}
		return strconv.Itoa(t.Day()) + "日"
	case "d":
		return strconv.Itoa(wd)
	case "dd":
		if en {
			return t.Weekday().String()[:2]
		}
		return weekMinZh[wd]
	case "ddd":
		if en {
			return t.Weekday().String()[:3]
		}
		return weekShortZh[wd]
	case "dddd":
		if en {
			return t.Weekday().String()
		}
		return weekdaysZh[wd]
	case "E":
		if wd == 0 {
			return "7"
		}
		return strconv.Itoa(wd)
	case "e":
		return strconv.Itoa(wd)
	case "w", "W":
		return strconv.Itoa(isoWeek)
	case "ww", "WW":
		return pad(isoWeek, 2)
	case "H":
		return strconv.Itoa(t.Hour())
	case "HH":
		return pad(t.Hour(), 2)
	case "h", "hh":
		h := t.Hour() % 12
		if h == 0 {
			h = 12
		}
		if tok == "hh" {
			return pad(h, 2)
		}
		return strconv.Itoa(h)
	case "k", "kk":
		h := t.Hour()
		if h == 0 {
			h = 24
		}
		if tok == "kk" {
			return pad(h, 2)
		}
		return strconv.Itoa(h)
	case "m":
		return strconv.Itoa(t.Minute())
	case "mm":
		return pad(t.Minute(), 2)
	case "s":
		return strconv.Itoa(t.Second())
	case "ss":
		return pad(t.Second(), 2)
	case "SSS":
		return pad(t.Nanosecond()/1e6, 3)
	case "A", "a":
		if en {
			if t.Hour() < 12 {
				return map[string]string{"A": "AM", "a": "am"}[tok]
			}
			return map[string]string{"A": "PM", "a": "pm"}[tok]
		}
		if t.Hour() < 12 {
			return "上午"
		}
		return "下午"
	case "Z", "ZZ":
		s := t.Format("-07:00")
		if tok == "ZZ" {
			s = t.Format("-0700")
		}
		return s
	case "X":
		return strconv.FormatInt(t.Unix(), 10)
	case "x":
		return strconv.FormatInt(t.UnixMilli(), 10)
	}
	return tok
}

func ordinal(n int) string {
	suf := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suf = "st"
	case n%10 == 2:
		suf = "nd"
	case n%10 == 3:
		suf = "rd"
	}
	return strconv.Itoa(n) + suf
}

// Parse 按格式串从标题里读出日期（只认年月日，用于找上一篇 / 下一篇日记）。格式里没有年月日或对不上时 ok 为假。
func Parse(s, layout string, loc *time.Location) (time.Time, bool) {
	var re strings.Builder
	re.WriteString("^")
	var fields []string
	for i := 0; i < len(layout); {
		if layout[i] == '[' {
			if j := strings.IndexByte(layout[i:], ']'); j > 0 {
				re.WriteString(regexp.QuoteMeta(layout[i+1 : i+j]))
				i += j + 1
				continue
			}
		}
		tok := ""
		for _, tk := range tokens {
			if strings.HasPrefix(layout[i:], tk) {
				tok = tk
				break
			}
		}
		if tok == "" {
			re.WriteString(regexp.QuoteMeta(layout[i : i+1]))
			i++
			continue
		}
		switch tok {
		case "YYYY":
			re.WriteString(`(\d{4})`)
			fields = append(fields, "Y")
		case "YY":
			re.WriteString(`(\d{2})`)
			fields = append(fields, "y")
		case "MM", "DD":
			re.WriteString(`(\d{2})`)
			fields = append(fields, tok[:1])
		case "M", "D":
			re.WriteString(`(\d{1,2})`)
			fields = append(fields, tok)
		case "Do":
			re.WriteString(`(\d{1,2})(?:日|st|nd|rd|th)`)
			fields = append(fields, "D")
		default:
			re.WriteString(`.+?`)
		}
		i += len(tok)
	}
	re.WriteString("$")
	rx, err := regexp.Compile(re.String())
	if err != nil {
		return time.Time{}, false
	}
	m := rx.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	y, mo, d := -1, -1, -1
	for i, f := range fields {
		n, _ := strconv.Atoi(m[i+1])
		switch f {
		case "Y":
			y = n
		case "y":
			y = 2000 + n
		case "M":
			mo = n
		case "D":
			d = n
		}
	}
	if y < 0 || mo < 1 || mo > 12 || d < 1 || d > 31 {
		return time.Time{}, false
	}
	return time.Date(y, time.Month(mo), d, 0, 0, 0, 0, loc), true
}
