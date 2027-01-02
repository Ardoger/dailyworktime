package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ardoger/dailyworktime/internal/review"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/workflow"
)

// Limits of one correction request (SEGURIDAD criterion 6).
const (
	maxCellEdits = 300
	maxRowEdits  = 100
	maxTextRunes = 200
	// Weeks the admin may assign: from two years back to one year ahead.
	maxWeeksBack  = 2
	maxWeeksAhead = 1
)

const (
	msgUploadState   = "la imagen no está en revisión (o publicada): no admite esta operación"
	msgEditEmpty     = "envía al menos una corrección"
	msgPublishIssues = "la imagen tiene pendientes que impiden publicarla"
)

// editError is a correction the admin has to change: it answers 400 with its
// message.
type editError string

func (e editError) Error() string { return string(e) }

func editErrorf(format string, a ...any) error { return editError(fmt.Sprintf(format, a...)) }

// editFail answers the error of a correction.
func editFail(w http.ResponseWriter, r *http.Request, err error) {
	var ee editError
	switch {
	case errors.As(err, &ee):
		badRequest(w, string(ee))
	case errors.Is(err, store.ErrBadState):
		writeError(w, http.StatusConflict, msgUploadState)
	default:
		storeFail(w, r, err, storeMsgs{invalidRef: "la corrección apunta a algo que ya no existe"})
	}
}

// ---- upload detail ----

type cellJSON struct {
	Day              int      `json:"day"`
	RawText          string   `json:"raw_text"`
	ColorHex         string   `json:"color_hex"`
	Mutator          string   `json:"mutator"`
	Confidence       *float64 `json:"confidence"`
	CorrectedByAdmin bool     `json:"corrected_by_admin"`
	Kind             string   `json:"kind"`
	StatusCode       string   `json:"status_code"`
	Entry            *string  `json:"entry"`
	LunchStart       *string  `json:"lunch_start"`
	LunchEnd         *string  `json:"lunch_end"`
	LunchText        string   `json:"lunch_text"`
	LunchTentative   bool     `json:"lunch_tentative"`
	Note             string   `json:"note"`
	ParseError       string   `json:"parse_error"`
	Warnings         []string `json:"warnings"`
}

type rowJSON struct {
	Row        int        `json:"row"`
	Kind       string     `json:"kind"`
	RawName    string     `json:"raw_name"`
	ZoneName   string     `json:"zone_name"`
	ZoneID     *int64     `json:"zone_id"`
	EmployeeID *int64     `json:"employee_id"`
	Proposal   string     `json:"proposal"`
	Warnings   []string   `json:"warnings"`
	Cells      []cellJSON `json:"cells"`
	// Ignored marks an employee row of an inactive zone that is not published.
	Ignored bool `json:"ignored"`
}

type uploadConflictJSON struct {
	ZoneName  string   `json:"zone_name"`
	ZoneID    *int64   `json:"zone_id"`
	Day       int      `json:"day"`
	Kind      string   `json:"kind"`
	Label     string   `json:"label"`
	Possible  bool     `json:"possible"`
	Detail    string   `json:"detail"`
	Employees []string `json:"employees"`
}

type extractionJSON struct {
	Warnings  []string             `json:"warnings"`
	Rows      []rowJSON            `json:"rows"`
	Conflicts []uploadConflictJSON `json:"conflicts"`
	// Problems are what still keeps the upload from being published.
	Problems []string `json:"problems"`
}

type uploadDetailJSON struct {
	uploadJSON
	extractionJSON
}

// clockText formats minutes since midnight as HH:MM.
func clockText(m int) string { return schedule.Clock(((m % 1440) + 1440) % 1440).HHMM() }

func optClock(m *int) *string {
	if m == nil {
		return nil
	}
	s := clockText(*m)
	return &s
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// extractionResponse maps the extraction for the review. The catalog decides,
// at this moment, which rows are ignored (inactive zones that are not
// published): they carry no pending warnings and their conflicts are left out.
func extractionResponse(ex store.Extraction, cat workflow.Catalog) extractionJSON {
	out := extractionJSON{
		Warnings: nonNilStrings(ex.Warnings), Rows: make([]rowJSON, len(ex.Rows)),
		Conflicts: make([]uploadConflictJSON, 0, len(ex.Conflicts)), Problems: []string{},
	}
	for i, r := range ex.Rows {
		row := rowJSON{
			Row: r.Index, Kind: r.Kind, RawName: r.RawName, ZoneName: r.ZoneName, ZoneID: r.ZoneID,
			EmployeeID: r.EmployeeID, Proposal: r.Proposal, Warnings: nonNilStrings(r.Warnings), Cells: []cellJSON{},
		}
		ignored := cat.Ignores(r.ZoneID)
		switch {
		case ignored && r.Kind == review.KindZone:
			row.Warnings = inactiveZoneWarnings(r)
		case ignored && r.Kind == review.KindEmployee:
			row.Ignored, row.Warnings = true, []string{}
		}
		for _, c := range r.Cells {
			cell := cellJSON{
				Day: c.Day, RawText: c.RawText, ColorHex: c.ColorHex, Mutator: c.MutatorCode, Confidence: c.Confidence,
				CorrectedByAdmin: c.CorrectedByAdmin, Kind: c.DraftKind, StatusCode: c.StatusCode, Entry: optClock(c.Entry),
				LunchStart: optClock(c.LunchStart), LunchEnd: optClock(c.LunchEnd), LunchTentative: c.LunchTentative,
				Note: c.Note, ParseError: c.ParseError, Warnings: nonNilStrings(c.Warnings),
			}
			if c.LunchStart != nil && c.LunchEnd != nil {
				lunch := schedule.Lunch{Start: schedule.Clock(*c.LunchStart), End: schedule.Clock(*c.LunchEnd), Tentative: c.LunchTentative}
				cell.LunchText = lunch.Text()
			}
			if row.Ignored {
				cell.Warnings = []string{}
			}
			row.Cells = append(row.Cells, cell)
		}
		out.Rows[i] = row
	}
	for _, c := range ex.Conflicts {
		if cat.Ignores(c.ZoneID) {
			continue
		}
		label := schedule.Conflict{Kind: schedule.ConflictKind(c.Kind), Possible: c.Possible}.Label()
		out.Conflicts = append(out.Conflicts, uploadConflictJSON{
			ZoneName: c.ZoneName, ZoneID: c.ZoneID, Day: c.Day, Kind: c.Kind, Label: label, Possible: c.Possible,
			Detail: c.Detail, Employees: nonNilStrings(c.Employees),
		})
	}
	return out
}

// inactiveZoneWarnings replaces the "zone is inactive" warning of a zone row
// with the one that says its rows are not published.
func inactiveZoneWarnings(r store.UploadRow) []string {
	stale := fmt.Sprintf("La zona %s está inactiva.", r.ZoneName)
	out := make([]string, 0, len(r.Warnings)+1)
	for _, w := range r.Warnings {
		if w != stale {
			out = append(out, w)
		}
	}
	return append(out, fmt.Sprintf("La zona %s está inactiva: sus filas no se publican.", r.ZoneName))
}

// publishable reports whether an upload in this status can be corrected and
// published.
func publishable(status string) bool {
	return status == store.UploadReview || status == store.UploadPublished
}

// problemsOf lists what keeps the upload from being published with the
// current rules and the catalog cat.
func (u *uploadsAPI) problemsOf(ctx context.Context, up store.Upload, ex store.Extraction, cat workflow.Catalog) ([]string, error) {
	if !publishable(up.Status) {
		return []string{}, nil
	}
	rules, err := u.st.LoadRules(ctx)
	if err != nil {
		return nil, err
	}
	_, problems, err := workflow.Build(up.WeekStart, &up.ID, ex, cat, rules)
	if err != nil {
		return nil, err
	}
	return nonNilStrings(problems), nil
}

// writeDetail answers with the upload, its extraction and what is pending.
func (u *uploadsAPI) writeDetail(w http.ResponseWriter, r *http.Request, id int64, status int) {
	ctx := r.Context()
	up, err := u.st.Upload(ctx, id)
	if err != nil {
		storeFail(w, r, err, storeMsgs{})
		return
	}
	ex, err := u.st.UploadExtraction(ctx, id)
	if err != nil {
		storeFail(w, r, err, storeMsgs{})
		return
	}
	cat, err := workflow.LoadCatalog(ctx, u.st)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	out := uploadDetailJSON{uploadJSON: uploadResponse(up), extractionJSON: extractionResponse(ex, cat)}
	if len(ex.Rows) > 0 {
		if out.Problems, err = u.problemsOf(ctx, up, ex, cat); err != nil {
			writeInternalError(w, r, err)
			return
		}
	}
	writeJSON(w, status, out)
}

// ---- cells ----

type cellEditJSON struct {
	Row     *int    `json:"row"`
	Day     *int    `json:"day"`
	Text    *string `json:"text"`
	Mutator *string `json:"mutator"`
}

type cellsBody struct {
	Cells []cellEditJSON `json:"cells"`
}

type cellEdit struct {
	row, day int
	text     *string
	mutator  *string
}

// validateCellEdits checks every correction of the body. Mutator codes are
// matched with the active ones of the catalog and stored as written there;
// "" removes the mutator.
func validateCellEdits(body cellsBody, mutators []store.Mutator) ([]cellEdit, string) {
	if len(body.Cells) == 0 {
		return nil, msgEditEmpty
	}
	if len(body.Cells) > maxCellEdits {
		return nil, fmt.Sprintf("se admiten hasta %d celdas por solicitud", maxCellEdits)
	}
	codes := map[string]string{}
	for _, m := range mutators {
		if m.Active {
			codes[strings.ToLower(m.Code)] = m.Code
		}
	}
	out := make([]cellEdit, 0, len(body.Cells))
	for i, c := range body.Cells {
		n := i + 1
		switch {
		case c.Row == nil || *c.Row < 0:
			return nil, fmt.Sprintf("celda %d: falta la fila (desde 0)", n)
		case c.Day == nil || *c.Day < 1 || *c.Day > 7:
			return nil, fmt.Sprintf("celda %d: el día debe estar entre 1 y 7", n)
		case c.Text == nil && c.Mutator == nil:
			return nil, fmt.Sprintf("celda %d: indica el texto, el mutador o ambos", n)
		}
		ed := cellEdit{row: *c.Row, day: *c.Day}
		if c.Text != nil {
			text, msg := cleanText("el texto de la celda", *c.Text, 0, maxTextRunes)
			if msg != "" {
				return nil, fmt.Sprintf("celda %d: %s", n, msg)
			}
			ed.text = &text
		}
		if c.Mutator != nil {
			code := ""
			if m := strings.TrimSpace(*c.Mutator); m != "" {
				var ok bool
				if code, ok = codes[strings.ToLower(m)]; !ok {
					return nil, fmt.Sprintf("celda %d: el mutador no existe o está inactivo", n)
				}
			}
			ed.mutator = &code
		}
		out = append(out, ed)
	}
	return out, ""
}

func rowPos(ex *store.Extraction, index int) int {
	for i := range ex.Rows {
		if ex.Rows[i].Index == index {
			return i
		}
	}
	return -1
}

func applyCellEdits(ex *store.Extraction, edits []cellEdit) ([]map[string]any, error) {
	audit := make([]map[string]any, 0, len(edits))
	for _, ed := range edits {
		pos := rowPos(ex, ed.row)
		if pos < 0 || ex.Rows[pos].Kind != review.KindEmployee {
			return nil, editErrorf("la fila %d no es una fila de colaborador", ed.row+1)
		}
		var cell *store.UploadCell
		for i := range ex.Rows[pos].Cells {
			if ex.Rows[pos].Cells[i].Day == ed.day {
				cell = &ex.Rows[pos].Cells[i]
			}
		}
		if cell == nil {
			return nil, editErrorf("la fila %d no tiene el día %d", ed.row+1, ed.day)
		}
		entry := map[string]any{"row": ed.row, "day": ed.day}
		if ed.text != nil {
			cell.RawText = *ed.text
			entry["text"] = *ed.text
		}
		if ed.mutator != nil {
			cell.MutatorCode = *ed.mutator
			entry["mutator"] = *ed.mutator
		}
		// The admin looked at this cell: the doubts the extraction had are settled.
		cell.CorrectedByAdmin, cell.Warnings = true, nil
		audit = append(audit, entry)
	}
	return audit, nil
}

func (u *uploadsAPI) putCells(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body cellsBody
	if !decodeJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	mutators, err := u.st.Mutators(ctx)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	edits, msg := validateCellEdits(body, mutators)
	if msg != "" {
		badRequest(w, msg)
		return
	}
	rules, err := u.st.LoadRules(ctx)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	inactive, err := u.includeInactiveZones(ctx)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	err = u.st.EditUpload(ctx, id, adminID(r), "upload.cells.update", func(ctx context.Context, e *store.UploadEdit) (any, error) {
		audit, err := applyCellEdits(e.Extraction, edits)
		if err != nil {
			return nil, err
		}
		if err := redraft(ctx, e, rules, inactive); err != nil {
			return nil, err
		}
		return map[string]any{"cells": audit}, nil
	})
	if err != nil {
		editFail(w, r, err)
		return
	}
	u.writeDetail(w, r, id, http.StatusOK)
}

// redraft computes the draft and the conflicts again inside the correction.
func redraft(ctx context.Context, e *store.UploadEdit, rules schedule.Rules, includeInactiveZones bool) error {
	emps, err := e.Employees(ctx)
	if err != nil {
		return err
	}
	zones, err := e.Zones(ctx)
	if err != nil {
		return err
	}
	workflow.Redraft(e.Extraction, workflow.Catalog{Zones: zones, Employees: emps, IncludeInactiveZones: includeInactiveZones}, rules)
	return nil
}

// includeInactiveZones reads the include_inactive_zones setting.
func (u *uploadsAPI) includeInactiveZones(ctx context.Context) (bool, error) {
	st, err := u.st.Settings(ctx)
	return st.IncludeInactiveZones, err
}

// ---- rows ----

type rowEditJSON struct {
	Row            *int   `json:"row"`
	EmployeeID     *int64 `json:"employee_id"`
	ZoneID         *int64 `json:"zone_id"`
	AcceptProposal bool   `json:"accept_proposal"`
}

type rowsBody struct {
	Rows []rowEditJSON `json:"rows"`
}

type rowEdit struct {
	row        int
	employeeID int64
	zoneID     int64
	accept     bool
}

// validateRowEdits checks that every correction does exactly one thing:
// assign an employee, change the zone, or accept the proposed new one.
func validateRowEdits(body rowsBody) ([]rowEdit, string) {
	if len(body.Rows) == 0 {
		return nil, msgEditEmpty
	}
	if len(body.Rows) > maxRowEdits {
		return nil, fmt.Sprintf("se admiten hasta %d filas por solicitud", maxRowEdits)
	}
	out := make([]rowEdit, 0, len(body.Rows))
	for i, x := range body.Rows {
		n := i + 1
		if x.Row == nil || *x.Row < 0 {
			return nil, fmt.Sprintf("fila %d: falta el índice de la fila (desde 0)", n)
		}
		ed := rowEdit{row: *x.Row, accept: x.AcceptProposal}
		actions := 0
		if x.EmployeeID != nil {
			actions++
			if *x.EmployeeID <= 0 {
				return nil, fmt.Sprintf("fila %d: colaborador inválido", n)
			}
			ed.employeeID = *x.EmployeeID
		}
		if x.ZoneID != nil {
			actions++
			if *x.ZoneID <= 0 {
				return nil, fmt.Sprintf("fila %d: zona inválida", n)
			}
			ed.zoneID = *x.ZoneID
		}
		if x.AcceptProposal {
			actions++
		}
		if actions != 1 {
			return nil, fmt.Sprintf("fila %d: indica una sola acción (employee_id, zone_id o accept_proposal)", n)
		}
		out = append(out, ed)
	}
	return out, ""
}

// rowsCatalog is the catalog the row corrections work with; the rows they
// create are added to it, so a later correction of the same request sees them.
type rowsCatalog struct {
	zones map[int64]store.Zone
	emps  map[int64]store.Employee
}

// setZone gives the row its zone. A zone row passes it on to the employee
// rows below it, up to the next zone row; an employee that belongs to another
// zone is let go, for the admin to choose again.
func setZone(ex *store.Extraction, pos int, z store.Zone, cat *rowsCatalog) {
	apply := func(r *store.UploadRow) {
		id := z.ID
		r.ZoneID, r.ZoneName = &id, z.Name
		if r.Kind == review.KindEmployee && r.EmployeeID != nil {
			if emp, ok := cat.emps[*r.EmployeeID]; !ok || emp.ZoneID != z.ID {
				r.EmployeeID = nil
			}
		}
	}
	row := &ex.Rows[pos]
	apply(row)
	row.Proposal, row.Warnings = "", nil
	if row.Kind != review.KindZone {
		return
	}
	for j := pos + 1; j < len(ex.Rows) && ex.Rows[j].Kind != review.KindZone; j++ {
		if ex.Rows[j].Kind == review.KindEmployee {
			apply(&ex.Rows[j])
		}
	}
}

func assignEmployee(row *store.UploadRow, emp store.Employee, cat *rowsCatalog) {
	id := emp.ID
	row.EmployeeID, row.Proposal, row.Warnings = &id, "", nil
	if row.ZoneID == nil {
		if z, ok := cat.zones[emp.ZoneID]; ok {
			zid := z.ID
			row.ZoneID, row.ZoneName = &zid, z.Name
		}
	}
}

func applyRowEdits(ctx context.Context, e *store.UploadEdit, edits []rowEdit) ([]map[string]any, error) {
	zones, err := e.Zones(ctx)
	if err != nil {
		return nil, err
	}
	emps, err := e.Employees(ctx)
	if err != nil {
		return nil, err
	}
	cat := &rowsCatalog{zones: make(map[int64]store.Zone, len(zones)), emps: make(map[int64]store.Employee, len(emps))}
	for _, z := range zones {
		cat.zones[z.ID] = z
	}
	for _, x := range emps {
		cat.emps[x.ID] = x
	}

	ex := e.Extraction
	audit := make([]map[string]any, 0, len(edits))
	for _, ed := range edits {
		pos := rowPos(ex, ed.row)
		if pos < 0 {
			return nil, editErrorf("la fila %d no existe", ed.row+1)
		}
		row := &ex.Rows[pos]
		entry := map[string]any{"row": ed.row}
		switch {
		case ed.employeeID > 0:
			emp, ok := cat.emps[ed.employeeID]
			switch {
			case row.Kind != review.KindEmployee:
				return nil, editErrorf("la fila %d no es una fila de colaborador", ed.row+1)
			case !ok:
				return nil, editErrorf("fila %d: el colaborador no existe", ed.row+1)
			case !emp.Active:
				return nil, editErrorf("fila %d: %s está inactivo", ed.row+1, emp.DisplayName)
			case row.ZoneID != nil && *row.ZoneID != emp.ZoneID:
				return nil, editErrorf("fila %d: %s pertenece a otra zona; cambia primero la zona de la fila", ed.row+1, emp.DisplayName)
			}
			assignEmployee(row, emp, cat)
			entry["employee_id"] = emp.ID

		case ed.zoneID > 0:
			z, ok := cat.zones[ed.zoneID]
			switch {
			case row.Kind == review.KindEmpty:
				return nil, editErrorf("la fila %d está vacía: no tiene zona", ed.row+1)
			case !ok:
				return nil, editErrorf("fila %d: la zona no existe", ed.row+1)
			case !z.Active:
				return nil, editErrorf("fila %d: la zona %s está inactiva", ed.row+1, z.Name)
			}
			setZone(ex, pos, z, cat)
			entry["zone_id"] = z.ID

		default:
			if err := acceptProposal(ctx, e, pos, cat); err != nil {
				return nil, err
			}
			entry["accept_proposal"] = true
			if row.EmployeeID != nil {
				entry["employee_id"] = *row.EmployeeID
			}
			if row.ZoneID != nil {
				entry["zone_id"] = *row.ZoneID
			}
		}
		audit = append(audit, entry)
	}
	return audit, nil
}

// acceptProposal creates the zone or the employee the extraction proposed
// for the row at pos and assigns it.
func acceptProposal(ctx context.Context, e *store.UploadEdit, pos int, cat *rowsCatalog) error {
	ex := e.Extraction
	row := &ex.Rows[pos]
	n := row.Index + 1
	switch row.Proposal {
	case review.ProposeZone:
		name, msg := cleanText("el nombre de la zona", row.RawName, 1, 60)
		if msg != "" {
			return editErrorf("fila %d: %s", n, msg)
		}
		z, err := e.CreateZone(ctx, name)
		if errors.Is(err, store.ErrDuplicate) {
			return editErrorf("fila %d: ya existe una zona llamada «%s»; asígnala con zone_id", n, name)
		}
		if err != nil {
			return err
		}
		cat.zones[z.ID] = z
		setZone(ex, pos, z, cat)
	case review.ProposeEmployee:
		if row.ZoneID == nil {
			return editErrorf("fila %d: asigna primero la zona de la fila", n)
		}
		name, msg := cleanText("el nombre del colaborador", row.RawName, 1, 80)
		if msg == "" && schedule.NormalizeName(name) == "" {
			msg = "el nombre del colaborador no tiene letras ni números"
		}
		if msg != "" {
			return editErrorf("fila %d: %s", n, msg)
		}
		emp, err := e.CreateEmployee(ctx, *row.ZoneID, name)
		if errors.Is(err, store.ErrDuplicate) {
			return editErrorf("fila %d: «%s» ya existe en %s; asígnalo con employee_id", n, name, row.ZoneName)
		}
		if err != nil {
			return err
		}
		cat.emps[emp.ID] = emp
		assignEmployee(row, emp, cat)
	default:
		return editErrorf("fila %d: no tiene un alta propuesta", n)
	}
	return nil
}

func (u *uploadsAPI) putRows(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body rowsBody
	if !decodeJSON(w, r, &body) {
		return
	}
	edits, msg := validateRowEdits(body)
	if msg != "" {
		badRequest(w, msg)
		return
	}
	ctx := r.Context()
	rules, err := u.st.LoadRules(ctx)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	inactive, err := u.includeInactiveZones(ctx)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	err = u.st.EditUpload(ctx, id, adminID(r), "upload.rows.update", func(ctx context.Context, e *store.UploadEdit) (any, error) {
		audit, err := applyRowEdits(ctx, e, edits)
		if err != nil {
			return nil, err
		}
		if err := redraft(ctx, e, rules, inactive); err != nil {
			return nil, err
		}
		return map[string]any{"rows": audit}, nil
	})
	if err != nil {
		editFail(w, r, err)
		return
	}
	u.writeDetail(w, r, id, http.StatusOK)
}

// ---- week ----

type weekBody struct {
	WeekStart *string `json:"week_start"`
}

// parseWeekStart reads a Monday "YYYY-MM-DD".
func parseWeekStart(s string) (time.Time, bool) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil || t.Weekday() != time.Monday {
		return time.Time{}, false
	}
	return t, true
}

func (u *uploadsAPI) putWeek(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body weekBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.WeekStart == nil {
		badRequest(w, "falta week_start (el lunes de la semana, AAAA-MM-DD)")
		return
	}
	week, ok := parseWeekStart(*body.WeekStart)
	if !ok {
		badRequest(w, "week_start debe ser un lunes con el formato AAAA-MM-DD")
		return
	}
	now := u.now()
	if week.Before(now.AddDate(-maxWeeksBack, 0, 0)) || week.After(now.AddDate(maxWeeksAhead, 0, 0)) {
		badRequest(w, "la semana está fuera del rango permitido (dos años atrás, un año adelante)")
		return
	}
	ctx := r.Context()
	rules, err := u.st.LoadRules(ctx)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	inactive, err := u.includeInactiveZones(ctx)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	err = u.st.EditUpload(ctx, id, adminID(r), "upload.week.update", func(ctx context.Context, e *store.UploadEdit) (any, error) {
		// A published week is corrected by recalculating it, not by moving its image.
		if e.Upload.Status != store.UploadReview {
			return nil, store.ErrBadState
		}
		from := e.Upload.WeekStart.Format(time.DateOnly)
		e.Upload.WeekStart = week
		if err := redraft(ctx, e, rules, inactive); err != nil {
			return nil, err
		}
		return map[string]any{"from": from, "to": week.Format(time.DateOnly)}, nil
	})
	if err != nil {
		editFail(w, r, err)
		return
	}
	u.writeDetail(w, r, id, http.StatusOK)
}

// ---- publish ----

type problemsJSON struct {
	Error    string   `json:"error"`
	Problems []string `json:"problems"`
}

// publish checks that the upload can be published now and queues the
// publish job; the upload becomes published when the job finishes.
func (u *uploadsAPI) publish(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	up, err := u.st.Upload(ctx, id)
	if err != nil {
		storeFail(w, r, err, storeMsgs{})
		return
	}
	if !publishable(up.Status) {
		writeError(w, http.StatusConflict, msgUploadState)
		return
	}
	ex, err := u.st.UploadExtraction(ctx, id)
	if err != nil {
		storeFail(w, r, err, storeMsgs{})
		return
	}
	cat, err := workflow.LoadCatalog(ctx, u.st)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	problems, err := u.problemsOf(ctx, up, ex, cat)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	if len(problems) > 0 {
		writeJSON(w, http.StatusConflict, problemsJSON{Error: msgPublishIssues, Problems: problems})
		return
	}
	var admin int64
	if a := adminID(r); a != nil {
		admin = *a
	}
	err = u.st.QueuePublish(ctx, id, adminID(r), func(ctx context.Context, tx pgx.Tx) error {
		return u.jobs.EnqueuePublish(ctx, tx, id, admin)
	})
	if err != nil {
		editFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, uploadResponse(up))
}
