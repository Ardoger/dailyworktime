package schedule

import "time"

// Week is a Monday-to-Sunday schedule week.
type Week struct {
	// Start is Monday at midnight in the configured time zone.
	Start time.Time
}

// End returns Sunday at midnight.
func (w Week) End() time.Time { return w.Date(Sunday) }

// Date returns the date of day d at midnight.
func (w Week) Date(d Day) time.Time { return w.Start.AddDate(0, 0, int(d)-1) }

// WeekFor returns the week an upload made at t belongs to (PLAN 2.6): the
// current week, or the next one from the Sunday cutoff on.
func WeekFor(t time.Time, rules Rules) (Week, error) {
	loc, err := rules.Location()
	if err != nil {
		return Week{}, err
	}
	local := t.In(loc)
	day := DayOf(local.Weekday())
	offset := -(int(day) - 1)
	if day == Sunday && At(local.Hour(), local.Minute()) >= rules.WeekCutoff {
		offset += 7
	}
	y, m, d := local.Date()
	return Week{Start: time.Date(y, m, d+offset, 0, 0, 0, 0, loc)}, nil
}
