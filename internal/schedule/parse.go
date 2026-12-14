package schedule

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Kind classifies a day of a person.
type Kind string

const (
	KindWork   Kind = "work"
	KindRest   Kind = "rest"   // status that counts for the rest limit (D by default)
	KindStatus Kind = "status" // any other status (V by default)
)

// Lunch is a lunch interval [Start, End). A tentative lunch was written as a
// single hour: End is Start plus the tentative duration.
type Lunch struct {
	Start     Clock
	End       Clock
	Tentative bool
}

// Minutes returns the lunch duration.
func (l Lunch) Minutes() int { return int(l.End - l.Start) }

// Text formats the lunch as written in the image: "2:00-3:30", or "2:30" if tentative.
func (l Lunch) Text() string {
	if l.Tentative {
		return l.Start.Short()
	}
	return l.Start.Short() + "-" + l.End.Short()
}

// Cell is the parsed text of a schedule cell, before the day and mutator apply.
type Cell struct {
	// Text is the normalized text.
	Text string
	Kind Kind
	// Status is set for KindRest and KindStatus.
	Status Status
	// Lunch is nil for statuses without lunch.
	Lunch *Lunch
}

// CellError marks a cell that needs review. Reason is in Spanish for the review page.
type CellError struct {
	Raw    string
	Reason string
}

func (e *CellError) Error() string { return fmt.Sprintf("celda %q: %s", e.Raw, e.Reason) }

var (
	dashBetweenRe = regexp.MustCompile(`(\d)\s*[-–—−/]\s*(\d)`)
	timeRe        = regexp.MustCompile(`^(\d{1,2})(?::(\d{2}))?(?:-(\d{1,2})(?::(\d{2}))?)?$`)
)

// Normalize trims and collapses spaces and turns long dashes and "/" between
// hours into "-". Case is kept: status codes compare case-insensitively.
func Normalize(raw string) string {
	s := strings.Join(strings.Fields(raw), " ")
	return dashBetweenRe.ReplaceAllString(s, "$1-$2")
}

// ParseCell reads the text of a cell (PLAN 2.2). It never panics: text that
// cannot be read returns a *CellError for review.
func ParseCell(raw string, rules Rules) (Cell, error) {
	text := Normalize(raw)
	fail := func(reason string) (Cell, error) { return Cell{}, &CellError{Raw: raw, Reason: reason} }
	if text == "" {
		return fail("celda vacía")
	}
	if st, ok := rules.Status(text); ok {
		return Cell{Text: strings.ToUpper(text), Kind: statusKind(st), Status: st}, nil
	}
	if code, rest, ok := strings.Cut(text, " "); ok {
		if st, ok := rules.Status(code); ok {
			if !st.HasLunch {
				return fail(fmt.Sprintf("el status %s no lleva horario de comida", st.Code))
			}
			lunch, reason := parseLunch(rest, rules)
			if reason != "" {
				return fail(reason)
			}
			return Cell{Text: strings.ToUpper(code) + " " + rest, Kind: statusKind(st), Status: st, Lunch: &lunch}, nil
		}
	}
	lunch, reason := parseLunch(text, rules)
	if reason != "" {
		return fail(reason)
	}
	return Cell{Text: text, Kind: KindWork, Lunch: &lunch}, nil
}

func statusKind(st Status) Kind {
	if st.CountsAsRest {
		return KindRest
	}
	return KindStatus
}

// parseLunch reads "H[:MM]" (tentative) or "H[:MM]-H[:MM]"; reason is empty on success.
func parseLunch(text string, rules Rules) (Lunch, string) {
	m := timeRe.FindStringSubmatch(text)
	if m == nil {
		return Lunch{}, "texto no reconocido"
	}
	start, reason := clockOf(m[1], m[2], rules)
	if reason != "" {
		return Lunch{}, reason
	}
	if m[3] == "" {
		return Lunch{Start: start, End: start + Clock(rules.TentativeLunchMinutes), Tentative: true}, ""
	}
	end, reason := clockOf(m[3], m[4], rules)
	if reason != "" {
		return Lunch{}, reason
	}
	if end <= start {
		return Lunch{}, "el fin de la comida no es posterior al inicio"
	}
	return Lunch{Start: start, End: end}, ""
}

// clockOf applies the AM/PM rule: AMFrom..AMTo are morning, 12 is noon, other
// hours below 12 are afternoon, and 13..23 are read as 24-hour.
func clockOf(hs, ms string, rules Rules) (Clock, string) {
	h, _ := strconv.Atoi(hs)
	m := 0
	if ms != "" {
		m, _ = strconv.Atoi(ms)
	}
	if m > 59 {
		return 0, fmt.Sprintf("minutos inválidos en %s:%s", hs, ms)
	}
	switch {
	case h >= 13 && h <= 23, h == 12, h >= rules.AMFrom && h <= rules.AMTo:
	case h >= 1 && h < 12:
		h += 12
	default:
		return 0, fmt.Sprintf("hora inválida %s", hs)
	}
	return At(h, m), ""
}
