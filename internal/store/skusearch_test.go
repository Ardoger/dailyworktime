package store

import (
	"slices"
	"testing"
)

func TestLikePatterns(t *testing.T) {
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"", []string{}},
		{" \xcc\x81 ", []string{}},
		{"  Eléctrico   MONTABLE ", []string{"%electrico%", "%montable%"}},
		{"ele\xcc\x81ctrico pingu\xcc\x88ino", []string{"%electrico%", "%pinguino%"}},
		{"Ñandú façade São", []string{"%nandu%", "%facade%", "%sao%"}},
		{`100% a_b c\d`, []string{`%100\%%`, `%a\_b%`, `%c\\d%`}},
	} {
		got := likePatterns(tc.text)
		if got == nil || !slices.Equal(got, tc.want) {
			t.Errorf("likePatterns(%q) = %#v, want %#v", tc.text, got, tc.want)
		}
	}
}
