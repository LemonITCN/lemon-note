package editcore

import (
	"unicode"
	"unicode/utf8"
)

// 偏移单位（§11）：界面、选区、presence 一律用 UTF-16；Rust（GTK4 端）的字符串按 UTF-8 字节索引，
// GtkTextIter 按码点（字符）计数，所以这里提供三种单位的互换。超出范围的偏移截到文本长度；落在代理对
// 中间（UTF-16）或多字节字符中间（UTF-8）的偏移向前取整到字符开头。

// Unit 是偏移单位。
type Unit string

const (
	UnitUTF16     Unit = "utf16"
	UnitCodepoint Unit = "cp"
	UnitUTF8      Unit = "utf8"
)

func utf16Len(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

// UTF16Len 返回字符串的 UTF-16 长度。
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16Len(r)
	}
	return n
}

// ConvertOffsets 把 s 里的一组偏移从 from 单位换算成 to 单位。
func ConvertOffsets(s string, from, to Unit, offs []int) []int {
	// 逐字符建立三种单位的累计表（只在需要时扫描一遍）。
	type pos struct{ u16, cp, u8 int }
	table := make([]pos, 0, len(s)+1)
	var p pos
	for i, r := range s {
		_ = i
		table = append(table, p)
		p.u16 += utf16Len(r)
		p.cp++
		p.u8 += utf8.RuneLen(r)
	}
	table = append(table, p)
	get := func(q pos, u Unit) int {
		switch u {
		case UnitCodepoint:
			return q.cp
		case UnitUTF8:
			return q.u8
		}
		return q.u16
	}
	out := make([]int, len(offs))
	for k, o := range offs {
		if o <= 0 {
			out[k] = 0
			continue
		}
		// 二分找最后一个 get(table[i], from) <= o 的字符边界
		lo, hi := 0, len(table)-1
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if get(table[mid], from) <= o {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		out[k] = get(table[lo], to)
	}
	return out
}

// UTF16ToCodepoint 把 UTF-16 偏移换成码点偏移。
func UTF16ToCodepoint(s string, off int) int {
	return ConvertOffsets(s, UnitUTF16, UnitCodepoint, []int{off})[0]
}

// CodepointToUTF16 把码点偏移换成 UTF-16 偏移。
func CodepointToUTF16(s string, off int) int {
	return ConvertOffsets(s, UnitCodepoint, UnitUTF16, []int{off})[0]
}

// UTF16ToByte 把 UTF-16 偏移换成 UTF-8 字节偏移。
func UTF16ToByte(s string, off int) int {
	return ConvertOffsets(s, UnitUTF16, UnitUTF8, []int{off})[0]
}

// ByteToUTF16 把 UTF-8 字节偏移换成 UTF-16 偏移。
func ByteToUTF16(s string, off int) int {
	return ConvertOffsets(s, UnitUTF8, UnitUTF16, []int{off})[0]
}

// ---------- 字形簇（退格 / 删除一次删一个用户可见字符） ----------

func isExtend(r rune) bool {
	switch {
	case r == 0x200D: // ZWJ 由 clusterBefore 单独处理
		return false
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF: // 变体选择符
		return true
	case r >= 0x1F3FB && r <= 0x1F3FF: // 肤色
		return true
	case r >= 0xE0020 && r <= 0xE007F: // 标签字符（旗帜子区域）
		return true
	case r == 0x20E3: // 键帽
		return true
	}
	return unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Mc, r)
}

func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// clusterBefore 返回 cells[:i] 最后一个字形簇的起点（近似 UAX #29：组合符、变体选择符、肤色、ZWJ 连接、
// 旗帜对）。原子与哨兵自成一簇。
func clusterBefore(cs []cell, i int) int {
	if i <= 0 {
		return 0
	}
	j := i - 1
	if cs[j].node != nil {
		return j
	}
	for {
		for j > 0 && cs[j].node == nil && isExtend(cs[j].r) && cs[j-1].node == nil {
			j--
		}
		if j >= 2 && cs[j-1].node == nil && cs[j-1].r == 0x200D && cs[j-2].node == nil {
			j -= 2
			continue
		}
		break
	}
	if isRegionalIndicator(cs[j].r) {
		// 前面连续的旗帜字符个数为奇数时，与前一个配对
		k := j
		for k > 0 && cs[k-1].node == nil && isRegionalIndicator(cs[k-1].r) {
			k--
		}
		if (j-k)%2 == 1 {
			j--
		}
	}
	return j
}

// clusterAfter 返回 cells[i:] 第一个字形簇的终点（不含）。
func clusterAfter(cs []cell, i int) int {
	if i >= len(cs) {
		return len(cs)
	}
	if cs[i].node != nil {
		return i + 1
	}
	j := i + 1
	if isRegionalIndicator(cs[i].r) && j < len(cs) && cs[j].node == nil && isRegionalIndicator(cs[j].r) {
		j++
	}
	for j < len(cs) && cs[j].node == nil {
		if isExtend(cs[j].r) {
			j++
			continue
		}
		if cs[j].r == 0x200D && j+1 < len(cs) && cs[j+1].node == nil {
			j += 2
			continue
		}
		break
	}
	return j
}
