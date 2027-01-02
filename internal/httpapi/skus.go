package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Ardoger/dailyworktime/internal/auth"
	"github.com/Ardoger/dailyworktime/internal/intake"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// DefaultSKULimit is product captures per hour and person (SEGURIDAD criterion
// 9); the changes of product texts have the same limit, counted apart.
const DefaultSKULimit = 60

const (
	maxSKUHistory = 50
	// The product list loads in short pages, as the app scrolls.
	defaultSKUListLimit = 3
	maxSKUListLimit     = 30
	// maxSKUQuery is the longest text= of the list, in characters.
	maxSKUQuery = 100
	// maxSKUTextsBody bounds the JSON with the two texts, even if every
	// character comes escaped.
	maxSKUTextsBody = 16 << 10
)

// skuFormLimits has the fields of the form and the bytes read of each at most;
// the valid texts are far shorter.
var skuFormLimits = map[string]int64{"sku": 64, "price": 64, "description": 4 << 10, "photo": MaxUploadBytes}

// skuZoneRe is the zones that sku_products computes.
var skuZoneRe = regexp.MustCompile(`^([0-9]|ropa|udi)$`)

const (
	msgSKUInvalid    = "el SKU debe tener entre 1 y 32 dígitos"
	msgPriceInvalid  = "el precio debe ser un número de 0 a 9999999999.99 con punto y máximo 2 decimales"
	msgSKUForm       = "envía un formulario multipart con los campos sku, price y photo y, si quieres, description, una vez cada uno"
	msgSKUDimensions = "la foto supera el máximo de 32 megapíxeles o de 8000 píxeles por lado"
	msgSKUListLimit  = "limit debe ser un número de 1 a 30"
	msgSKUListBefore = "before debe ser el valor next de la página anterior"
	msgSKUListZone   = "zone debe ser un dígito del 0 al 9, ropa o udi"
	msgSKUText       = "la descripción y el título de Coppel admiten hasta 200 caracteres, sin caracteres de control"
	msgSKUTexts      = "envía un JSON con description y com_title"
)

// Age of an entry in local days; the app colours the price and date with it.
const (
	ageToday     = "today"
	ageYesterday = "yesterday"
	ageOlder     = "older"
)

// skusAPI serves /api/skus to employees and admins: the latest capture of a
// product, its history, the list of products and their zones, the photos, new
// captures and the texts of each product.
type skusAPI struct {
	st           *store.Store
	auth         *auth.Service
	svc          *intake.SKUService
	storage      *os.Root
	perHour      *limiter // captures
	textsPerHour *limiter
	now          func() time.Time
	logger       *slog.Logger
}

func (a *skusAPI) routes(r chi.Router) {
	r = r.With(a.activeOnly)
	r.Get("/", a.lookup)
	r.Post("/", a.create)
	r.Get("/list", a.list)
	r.Get("/zones", a.zones)
	r.Get("/{sku}/history", a.history)
	r.Put("/{sku}/texts", a.updateTexts)
	r.Get("/{id}/photo", a.photo)
}

// activeOnly refuses the sessions of employees deleted or deactivated since
// they signed in, as /api/me does.
func (a *skusAPI) activeOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sess, _ := sessionFrom(r); sess.Subject == store.SubjectEmployee {
			_, err := a.auth.ActiveEmployee(r.Context(), sess.SubjectID)
			if errors.Is(err, auth.ErrEmployeeInactive) {
				writeError(w, http.StatusUnauthorized, msgUnauthorized)
				return
			}
			if err != nil {
				writeInternalError(w, r, err)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type skuEntryJSON struct {
	ID          int64     `json:"id"`
	SKU         string    `json:"sku"`
	Description string    `json:"description"`
	ComTitle    string    `json:"com_title"`
	Zone        string    `json:"zone"`
	Price       string    `json:"price"`
	SavedBy     string    `json:"saved_by"`
	CreatedAt   time.Time `json:"created_at"`
	AgeStatus   string    `json:"age_status"`
	PhotoURL    string    `json:"photo_url"`
}

type skuLookupJSON struct {
	Latest       skuEntryJSON `json:"latest"`
	HistoryCount int64        `json:"history_count"`
}

type skuHistoryJSON struct {
	Items []skuEntryJSON `json:"items"`
}

// skuListJSON is a page of products; Next is null on the last one.
type skuListJSON struct {
	Items []skuEntryJSON `json:"items"`
	Next  *string        `json:"next"`
}

type skuZoneJSON struct {
	Zone  string `json:"zone"`
	Total int64  `json:"total"`
}

type skuZonesJSON struct {
	Items []skuZoneJSON `json:"items"`
}

// skuTextsRequest replaces both texts; a missing one is refused instead of
// erasing it.
type skuTextsRequest struct {
	Description *string `json:"description"`
	ComTitle    *string `json:"com_title"`
}

type skuProductJSON struct {
	SKU         string `json:"sku"`
	Description string `json:"description"`
	ComTitle    string `json:"com_title"`
	Zone        string `json:"zone"`
}

func (a *skusAPI) lookup(w http.ResponseWriter, r *http.Request) {
	sku := r.URL.Query().Get("q")
	if !intake.ValidSKU(sku) {
		badRequest(w, msgSKUInvalid)
		return
	}
	ctx := r.Context()
	latest, err := a.st.LatestSKUEntry(ctx, sku)
	if err != nil {
		storeFail(w, r, err, storeMsgs{})
		return
	}
	total, err := a.st.CountSKUEntries(ctx, sku)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	items, ok := a.response(w, r, latest)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, skuLookupJSON{Latest: items[0], HistoryCount: total})
}

func (a *skusAPI) history(w http.ResponseWriter, r *http.Request) {
	sku := chi.URLParam(r, "sku")
	if !intake.ValidSKU(sku) {
		badRequest(w, msgSKUInvalid)
		return
	}
	entries, err := a.st.SKUHistory(r.Context(), sku, maxSKUHistory)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	if items, ok := a.response(w, r, entries...); ok {
		writeJSON(w, http.StatusOK, skuHistoryJSON{Items: items})
	}
}

// list answers a page of products, each with its latest capture, from the most
// recently captured to the oldest. A SKU captured again while someone scrolls
// moves to the top, which that person has already passed. text and zone narrow
// the list; the client repeats them with each cursor.
func (a *skusAPI) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := defaultSKUListLimit
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > maxSKUListLimit {
			badRequest(w, msgSKUListLimit)
			return
		}
		limit = n
	}
	text, msg := cleanText("text", q.Get("text"), 0, maxSKUQuery)
	if msg != "" {
		badRequest(w, msg)
		return
	}
	zone := q.Get("zone")
	if q.Has("zone") && !skuZoneRe.MatchString(zone) {
		badRequest(w, msgSKUListZone)
		return
	}
	var before *store.SKUCursor
	if q.Has("before") {
		c, ok := parseSKUCursor(q.Get("before"))
		if !ok {
			badRequest(w, msgSKUListBefore)
			return
		}
		before = &c
	}
	// One more than asked tells whether there is another page.
	entries, err := a.st.LatestSKUEntries(r.Context(), store.SKUFilter{Text: text, Zone: zone}, before, limit+1)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	var next *string
	if len(entries) > limit {
		entries = entries[:limit]
		c := formatSKUCursor(entries[limit-1])
		next = &c
	}
	if items, ok := a.response(w, r, entries...); ok {
		writeJSON(w, http.StatusOK, skuListJSON{Items: items, Next: next})
	}
}

// zones answers the zones that have products, with how many.
func (a *skusAPI) zones(w http.ResponseWriter, r *http.Request) {
	zones, err := a.st.SKUZones(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	items := make([]skuZoneJSON, len(zones))
	for i, z := range zones {
		items[i] = skuZoneJSON(z)
	}
	writeJSON(w, http.StatusOK, skuZonesJSON{Items: items})
}

// updateTexts replaces the description and the title of a product.
func (a *skusAPI) updateTexts(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r)
	if !allowPerson(w, a.textsPerHour, sess) {
		return
	}
	sku := chi.URLParam(r, "sku")
	if !intake.ValidSKU(sku) {
		badRequest(w, msgSKUInvalid)
		return
	}
	var req skuTextsRequest
	if !decodeJSONLimit(w, r, &req, maxSKUTextsBody) {
		return
	}
	if req.Description == nil || req.ComTitle == nil {
		badRequest(w, msgSKUTexts)
		return
	}
	description, errDescription := intake.CleanSKUText(*req.Description)
	comTitle, errTitle := intake.CleanSKUText(*req.ComTitle)
	if errDescription != nil || errTitle != nil {
		badRequest(w, msgSKUText)
		return
	}
	var adminID *int64
	if sess.Subject == store.SubjectAdmin {
		adminID = &sess.SubjectID
	}
	p, err := a.st.UpdateSKUTexts(r.Context(), adminID, sku, description, comTitle)
	if err != nil {
		storeFail(w, r, err, storeMsgs{})
		return
	}
	writeJSON(w, http.StatusOK, skuProductJSON(p))
}

// allowPerson spends one use of l by the signed-in person; over the limit it
// has already answered 429.
func allowPerson(w http.ResponseWriter, l *limiter, sess store.Session) bool {
	ok, retry := l.allow(sess.Subject + ":" + strconv.FormatInt(sess.SubjectID, 10))
	if !ok {
		tooManyRequests(w, retry)
	}
	return ok
}

// formatSKUCursor encodes the position of e, in microseconds as Postgres
// stores it, so the client has nothing to build or interpret.
func formatSKUCursor(e store.SKUEntry) string {
	return base64.RawURLEncoding.EncodeToString(
		[]byte(strconv.FormatInt(e.CreatedAt.UnixMicro(), 10) + "." + strconv.FormatInt(e.ID, 10)))
}

func parseSKUCursor(s string) (store.SKUCursor, bool) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil {
		return store.SKUCursor{}, false
	}
	at, id, _ := strings.Cut(string(raw), ".")
	micros, errAt := strconv.ParseInt(at, 10, 64)
	n, errID := strconv.ParseInt(id, 10, 64)
	if errAt != nil || errID != nil || micros < 0 || n <= 0 {
		return store.SKUCursor{}, false
	}
	return store.SKUCursor{CreatedAt: time.UnixMicro(micros), ID: n}, true
}

// photo serves the optimized photo of an entry. The file is opened through
// os.Root, so the stored path cannot leave STORAGE_DIR.
func (a *skusAPI) photo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	e, err := a.st.SKUEntry(r.Context(), id)
	if err != nil {
		storeFail(w, r, err, storeMsgs{})
		return
	}
	f, err := a.storage.Open(filepath.FromSlash(e.PhotoPath))
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, msgNotFound)
		return
	}
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, f); err != nil {
		a.logger.WarnContext(r.Context(), "send sku photo", "id", id, "error", err)
	}
}

// create records a capture. Its author is the session's: the form has no
// field for it and any extra field is refused.
func (a *skusAPI) create(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r)
	if !allowPerson(w, a.perHour, sess) {
		return
	}
	c, ok := readSKUForm(w, r)
	if !ok {
		return
	}
	var by intake.SKUAuthor
	switch sess.Subject {
	case store.SubjectEmployee:
		by.EmployeeID = &sess.SubjectID
	case store.SubjectAdmin:
		by.AdminID = &sess.SubjectID
	}
	e, err := a.svc.Register(r.Context(), by, c)
	switch {
	case err == nil:
		if items, ok := a.response(w, r, e); ok {
			writeJSON(w, http.StatusCreated, items[0])
		}
	case errors.Is(err, intake.ErrSKU):
		badRequest(w, msgSKUInvalid)
	case errors.Is(err, intake.ErrPrice):
		badRequest(w, msgPriceInvalid)
	case errors.Is(err, intake.ErrSKUText):
		badRequest(w, msgSKUText)
	case errors.Is(err, intake.ErrSKUAuthor):
		writeError(w, http.StatusUnauthorized, msgUnauthorized)
	case errors.Is(err, intake.ErrType):
		writeError(w, http.StatusUnsupportedMediaType, msgUploadType)
	case errors.Is(err, intake.ErrDimensions):
		writeError(w, http.StatusRequestEntityTooLarge, msgSKUDimensions)
	case errors.Is(err, intake.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, msgUploadTooLarge)
	default:
		writeInternalError(w, r, err)
	}
}

// readSKUForm reads the parts sku, price and photo, each exactly once, and
// description, at most once, of a body of at most MaxUploadBytes plus the
// framing. On failure it has already answered 400 or 413.
func readSKUForm(w http.ResponseWriter, r *http.Request) (intake.SKUCapture, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxUploadBytes+multipartSlack)
	mr, err := r.MultipartReader()
	if err != nil {
		badRequest(w, msgSKUForm)
		return intake.SKUCapture{}, false
	}
	parts := map[string][]byte{}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return intake.SKUCapture{}, uploadReadFailed(w, r, err, msgSKUForm)
		}
		name := part.FormName()
		limit, known := skuFormLimits[name]
		if _, repeated := parts[name]; repeated || !known {
			badRequest(w, msgSKUForm)
			return intake.SKUCapture{}, false
		}
		data, err := io.ReadAll(io.LimitReader(part, limit+1))
		if err != nil {
			return intake.SKUCapture{}, uploadReadFailed(w, r, err, msgSKUForm)
		}
		if int64(len(data)) > limit {
			switch name {
			case "photo":
				writeError(w, http.StatusRequestEntityTooLarge, msgUploadTooLarge)
			case "sku":
				badRequest(w, msgSKUInvalid)
			case "description":
				badRequest(w, msgSKUText)
			default:
				badRequest(w, msgPriceInvalid)
			}
			return intake.SKUCapture{}, false
		}
		parts[name] = data
	}
	_, hasSKU := parts["sku"]
	_, hasPrice := parts["price"]
	if !hasSKU || !hasPrice || len(parts["photo"]) == 0 {
		badRequest(w, msgSKUForm)
		return intake.SKUCapture{}, false
	}
	return intake.SKUCapture{
		SKU: string(parts["sku"]), Price: string(parts["price"]), Photo: parts["photo"],
		Description: string(parts["description"]),
	}, true
}

// response converts entries, with their date and age in the configured time
// zone, so the app shows the same day the age was computed with. When it
// fails it has already answered 500.
func (a *skusAPI) response(w http.ResponseWriter, r *http.Request, entries ...store.SKUEntry) ([]skuEntryJSON, bool) {
	loc, err := a.location(r.Context())
	if err != nil {
		writeInternalError(w, r, err)
		return nil, false
	}
	now := a.now()
	out := make([]skuEntryJSON, len(entries))
	for i, e := range entries {
		out[i] = skuEntryJSON{
			ID: e.ID, SKU: e.SKU, Description: e.Description, ComTitle: e.ComTitle, Zone: e.Zone,
			Price: e.Price, SavedBy: e.SavedBy, CreatedAt: e.CreatedAt.In(loc),
			AgeStatus: ageStatus(e.CreatedAt, now, loc),
			PhotoURL:  "/api/skus/" + strconv.FormatInt(e.ID, 10) + "/photo",
		}
	}
	return out, true
}

func (a *skusAPI) location(ctx context.Context) (*time.Location, error) {
	st, err := a.st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	return time.LoadLocation(st.Timezone)
}

// ageStatus compares calendar days in loc, not spans of 24 hours.
func ageStatus(created, now time.Time, loc *time.Location) string {
	y, m, d := now.In(loc).Date()
	switch {
	case !created.Before(time.Date(y, m, d, 0, 0, 0, 0, loc)):
		return ageToday
	case !created.Before(time.Date(y, m, d-1, 0, 0, 0, 0, loc)):
		return ageYesterday
	}
	return ageOlder
}
