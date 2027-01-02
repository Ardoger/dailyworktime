package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// configAPI serves the rules and catalogs under /api/admin. Every body is
// validated here, in the server, whatever the page already checked; every
// change is audited by the store in the same transaction.
type configAPI struct {
	st *store.Store
}

func (c *configAPI) routes(r chi.Router) {
	r.Get("/config/day-rules", c.getDayRules)
	r.Put("/config/day-rules", c.putDayRules)
	r.Get("/config/settings", c.getSettings)
	r.Put("/config/settings", c.putSettings)

	r.Get("/config/mutators", c.listMutators)
	r.Post("/config/mutators", c.createMutator)
	r.Get("/config/mutators/{id}", c.getMutator)
	r.Put("/config/mutators/{id}", c.updateMutator)
	r.Delete("/config/mutators/{id}", c.deleteMutator)

	r.Get("/config/statuses", c.listStatuses)
	r.Post("/config/statuses", c.createStatus)
	r.Get("/config/statuses/{id}", c.getStatus)
	r.Put("/config/statuses/{id}", c.updateStatus)
	r.Delete("/config/statuses/{id}", c.deleteStatus)

	r.Get("/zones", c.listZones)
	r.Post("/zones", c.createZone)
	r.Get("/zones/{id}", c.getZone)
	r.Put("/zones/{id}", c.updateZone)
	r.Delete("/zones/{id}", c.deleteZone)

	r.Get("/employees", c.listEmployees)
	r.Post("/employees", c.createEmployee)
	r.Get("/employees/{id}", c.getEmployee)
	r.Put("/employees/{id}", c.updateEmployee)
	r.Delete("/employees/{id}", c.deleteEmployee)
}

// ---- shared helpers ----

// adminID is the signed-in admin, taken from the session only.
func adminID(r *http.Request) *int64 {
	sess, ok := sessionFrom(r)
	if !ok {
		return nil
	}
	id := sess.SubjectID
	return &id
}

func badRequest(w http.ResponseWriter, msg string) { writeError(w, http.StatusBadRequest, msg) }

// pathID reads the {id} of the URL; a bad one has already been answered.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, msgNotFound)
		return 0, false
	}
	return id, true
}

// storeMsgs are the user messages for the errors a store call may return.
type storeMsgs struct {
	duplicate  string
	invalidRef string
	protected  string
	conflict   string
}

// storeFail answers a store error: known ones with their message, the rest as 500.
func storeFail(w http.ResponseWriter, r *http.Request, err error, m storeMsgs) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, msgNotFound)
	case errors.Is(err, store.ErrDuplicate) && m.duplicate != "":
		badRequest(w, m.duplicate)
	case errors.Is(err, store.ErrInvalidRef) && m.invalidRef != "":
		badRequest(w, m.invalidRef)
	case errors.Is(err, store.ErrProtected) && m.protected != "":
		badRequest(w, m.protected)
	case errors.Is(err, store.ErrReferenced) && m.conflict != "":
		writeError(w, http.StatusConflict, m.conflict)
	default:
		writeInternalError(w, r, err)
	}
}

// cleanText trims s and checks its length in characters; control characters
// and invalid UTF-8 are rejected. The message is empty when s is fine.
func cleanText(label, s string, minLen, maxLen int) (string, string) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", label + " contiene caracteres no permitidos"
	}
	if n := utf8.RuneCountInString(s); n < minLen || n > maxLen {
		if minLen == 1 {
			return "", label + " es obligatorio y admite hasta " + strconv.Itoa(maxLen) + " caracteres"
		}
		return "", label + " debe tener entre " + strconv.Itoa(minLen) + " y " + strconv.Itoa(maxLen) + " caracteres"
	}
	return s, ""
}

func inRange(label string, n, lo, hi int) string {
	if n < lo || n > hi {
		return label + " debe estar entre " + strconv.Itoa(lo) + " y " + strconv.Itoa(hi)
	}
	return ""
}

var hhmmRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// parseHHMM reads a strict 24-hour "HH:MM".
func parseHHMM(label, s string) (schedule.Clock, string) {
	if !hhmmRe.MatchString(s) {
		return 0, label + " debe tener el formato HH:MM (de 00:00 a 23:59)"
	}
	c, err := schedule.ParseClock(s)
	if err != nil {
		return 0, label + " no es una hora válida"
	}
	return c, ""
}

// nullableInt tells a JSON null apart from an absent field.
type nullableInt struct {
	Set   bool
	Value *int
}

func (n *nullableInt) UnmarshalJSON(b []byte) error {
	n.Set = true
	if string(b) == "null" {
		n.Value = nil
		return nil
	}
	var v int
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	n.Value = &v
	return nil
}

// ---- day rules ----

type dayRuleJSON struct {
	Day             *int    `json:"day"`
	EntryNormal     *string `json:"entry_normal"`
	EntryShortLunch *string `json:"entry_short_lunch"`
}

type dayRulesBody struct {
	Days []dayRuleJSON `json:"days"`
}

func dayRulesResponse(days []store.DayRule) map[string]any {
	out := make([]map[string]any, len(days))
	for i, d := range days {
		out[i] = map[string]any{"day": d.Day, "entry_normal": d.EntryNormal.HHMM(), "entry_short_lunch": d.EntryShortLunch.HHMM()}
	}
	return map[string]any{"days": out}
}

func (c *configAPI) getDayRules(w http.ResponseWriter, r *http.Request) {
	days, err := c.st.DayRules(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dayRulesResponse(days))
}

func (c *configAPI) putDayRules(w http.ResponseWriter, r *http.Request) {
	var body dayRulesBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if len(body.Days) != 7 {
		badRequest(w, "se esperan los 7 días de la semana")
		return
	}
	var seen [8]bool
	days := make([]store.DayRule, 0, 7)
	for _, d := range body.Days {
		if d.Day == nil || d.EntryNormal == nil || d.EntryShortLunch == nil {
			badRequest(w, "cada día necesita day, entry_normal y entry_short_lunch")
			return
		}
		if *d.Day < 1 || *d.Day > 7 || seen[*d.Day] {
			badRequest(w, "los días deben ser del 1 (lunes) al 7 (domingo), sin repetir")
			return
		}
		seen[*d.Day] = true
		name := schedule.Day(*d.Day).String()
		normal, msg := parseHHMM("la entrada normal de "+name, *d.EntryNormal)
		if msg != "" {
			badRequest(w, msg)
			return
		}
		short, msg := parseHHMM("la entrada con comida corta de "+name, *d.EntryShortLunch)
		if msg != "" {
			badRequest(w, msg)
			return
		}
		days = append(days, store.DayRule{Day: *d.Day, EntryNormal: normal, EntryShortLunch: short})
	}
	if err := c.st.SetDayRules(r.Context(), adminID(r), days); err != nil {
		writeInternalError(w, r, err)
		return
	}
	c.getDayRules(w, r)
}

// ---- settings ----

type settingsBody struct {
	Timezone              *string `json:"timezone"`
	WeekCutoff            *string `json:"week_cutoff"`
	ShortLunchMinutes     *int    `json:"short_lunch_minutes"`
	TentativeLunchMinutes *int    `json:"tentative_lunch_minutes"`
	RestLimit             *int    `json:"rest_limit"`
	AMFrom                *int    `json:"am_from"`
	AMTo                  *int    `json:"am_to"`
	// MaxExtractionsPerDay is optional in a PUT: absent keeps the current cap.
	MaxExtractionsPerDay *int `json:"max_extractions_per_day"`
	// IncludeInactiveZones is optional in a PUT too: absent keeps the current value.
	IncludeInactiveZones *bool `json:"include_inactive_zones"`
	// AutoPublish is optional in a PUT as well: absent keeps the current value.
	AutoPublish *bool `json:"auto_publish"`
}

// maxExtractionsCap bounds max_extractions_per_day.
const maxExtractionsCap = 1000

func settingsResponse(s store.Settings) settingsBody {
	return settingsBody{
		Timezone: &s.Timezone, WeekCutoff: ptr(s.WeekCutoff.HHMM()),
		ShortLunchMinutes: &s.ShortLunchMinutes, TentativeLunchMinutes: &s.TentativeLunchMinutes,
		RestLimit: &s.RestLimit, AMFrom: &s.AMFrom, AMTo: &s.AMTo, MaxExtractionsPerDay: &s.MaxExtractionsPerDay,
		IncludeInactiveZones: &s.IncludeInactiveZones, AutoPublish: &s.AutoPublish,
	}
}

func ptr[T any](v T) *T { return &v }

func (c *configAPI) getSettings(w http.ResponseWriter, r *http.Request) {
	s, err := c.st.Settings(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, settingsResponse(s))
}

func (c *configAPI) putSettings(w http.ResponseWriter, r *http.Request) {
	var b settingsBody
	if !decodeJSON(w, r, &b) {
		return
	}
	if b.Timezone == nil || b.WeekCutoff == nil || b.ShortLunchMinutes == nil || b.TentativeLunchMinutes == nil ||
		b.RestLimit == nil || b.AMFrom == nil || b.AMTo == nil {
		badRequest(w, "faltan campos: se esperan timezone, week_cutoff, short_lunch_minutes, tentative_lunch_minutes, rest_limit, am_from y am_to")
		return
	}
	tz := strings.TrimSpace(*b.Timezone)
	if tz == "" || len(tz) > 64 || tz == "Local" || strings.ContainsAny(tz, "\\\x00") {
		badRequest(w, "la zona horaria no es válida")
		return
	}
	if _, err := time.LoadLocation(tz); err != nil {
		badRequest(w, "la zona horaria no es reconocida (usa un nombre como America/Mexico_City)")
		return
	}
	cutoff, msg := parseHHMM("la hora de corte semanal", *b.WeekCutoff)
	if msg == "" {
		msg = firstMsg(
			inRange("la comida corta (minutos)", *b.ShortLunchMinutes, 1, 480),
			inRange("la comida tentativa (minutos)", *b.TentativeLunchMinutes, 1, 480),
			inRange("el límite de descansos", *b.RestLimit, 0, 100),
			inRange("la hora de inicio de la mañana", *b.AMFrom, 1, 11),
			inRange("la hora de fin de la mañana", *b.AMTo, 1, 11),
		)
	}
	if msg == "" && *b.AMFrom > *b.AMTo {
		msg = "la mañana debe empezar antes de terminar (am_from ≤ am_to)"
	}
	if msg == "" && b.MaxExtractionsPerDay != nil {
		msg = inRange("el tope diario de extracciones", *b.MaxExtractionsPerDay, 0, maxExtractionsCap)
	}
	if msg != "" {
		badRequest(w, msg)
		return
	}
	maxExtractions, includeInactive, autoPublish := b.MaxExtractionsPerDay, b.IncludeInactiveZones, b.AutoPublish
	if maxExtractions == nil || includeInactive == nil || autoPublish == nil {
		cur, err := c.st.Settings(r.Context())
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		if maxExtractions == nil {
			maxExtractions = &cur.MaxExtractionsPerDay
		}
		if includeInactive == nil {
			includeInactive = &cur.IncludeInactiveZones
		}
		if autoPublish == nil {
			autoPublish = &cur.AutoPublish
		}
	}
	err := c.st.SetSettings(r.Context(), adminID(r), store.Settings{
		Timezone: tz, WeekCutoff: cutoff, ShortLunchMinutes: *b.ShortLunchMinutes,
		TentativeLunchMinutes: *b.TentativeLunchMinutes, RestLimit: *b.RestLimit, AMFrom: *b.AMFrom, AMTo: *b.AMTo,
		MaxExtractionsPerDay: *maxExtractions, IncludeInactiveZones: *includeInactive, AutoPublish: *autoPublish,
	})
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	c.getSettings(w, r)
}

func firstMsg(msgs ...string) string {
	for _, m := range msgs {
		if m != "" {
			return m
		}
	}
	return ""
}

// ---- mutators ----

type mutatorBody struct {
	Code           *string `json:"code"`
	Name           *string `json:"name"`
	ColorHex       *string `json:"color_hex"`
	EntryOffsetMin *int    `json:"entry_offset_min"`
	Active         *bool   `json:"active"`
	SortOrder      *int    `json:"sort_order"`
}

var mutatorCodeRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// merge overlays the fields present in the body on base and validates the result.
func (b mutatorBody) merge(base store.Mutator) (store.Mutator, string) {
	m := base
	var msg string
	if b.Code != nil {
		m.Code = strings.ToLower(strings.TrimSpace(*b.Code))
	}
	if b.Name != nil {
		if m.Name, msg = cleanText("el nombre", *b.Name, 1, 40); msg != "" {
			return m, msg
		}
	}
	if b.ColorHex != nil {
		m.ColorHex = strings.ToUpper(strings.TrimSpace(*b.ColorHex))
	}
	if b.EntryOffsetMin != nil {
		m.EntryOffsetMin = *b.EntryOffsetMin
	}
	if b.Active != nil {
		m.Active = *b.Active
	}
	if b.SortOrder != nil {
		m.SortOrder = *b.SortOrder
	}
	switch {
	case !mutatorCodeRe.MatchString(m.Code):
		return m, "el código es obligatorio: letras minúsculas, números o _, empieza con letra, hasta 32 caracteres"
	case m.Name == "":
		return m, "el nombre es obligatorio"
	case !schedule.ValidColorHex(m.ColorHex):
		return m, "el color debe tener el formato #RRGGBB"
	}
	return m, firstMsg(
		inRange("el ajuste de entrada (minutos)", m.EntryOffsetMin, -schedule.MaxOffsetMin, schedule.MaxOffsetMin),
		inRange("el orden", m.SortOrder, 0, 10000),
	)
}

var mutatorMsgs = storeMsgs{duplicate: "ya existe un mutador con ese código"}

func (c *configAPI) listMutators(w http.ResponseWriter, r *http.Request) {
	list, err := c.st.Mutators(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mutators": list})
}

func (c *configAPI) getMutator(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	m, err := c.st.Mutator(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, mutatorMsgs)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (c *configAPI) createMutator(w http.ResponseWriter, r *http.Request) {
	var b mutatorBody
	if !decodeJSON(w, r, &b) {
		return
	}
	if b.Code == nil || b.Name == nil || b.ColorHex == nil {
		badRequest(w, "faltan campos: se esperan code, name y color_hex")
		return
	}
	m, msg := b.merge(store.Mutator{Active: true})
	if msg != "" {
		badRequest(w, msg)
		return
	}
	out, err := c.st.CreateMutator(r.Context(), adminID(r), m)
	if err != nil {
		storeFail(w, r, err, mutatorMsgs)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (c *configAPI) updateMutator(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var b mutatorBody
	if !decodeJSON(w, r, &b) {
		return
	}
	cur, err := c.st.Mutator(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, mutatorMsgs)
		return
	}
	m, msg := b.merge(cur)
	if msg != "" {
		badRequest(w, msg)
		return
	}
	out, err := c.st.UpdateMutator(r.Context(), adminID(r), m)
	if err != nil {
		storeFail(w, r, err, mutatorMsgs)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *configAPI) deleteMutator(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := c.st.DeleteMutator(r.Context(), adminID(r), id); err != nil {
		storeFail(w, r, err, mutatorMsgs)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- statuses ----

type statusBody struct {
	Code         *string `json:"code"`
	Name         *string `json:"name"`
	CountsAsRest *bool   `json:"counts_as_rest"`
	HasLunch     *bool   `json:"has_lunch"`
	Active       *bool   `json:"active"`
}

func (b statusBody) merge(base store.CellStatus) (store.CellStatus, string) {
	x := base
	var msg string
	if b.Code != nil {
		x.Code = strings.TrimSpace(*b.Code)
	}
	if b.Name != nil {
		if x.Name, msg = cleanText("el nombre", *b.Name, 1, 40); msg != "" {
			return x, msg
		}
	}
	if b.CountsAsRest != nil {
		x.CountsAsRest = *b.CountsAsRest
	}
	if b.HasLunch != nil {
		x.HasLunch = *b.HasLunch
	}
	if b.Active != nil {
		x.Active = *b.Active
	}
	switch {
	case utf8.RuneCountInString(x.Code) > 10 || !schedule.ValidStatusCode(x.Code):
		return x, "el código es obligatorio: empieza con letra, solo letras y números, hasta 10 caracteres"
	case x.Name == "":
		return x, "el nombre es obligatorio"
	}
	return x, ""
}

var statusMsgs = storeMsgs{
	duplicate: "ya existe un status con ese código",
	protected: "D y V no se pueden borrar ni cambiar de código: desactívalos si no se usan",
}

func (c *configAPI) listStatuses(w http.ResponseWriter, r *http.Request) {
	list, err := c.st.Statuses(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"statuses": list})
}

func (c *configAPI) getStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	x, err := c.st.CellStatus(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, statusMsgs)
		return
	}
	writeJSON(w, http.StatusOK, x)
}

func (c *configAPI) createStatus(w http.ResponseWriter, r *http.Request) {
	var b statusBody
	if !decodeJSON(w, r, &b) {
		return
	}
	if b.Code == nil || b.Name == nil {
		badRequest(w, "faltan campos: se esperan code y name")
		return
	}
	x, msg := b.merge(store.CellStatus{Active: true})
	if msg != "" {
		badRequest(w, msg)
		return
	}
	out, err := c.st.CreateStatus(r.Context(), adminID(r), x)
	if err != nil {
		storeFail(w, r, err, statusMsgs)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (c *configAPI) updateStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var b statusBody
	if !decodeJSON(w, r, &b) {
		return
	}
	cur, err := c.st.CellStatus(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, statusMsgs)
		return
	}
	x, msg := b.merge(cur)
	if msg != "" {
		badRequest(w, msg)
		return
	}
	out, err := c.st.UpdateStatus(r.Context(), adminID(r), x)
	if err != nil {
		storeFail(w, r, err, statusMsgs)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *configAPI) deleteStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := c.st.DeleteStatus(r.Context(), adminID(r), id); err != nil {
		storeFail(w, r, err, statusMsgs)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- zones ----

type zoneBody struct {
	Name      *string     `json:"name"`
	SortOrder *int        `json:"sort_order"`
	RestLimit nullableInt `json:"rest_limit"`
	Active    *bool       `json:"active"`
}

// merge overlays the body on base. rest_limit is overlaid only when the body
// carries it, so an explicit null clears the zone's own limit.
func (b zoneBody) merge(base store.Zone) (store.Zone, string) {
	z := base
	var msg string
	if b.Name != nil {
		if z.Name, msg = cleanText("el nombre de la zona", *b.Name, 1, 60); msg != "" {
			return z, msg
		}
	}
	if b.SortOrder != nil {
		z.SortOrder = *b.SortOrder
	}
	if b.RestLimit.Set {
		z.RestLimit = b.RestLimit.Value
	}
	if b.Active != nil {
		z.Active = *b.Active
	}
	if z.Name == "" {
		return z, "el nombre de la zona es obligatorio"
	}
	msg = inRange("el orden", z.SortOrder, 0, 10000)
	if msg == "" && z.RestLimit != nil {
		msg = inRange("el límite de descansos de la zona", *z.RestLimit, 0, 100)
	}
	return z, msg
}

var zoneMsgs = storeMsgs{duplicate: "ya existe una zona con ese nombre"}

func (c *configAPI) listZones(w http.ResponseWriter, r *http.Request) {
	list, err := c.st.Zones(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"zones": list})
}

func (c *configAPI) getZone(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	z, err := c.st.Zone(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, zoneMsgs)
		return
	}
	writeJSON(w, http.StatusOK, z)
}

func (c *configAPI) createZone(w http.ResponseWriter, r *http.Request) {
	var b zoneBody
	if !decodeJSON(w, r, &b) {
		return
	}
	if b.Name == nil {
		badRequest(w, "falta el nombre de la zona")
		return
	}
	base := store.Zone{Active: true}
	if b.SortOrder == nil {
		zones, err := c.st.Zones(r.Context())
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		for _, z := range zones {
			base.SortOrder = max(base.SortOrder, z.SortOrder+1)
		}
	}
	z, msg := b.merge(base)
	if msg != "" {
		badRequest(w, msg)
		return
	}
	out, err := c.st.CreateZone(r.Context(), adminID(r), z)
	if err != nil {
		storeFail(w, r, err, zoneMsgs)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (c *configAPI) updateZone(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var b zoneBody
	if !decodeJSON(w, r, &b) {
		return
	}
	cur, err := c.st.Zone(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, zoneMsgs)
		return
	}
	z, msg := b.merge(cur)
	if msg != "" {
		badRequest(w, msg)
		return
	}
	out, err := c.st.UpdateZone(r.Context(), adminID(r), z)
	if err != nil {
		storeFail(w, r, err, zoneMsgs)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *configAPI) deleteZone(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	z, err := c.st.Zone(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, zoneMsgs)
		return
	}
	msgs := zoneMsgs
	msgs.conflict = "La zona " + z.Name + " tiene colaboradores u horarios publicados: desactívala en lugar de borrarla."
	if err := c.st.DeleteZone(r.Context(), adminID(r), id); err != nil {
		storeFail(w, r, err, msgs)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- employees ----

const maxAliases = 10

type employeeBody struct {
	ZoneID      *int64    `json:"zone_id"`
	DisplayName *string   `json:"display_name"`
	Aliases     *[]string `json:"aliases"`
	Email       *string   `json:"email"`
	EmailOptIn  *bool     `json:"email_opt_in"`
	Active      *bool     `json:"active"`
}

// parseEmail accepts an empty address or a plain address@domain.
func parseEmail(s string) (string, string) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", ""
	}
	const bad = "el correo no es válido"
	if len(s) > 254 {
		return "", "el correo admite hasta 254 caracteres"
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || strings.ContainsAny(s, " \t\r\n<>\"") || !strings.Contains(s[strings.LastIndex(s, "@"):], ".") {
		return "", bad
	}
	return s, ""
}

func (b employeeBody) merge(base store.Employee) (store.Employee, string) {
	e := base
	var msg string
	if b.ZoneID != nil {
		e.ZoneID = *b.ZoneID
	}
	if b.DisplayName != nil {
		if e.DisplayName, msg = cleanText("el nombre", *b.DisplayName, 1, 80); msg != "" {
			return e, msg
		}
	}
	if b.Aliases != nil {
		if len(*b.Aliases) > maxAliases {
			return e, "se admiten hasta " + strconv.Itoa(maxAliases) + " alias"
		}
		e.Aliases = []string{}
		seen := map[string]bool{}
		for _, raw := range *b.Aliases {
			alias, msg := cleanText("cada alias", raw, 1, 80)
			if msg != "" {
				return e, msg
			}
			if key := schedule.NormalizeName(alias); !seen[key] {
				seen[key] = true
				e.Aliases = append(e.Aliases, alias)
			}
		}
	}
	if b.Email != nil {
		if e.Email, msg = parseEmail(*b.Email); msg != "" {
			return e, msg
		}
	}
	if b.EmailOptIn != nil {
		e.EmailOptIn = *b.EmailOptIn
	}
	if b.Active != nil {
		e.Active = *b.Active
	}
	switch {
	case e.ZoneID <= 0:
		return e, "la zona es obligatoria"
	case e.DisplayName == "" || schedule.NormalizeName(e.DisplayName) == "":
		return e, "el nombre es obligatorio"
	case e.EmailOptIn && e.Email == "":
		return e, "para recibir el horario por correo hace falta un correo"
	}
	return e, ""
}

var employeeMsgs = storeMsgs{
	duplicate:  "ya hay una persona con ese nombre en la zona",
	invalidRef: "la zona no existe",
}

func (c *configAPI) listEmployees(w http.ResponseWriter, r *http.Request) {
	var f store.EmployeeFilter
	q := r.URL.Query()
	if v := q.Get("zone_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			badRequest(w, "zone_id no es válido")
			return
		}
		f.ZoneID = &id
	}
	if v := q.Get("active"); v != "" {
		active, err := strconv.ParseBool(v)
		if err != nil {
			badRequest(w, "active debe ser true o false")
			return
		}
		f.Active = &active
	}
	list, err := c.st.Employees(r.Context(), f)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"employees": list})
}

func (c *configAPI) getEmployee(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	e, err := c.st.Employee(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, employeeMsgs)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (c *configAPI) createEmployee(w http.ResponseWriter, r *http.Request) {
	var b employeeBody
	if !decodeJSON(w, r, &b) {
		return
	}
	if b.ZoneID == nil || b.DisplayName == nil {
		badRequest(w, "faltan campos: se esperan zone_id y display_name")
		return
	}
	e, msg := b.merge(store.Employee{Active: true, Aliases: []string{}})
	if msg != "" {
		badRequest(w, msg)
		return
	}
	out, err := c.st.CreateEmployee(r.Context(), adminID(r), e)
	if err != nil {
		storeFail(w, r, err, employeeMsgs)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (c *configAPI) updateEmployee(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var b employeeBody
	if !decodeJSON(w, r, &b) {
		return
	}
	cur, err := c.st.Employee(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, employeeMsgs)
		return
	}
	e, msg := b.merge(cur)
	if msg != "" {
		badRequest(w, msg)
		return
	}
	out, err := c.st.UpdateEmployee(r.Context(), adminID(r), e)
	if err != nil {
		storeFail(w, r, err, employeeMsgs)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (c *configAPI) deleteEmployee(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	e, err := c.st.Employee(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, employeeMsgs)
		return
	}
	msgs := employeeMsgs
	msgs.conflict = e.DisplayName + " tiene horarios publicados: desactívalo en lugar de borrarlo."
	if err := c.st.DeleteEmployee(r.Context(), adminID(r), id); err != nil {
		storeFail(w, r, err, msgs)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
