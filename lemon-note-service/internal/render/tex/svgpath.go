package tex

import (
	"strconv"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/scene"
)

// parseSVGPath 把 SVG 路径文本（KaTeX 的 svgGeometry 用到 M L H V C S Q T Z 及其小写形式）转成绝对坐标的 M/L/Q/C/Z。
// 与浏览器一样，遇到错误就停在出错的地方，前面已解析的部分照常保留。
func parseSVGPath(s string) []scene.Seg {
	p := &pathScanner{s: s}
	var out []scene.Seg
	var cx, cy, sx, sy float64 // 当前点、子路径起点
	var lcx, lcy float64       // 上一条曲线的控制点（S / T 用）
	var lastOp byte
	cmd := byte(0)
	for {
		p.skipSep()
		if p.i >= len(p.s) {
			break
		}
		c := p.s[p.i]
		if isPathCmd(c) {
			cmd = c
			p.i++
		} else if cmd == 0 {
			break
		} else if cmd == 'M' {
			cmd = 'L' // M 后面的隐式坐标按 L
		} else if cmd == 'm' {
			cmd = 'l'
		} else if cmd == 'Z' || cmd == 'z' {
			break
		}
		rel := cmd >= 'a'
		up := cmd &^ 0x20
		var v [6]float64
		n := pathArgs(up)
		ok := true
		for k := 0; k < n; k++ {
			f, good := p.num()
			if !good {
				ok = false
				break
			}
			v[k] = f
		}
		if !ok {
			break
		}
		switch up {
		case 'M':
			if rel {
				v[0] += cx
				v[1] += cy
			}
			cx, cy, sx, sy = v[0], v[1], v[0], v[1]
			out = append(out, scene.Seg{Op: 'M', V: [6]float64{cx, cy}})
		case 'L', 'H', 'V':
			x, y := cx, cy
			switch up {
			case 'L':
				x, y = v[0], v[1]
				if rel {
					x += cx
					y += cy
				}
			case 'H':
				x = v[0]
				if rel {
					x += cx
				}
			case 'V':
				y = v[0]
				if rel {
					y += cy
				}
			}
			cx, cy = x, y
			out = append(out, scene.Seg{Op: 'L', V: [6]float64{cx, cy}})
		case 'C', 'S':
			var x1, y1, x2, y2, x, y float64
			if up == 'C' {
				x1, y1, x2, y2, x, y = v[0], v[1], v[2], v[3], v[4], v[5]
				if rel {
					x1, y1, x2, y2, x, y = x1+cx, y1+cy, x2+cx, y2+cy, x+cx, y+cy
				}
			} else {
				x2, y2, x, y = v[0], v[1], v[2], v[3]
				if rel {
					x2, y2, x, y = x2+cx, y2+cy, x+cx, y+cy
				}
				x1, y1 = cx, cy
				if lastOp == 'C' || lastOp == 'S' {
					x1, y1 = float64(2*cx)-lcx, float64(2*cy)-lcy
				}
			}
			out = append(out, scene.Seg{Op: 'C', V: [6]float64{x1, y1, x2, y2, x, y}})
			lcx, lcy = x2, y2
			cx, cy = x, y
		case 'Q', 'T':
			var x1, y1, x, y float64
			if up == 'Q' {
				x1, y1, x, y = v[0], v[1], v[2], v[3]
				if rel {
					x1, y1, x, y = x1+cx, y1+cy, x+cx, y+cy
				}
			} else {
				x, y = v[0], v[1]
				if rel {
					x, y = x+cx, y+cy
				}
				x1, y1 = cx, cy
				if lastOp == 'Q' || lastOp == 'T' {
					x1, y1 = float64(2*cx)-lcx, float64(2*cy)-lcy
				}
			}
			out = append(out, scene.Seg{Op: 'Q', V: [6]float64{x1, y1, x, y}})
			lcx, lcy = x1, y1
			cx, cy = x, y
		case 'Z':
			out = append(out, scene.Seg{Op: 'Z'})
			cx, cy = sx, sy
		}
		lastOp = up
	}
	return out
}

func pathArgs(up byte) int {
	switch up {
	case 'M', 'L', 'T':
		return 2
	case 'H', 'V':
		return 1
	case 'C':
		return 6
	case 'S', 'Q':
		return 4
	}
	return 0
}

func isPathCmd(c byte) bool {
	return strings.IndexByte("MmLlHhVvCcSsQqTtZz", c) >= 0
}

type pathScanner struct {
	s string
	i int
}

func (p *pathScanner) skipSep() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\n', '\t', '\r', ',':
			p.i++
		default:
			return
		}
	}
}

// num 读一个数（"-.5"、"1.2.3" 这种紧挨着写的也能拆开）。
func (p *pathScanner) num() (float64, bool) {
	p.skipSep()
	start := p.i
	if p.i < len(p.s) && (p.s[p.i] == '-' || p.s[p.i] == '+') {
		p.i++
	}
	digits, dot := 0, false
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c >= '0' && c <= '9' {
			digits++
			p.i++
		} else if c == '.' && !dot {
			dot = true
			p.i++
		} else {
			break
		}
	}
	if digits == 0 {
		p.i = start
		return 0, false
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		j := p.i + 1
		if j < len(p.s) && (p.s[j] == '-' || p.s[j] == '+') {
			j++
		}
		if j < len(p.s) && p.s[j] >= '0' && p.s[j] <= '9' {
			for j < len(p.s) && p.s[j] >= '0' && p.s[j] <= '9' {
				j++
			}
			p.i = j
		}
	}
	f, err := strconv.ParseFloat(p.s[start:p.i], 64)
	if err != nil {
		return 0, false
	}
	return f, true
}
