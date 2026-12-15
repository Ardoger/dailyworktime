package ocr

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// dashes are the hyphen look-alikes OCR may return; a cell keeps a plain "-".
var dashes = strings.NewReplacer("–", "-", "—", "-", "‐", "-", "‑", "-", "−", "-")

// normalizeCell tidies what Tesseract read in a schedule cell without
// interpreting it: hyphen look-alikes become "-", and in a cell with digits
// the letter O becomes 0 and spaces go away ("11 - 12:3O" → "11-12:30").
// Status letters keep their case; the rules engine reads the result.
func normalizeCell(s string) string {
	s = dashes.Replace(s)
	if !strings.ContainsFunc(s, unicode.IsDigit) {
		return strings.Join(strings.Fields(s), " ")
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == 'O' || r == 'o':
			return '0'
		case unicode.IsSpace(r):
			return -1
		}
		return r
	}, s)
}

// normalizeText tidies a name, zone, day or legend label: hyphen
// look-alikes, runs of spaces and stray bars left by a grid line.
func normalizeText(s string) string {
	s = dashes.Replace(s)
	s = strings.Trim(s, "|_ ")
	return strings.Join(strings.Fields(s), " ")
}

// cellRe is what a schedule cell may say besides a status (PLAN 2.2): an
// hour, a range or an H/H range, each hour with optional minutes.
var cellRe = regexp.MustCompile(`^(\d{1,2})(?::(\d{2}))?(?:[-/](\d{1,2})(?::(\d{2}))?)?$`)

// plausibleCell reports whether text looks like a cell of PLAN 2.2: empty, a
// configured status code or hours from 1 to 12 with minutes under 60. It
// only decides the confidence; the rules engine still parses the text.
func plausibleCell(text string, statuses map[string]bool) bool {
	if text == "" || statuses[strings.ToUpper(text)] {
		return true
	}
	m := cellRe.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	for i, v := range m[1:] {
		if v == "" {
			continue
		}
		n, _ := strconv.Atoi(v)
		if i%2 == 0 && (n < 1 || n > 12) || i%2 == 1 && n > 59 {
			return false
		}
	}
	return true
}

// glyphCount is how many separate ink blobs text should leave in a cell:
// one per character, two for a colon (and for i or j).
func glyphCount(text string) int {
	n := 0
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
		case r == ':' || r == 'i' || r == 'j':
			n += 2
		default:
			n++
		}
	}
	return n
}
