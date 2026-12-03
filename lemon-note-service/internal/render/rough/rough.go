// Package rough 是 roughjs 4.6.6（MIT，版权声明见 LICENSE-roughjs.txt）手绘风生成算法的 Go 移植：
// 同样的种子与参数得到同样的抖动路径（与原版逐点误差在 0.01 以内），三端一致。
//
// 移植范围：随机数（线性同余）、生成器 line / linearPath / polygon / rectangle / ellipse / circle / arc / curve / path，
// 填充 hachure / cross-hatch / zigzag / dots / dashed / zigzag-line / solid，以及它依赖的 path-data-parser
// （SVG 路径解析、相对转绝对、弧转贝塞尔）、points-on-curve、points-on-path、hachure-fill。
//
// 与原版的差别（为了三端结果确定）：
//   - 种子为 0 时原版用 Math.random，这里按种子 1 处理；
//   - dots 填充里原版用 Math.random 抖动圆点位置，这里改用同一个种子的随机数；
//   - 扫描线填充在随机数还没初始化时原版用 Math.random，这里先按种子初始化再取。
package rough

import "math"

// Point 是二维点。
type Point = [2]float64

// Op 是一条绘制命令：'M' 移到（Data[0:2]）、'L' 直线到（Data[0:2]）、'C' 三次贝塞尔（Data[0:6]）。
type Op struct {
	Op   byte
	Data [6]float64
}

// OpSet 是一组命令：Type 为 path（描边）、fillPath（填充）或 fillSketch（用填充色描出的阴影线）。
type OpSet struct {
	Type string
	Ops  []Op
}

// Drawable 是生成结果：Shape 是生成器名，Sets 按绘制顺序排列（先填充后描边），Options 是生成时用的参数。
type Drawable struct {
	Shape   string
	Sets    []OpSet
	Options *Options
}

// Options 是 roughjs 的参数，含义与原版同名字段相同；用 Defaults() 取默认值后再改。
type Options struct {
	MaxRandomnessOffset    float64
	Roughness              float64
	Bowing                 float64
	Stroke                 string // "none" 表示不描边
	StrokeWidth            float64
	CurveTightness         float64
	CurveFitting           float64
	CurveStepCount         float64
	Fill                   string // 空表示不填充
	FillStyle              string // hachure（默认）/ solid / zigzag / cross-hatch / dots / dashed / zigzag-line
	FillWeight             float64
	HachureAngle           float64
	HachureGap             float64
	Simplification         float64
	DashOffset             float64
	DashGap                float64
	ZigzagOffset           float64
	Seed                   int64
	DisableMultiStroke     bool
	DisableMultiStrokeFill bool
	PreserveVertices       bool
	FillShapeRoughnessGain float64
	StrokeLineDash         []float64
	FillLineDash           []float64

	rnd *Random // 与原版 options.randomizer 相同：第一次取随机数时按 Seed 创建，复制 Options 时共用
}

// Defaults 返回 roughjs 生成器的默认参数。
func Defaults() Options {
	return Options{
		MaxRandomnessOffset:    2,
		Roughness:              1,
		Bowing:                 1,
		Stroke:                 "#000",
		StrokeWidth:            1,
		CurveTightness:         0,
		CurveFitting:           0.95,
		CurveStepCount:         9,
		FillStyle:              "hachure",
		FillWeight:             -1,
		HachureAngle:           -41,
		HachureGap:             -1,
		DashOffset:             -1,
		DashGap:                -1,
		ZigzagOffset:           -1,
		FillShapeRoughnessGain: 0.8,
	}
}

// Random 是 roughjs 的随机数：Park–Miller 线性同余（乘数 48271），32 位整数运算与 Math.imul 一致。
type Random struct{ seed int32 }

// NewRandom 按种子创建随机数（种子按 32 位整数截取，与 Math.imul 的 ToInt32 一致；0 按 1 处理）。
func NewRandom(seed int64) *Random {
	s := int32(uint32(seed))
	if s == 0 {
		s = 1
	}
	return &Random{seed: s}
}

// Next 返回 [0, 1) 内的下一个数。
func (r *Random) Next() float64 {
	r.seed = r.seed * 48271
	return float64(int32(0x7fffffff)&r.seed) / 2147483648.0
}

func random(o *Options) float64 {
	if o.rnd == nil {
		o.rnd = NewRandom(o.Seed)
	}
	return o.rnd.Next()
}

func offset(lo, hi float64, o *Options, gain float64) float64 {
	return float64(float64(o.Roughness*gain) * ((float64(random(o) * (hi - lo))) + lo))
}

func offsetOpt(x float64, o *Options, gain float64) float64 {
	return offset(-x, x, o, gain)
}

// jsRound 与 JavaScript 的 Math.round 相同（.5 向正无穷取整）。
func jsRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	r := math.Floor(x)
	if x-r >= 0.5 {
		r++
	}
	return r
}

func sq(x float64) float64 { return float64(x * x) }
