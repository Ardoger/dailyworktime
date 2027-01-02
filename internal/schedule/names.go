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

// FoldAccents returns s in lower case and without accents.
func FoldAccents(s string) string { return accentFold.Replace(strings.ToLower(s)) }

// NormalizeName is the key under which a person's name is compared: lower
// case, accents removed, dots and commas (the initial of "Emmanuel. O") taken
// as spaces and runs of spaces collapsed ("  Ángel  Orozco" → "angel
// orozco", "Andrea.V" → "andrea v"). Apostrophes stay: "O'Brien".
func NormalizeName(s string) string {
	return strings.Join(strings.FieldsFunc(FoldAccents(s), nameSeparator), " ")
}

func nameSeparator(r rune) bool { return unicode.IsSpace(r) || r == '.' || r == ',' }
