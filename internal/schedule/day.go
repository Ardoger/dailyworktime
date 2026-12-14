package schedule

import (
	"fmt"
	"strings"
)

// CellInput is what extraction produces for one cell: its text and the code of
// the mutator matched by its background color (empty if none).
type CellInput struct {
	Text        string
	MutatorCode string
}

// DayResult is the computed schedule of one person on one day.
type DayResult struct {
	Day  Day
	Kind Kind
	// Text is the normalized cell text.
	Text string
	// StatusCode is set for KindRest and KindStatus.
	StatusCode string
	// Entry is nil when the person does not work that day.
	Entry *Clock
	Lunch *Lunch
	// MutatorCode is the applied mutator; statuses ignore the color.
	MutatorCode string
	Note        string
}

// Works reports whether the person works that day.
func (r DayResult) Works() bool { return r.Entry != nil }

// Evaluate parses a cell and computes its entry time and note (PLAN 2.3, 2.4).
// An unknown mutator code is a *CellError; an inactive one is ignored.
func Evaluate(day Day, in CellInput, rules Rules) (DayResult, error) {
	if !day.Valid() {
		return DayResult{}, fmt.Errorf("día inválido %d", int(day))
	}
	cell, err := ParseCell(in.Text, rules)
	if err != nil {
		return DayResult{}, err
	}
	res := DayResult{Day: day, Kind: cell.Kind, Text: cell.Text, Lunch: cell.Lunch}
	if cell.Kind != KindWork {
		res.StatusCode = cell.Status.Code
		res.Note = fmt.Sprintf("%s (%s)", cell.Status.Name, cell.Status.Code)
		if cell.Lunch == nil {
			// A status predominates over the color (PLAN 2.2).
			return res, nil
		}
	}

	var mut *Mutator
	if code := strings.TrimSpace(in.MutatorCode); code != "" {
		if m, ok := rules.Mutator(code); ok {
			mut = &m
		} else if !hasMutator(rules, code) {
			return DayResult{}, &CellError{Raw: in.Text, Reason: fmt.Sprintf("mutador %q desconocido", code)}
		}
	}

	entries := rules.Entry(day)
	base := entries.Normal
	short := !cell.Lunch.Tentative && cell.Lunch.Minutes() == rules.ShortLunchMinutes
	if short {
		base = entries.ShortLunch
	}
	entry := base
	if mut != nil {
		entry += Clock(mut.EntryOffsetMin)
		res.MutatorCode = mut.Code
	}
	res.Entry = &entry

	if cell.Kind == KindWork {
		switch {
		case mut != nil:
			res.Note = mut.Name
		case short:
			res.Note = shortLunchNote(rules.ShortLunchMinutes)
		}
	}
	return res, nil
}

func hasMutator(rules Rules, code string) bool {
	for _, m := range rules.Mutators {
		if strings.EqualFold(m.Code, code) {
			return true
		}
	}
	return false
}

func shortLunchNote(minutes int) string {
	if minutes == 30 {
		return "Media hora de comida"
	}
	return fmt.Sprintf("Comida corta (%d min)", minutes)
}
