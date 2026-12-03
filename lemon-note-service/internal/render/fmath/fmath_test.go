package fmath

import (
	"math"
	"testing"
)

// 与标准库相比只允许最后几位的差别（标准库在不同架构上本身就差在这里）。
func TestCloseToStdlib(t *testing.T) {
	near := func(a, b float64) bool {
		if math.IsNaN(a) || math.IsNaN(b) {
			return math.IsNaN(a) && math.IsNaN(b)
		}
		if a == b {
			return true
		}
		return math.Abs(a-b) <= 1e-15*math.Max(1, math.Max(math.Abs(a), math.Abs(b)))
	}
	xs := []float64{0, 1e-300, 0.1, 0.5, 1, 1.5, 2, 3.14159, 10, 100, 1e5, 1e10, -0.7, -3, math.Inf(1), math.NaN()}
	for _, x := range xs {
		for _, c := range []struct {
			name string
			a, b float64
		}{
			{"Sin", Sin(x), math.Sin(x)}, {"Cos", Cos(x), math.Cos(x)}, {"Tan", Tan(x), math.Tan(x)}, {"Atan", Atan(x), math.Atan(x)},
			{"Exp", Exp(x / 100), math.Exp(x / 100)}, {"Log", Log(x), math.Log(x)}, {"Log10", Log10(x), math.Log10(x)},
			{"Atan2", Atan2(x, 1.3), math.Atan2(x, 1.3)}, {"Hypot", Hypot(x, 2.5), math.Hypot(x, 2.5)}, {"Pow", Pow(x, 1.7), math.Pow(x, 1.7)},
			{"Asin", Asin(x / 1e10), math.Asin(x / 1e10)}, {"Acos", Acos(x / 1e10), math.Acos(x / 1e10)},
		} {
			if !near(c.a, c.b) {
				t.Errorf("%s(%v) = %v，标准库 %v", c.name, x, c.a, c.b)
			}
		}
	}
	if s, c := Sincos(1); s != Sin(1) || c != Cos(1) {
		t.Fatal("Sincos")
	}
}

// 固定输入的位模式（在 arm64 与 amd64 上必须相同；CI 在 amd64 上跑，本机在 arm64 上跑）。
func TestBitExact(t *testing.T) {
	got := []uint64{math.Float64bits(Sin(0.7)), math.Float64bits(Cos(1.3)), math.Float64bits(Exp(2.2)), math.Float64bits(Log(7.5)),
		math.Float64bits(Pow(2.3, 3.7)), math.Float64bits(Hypot(3.3, 4.4)), math.Float64bits(Atan2(1.1, -2.2))}
	want := []uint64{0x3fe49d6e694619b8, 0x3fd11eb3682a4c5f, 0x40220cce91c40e5f, 0x40001e85798eb9a3, 0x4035cbfbeb9340ba, 0x4016000000000000, 0x40056c6e7397f5ae}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("第 %d 个：%#x，期望 %#x", i, got[i], want[i])
		}
	}
}
