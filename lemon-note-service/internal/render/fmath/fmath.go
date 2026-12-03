// Package fmath 是跨 CPU 架构逐位一致的初等函数（docs/desktop.md §12.11）。
//
// 标准库 math 的 Sin、Cos、Exp、Log、Pow、Hypot、Atan2 等在不同架构上实现不同：amd64 有几个是汇编，纯 Go 的部分在 arm64
// 上又会被编译器把 x*y+z 融合成 FMA 指令，结果在最后一位上可能不同，迭代布局会把这点差别放大成不同的图。这里是
// Go 1.26 标准库这些函数的纯 Go 实现原样复制（BSD 许可，版权归 The Go Authors），去掉架构分派，并且每个浮点乘法都包了
// 显式 float64(...) 转换阻止融合，因此在任何架构上结果都相同。Sqrt、Abs、Floor、Ceil、Trunc、Mod、Frexp、Ldexp 等
// 本来就是精确运算（或硬件按 IEEE 754 舍入），直接用标准库。
//
// 公共引擎里凡是会进入输出的计算，一律用本包的函数，不用 math 包的同名函数（render 包的测试会检查）。
package fmath

const (
	mask  = 0x7FF
	shift = 64 - 11 - 1
	bias  = 1023
)

// Sin 正弦。
func Sin(x float64) float64 { return sin(x) }

// Cos 余弦。
func Cos(x float64) float64 { return cos(x) }

// Sincos 同时返回正弦与余弦。
func Sincos(x float64) (float64, float64) { return sin(x), cos(x) }

// Tan 正切。
func Tan(x float64) float64 { return tan(x) }

// Asin 反正弦。
func Asin(x float64) float64 { return asin(x) }

// Acos 反余弦。
func Acos(x float64) float64 { return acos(x) }

// Atan 反正切。
func Atan(x float64) float64 { return atan(x) }

// Atan2 二参数反正切。
func Atan2(y, x float64) float64 { return atan2(y, x) }

// Exp 指数。
func Exp(x float64) float64 { return exp(x) }

// Log 自然对数。
func Log(x float64) float64 { return log(x) }

// Log10 常用对数。
func Log10(x float64) float64 { return log10(x) }

// Log2 以 2 为底的对数。
func Log2(x float64) float64 { return log2(x) }

// Pow 幂。
func Pow(x, y float64) float64 { return pow(x, y) }

// Hypot 斜边长 √(p² + q²)，避免中间溢出。
func Hypot(p, q float64) float64 { return hypot(p, q) }
