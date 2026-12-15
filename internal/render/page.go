// Package render turns a person's published week into the PNG of PLAN 8: an
// html/template page with the web's style tokens, captured by a headless
// Chromium (chromedp) at Width pixels. Everything in the page comes from the
// server: no external resources, no scripts, no remote fonts.
package render

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"slices"
	"time"

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// Width is the width of every PNG, in CSS pixels at scale 1.
const Width = 1080

// noValue fills the cells of a day without entry or lunch.
const noValue = "—"

var monthNames = [...]string{
	"enero", "febrero", "marzo", "abril", "mayo", "junio",
	"julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre",
}

//go:embed schedule.html.tmpl
var pageSource string

var pageTemplate = template.Must(template.New("schedule").Parse(pageSource))

// Page is what the image of one person's week shows.
type Page struct {
	Name      string
	Zone      string
	WeekStart time.Time
	Days      []PageDay
	// Updated is when the week was published, in the rules' time zone; the
	// zero time hides the line.
	Updated time.Time
}

// PageDay is one row of the table.
type PageDay struct {
	Name  string
	Date  string
	Entry string
	Lunch string
	// Tentative marks a lunch written as a single hour: it may change.
	Tentative bool
	Note      string
	// Off is a day without entry (rest or a status without lunch).
	Off bool
}

// NewPage lays out the seven days of the week starting at week (a Monday)
// from the saved days of one person. A day missing from days shows dashes.
func NewPage(name, zone string, week time.Time, days []store.ScheduleDay, updated time.Time) Page {
	y, m, d := week.Date()
	monday := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	p := Page{Name: name, Zone: zone, WeekStart: monday, Updated: updated, Days: make([]PageDay, 7)}
	for i := range p.Days {
		date := monday.AddDate(0, 0, i)
		p.Days[i] = PageDay{
			Name: schedule.Day(i + 1).String(), Date: fmt.Sprintf("%d/%02d", date.Day(), int(date.Month())),
			Entry: noValue, Lunch: noValue, Note: noValue, Off: true,
		}
	}
	for _, sd := range days {
		y, m, d := sd.Date.Date()
		i := int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Sub(monday).Hours() / 24)
		if i < 0 || i >= len(p.Days) {
			continue
		}
		day := &p.Days[i]
		if sd.Entry != nil {
			day.Entry, day.Off = schedule.Clock(*sd.Entry).Short(), false
		}
		if sd.LunchStart != nil {
			day.Lunch, day.Tentative = schedule.Clock(*sd.LunchStart).Short(), sd.LunchTentative
			if sd.LunchEnd != nil && !sd.LunchTentative {
				day.Lunch += " – " + schedule.Clock(*sd.LunchEnd).Short()
			}
		}
		if sd.Note != "" {
			day.Note = sd.Note
		}
	}
	return p
}

// Range is the week in words: "14 al 20 de diciembre de 2026".
func (p Page) Range() string {
	end := p.WeekStart.AddDate(0, 0, 6)
	s, e := p.WeekStart, end
	switch {
	case s.Year() != e.Year():
		return fmt.Sprintf("%s al %s", longDate(s), longDate(e))
	case s.Month() != e.Month():
		return fmt.Sprintf("%d de %s al %s", s.Day(), monthNames[s.Month()-1], longDate(e))
	}
	return fmt.Sprintf("%d al %s", s.Day(), longDate(e))
}

// UpdatedText is the publication date in words, or "" without one.
func (p Page) UpdatedText() string {
	if p.Updated.IsZero() {
		return ""
	}
	return fmt.Sprintf("%s, %s", longDate(p.Updated), p.Updated.Format("15:04"))
}

// HasTentative reports whether any lunch of the week is tentative.
func (p Page) HasTentative() bool {
	return slices.ContainsFunc(p.Days, func(d PageDay) bool { return d.Tentative })
}

func longDate(t time.Time) string {
	return fmt.Sprintf("%d de %s de %d", t.Day(), monthNames[t.Month()-1], t.Year())
}

// HTML renders the page. html/template escapes every value, so a name read
// from the image can never become markup.
func HTML(p Page) ([]byte, error) {
	var buf bytes.Buffer
	if err := pageTemplate.Execute(&buf, p); err != nil {
		return nil, fmt.Errorf("render page: %w", err)
	}
	return buf.Bytes(), nil
}
