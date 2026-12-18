// Package workflow joins the review of an upload with the stored data: it
// maps the merged rows to their stored form and back, recomputes the draft
// after the admin's corrections and builds the schedule version that a
// publication or a recalculation saves (PLAN 5, steps 3 and 4).
package workflow

import (
	"github.com/Ardoger/dailyworktime/internal/review"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// ToExtraction maps the merged upload to its stored form.
func ToExtraction(res review.Result) store.Extraction {
	ex := store.Extraction{Warnings: res.Warnings}
	for _, r := range res.Rows {
		row := store.UploadRow{
			Index: r.Index, Kind: r.Kind, RawName: r.RawName, ZoneName: r.ZoneName,
			ZoneID: r.ZoneID, EmployeeID: r.EmployeeID, Proposal: r.Proposal, Warnings: r.Warnings,
		}
		for _, c := range r.Cells {
			cell := store.UploadCell{
				Day: int(c.Day), RawText: c.RawText, ColorHex: c.ColorHex, MutatorCode: c.MutatorCode,
				Confidence: c.Confidence, CorrectedByAdmin: c.CorrectedByAdmin, ParseError: c.ParseError, Warnings: c.Warnings,
			}
			if d := c.Draft; d != nil {
				cell.DraftKind, cell.StatusCode, cell.Note = string(d.Kind), d.StatusCode, d.Note
				if d.Entry != nil {
					cell.Entry = new(int(*d.Entry))
				}
				if d.Lunch != nil {
					cell.LunchStart, cell.LunchEnd = new(int(d.Lunch.Start)), new(int(d.Lunch.End))
					cell.LunchTentative = d.Lunch.Tentative
				}
			}
			row.Cells = append(row.Cells, cell)
		}
		ex.Rows = append(ex.Rows, row)
	}
	for _, c := range res.Conflicts {
		ex.Conflicts = append(ex.Conflicts, store.UploadConflict{
			ZoneName: c.Zone, ZoneID: c.ZoneID, Day: int(c.Day), Kind: string(c.Kind),
			Employees: c.Employees, Possible: c.Possible, Detail: c.Detail,
		})
	}
	return ex
}

// Names maps each employee id to its display name, which labels the person
// in the conflicts.
func Names(employees []store.Employee) map[int64]string {
	out := make(map[int64]string, len(employees))
	for _, e := range employees {
		out[e.ID] = e.DisplayName
	}
	return out
}

// Redraft computes again the draft and the conflicts of ex with the rules,
// after the admin corrected a cell, a row or the week. Everything else the
// extraction holds stays as it was. Only the zones and employees of cat (and
// its IncludeInactiveZones) are used: the rows of ignored zones stay out of
// the conflicts.
func Redraft(ex *store.Extraction, cat Catalog, rules schedule.Rules) {
	names := Names(cat.Employees)
	rows := make([]review.Row, len(ex.Rows))
	for i, r := range ex.Rows {
		row := review.Row{
			Index: r.Index, Kind: r.Kind, RawName: r.RawName, ZoneName: r.ZoneName, ZoneID: r.ZoneID,
			EmployeeID: r.EmployeeID, Proposal: r.Proposal, Warnings: r.Warnings, Label: r.RawName,
		}
		if r.EmployeeID != nil {
			if name, ok := names[*r.EmployeeID]; ok {
				row.Label = name
			}
		}
		for _, c := range r.Cells {
			row.Cells = append(row.Cells, review.Cell{
				Day: schedule.Day(c.Day), RawText: c.RawText, ColorHex: c.ColorHex, MutatorCode: c.MutatorCode,
				Confidence: c.Confidence, Warnings: c.Warnings, CorrectedByAdmin: c.CorrectedByAdmin,
			})
		}
		rows[i] = row
	}
	conflicts := review.Redraft(rows, rules, cat.Ignores)
	*ex = ToExtraction(review.Result{Warnings: ex.Warnings, Rows: rows, Conflicts: conflicts})
}
