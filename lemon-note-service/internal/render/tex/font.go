package tex

import (
	"bytes"
	"compress/flate"
	_ "embed"
	"encoding/binary"
	"io"
	"strconv"
	"sync"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

//go:generate go run gen.go

//go:embed glyphs.bin
var glyphsBin []byte

// metricRow 是一条字形度量（生成数据的行格式）。
type metricRow struct {
	font                             uint8
	cp                               int32
	depth, height, italic, skew, wid float64
}

// advanceRow 是一条前进宽度（生成数据的行格式）。
type advanceRow struct {
	font uint8
	cp   int32
	adv  float64
}

// symbolRow 是符号表的一行（生成数据的行格式）。
type symbolRow struct {
	mode                       uint8
	name, font, group, replace string
}

// charMetrics 是字形度量（em）。
type charMetrics struct {
	depth, height, italic, skew, width float64
}

// symInfo 是符号表的一项。
type symInfo struct {
	font    string // main | ams
	group   string // mathord / textord / bin / rel / open / close / punct / inner / op-token / accent-token / spacing
	replace string
}

type fontData struct {
	metrics map[string]map[rune]charMetrics // 字体名 → 码点 → 度量
	symbols [2]map[string]symInfo           // 0 数学 1 文本
	glyphs  map[string][]scene.Seg          // "字体:十六进制码点" → 轮廓
	paths   map[string][]scene.Seg          // 已解析的静态 SVG 路径
	advance map[string]map[rune]float64     // 字体文件的前进宽度与度量表不同的字形
}

var (
	dataOnce sync.Once
	data     *fontData
)

// fd 返回全局字体数据（只解码一次）。
func fd() *fontData {
	dataOnce.Do(func() {
		d := &fontData{metrics: map[string]map[rune]charMetrics{}, glyphs: map[string][]scene.Seg{}, paths: map[string][]scene.Seg{}}
		for _, r := range metricRows {
			name := fontNames[r.font]
			m := d.metrics[name]
			if m == nil {
				m = map[rune]charMetrics{}
				d.metrics[name] = m
			}
			m[rune(r.cp)] = charMetrics{r.depth, r.height, r.italic, r.skew, r.wid}
		}
		d.advance = map[string]map[rune]float64{}
		for _, r := range advanceRows {
			name := fontNames[r.font]
			if d.advance[name] == nil {
				d.advance[name] = map[rune]float64{}
			}
			d.advance[name][rune(r.cp)] = r.adv
		}
		d.symbols[0] = map[string]symInfo{}
		d.symbols[1] = map[string]symInfo{}
		for _, s := range symbolRows {
			d.symbols[s.mode][s.name] = symInfo{s.font, s.group, s.replace}
		}
		decodeGlyphs(d)
		for name, p := range svgPaths {
			d.paths[name] = parseSVGPath(p)
		}
		data = d
	})
	return data
}

// glyphName 是 Scene 里的字形名：「字体:十六进制码点」。
func glyphName(font string, cp rune) string {
	return font + ":" + strconv.FormatInt(int64(cp), 16)
}

func decodeGlyphs(d *fontData) {
	r := flate.NewReader(bytes.NewReader(glyphsBin))
	raw, err := io.ReadAll(r)
	if err != nil {
		return
	}
	br := bytes.NewReader(raw)
	nf, err := binary.ReadUvarint(br)
	if err != nil {
		return
	}
	for fi := 0; fi < int(nf) && fi < len(fontNames); fi++ {
		name := fontNames[fi]
		ng, _ := binary.ReadUvarint(br)
		cp := 0
		for g := 0; g < int(ng); g++ {
			dcp, _ := binary.ReadUvarint(br)
			cp += int(dcp)
			nc, _ := binary.ReadUvarint(br)
			var segs []scene.Seg
			var px, py int64
			for c := 0; c < int(nc); c++ {
				op, err := br.ReadByte()
				if err != nil {
					return
				}
				var s scene.Seg
				n := 0
				switch op {
				case 0:
					s.Op, n = 'M', 1
				case 1:
					s.Op, n = 'L', 1
				case 2:
					s.Op, n = 'Q', 2
				case 3:
					s.Op, n = 'C', 3
				default:
					s.Op = 'Z'
				}
				for i := 0; i < n; i++ {
					dx, _ := binary.ReadVarint(br)
					dy, _ := binary.ReadVarint(br)
					px += dx
					py += dy
					s.V[2*i] = float64(px) / 2
					s.V[2*i+1] = float64(py) / 2
				}
				segs = append(segs, s)
			}
			if len(segs) > 0 {
				d.glyphs[glyphName(name, rune(cp))] = segs
			}
		}
	}
}

// extraCharacterMap 与 KaTeX fontMetrics.ts 一致：没有度量的字母借用形近字母的度量。
var extraCharacterMap = map[rune]rune{
	'Å': 'A', 'Ð': 'D', 'Þ': 'o', 'å': 'a', 'ð': 'd', 'þ': 'o',
	'А': 'A', 'Б': 'B', 'В': 'B', 'Г': 'F', 'Д': 'A', 'Е': 'E', 'Ж': 'K', 'З': '3', 'И': 'N', 'Й': 'N', 'К': 'K', 'Л': 'N',
	'М': 'M', 'Н': 'H', 'О': 'O', 'П': 'N', 'Р': 'P', 'С': 'C', 'Т': 'T', 'У': 'y', 'Ф': 'O', 'Х': 'X', 'Ц': 'U', 'Ч': 'h',
	'Ш': 'W', 'Щ': 'W', 'Ъ': 'B', 'Ы': 'X', 'Ь': 'B', 'Э': '3', 'Ю': 'X', 'Я': 'R',
	'а': 'a', 'б': 'b', 'в': 'a', 'г': 'r', 'д': 'y', 'е': 'e', 'ж': 'm', 'з': 'e', 'и': 'n', 'й': 'n', 'к': 'n', 'л': 'n',
	'м': 'm', 'н': 'n', 'о': 'o', 'п': 'n', 'р': 'p', 'с': 'c', 'т': 'o', 'у': 'y', 'ф': 'b', 'х': 'x', 'ц': 'n', 'ч': 'n',
	'ш': 'w', 'щ': 'w', 'ъ': 'a', 'ы': 'm', 'ь': 'a', 'э': 'e', 'ю': 'm', 'я': 'r',
}

// firstRune 返回字符串的第一个字符（空串返回 0）。
func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

// getCharacterMetrics 与 KaTeX 同名函数一致：先查本字，再查形近字，文本模式下支持的文字借用 M 的度量。
func getCharacterMetrics(ch string, font string, mode int) (charMetrics, bool) {
	fm := fd().metrics[font]
	if fm == nil {
		return charMetrics{}, false
	}
	c := firstRune(ch)
	m, ok := fm[c]
	if !ok {
		if alt, ok2 := extraCharacterMap[c]; ok2 {
			m, ok = fm[alt]
		}
	}
	if !ok && mode == modeText && supportedCodepoint(c) {
		m, ok = fm['M']
	}
	return m, ok
}

// advanceOf 返回字形在字体文件里的前进宽度（em）：浏览器按它摆字，与度量表不同时以它为准。
func advanceOf(font string, c rune, m charMetrics) float64 {
	if a, ok := fd().advance[font][c]; ok {
		return a
	}
	return m.width
}

// hasGlyph 报告字体里是否真有这个字（借用度量的不算）。
func hasGlyph(font string, c rune) bool {
	_, ok := fd().metrics[font][c]
	return ok
}

// supportedCodepoint 与 KaTeX unicodeScripts.ts 一致：拉丁、西里尔、亚美尼亚、婆罗米系、泰文、格鲁吉亚、中日韩、韩文。
func supportedCodepoint(c rune) bool {
	for _, r := range scriptRanges {
		if c >= r[0] && c <= r[1] {
			return true
		}
	}
	return false
}

var scriptRanges = [][2]rune{
	{0x0100, 0x024f}, {0x0300, 0x036f}, // 拉丁扩展、组合附加符号
	{0x0400, 0x04ff},                   // 西里尔
	{0x0530, 0x058F},                   // 亚美尼亚
	{0x0900, 0x109f},                   // 婆罗米系
	{0x10A0, 0x10FF},                   // 格鲁吉亚
	{0x3000, 0x30FF}, {0x4E00, 0x9FAF}, {0xFF00, 0xFF60}, // 中日
	{0xAC00, 0xD7AF}, // 韩文
}
