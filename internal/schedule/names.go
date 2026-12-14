package schedule

import (
	"strings"
	"unicode"
)

var accentFold = strings.NewReplacer(
	"á", "a", "à", "a", "ä", "a", "â", "a",
	"é", "e", "è", "e", "ë", "e", "ê", "e",
	"í", "i", "ì", "i", "ï", "i", "î", "i",
	"ó", "o", "ò", "o", "ö", "o", "ô", "o",
	"ú", "u", "ù", "u", "ü", "u", "û", "u",
	"ñ", "n",
)

// NormalizeName is the key under which a person's name is compared: lower
// case, accents removed and runs of spaces collapsed ("  Ángel  Orozco" →
// "angel orozco").
func NormalizeName(s string) string {
	return strings.Join(strings.FieldsFunc(accentFold.Replace(strings.ToLower(s)), unicode.IsSpace), " ")
}
