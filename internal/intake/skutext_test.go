package intake

import (
	"errors"
	"strings"
	"testing"
)

func TestCleanSKUText(t *testing.T) {
	longest := strings.Repeat("ñ", maxSKUText)
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"  ", ""},
		{"  Carro \xc2\xa0 montable\n", "Carro montable"},
		{" " + longest + " ", longest},
		{"a" + strings.Repeat(" ", maxSKUText) + "b", "a b"},
	} {
		if got, err := CleanSKUText(tc.in); err != nil || got != tc.want {
			t.Errorf("CleanSKUText(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	for _, in := range []string{longest + "a", "a\x00b", "a\nb", "a\tb", "a\u0085b", "a\xffb"} {
		if got, err := CleanSKUText(in); !errors.Is(err, ErrSKUText) || got != "" {
			t.Errorf("CleanSKUText(%q) = %q, %v; want ErrSKUText", in, got, err)
		}
	}
}
