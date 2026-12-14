package extract

import (
	"encoding/hex"
	"fmt"
	"math"
)

// rgb is an 8-bit sRGB color.
type rgb struct{ r, g, b uint8 }

// hex formats the color as #RRGGBB.
func (c rgb) hex() string { return fmt.Sprintf("#%02X%02X%02X", c.r, c.g, c.b) }

// luma is the Rec. 601 brightness, 0-255.
func (c rgb) luma() int { return (299*int(c.r) + 587*int(c.g) + 114*int(c.b)) / 1000 }

// parseHex reads a #RRGGBB color.
func parseHex(s string) (rgb, bool) {
	if len(s) != 7 || s[0] != '#' {
		return rgb{}, false
	}
	v, err := hex.DecodeString(s[1:])
	if err != nil {
		return rgb{}, false
	}
	return rgb{v[0], v[1], v[2]}, true
}

// lab is a CIE L*a*b* color (D65 white).
type lab struct{ l, a, b float64 }

var whiteLab = rgb{255, 255, 255}.lab()

// lab converts sRGB to CIE L*a*b*.
func (c rgb) lab() lab {
	r, g, b := linear(c.r), linear(c.g), linear(c.b)
	x := (0.4124564*r + 0.3575761*g + 0.1804375*b) / 0.95047
	y := 0.2126729*r + 0.7151522*g + 0.0721750*b
	z := (0.0193339*r + 0.1191920*g + 0.9503041*b) / 1.08883
	fx, fy, fz := labF(x), labF(y), labF(z)
	return lab{l: 116*fy - 16, a: 500 * (fx - fy), b: 200 * (fy - fz)}
}

func linear(c uint8) float64 {
	v := float64(c) / 255
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func labF(t float64) float64 {
	const d = 6.0 / 29
	if t > d*d*d {
		return math.Cbrt(t)
	}
	return t/(3*d*d) + 4.0/29
}

// deltaE is the CIEDE2000 color difference.
func deltaE(p, q lab) float64 {
	c1, c2 := math.Hypot(p.a, p.b), math.Hypot(q.a, q.b)
	cBar7 := math.Pow((c1+c2)/2, 7)
	pow25 := math.Pow(25, 7)
	g := 0.5 * (1 - math.Sqrt(cBar7/(cBar7+pow25)))
	a1, a2 := (1+g)*p.a, (1+g)*q.a
	c1p, c2p := math.Hypot(a1, p.b), math.Hypot(a2, q.b)
	h1p, h2p := hueDeg(p.b, a1), hueDeg(q.b, a2)

	dL := q.l - p.l
	dC := c2p - c1p
	dh := 0.0
	if c1p*c2p != 0 {
		dh = h2p - h1p
		if dh > 180 {
			dh -= 360
		} else if dh < -180 {
			dh += 360
		}
	}
	dH := 2 * math.Sqrt(c1p*c2p) * math.Sin(rad(dh/2))

	lBar := (p.l + q.l) / 2
	cBarP := (c1p + c2p) / 2
	hBarP := h1p + h2p
	if c1p*c2p != 0 {
		switch {
		case math.Abs(h1p-h2p) <= 180:
			hBarP /= 2
		case h1p+h2p < 360:
			hBarP = (hBarP + 360) / 2
		default:
			hBarP = (hBarP - 360) / 2
		}
	}
	t := 1 - 0.17*math.Cos(rad(hBarP-30)) + 0.24*math.Cos(rad(2*hBarP)) +
		0.32*math.Cos(rad(3*hBarP+6)) - 0.20*math.Cos(rad(4*hBarP-63))
	dTheta := 30 * math.Exp(-math.Pow((hBarP-275)/25, 2))
	cBarP7 := math.Pow(cBarP, 7)
	rc := 2 * math.Sqrt(cBarP7/(cBarP7+pow25))
	l50 := (lBar - 50) * (lBar - 50)
	sl := 1 + 0.015*l50/math.Sqrt(20+l50)
	sc := 1 + 0.045*cBarP
	sh := 1 + 0.015*cBarP*t
	rt := -math.Sin(rad(2*dTheta)) * rc
	tl, tc, th := dL/sl, dC/sc, dH/sh
	return math.Sqrt(tl*tl + tc*tc + th*th + rt*tc*th)
}

func hueDeg(b, a float64) float64 {
	if a == 0 && b == 0 {
		return 0
	}
	h := math.Atan2(b, a) * 180 / math.Pi
	if h < 0 {
		h += 360
	}
	return h
}

func rad(deg float64) float64 { return deg * math.Pi / 180 }

const (
	// whiteDeltaE is how far from white a cell may be and still count as
	// white when telling zone rows apart.
	whiteDeltaE = 5.0
	// sameColorDeltaE is how far two cells may differ and still be the same fill.
	sameColorDeltaE = 10.0
	// matchDeltaE is the distance at which a mutator match has no confidence left.
	matchDeltaE = 25.0
	// legendDeltaE is the largest distance at which a legend swatch is taken
	// for a configured mutator.
	legendDeltaE = 40.0
)

func isWhite(c lab) bool { return deltaE(c, whiteLab) <= whiteDeltaE }

// swatch is one reference color: a mutator code, or "" for white (no mutator).
type swatch struct {
	code string
	lab  lab
}

// classify returns the nearest swatch and a confidence in [0, 1]: high when
// the color is close to it and clearly closer to it than to any other.
func classify(c lab, palette []swatch) (string, float64) {
	best, second := math.Inf(1), math.Inf(1)
	code := ""
	for _, s := range palette {
		d := deltaE(c, s.lab)
		switch {
		case d < best:
			second, best, code = best, d, s.code
		case d < second:
			second = d
		}
	}
	conf := math.Max(0, 1-best/matchDeltaE)
	if !math.IsInf(second, 1) && second > 0 {
		conf *= (second - best) / second
	}
	return code, math.Round(conf*100) / 100
}

// assign matches legend colors to mutator colors one to one, minimizing the
// total distance. It returns, for each legend color, the index of its mutator
// or -1. Pairs farther than legendDeltaE are never matched.
func assign(legend, mutators []lab) []int {
	cost := make([][]float64, len(legend))
	for i, l := range legend {
		cost[i] = make([]float64, len(mutators))
		for j, m := range mutators {
			cost[i][j] = deltaE(l, m)
		}
	}
	if len(mutators) > 16 {
		return assignGreedy(cost)
	}
	type key struct{ i, used int }
	type step struct {
		cost   float64
		choice int // mutator index for legend[i], or -1
	}
	memo := map[key]step{}
	// best returns the lowest cost of matching legend[i:] with the mutators
	// not in used, and the choice for legend[i]; an unmatched legend color
	// costs legendDeltaE.
	var best func(i, used int) step
	best = func(i, used int) step {
		if i == len(cost) {
			return step{choice: -1}
		}
		k := key{i, used}
		if s, ok := memo[k]; ok {
			return s
		}
		s := step{cost: legendDeltaE + best(i+1, used).cost, choice: -1}
		for j, c := range cost[i] {
			if used&(1<<j) != 0 || c > legendDeltaE {
				continue
			}
			if v := c + best(i+1, used|1<<j).cost; v < s.cost {
				s = step{cost: v, choice: j}
			}
		}
		memo[k] = s
		return s
	}
	out := make([]int, len(cost))
	used := 0
	for i := range cost {
		out[i] = best(i, used).choice
		if out[i] >= 0 {
			used |= 1 << out[i]
		}
	}
	return out
}

// assignGreedy matches the closest pairs first; used when there are too many
// mutators for the exact search.
func assignGreedy(cost [][]float64) []int {
	out := make([]int, len(cost))
	for i := range out {
		out[i] = -1
	}
	taken := map[int]bool{}
	for {
		bi, bj, bc := -1, -1, legendDeltaE
		for i, row := range cost {
			if out[i] >= 0 {
				continue
			}
			for j, c := range row {
				if !taken[j] && c <= bc {
					bi, bj, bc = i, j, c
				}
			}
		}
		if bi < 0 {
			return out
		}
		out[bi] = bj
		taken[bj] = true
	}
}
