package telegram

import (
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/Ardoger/dailyworktime/internal/intake"
)

// captionKind says what the caption of an image asks for.
type captionKind int

const (
	// captionOther does not try to be a product: no caption, a week, a note.
	captionOther captionKind = iota
	// captionSKU is a SKU and its price.
	captionSKU
	// captionBadSKU tries to be a product but is malformed or ambiguous. Its
	// image must never be taken as a schedule, which may publish itself.
	captionBadSKU
)

// minBareSKU is the fewest digits a SKU may have without the SKU prefix:
// "14 20" is more likely the days of a week than a product and its price.
const minBareSKU = 5

var (
	// captionPriceRe takes an optional $ and commas only as thousands, so
	// "1,50" and "1.299" (cents or thousands?) are refused.
	captionPriceRe = regexp.MustCompile(`^\$?((?:0|[1-9][0-9]*|[1-9][0-9]{0,2}(?:,[0-9]{3})+)(?:\.[0-9]{1,2})?)$`)
	productMarkRe  = regexp.MustCompile(`(?i)sku|\$`)
	longNumberRe   = regexp.MustCompile(`[0-9]{5,}`) // minBareSKU digits
	dateRe         = regexp.MustCompile(`[0-9]{4}[-/.][0-9]{1,2}[-/.][0-9]{1,2}` +
		`|[0-9]{1,2}[-/.][0-9]{1,2}[-/.][0-9]{2,4}` +
		`|[0-9]{1,2}\s*[-–—/]\s*[0-9]{1,2}`)
)

// parseCaption reads "<sku> <price>", optionally after SKU or /sku. The price
// comes back as a decimal with a point and no commas. It never guesses: what
// looks like a product but is not exactly that is captionBadSKU.
func parseCaption(s string) (kind captionKind, sku, price string) {
	fields := strings.Fields(s)
	prefixed := false
	if len(fields) > 0 {
		name, _, _ := strings.Cut(strings.ToLower(fields[0]), "@") // "/sku@ElBot"
		if name == "sku" || name == "/sku" {
			fields, prefixed = fields[1:], true
		}
	}
	if len(fields) == 2 && intake.ValidSKU(fields[0]) && (prefixed || len(fields[0]) >= minBareSKU) {
		if p, ok := parsePrice(fields[1]); ok {
			return captionSKU, fields[0], p
		}
	}
	if prefixed || looksLikeProduct(s) {
		return captionBadSKU, "", ""
	}
	return captionOther, "", ""
}

func parsePrice(s string) (string, bool) {
	m := captionPriceRe.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	p := strings.ReplaceAll(m[1], ",", "")
	return p, intake.ValidPrice(p)
}

// looksLikeProduct reports whether a caption that is not a valid product
// tries to be one: it mentions a SKU or a $, has a number as long as a SKU
// that is not a date, or is only numbers that are not dates.
func looksLikeProduct(s string) bool {
	if productMarkRe.MatchString(s) {
		return true
	}
	for _, n := range longNumberRe.FindAllString(s, -1) {
		if !compactDate(n) {
			return true
		}
	}
	return !strings.ContainsFunc(s, unicode.IsLetter) &&
		strings.ContainsFunc(dateRe.ReplaceAllString(s, ""), unicode.IsDigit)
}

// compactDate reports whether digits is a date of this century such as
// 20261214 or 14122026.
func compactDate(digits string) bool {
	for _, layout := range []string{"20060102", "02012006"} {
		if d, err := time.Parse(layout, digits); err == nil && d.Year()/100 == 20 {
			return true
		}
	}
	return false
}
