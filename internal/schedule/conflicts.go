package schedule

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// ConflictKind is the type of a zone conflict.
type ConflictKind string

const (
	ConflictLunchOverlap ConflictKind = "lunch_overlap"
	ConflictRestLimit    ConflictKind = "rest_limit"
)

// Conflict is an informative warning for a zone and day (PLAN 2.5).
type Conflict struct {
	Zone string
	Day  Day
	Kind ConflictKind
	// Employees are the names involved, in name order.
	Employees []string
	// Possible marks a lunch overlap that involves a tentative lunch.
	Possible bool
	// Detail is a readable Spanish description.
	Detail string
}

// Label is the Spanish type shown in the conflicts table.
func (c Conflict) Label() string {
	switch {
	case c.Kind == ConflictRestLimit:
		return "Descansos"
	case c.Possible:
		return "Comida (posible)"
	default:
		return "Comida"
	}
}

// Person is one member of a zone on one day.
type Person struct {
	Name string
	Day  DayResult
}

// Row is one member of a zone over the whole week; Days is indexed by Day-1.
// Cells left as a zero DayResult (e.g. pending review) are ignored.
type Row struct {
	Name string
	Days [7]DayResult
}

// ZoneConflicts returns the conflicts of a zone over the week, ordered by day.
func ZoneConflicts(zone string, rows []Row, rules Rules) []Conflict {
	var out []Conflict
	for d := Monday; d <= Sunday; d++ {
		people := make([]Person, len(rows))
		for i, r := range rows {
			people[i] = Person{Name: r.Name, Day: r.Days[d-1]}
		}
		out = append(out, Conflicts(zone, d, people, rules)...)
	}
	return out
}

// Conflicts returns the conflicts of a zone on one day: overlapping lunches
// (half-open intervals) first, then too many rests. Output is stable: ordered
// by kind and by name.
func Conflicts(zone string, day Day, people []Person, rules Rules) []Conflict {
	sorted := slices.Clone(people)
	slices.SortStableFunc(sorted, func(a, b Person) int { return compareNames(a.Name, b.Name) })

	var out []Conflict
	for i, a := range sorted {
		if a.Day.Lunch == nil || !a.Day.Works() {
			continue
		}
		for _, b := range sorted[i+1:] {
			if b.Day.Lunch == nil || !b.Day.Works() {
				continue
			}
			la, lb := *a.Day.Lunch, *b.Day.Lunch
			if la.Start < lb.End && lb.Start < la.End {
				out = append(out, Conflict{
					Zone:      zone,
					Day:       day,
					Kind:      ConflictLunchOverlap,
					Employees: []string{a.Name, b.Name},
					Possible:  la.Tentative || lb.Tentative,
					Detail:    fmt.Sprintf("%s %s y %s %s", a.Name, la.Text(), b.Name, lb.Text()),
				})
			}
		}
	}

	var resting []string
	away := map[string][]string{} // status code -> names, for statuses that do not count
	for _, p := range sorted {
		switch {
		case p.Day.Kind == KindRest:
			resting = append(resting, p.Name)
		case p.Day.Kind == KindStatus && !p.Day.Works():
			away[strings.ToUpper(p.Day.StatusCode)] = append(away[strings.ToUpper(p.Day.StatusCode)], p.Name)
		}
	}
	if limit := rules.RestLimitFor(zone); len(resting) > limit {
		detail := fmt.Sprintf("%s (%d > %d)", joinNames(resting), len(resting), limit)
		var extra []string
		for _, st := range rules.Statuses {
			if names := away[strings.ToUpper(st.Code)]; len(names) > 0 {
				extra = append(extra, joinNames(names)+" de "+strings.ToLower(st.Name))
			}
		}
		if len(extra) > 0 {
			detail += "; además: " + strings.Join(extra, ", ")
		}
		out = append(out, Conflict{
			Zone:      zone,
			Day:       day,
			Kind:      ConflictRestLimit,
			Employees: resting,
			Detail:    detail,
		})
	}
	return out
}

// joinNames lists names in Spanish: "A", "A y B", "A, B y C".
func joinNames(names []string) string {
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " y " + names[len(names)-1]
}

var foldAccents = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n~")

// compareNames orders names ignoring case and Spanish accents, then by raw text.
func compareNames(a, b string) int {
	ka, kb := foldAccents.Replace(strings.ToLower(a)), foldAccents.Replace(strings.ToLower(b))
	return cmp.Or(strings.Compare(ka, kb), strings.Compare(a, b))
}
