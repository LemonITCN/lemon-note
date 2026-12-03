package rough

import (
	"errors"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/render/fmath"
	"math"
	"strconv"
)

// 本文件对应 path-data-parser：SVG 路径解析（parsePath）、相对转绝对（absolutize）、
// 规整成只有 M / L / C / Z（normalize，含二次贝塞尔、平滑曲线与椭圆弧转三次贝塞尔）。

// Segment 是一段路径命令：Key 为命令字母，Data 为参数。
type Segment struct {
	Key  byte
	Data []float64
}

var paramCount = map[byte]int{
	'A': 7, 'a': 7, 'C': 6, 'c': 6, 'H': 1, 'h': 1, 'L': 2, 'l': 2, 'M': 2, 'm': 2,
	'Q': 4, 'q': 4, 'S': 4, 's': 4, 'T': 2, 't': 2, 'V': 1, 'v': 1, 'Z': 0, 'z': 0,
}

type pathToken struct {
	cmd  byte // 0 表示数
	num  float64
	text string
}

func isDigitByte(c byte) bool { return c >= '0' && c <= '9' }

// scanNumber 匹配 ^(([-+]?[0-9]+(\.[0-9]*)?|[-+]?\.[0-9]+)([eE][-+]?[0-9]+)?)，返回长度（0 表示不匹配）。
func scanNumber(d string) int {
	i := 0
	if i < len(d) && (d[i] == '-' || d[i] == '+') {
		i++
	}
	start := i
	for i < len(d) && isDigitByte(d[i]) {
		i++
	}
	if i > start {
		if i < len(d) && d[i] == '.' {
			i++
			for i < len(d) && isDigitByte(d[i]) {
				i++
			}
		}
	} else {
		if i < len(d) && d[i] == '.' && i+1 < len(d) && isDigitByte(d[i+1]) {
			i++
			for i < len(d) && isDigitByte(d[i]) {
				i++
			}
		} else {
			return 0
		}
	}
	if i < len(d) && (d[i] == 'e' || d[i] == 'E') {
		j := i + 1
		if j < len(d) && (d[j] == '-' || d[j] == '+') {
			j++
		}
		k := j
		for k < len(d) && isDigitByte(d[k]) {
			k++
		}
		if k > j {
			i = k
		}
	}
	return i
}

func tokenize(d string) []pathToken {
	var tokens []pathToken
	for d != "" {
		c := d[0]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ',':
			d = d[1:]
		case paramCount[c] > 0 || c == 'Z' || c == 'z':
			tokens = append(tokens, pathToken{cmd: c, text: string(c)})
			d = d[1:]
		default:
			n := scanNumber(d)
			if n == 0 {
				return nil
			}
			v, err := strconv.ParseFloat(d[:n], 64)
			if err != nil {
				return nil
			}
			tokens = append(tokens, pathToken{num: v})
			d = d[n:]
		}
	}
	return tokens
}

// ParsePath 解析 SVG 路径数据（与 path-data-parser 的 parsePath 相同：不以 M 开头时补 M0,0）。
func ParsePath(d string) ([]Segment, error) {
	return parsePath(d, true)
}

func parsePath(d string, retry bool) ([]Segment, error) {
	tokens := tokenize(d)
	var segs []Segment
	mode := byte(0)
	index := 0
	for index < len(tokens) {
		token := tokens[index]
		n := 0
		if mode == 0 {
			if token.cmd == 'M' || token.cmd == 'm' {
				index++
				n = paramCount[token.cmd]
				mode = token.cmd
			} else {
				if !retry {
					return nil, errors.New("路径数据必须以 M 开头")
				}
				return parsePath("M0,0"+d, false)
			}
		} else if token.cmd == 0 {
			n = paramCount[mode]
		} else {
			index++
			n = paramCount[token.cmd]
			mode = token.cmd
		}
		if index+n > len(tokens) {
			return nil, errors.New("路径数据不完整")
		}
		params := make([]float64, n)
		for i := 0; i < n; i++ {
			t := tokens[index+i]
			if t.cmd != 0 {
				return nil, errors.New("路径参数不是数：" + string(mode) + "," + t.text)
			}
			params[i] = t.num
		}
		segs = append(segs, Segment{Key: mode, Data: params})
		index += n
		if mode == 'M' {
			mode = 'L'
		}
		if mode == 'm' {
			mode = 'l'
		}
		if n == 0 && index < len(tokens) && tokens[index].cmd == 0 {
			// Z 后面直接跟数：原版会死循环，这里报错
			return nil, errors.New("路径数据格式不对")
		}
	}
	return segs, nil
}

// Absolutize 把相对命令转成绝对命令。
func Absolutize(segs []Segment) []Segment {
	var cx, cy, subx, suby float64
	out := make([]Segment, 0, len(segs))
	cp := func(d []float64) []float64 { return append([]float64(nil), d...) }
	for _, s := range segs {
		d := s.Data
		switch s.Key {
		case 'M':
			out = append(out, Segment{'M', cp(d)})
			cx, cy = d[0], d[1]
			subx, suby = d[0], d[1]
		case 'm':
			cx += d[0]
			cy += d[1]
			out = append(out, Segment{'M', []float64{cx, cy}})
			subx, suby = cx, cy
		case 'L':
			out = append(out, Segment{'L', cp(d)})
			cx, cy = d[0], d[1]
		case 'l':
			cx += d[0]
			cy += d[1]
			out = append(out, Segment{'L', []float64{cx, cy}})
		case 'C':
			out = append(out, Segment{'C', cp(d)})
			cx, cy = d[4], d[5]
		case 'c':
			nd := rel(d, cx, cy)
			out = append(out, Segment{'C', nd})
			cx, cy = nd[4], nd[5]
		case 'Q':
			out = append(out, Segment{'Q', cp(d)})
			cx, cy = d[2], d[3]
		case 'q':
			nd := rel(d, cx, cy)
			out = append(out, Segment{'Q', nd})
			cx, cy = nd[2], nd[3]
		case 'A':
			out = append(out, Segment{'A', cp(d)})
			cx, cy = d[5], d[6]
		case 'a':
			cx += d[5]
			cy += d[6]
			out = append(out, Segment{'A', []float64{d[0], d[1], d[2], d[3], d[4], cx, cy}})
		case 'H':
			out = append(out, Segment{'H', cp(d)})
			cx = d[0]
		case 'h':
			cx += d[0]
			out = append(out, Segment{'H', []float64{cx}})
		case 'V':
			out = append(out, Segment{'V', cp(d)})
			cy = d[0]
		case 'v':
			cy += d[0]
			out = append(out, Segment{'V', []float64{cy}})
		case 'S':
			out = append(out, Segment{'S', cp(d)})
			cx, cy = d[2], d[3]
		case 's':
			nd := rel(d, cx, cy)
			out = append(out, Segment{'S', nd})
			cx, cy = nd[2], nd[3]
		case 'T':
			out = append(out, Segment{'T', cp(d)})
			cx, cy = d[0], d[1]
		case 't':
			cx += d[0]
			cy += d[1]
			out = append(out, Segment{'T', []float64{cx, cy}})
		case 'Z', 'z':
			out = append(out, Segment{'Z', nil})
			cx, cy = subx, suby
		}
	}
	return out
}

func rel(d []float64, cx, cy float64) []float64 {
	nd := make([]float64, len(d))
	for i, v := range d {
		if i%2 == 1 {
			nd[i] = v + cy
		} else {
			nd[i] = v + cx
		}
	}
	return nd
}

// Normalize 把绝对命令规整成只有 M、L、C、Z。
func Normalize(segs []Segment) []Segment {
	var out []Segment
	var lastType byte
	var cx, cy, subx, suby, lcx, lcy float64
	for _, s := range segs {
		d := s.Data
		switch s.Key {
		case 'M':
			out = append(out, Segment{'M', append([]float64(nil), d...)})
			cx, cy = d[0], d[1]
			subx, suby = d[0], d[1]
		case 'C':
			out = append(out, Segment{'C', append([]float64(nil), d...)})
			cx, cy = d[4], d[5]
			lcx, lcy = d[2], d[3]
		case 'L':
			out = append(out, Segment{'L', append([]float64(nil), d...)})
			cx, cy = d[0], d[1]
		case 'H':
			cx = d[0]
			out = append(out, Segment{'L', []float64{cx, cy}})
		case 'V':
			cy = d[0]
			out = append(out, Segment{'L', []float64{cx, cy}})
		case 'S':
			var cx1, cy1 float64
			if lastType == 'C' || lastType == 'S' {
				cx1 = cx + (cx - lcx)
				cy1 = cy + (cy - lcy)
			} else {
				cx1, cy1 = cx, cy
			}
			out = append(out, Segment{'C', []float64{cx1, cy1, d[0], d[1], d[2], d[3]}})
			lcx, lcy = d[0], d[1]
			cx, cy = d[2], d[3]
		case 'T':
			x, y := d[0], d[1]
			var x1, y1 float64
			if lastType == 'Q' || lastType == 'T' {
				x1 = cx + (cx - lcx)
				y1 = cy + (cy - lcy)
			} else {
				x1, y1 = cx, cy
			}
			cx1 := cx + float64(2*(x1-cx))/3
			cy1 := cy + float64(2*(y1-cy))/3
			cx2 := x + float64(2*(x1-x))/3
			cy2 := y + float64(2*(y1-y))/3
			out = append(out, Segment{'C', []float64{cx1, cy1, cx2, cy2, x, y}})
			lcx, lcy = x1, y1
			cx, cy = x, y
		case 'Q':
			x1, y1, x, y := d[0], d[1], d[2], d[3]
			cx1 := cx + float64(2*(x1-cx))/3
			cy1 := cy + float64(2*(y1-cy))/3
			cx2 := x + float64(2*(x1-x))/3
			cy2 := y + float64(2*(y1-y))/3
			out = append(out, Segment{'C', []float64{cx1, cy1, cx2, cy2, x, y}})
			lcx, lcy = x1, y1
			cx, cy = x, y
		case 'A':
			r1 := math.Abs(d[0])
			r2 := math.Abs(d[1])
			angle, large, sweep, x, y := d[2], d[3], d[4], d[5], d[6]
			if r1 == 0 || r2 == 0 {
				out = append(out, Segment{'C', []float64{cx, cy, x, y, x, y}})
				cx, cy = x, y
			} else if cx != x || cy != y {
				for _, c := range arcToCubicCurves(cx, cy, x, y, r1, r2, angle, large, sweep, nil, 0) {
					out = append(out, Segment{'C', c})
				}
				cx, cy = x, y
			}
		case 'Z':
			out = append(out, Segment{'Z', nil})
			cx, cy = subx, suby
		}
		lastType = s.Key
	}
	return out
}

func rotateXY(x, y, a float64) (float64, float64) {
	return float64(x*Cos(a)) - float64(y*Sin(a)), float64(x*Sin(a)) + float64(y*Cos(a))
}

// toFixed9 与 parseFloat(v.toFixed(9)) 相同。
func toFixed9(v float64) float64 {
	f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 9, 64), 64)
	return f
}

func arcToCubicCurves(x1, y1, x2, y2, r1, r2, angle, large, sweep float64, recursive *[4]float64, depth int) [][]float64 {
	angleRad := (float64(math.Pi * angle)) / 180
	var params [][2]float64
	var f1, f2, cx, cy float64
	if recursive != nil {
		f1, f2, cx, cy = recursive[0], recursive[1], recursive[2], recursive[3]
	} else {
		x1, y1 = rotateXY(x1, y1, -angleRad)
		x2, y2 = rotateXY(x2, y2, -angleRad)
		x := (x1 - x2) / 2
		y := (y1 - y2) / 2
		h := (float64(x*x))/(float64(r1*r1)) + (float64(y*y))/(float64(r2*r2))
		if h > 1 {
			h = math.Sqrt(h)
			r1 = float64(h * r1)
			r2 = float64(h * r2)
		}
		sgn := 1.0
		if large == sweep {
			sgn = -1
		}
		r1Pow := float64(r1 * r1)
		r2Pow := float64(r2 * r2)
		left := float64(r1Pow*r2Pow) - float64(float64(r1Pow*y)*y) - float64(float64(r2Pow*x)*x)
		right := float64(float64(r1Pow*y)*y) + float64(float64(r2Pow*x)*x)
		k := float64(sgn * math.Sqrt(math.Abs(left/right)))
		cx = float64(float64(k*r1)*y)/r2 + (x1+x2)/2
		cy = float64(float64(k*-r2)*x)/r1 + (y1+y2)/2
		f1 = fmath.Asin(toFixed9((y1 - cy) / r2))
		f2 = fmath.Asin(toFixed9((y2 - cy) / r2))
		if x1 < cx {
			f1 = math.Pi - f1
		}
		if x2 < cx {
			f2 = math.Pi - f2
		}
		if f1 < 0 {
			f1 = math.Pi*2 + f1
		}
		if f2 < 0 {
			f2 = math.Pi*2 + f2
		}
		if sweep != 0 && f1 > f2 {
			f1 = f1 - math.Pi*2
		}
		if sweep == 0 && f2 > f1 {
			f2 = f2 - math.Pi*2
		}
	}
	df := f2 - f1
	var rest [][]float64
	if math.Abs(df) > (math.Pi*120/180) && depth < 64 {
		f2old, x2old, y2old := f2, x2, y2
		if sweep != 0 && f2 > f1 {
			f2 = f1 + (math.Pi*120/180)*(1)
		} else {
			f2 = f1 + (math.Pi*120/180)*(-1)
		}
		x2 = cx + float64(r1*Cos(f2))
		y2 = cy + float64(r2*Sin(f2))
		rest = arcToCubicCurves(x2, y2, x2old, y2old, r1, r2, angle, 0, sweep, &[4]float64{f2, f2old, cx, cy}, depth+1)
	}
	df = f2 - f1
	c1, s1 := Cos(f1), Sin(f1)
	c2, s2 := Cos(f2), Sin(f2)
	t := fmath.Tan(df / 4)
	hx := float64(float64(4.0/3*r1) * t)
	hy := float64(float64(4.0/3*r2) * t)
	m1 := [2]float64{x1, y1}
	m2 := [2]float64{x1 + float64(hx*s1), y1 - float64(hy*c1)}
	m3 := [2]float64{x2 + float64(hx*s2), y2 - float64(hy*c2)}
	m4 := [2]float64{x2, y2}
	m2[0] = float64(2*m1[0]) - m2[0]
	m2[1] = float64(2*m1[1]) - m2[1]
	params = append(params, m2, m3, m4)
	if recursive != nil {
		// 递归层返回点列（每 3 个点一段），由最外层统一旋转
		out := make([][]float64, 0, len(params)+len(rest))
		for _, p := range params {
			out = append(out, []float64{p[0], p[1]})
		}
		return append(out, rest...)
	}
	all := make([][]float64, 0, len(params)+len(rest))
	for _, p := range params {
		all = append(all, []float64{p[0], p[1]})
	}
	all = append(all, rest...)
	var curves [][]float64
	for i := 0; i+2 < len(all); i += 3 {
		ax, ay := rotateXY(all[i][0], all[i][1], angleRad)
		bx, by := rotateXY(all[i+1][0], all[i+1][1], angleRad)
		ex, ey := rotateXY(all[i+2][0], all[i+2][1], angleRad)
		curves = append(curves, []float64{ax, ay, bx, by, ex, ey})
	}
	return curves
}
