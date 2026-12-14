// Package schedule holds the business rules of the weekly schedule: cell
// parsing, entry times, week assignment and per-zone conflicts. It is pure Go:
// no network, no database, standard library only.
package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Clock is a time of day in minutes since midnight.
type Clock int

// At builds a Clock from a 24-hour hour and minute.
func At(hour, minute int) Clock { return Clock(hour*60 + minute) }

// Hour returns the 24-hour hour.
func (c Clock) Hour() int { return int(c) / 60 }

// Minute returns the minute within the hour.
func (c Clock) Minute() int { return int(c) % 60 }

// String formats the clock in 24-hour form, e.g. "13:30".
func (c Clock) String() string { return fmt.Sprintf("%d:%02d", c.Hour(), c.Minute()) }

// HHMM formats the clock as a zero-padded 24-hour "HH:MM".
func (c Clock) HHMM() string { return fmt.Sprintf("%02d:%02d", c.Hour(), c.Minute()) }

// Short formats the clock in 12-hour form without AM/PM, as the schedule
// image writes it, e.g. "1:30" for 13:30.
func (c Clock) Short() string {
	h := c.Hour() % 12
	if h == 0 {
		h = 12
	}
	return fmt.Sprintf("%d:%02d", h, c.Minute())
}

// ParseClock reads a 24-hour "H:MM" or "HH:MM" clock.
func ParseClock(s string) (Clock, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok || len(m) != 2 {
		return 0, fmt.Errorf("hora inválida %q: se espera H:MM", s)
	}
	hour, err1 := strconv.Atoi(h)
	minute, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, fmt.Errorf("hora inválida %q", s)
	}
	return At(hour, minute), nil
}

// MarshalText encodes the clock as "H:MM" (24-hour).
func (c Clock) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

// UnmarshalText decodes a 24-hour "H:MM" clock.
func (c *Clock) UnmarshalText(b []byte) error {
	v, err := ParseClock(string(b))
	if err != nil {
		return err
	}
	*c = v
	return nil
}

// Day is a day of the schedule week: Monday = 1 ... Sunday = 7.
type Day int

const (
	Monday Day = iota + 1
	Tuesday
	Wednesday
	Thursday
	Friday
	Saturday
	Sunday
)

var dayNames = [...]string{"Lunes", "Martes", "Miércoles", "Jueves", "Viernes", "Sábado", "Domingo"}

// Valid reports whether d is in 1..7.
func (d Day) Valid() bool { return d >= Monday && d <= Sunday }

// String returns the Spanish name of the day.
func (d Day) String() string {
	if !d.Valid() {
		return fmt.Sprintf("Día(%d)", int(d))
	}
	return dayNames[d-1]
}

// DayOf converts a time.Weekday to a Day.
func DayOf(w time.Weekday) Day {
	if w == time.Sunday {
		return Sunday
	}
	return Day(w)
}
