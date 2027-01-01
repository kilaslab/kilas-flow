// Package jsmath has the functions of JavaScript's Math that Go's math answers
// otherwise, for the expressions. They give what Node.js gives.
//
// The engine of the Code node has copies of its own: it is another module, and
// nothing outside internal/jsrun may use it. A test there compares the two.
package jsmath

import "math"

// Pow is Math.pow and the operator **. Unlike in C, 1 to the power of NaN is NaN, and so
// are 1 and -1 to the power of an infinity.
func Pow(x, y float64) float64 {
	if math.Abs(x) == 1 && math.IsInf(y, 0) || x == 1 && math.IsNaN(y) {
		return math.NaN()
	}
	return fdPow(x, y)
}

// smallestNormal is the smallest number with all its digits. math.Log reads the ones
// below it wrong on some machines.
const smallestNormal = 0x1p-1022

// Log10 is Math.log10. math.Log10 is a little off for 1e15, so a count of its digits came
// out one short, and far off for the numbers next to zero.
func Log10(x float64) float64 {
	if x > 0 && x < smallestNormal {
		return Log10(x*1e200) - 200
	}
	log := math.Log10(x)
	if n := math.Round(log); n != log && math.Abs(n-log) < 1e-9 && math.Pow10(int(n)) == x {
		return n
	}
	return log
}

// Round is Math.round: a half goes up, also below zero, so -2.5 is -2. Adding a half first
// would round 0.49999999999999994 to 1 and move a whole number beyond 2^52.
func Round(x float64) float64 {
	down := math.Floor(x)
	if x-down >= 0.5 {
		down++
	}
	return down
}

// Hypot is Math.hypot: the numbers are divided by the largest, so that no square
// overflows, and added with what each step loses.
func Hypot(values []float64) float64 {
	largest, missing := 0.0, false
	for _, value := range values {
		missing = missing || math.IsNaN(value)
		largest = max(largest, math.Abs(value))
		if math.IsInf(value, 0) {
			return math.Inf(1)
		}
	}
	if missing {
		return math.NaN()
	}
	if largest == 0 {
		return 0
	}
	sum, lost := 0.0, 0.0
	for _, value := range values {
		part := math.Abs(value) / largest
		square := float64(part*part) - lost
		next := sum + square
		lost = (next - sum) - square
		sum = next
	}
	return math.Sqrt(sum) * largest
}

// fdPow is x to the power y as FreeBSD's msun computes it (e_pow.c), whose
// error is below 0.70 units in the last place. math.Pow is off by one or more
// for most fractional exponents: 9 ** 1.5 is 27.000000000000004 with it, and
// Math.floor(8 ** (1 / 3)) is 1.
//
// ====================================================
// Copyright (C) 2004 by Sun Microsystems, Inc. All rights reserved.
//
// Permission to use, copy, modify, and distribute this
// software is freely granted, provided that this notice
// is preserved.
// ====================================================
func fdPow(x, y float64) float64 {
	const (
		two53    = 9007199254740992.0
		l1       = 5.99999999999994648725e-01
		l2       = 4.28571428578550184252e-01
		l3       = 3.33333329818377432918e-01
		l4       = 2.72728123808534006489e-01
		l5       = 2.30660745775561754067e-01
		l6       = 2.06975017800338417784e-01
		p1       = 1.66666666666666019037e-01
		p2       = -2.77777777770155933842e-03
		p3       = 6.61375632143793436117e-05
		p4       = -1.65339022054652515390e-06
		p5       = 4.13813679705723846039e-08
		lg2      = 6.93147180559945286227e-01
		lg2h     = 6.93147182464599609375e-01
		lg2l     = -1.90465429995776804525e-09
		ovt      = 8.0085662595372944372e-0017
		cp       = 9.61796693925975554329e-01
		cph      = 9.61796700954437255859e-01
		cpl      = -7.02846165095275826516e-09
		ivln2    = 1.44269504088896338700e+00
		ivln2h   = 1.44269502162933349609e+00
		ivln2l   = 1.92596299112661746887e-08
		lowWord  = 0xFFFFFFFF
		highOnes = 0x7fffffff
	)
	bp := [2]float64{1.0, 1.5}
	dph := [2]float64{0.0, 5.84962487220764160156e-01}
	dpl := [2]float64{0.0, 1.35003920212974897128e-08}
	words := func(f float64) (int32, uint32) {
		b := math.Float64bits(f)
		return int32(b >> 32), uint32(b)
	}
	clearLow := func(f float64) float64 { return math.Float64frombits(math.Float64bits(f) &^ lowWord) }

	hx, lx := words(x)
	hy, ly := words(y)
	ix, iy := hx&highOnes, hy&highOnes
	switch {
	case y == 0, x == 1:
		return 1
	case math.IsNaN(x) || math.IsNaN(y):
		return math.NaN()
	}
	// yisint: 0 y is not an integer, 1 odd, 2 even
	yisint := 0
	if hx < 0 {
		if iy >= 0x43400000 {
			yisint = 2
		} else if iy >= 0x3ff00000 {
			k := (iy >> 20) - 0x3ff
			if k > 20 {
				j := ly >> (52 - k)
				if j<<(52-k) == ly {
					yisint = 2 - int(j&1)
				}
			} else if ly == 0 {
				j := iy >> (20 - k)
				if j<<(20-k) == iy {
					yisint = 2 - int(j&1)
				}
			}
		}
	}
	if ly == 0 {
		switch {
		case iy == 0x7ff00000:
			if (ix-0x3ff00000)|int32(lx) == 0 {
				return 1
			} else if ix >= 0x3ff00000 {
				if hy >= 0 {
					return y
				}
				return 0
			}
			if hy < 0 {
				return -y
			}
			return 0
		case iy == 0x3ff00000:
			if hy < 0 {
				return 1 / x
			}
			return x
		case hy == 0x40000000:
			return x * x
		case hy == 0x3fe00000 && hx >= 0:
			return math.Sqrt(x)
		}
	}
	ax := math.Abs(x)
	if lx == 0 && (ix == 0x7ff00000 || ix == 0 || ix == 0x3ff00000) {
		z := ax
		if hy < 0 {
			z = 1 / z
		}
		if hx < 0 {
			if (ix-0x3ff00000)|int32(yisint) == 0 {
				z = math.NaN()
			} else if yisint == 1 {
				z = -z
			}
		}
		return z
	}
	negative := hx < 0
	if negative && yisint == 0 {
		return math.NaN()
	}
	s := 1.0
	if negative && yisint == 1 {
		s = -1
	}
	var t1, t2 float64
	if iy > 0x41e00000 {
		if iy > 0x43f00000 {
			if ix <= 0x3fefffff {
				if hy < 0 {
					return math.Inf(1)
				}
				return 0
			}
			if ix >= 0x3ff00000 {
				if hy > 0 {
					return math.Inf(1)
				}
				return 0
			}
		}
		if ix < 0x3fefffff {
			if hy < 0 {
				return s * math.Inf(1)
			}
			return s * 0
		}
		if ix > 0x3ff00000 {
			if hy > 0 {
				return s * math.Inf(1)
			}
			return s * 0
		}
		t := ax - 1
		w := float64(t*t) * (0.5 - float64(t*(0.3333333333333333333333-float64(t*0.25))))
		u := float64(ivln2h * t)
		v := float64(t*ivln2l) - float64(w*ivln2)
		t1 = clearLow(u + v)
		t2 = v - (t1 - u)
	} else {
		n := int32(0)
		if ix < 0x00100000 {
			ax *= two53
			n -= 53
			ix, _ = words(ax)
		}
		n += (ix >> 20) - 0x3ff
		j := ix & 0x000fffff
		ix = j | 0x3ff00000
		k := 0
		if j <= 0x3988E {
			k = 0
		} else if j < 0xBB67A {
			k = 1
		} else {
			n++
			ix -= 0x00100000
		}
		ax = math.Float64frombits(uint64(uint32(ix))<<32 | math.Float64bits(ax)&lowWord)
		u := ax - bp[k]
		v := 1 / (ax + bp[k])
		ss := float64(u * v)
		sh := clearLow(ss)
		th := math.Float64frombits(uint64(uint32((ix>>1|0x20000000)+0x00080000+int32(k)<<18)) << 32)
		tl := ax - (th - bp[k])
		sl := float64(v * (float64(u-float64(sh*th)) - float64(sh*tl)))
		s2 := float64(ss * ss)
		r := float64(s2*s2) * (l1 + float64(s2*(l2+float64(s2*(l3+float64(s2*(l4+float64(s2*(l5+float64(s2*l6))))))))))
		r += float64(sl * (sh + ss))
		s2 = float64(sh * sh)
		th = clearLow(3.0 + s2 + r)
		tl = r - ((th - 3.0) - s2)
		u = float64(sh * th)
		v = float64(sl*th) + float64(tl*ss)
		ph := clearLow(u + v)
		pl := v - (ph - u)
		zh := float64(cph * ph)
		zl := float64(cpl*ph) + float64(pl*cp) + dpl[k]
		t := float64(n)
		t1 = clearLow(((zh + zl) + dph[k]) + t)
		t2 = zl - (((t1 - t) - dph[k]) - zh)
	}
	y1 := clearLow(y)
	pl := float64((y-y1)*t1) + float64(y*t2)
	ph := float64(y1 * t1)
	z := pl + ph
	j, i := words(z)
	if j >= 0x40900000 {
		if (j-0x40900000)|int32(i) != 0 || pl+ovt > z-ph {
			return s * math.Inf(1)
		}
	} else if j&highOnes >= 0x4090cc00 {
		if uint32(j)-0xc090cc00|i != 0 || pl <= z-ph {
			return s * 0
		}
	}
	e := j & highOnes
	k := (e >> 20) - 0x3ff
	n := int32(0)
	if e > 0x3fe00000 {
		n = j + (0x00100000 >> (k + 1))
		k = ((n & highOnes) >> 20) - 0x3ff
		t := math.Float64frombits(uint64(uint32(n&^(0x000fffff>>k))) << 32)
		n = ((n & 0x000fffff) | 0x00100000) >> (20 - k)
		if j < 0 {
			n = -n
		}
		ph -= t
	}
	t := clearLow(pl + ph)
	u := float64(t * lg2h)
	v := float64((pl-(t-ph))*lg2) + float64(t*lg2l)
	z = u + v
	w := v - (z - u)
	t = float64(z * z)
	t1 = z - float64(t*(p1+float64(t*(p2+float64(t*(p3+float64(t*(p4+float64(t*p5)))))))))
	r := float64(z*t1)/(t1-2) - (w + float64(z*w))
	z = 1 - (r - z)
	hz, _ := words(z)
	if hz += n << 20; hz>>20 <= 0 {
		z = math.Ldexp(z, int(n))
	} else {
		z = math.Float64frombits(uint64(uint32(hz))<<32 | math.Float64bits(z)&lowWord)
	}
	return s * z
}
