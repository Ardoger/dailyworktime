package httpapi

import (
	"net/http"
	"slices"
	"time"

	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/workflow"
)

// Delivery states that are not a stored status: the person had no changes in
// the version, changed but has no approved Telegram link, or changed and
// linked only after the publish (nothing was queued then, so no notice went
// out for this version).
const (
	deliveryUnchanged  = "unchanged"
	deliveryNoLink     = "no_link"
	deliveryLinkedLate = "linked_late"
)

type deliveryJSON struct {
	EmployeeID int64      `json:"employee_id"`
	Name       string     `json:"name"`
	Zone       string     `json:"zone"`
	Changed    bool       `json:"changed"`
	Linked     bool       `json:"linked"`
	Status     string     `json:"status"`
	Attempts   int        `json:"attempts"`
	SentAt     *time.Time `json:"sent_at"`
	Error      string     `json:"error"`
}

type deliveriesJSON struct {
	WeekStart string         `json:"week_start"`
	Version   int            `json:"version"`
	People    []deliveryJSON `json:"people"`
}

// deliveries answers, for the newest published version of the week, what
// happened with the notice of each person: sent, pending, failed (with the
// attempts and a short error), skipped, or why none was queued.
func (a *weeksAPI) deliveries(w http.ResponseWriter, r *http.Request) {
	week, ok := weekParam(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	d, err := a.st.PublishedDetail(ctx, week)
	if err != nil {
		storeFail(w, r, err, storeMsgs{})
		return
	}
	rows, err := a.st.ScheduleDeliveries(ctx, d.ID)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	zones, err := a.st.Zones(ctx)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	emps, err := a.st.Employees(ctx, store.EmployeeFilter{})
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	names, zoneName := workflow.Names(emps), map[int64]string{}
	for _, z := range zones {
		zoneName[z.ID] = z.Name
	}

	var ids []int64
	zoneOf := map[int64]int64{}
	for _, sd := range d.Days {
		if _, seen := zoneOf[sd.EmployeeID]; !seen {
			zoneOf[sd.EmployeeID] = sd.ZoneID
			ids = append(ids, sd.EmployeeID)
		}
	}
	chats, err := a.st.ApprovedTelegramChats(ctx, ids)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	byEmployee := map[int64]store.Delivery{}
	for _, row := range rows {
		if row.Channel == store.ChannelTelegram {
			byEmployee[row.EmployeeID] = row
		}
	}

	out := deliveriesJSON{WeekStart: d.WeekStart.Format(time.DateOnly), Version: d.Version, People: []deliveryJSON{}}
	for _, id := range ids {
		_, linked := chats[id]
		p := deliveryJSON{
			EmployeeID: id, Name: names[id], Zone: zoneName[zoneOf[id]],
			Changed: slices.Contains(d.ChangedEmployeeIDs, id), Linked: linked,
		}
		switch row, has := byEmployee[id]; {
		case has:
			p.Status, p.Attempts, p.SentAt, p.Error = row.Status, row.Attempts, row.SentAt, row.Error
		case !p.Changed:
			p.Status = deliveryUnchanged
		case linked:
			p.Status = deliveryLinkedLate
		default:
			p.Status = deliveryNoLink
		}
		out.People = append(out.People, p)
	}
	writeJSON(w, http.StatusOK, out)
}
