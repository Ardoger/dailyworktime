package workflow

import (
	"strings"
	"time"

	"github.com/Ardoger/dailyworktime/internal/review"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// AutoPublishable reports whether a freshly extracted upload can be published
// without a review: the week builds with no problems, and no row that would
// be published has a doubtful name, a pending proposal, a cell read with low
// confidence (review.LowConfidence, the threshold the web marks) or a cell
// that could not be parsed. Zone conflicts are informative and do not count.
// Rows of ignored (inactive) zones are not published, so they do not count.
func AutoPublishable(week time.Time, uploadID int64, ex store.Extraction, cat Catalog, rules schedule.Rules) (bool, error) {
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
			if strings.HasPrefix(w, review.NameDoubtWarning) {
				return false, nil
			}
		}
		for _, c := range r.Cells {
			if c.ParseError != "" || (!c.CorrectedByAdmin && c.Confidence != nil && *c.Confidence < review.LowConfidence) {
				return false, nil
			}
		}
	}
	return true, nil
}
