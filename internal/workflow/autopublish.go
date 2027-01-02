package workflow

import (
	"strings"
	"time"

	"github.com/Ardoger/dailyworktime/internal/review"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// AutoPublishable reports whether a freshly extracted upload can be published
// without a review: the week builds with no problems, the image was read
// completely and nothing in it is doubtful. Any warning of the upload stops
// it (no grid, columns or rows that do not match, text not read, reader not
// available) except the doubtful legend, which is informative. For the rows
// that would be published, a pending proposal, a doubtful name, a row missing
// in the grid or in the text, any cell warning, a cell with no confidence
// (not measured) or with low confidence (review.LowConfidence, the threshold
// the web marks) that the admin did not correct, and a cell that could not be
// parsed all stop it. Zone conflicts are informative and do not count, and
// neither do the rows of ignored (inactive) zones, which are not published.
func AutoPublishable(week time.Time, uploadID int64, ex store.Extraction, cat Catalog, rules schedule.Rules) (bool, error) {
	for _, w := range ex.Warnings {
		if !strings.HasPrefix(w, review.LegendDoubtWarning) {
			return false, nil
		}
	}
	_, problems, err := Build(week, &uploadID, ex, cat, rules)
	if err != nil || len(problems) > 0 {
		return false, err
	}
	for _, r := range ex.Rows {
		if r.Kind != review.KindEmployee || cat.Ignores(r.ZoneID) {
			continue
		}
		if r.Proposal != "" {
			return false, nil
		}
		for _, w := range r.Warnings {
			if strings.HasPrefix(w, review.NameDoubtWarning) ||
				strings.HasPrefix(w, review.MissingInGridWarning) ||
				strings.HasPrefix(w, review.MissingInTextWarning) {
				return false, nil
			}
		}
		for _, c := range r.Cells {
			if c.ParseError != "" || len(c.Warnings) > 0 {
				return false, nil
			}
			if c.CorrectedByAdmin {
				continue
			}
			if c.Confidence == nil || *c.Confidence < review.LowConfidence {
				return false, nil
			}
		}
	}
	return true, nil
}
