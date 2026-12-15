package extract

import (
	"math"
	"slices"
	"testing"
)

func TestDeltaE2000(t *testing.T) {
	// Pairs from Sharma, Wu and Dalal, "The CIEDE2000 color-difference formula".
	tests := []struct {
		p, q lab
		want float64
	}{
		{lab{50, 2.6772, -79.7751}, lab{50, 0, -82.7485}, 2.0425},
		{lab{50, 0, 0}, lab{50, -1, 2}, 2.3669},
		{lab{50, 2.5, 0}, lab{73, 25, -18}, 27.1492},
		{lab{60.2574, -34.0099, 36.2677}, lab{60.4626, -34.1751, 39.4387}, 1.2644},
	}
	for _, tc := range tests {
		if got := deltaE(tc.p, tc.q); math.Abs(got-tc.want) > 1e-3 {
			t.Errorf("deltaE(%v, %v) = %.4f, want %.4f", tc.p, tc.q, got, tc.want)
		}
		if got := deltaE(tc.q, tc.p); math.Abs(got-tc.want) > 1e-3 {
			t.Errorf("deltaE is not symmetric for %v, %v: %.4f", tc.p, tc.q, got)
		}
	}
}

func TestLab(t *testing.T) {
	if w := whiteLab; math.Abs(w.l-100) > 0.01 || math.Abs(w.a) > 0.01 || math.Abs(w.b) > 0.01 {
		t.Errorf("white = %v, want 100 0 0", w)
	}
	// sRGB red is about L 53.24, a 80.09, b 67.20.
	if r := (rgb{255, 0, 0}).lab(); math.Abs(r.l-53.24) > 0.05 || math.Abs(r.a-80.09) > 0.05 || math.Abs(r.b-67.20) > 0.05 {
		t.Errorf("red = %v", r)
	}
}

func TestParseHex(t *testing.T) {
	if c, ok := parseHex("#F4b183"); !ok || c != (rgb{0xF4, 0xB1, 0x83}) || c.hex() != "#F4B183" {
		t.Errorf("parseHex = %v, %v", c, ok)
	}
	for _, s := range []string{"", "F4B183", "#F4B18", "#GGGGGG"} {
		if _, ok := parseHex(s); ok {
			t.Errorf("parseHex(%q) accepted", s)
		}
	}
}

func TestAssignPicksTheBestTotal(t *testing.T) {
	// Pale legend colors of the sample image against the default mutator colors:
	// matching each to its nearest alone could give pink to Pase.
	legend := []lab{
		mustHex(t, "#F4A582").lab(), // orange
		mustHex(t, "#F9D3E3").lab(), // pink
		mustHex(t, "#D9CCF5").lab(), // purple
		mustHex(t, "#FFF59D").lab(), // yellow
		mustHex(t, "#C9EEF9").lab(), // light blue
		mustHex(t, "#202020").lab(), // matches nothing
	}
	muts := []lab{
		mustHex(t, "#F4B183").lab(), // descarga
		mustHex(t, "#FF99CC").lab(), // etiquetas
		mustHex(t, "#FFFF00").lab(), // inventario
		mustHex(t, "#B4A7D6").lab(), // pase
		mustHex(t, "#9DC3E6").lab(), // fondos
	}
	want := []int{0, 1, 3, 2, 4, -1}
	if got := assign(legend, muts); !slices.Equal(got, want) {
		t.Errorf("assign = %v, want %v", got, want)
	}
	cost := [][]float64{{1, 2}, {1.5, 30}, {50, 50}}
	if got := assignGreedy(cost); !slices.Equal(got, []int{0, 1, -1}) {
		t.Errorf("assignGreedy = %v", got)
	}
}

func TestClassify(t *testing.T) {
	pal := []swatch{{"", whiteLab}, {"descarga", mustHex(t, "#F4A582").lab()}}
	if code, conf := classify(mustHex(t, "#F3A481").lab(), pal); code != "descarga" || conf < 0.9 {
		t.Errorf("orange = %q, %.2f", code, conf)
	}
	if code, conf := classify(mustHex(t, "#FEFEFE").lab(), pal); code != "" || conf < 0.9 {
		t.Errorf("white = %q, %.2f", code, conf)
	}
	if _, conf := classify(mustHex(t, "#2050A0").lab(), pal); conf > 0.2 {
		t.Errorf("unrelated blue has confidence %.2f", conf)
	}
}

func mustHex(t *testing.T, s string) rgb {
	t.Helper()
	c, ok := parseHex(s)
	if !ok {
		t.Fatalf("bad color %q", s)
	}
	return c
}
