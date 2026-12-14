package schedule

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // WeekFor must work on hosts without a system zoneinfo.
)

// DayEntry holds the entry times of one day of the week.
type DayEntry struct {
	Normal     Clock
	ShortLunch Clock
}

// Mutator is an activity marked by the background color of a cell.
type Mutator struct {
	Code           string
	Name           string
	ColorHex       string
	EntryOffsetMin int
	Active         bool
}

// Status is a non-working cell code such as D (rest) or V (vacation).
type Status struct {
	Code         string
	Name         string
	CountsAsRest bool
	// HasLunch lets the code be followed by a lunch time ("c 1-2"); the
	// person then works that day under this status.
	HasLunch bool
	Active   bool
}

// Rules holds every configurable value of the schedule rules.
type Rules struct {
	// Entries is indexed by Day-1 (Monday first).
	Entries               [7]DayEntry
	ShortLunchMinutes     int
	TentativeLunchMinutes int
	RestLimit             int
	// ZoneRestLimits overrides RestLimit by zone name.
	ZoneRestLimits map[string]int
	// Hours AMFrom..AMTo are morning; 12 is noon; any other hour below 12 is afternoon.
	AMFrom   int
	AMTo     int
	Mutators []Mutator
	Statuses []Status
	Timezone string
	// WeekCutoff is the Sunday time from which an upload belongs to the next week.
	WeekCutoff Clock
}

// Default codes and names.
const (
	StatusRest     = "D"
	StatusVacation = "V"

	DefaultTimezone = "America/Mexico_City"
)

// DefaultRules returns the default values of PLAN 2 and 16.
func DefaultRules() Rules {
	weekday := DayEntry{Normal: At(9, 0), ShortLunch: At(10, 30)}
	sunday := DayEntry{Normal: At(10, 30), ShortLunch: At(11, 30)}
	return Rules{
		Entries:               [7]DayEntry{weekday, weekday, weekday, weekday, weekday, weekday, sunday},
		ShortLunchMinutes:     30,
		TentativeLunchMinutes: 60,
		RestLimit:             2,
		ZoneRestLimits:        map[string]int{},
		AMFrom:                7,
		AMTo:                  11,
		Mutators: []Mutator{
			{Code: "descarga", Name: "Descarga", ColorHex: "#F4B183", EntryOffsetMin: -30, Active: true},
			{Code: "etiquetas", Name: "Etiquetas", ColorHex: "#FF99CC", EntryOffsetMin: -30, Active: true},
			{Code: "inventario", Name: "Inventario", ColorHex: "#FFFF00", EntryOffsetMin: -60, Active: true},
			{Code: "pase", Name: "Pase", ColorHex: "#B4A7D6", EntryOffsetMin: 0, Active: true},
			{Code: "fondos", Name: "Fondos", ColorHex: "#9DC3E6", EntryOffsetMin: 0, Active: true},
		},
		Statuses: []Status{
			{Code: StatusRest, Name: "Descanso", CountsAsRest: true, Active: true},
			{Code: StatusVacation, Name: "Vacaciones", Active: true},
		},
		Timezone:   DefaultTimezone,
		WeekCutoff: At(20, 0),
	}
}

// DefaultZoneNames returns the zones of PLAN 2.1, in display order.
func DefaultZoneNames() []string {
	return []string{"Zona 2", "Zona 1", "Optica", "Telefonia", "Auxiliar", "Bodeguita"}
}

// Entry returns the entry times of day d.
func (r Rules) Entry(d Day) DayEntry { return r.Entries[d-1] }

// RestLimitFor returns the rest limit of a zone, or the global one.
func (r Rules) RestLimitFor(zone string) int {
	if n, ok := r.ZoneRestLimits[zone]; ok {
		return n
	}
	return r.RestLimit
}

// Mutator returns the active mutator with the given code (case-insensitive).
func (r Rules) Mutator(code string) (Mutator, bool) {
	for _, m := range r.Mutators {
		if m.Active && strings.EqualFold(m.Code, code) {
			return m, true
		}
	}
	return Mutator{}, false
}

// Status returns the active status with the given code (case-insensitive).
func (r Rules) Status(code string) (Status, bool) {
	for _, s := range r.Statuses {
		if s.Active && strings.EqualFold(s.Code, code) {
			return s, true
		}
	}
	return Status{}, false
}

// Location loads the configured time zone.
func (r Rules) Location() (*time.Location, error) {
	if r.Timezone == "" {
		return nil, errors.New("zona horaria vacía")
	}
	loc, err := time.LoadLocation(r.Timezone)
	if err != nil {
		return nil, fmt.Errorf("zona horaria %q no reconocida", r.Timezone)
	}
	return loc, nil
}

var (
	colorHexRe   = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	statusCodeRe = regexp.MustCompile(`^\p{L}[\p{L}\p{N}]*$`)
)

// MaxOffsetMin bounds a mutator's entry adjustment (±12 hours).
const MaxOffsetMin = 12 * 60

// ValidColorHex reports whether s is a #RRGGBB color.
func ValidColorHex(s string) bool { return colorHexRe.MatchString(s) }

// ValidStatusCode reports whether s can be a status code: a letter followed by letters or digits.
func ValidStatusCode(s string) bool { return statusCodeRe.MatchString(s) }

// Validate checks that the rules are consistent; messages are in Spanish for the rules page.
func (r Rules) Validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	for i, e := range r.Entries {
		d := Day(i + 1)
		if e.Normal < 0 || e.Normal >= At(24, 0) || e.ShortLunch < 0 || e.ShortLunch >= At(24, 0) {
			add("%s: hora de entrada fuera del día", d)
		}
	}
	if r.ShortLunchMinutes <= 0 {
		add("la comida corta debe durar más de 0 minutos")
	}
	if r.TentativeLunchMinutes <= 0 {
		add("la comida tentativa debe durar más de 0 minutos")
	}
	if r.RestLimit < 0 {
		add("el límite de descansos no puede ser negativo")
	}
	for zone, n := range r.ZoneRestLimits {
		if n < 0 {
			add("%s: el límite de descansos no puede ser negativo", zone)
		}
	}
	if r.AMFrom < 1 || r.AMTo > 11 || r.AMFrom > r.AMTo {
		add("las horas de la mañana deben cumplir 1 ≤ desde ≤ hasta ≤ 11")
	}
	seen := map[string]bool{}
	for _, m := range r.Mutators {
		key := strings.ToLower(m.Code)
		switch {
		case strings.TrimSpace(m.Code) == "" || strings.TrimSpace(m.Name) == "":
			add("mutador sin código o sin nombre")
		case seen[key]:
			add("mutador %q repetido", m.Code)
		}
		seen[key] = true
		if !colorHexRe.MatchString(m.ColorHex) {
			add("mutador %q: color %q inválido (se espera #RRGGBB)", m.Code, m.ColorHex)
		}
		if m.EntryOffsetMin < -MaxOffsetMin || m.EntryOffsetMin > MaxOffsetMin {
			add("mutador %q: ajuste fuera de ±12 horas", m.Code)
		}
	}
	seen = map[string]bool{}
	for _, s := range r.Statuses {
		key := strings.ToLower(s.Code)
		switch {
		case !statusCodeRe.MatchString(s.Code) || strings.TrimSpace(s.Name) == "":
			add("status %q: el código debe empezar con letra y llevar nombre", s.Code)
		case seen[key]:
			add("status %q repetido", s.Code)
		}
		seen[key] = true
	}
	if _, err := r.Location(); err != nil {
		errs = append(errs, err)
	}
	if r.WeekCutoff < 0 || r.WeekCutoff >= At(24, 0) {
		add("hora de corte fuera del día")
	}
	return errors.Join(errs...)
}
