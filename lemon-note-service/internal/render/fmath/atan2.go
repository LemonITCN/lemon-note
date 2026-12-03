// Copyright 2009 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package fmath

import "math"

// Atan2 returns the arc tangent of y/x, using
// the signs of the two to determine the quadrant
// of the return value.
//
// Special cases are (in order):
//
//	atan2(y, math.NaN) = math.NaN
//	atan2(math.NaN, x) = math.NaN
//	atan2(+0, x>=0) = +0
//	atan2(-0, x>=0) = -0
//	atan2(+0, x<=-0) = +math.Pi
//	atan2(-0, x<=-0) = -math.Pi
//	atan2(y>0, 0) = +math.Pi/2
//	atan2(y<0, 0) = -math.Pi/2
//	atan2(+math.Inf, +math.Inf) = +math.Pi/4
//	atan2(-math.Inf, +math.Inf) = -math.Pi/4
//	atan2(+math.Inf, -math.Inf) = 3Pi/4
//	atan2(-math.Inf, -math.Inf) = -3Pi/4
//	atan2(y, +math.Inf) = 0
//	atan2(y>0, -math.Inf) = +math.Pi
//	atan2(y<0, -math.Inf) = -math.Pi
//	atan2(+math.Inf, x) = +math.Pi/2
//	atan2(-math.Inf, x) = -math.Pi/2

func atan2(y, x float64) float64 {
	// special cases
	switch {
	case math.IsNaN(y) || math.IsNaN(x):
		return math.NaN()
	case y == 0:
		if x >= 0 && !math.Signbit(x) {
			return math.Copysign(0, y)
		}
		return math.Copysign(math.Pi, y)
	case x == 0:
		return math.Copysign(math.Pi/2, y)
	case math.IsInf(x, 0):
		if math.IsInf(x, 1) {
			switch {
			case math.IsInf(y, 0):
				return math.Copysign(math.Pi/4, y)
			default:
				return math.Copysign(0, y)
			}
		}
		switch {
		case math.IsInf(y, 0):
			return math.Copysign(3*math.Pi/4, y)
		default:
			return math.Copysign(math.Pi, y)
		}
	case math.IsInf(y, 0):
		return math.Copysign(math.Pi/2, y)
	}

	// Call atan and determine the quadrant.
	q := atan(y / x)
	if x < 0 {
		if q <= 0 {
			return q + math.Pi
		}
		return q - math.Pi
	}
	return q
}
