package httpapi

import (
	"bytes"
	"context"
	"image"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/intake"
	"github.com/Ardoger/dailyworktime/internal/store"
)

const (
	skusPath = "/api/skus"
	testSKU  = "7501055300075"
)

type skuEnv struct {
	*uploadEnv
	emp      store.Employee
	empToken string
}

// newSKUEnv adds the employee Andrea, signed in, to an upload environment at
// 10:00 in Mexico City.
func newSKUEnv(t *testing.T, mod func(*Deps)) *skuEnv {
	t.Helper()
	env := &skuEnv{uploadEnv: newUploadEnv(t, mexicoCity(t, 2026, time.December, 15, 10), mod)}
	ctx := context.Background()
	zones, err := env.st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if env.emp, err = env.st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zones[0].ID, DisplayName: "Andrea", Active: true}); err != nil {
		t.Fatal(err)
	}
	if env.empToken, _, err = env.svc.CreateEmployeeSession(ctx, env.emp.ID); err != nil {
		t.Fatal(err)
	}
	return env
}

type formField struct{ name, value string }

func skuFields(sku, price string, photo []byte) []formField {
	return []formField{{"sku", sku}, {"price", price}, {"photo", string(photo)}}
}

// capture builds the POST; the caller may change it before sending.
func (e *skuEnv) capture(token string, withXSRF bool, fields []formField) *http.Request {
	e.t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for _, f := range fields {
		var pw io.Writer
		var err error
		if f.name == "photo" {
			pw, err = mw.CreateFormFile(f.name, "../../evil.php")
		} else {
			pw, err = mw.CreateFormField(f.name)
		}
		if err != nil {
			e.t.Fatal(err)
		}
		if _, err := io.WriteString(pw, f.value); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		e.t.Fatal(err)
	}
	r := e.req(http.MethodPost, skusPath, token, withXSRF)
	r.Body = io.NopCloser(&b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return r
}

func (e *skuEnv) post(token string, fields []formField) *httptest.ResponseRecorder {
	e.t.Helper()
	return do(e.t, e.h, e.capture(token, true, fields))
}

func (e *skuEnv) get(path, token string) *httptest.ResponseRecorder {
	e.t.Helper()
	return do(e.t, e.h, e.req(http.MethodGet, path, token, false))
}

// counts returns the stored entries and photos.
func (e *skuEnv) counts() (rows, photos int) {
	e.t.Helper()
	if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM sku_entries").Scan(&rows); err != nil {
		e.t.Fatal(err)
	}
	return rows, e.photos()
}

func (e *skuEnv) photos() int {
	e.t.Helper()
	entries, err := os.ReadDir(filepath.Join(e.dir, intake.SKUDir))
	if err != nil && !os.IsNotExist(err) {
		e.t.Fatal(err)
	}
	return len(entries)
}

// sameSKUEntry compares decoded entries; == would also compare the pointers
// to the time zones of their dates.
func sameSKUEntry(a, b skuEntryJSON) bool {
	same := a.CreatedAt.Equal(b.CreatedAt)
	a.CreatedAt, b.CreatedAt = time.Time{}, time.Time{}
	return same && a == b
}

func TestSKUCreateLookupHistoryAndPhoto(t *testing.T) {
	env := newSKUEnv(t, nil)
	now := env.clock.Now()
	// Entries of other days; the local midnight is what separates them.
	midnight := mexicoCity(t, 2026, time.December, 15, 0)
	for _, at := range []time.Time{midnight.AddDate(0, 0, -1).Add(-time.Minute), midnight.Add(-time.Minute)} {
		if _, err := env.st.CreateSKUEntry(context.Background(), nil, store.SKUEntry{
			SKU: testSKU, Price: "19.90", PhotoPath: "skus/gone.jpg", SavedBy: "Otra persona", CreatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
	}

	rec := env.post(env.empToken, skuFields(testSKU, "22.5", pngOf(t, 1600, 800, 9)))
	env.want(rec, http.StatusCreated)
	byEmp := decodeBody[skuEntryJSON](t, rec)
	if byEmp.SKU != testSKU || byEmp.Price != "22.50" || byEmp.SavedBy != "Andrea" || byEmp.AgeStatus != ageToday || !byEmp.CreatedAt.Equal(now) {
		t.Errorf("employee entry = %+v", byEmp)
	}
	// The date is written in the business time zone, whatever the server's.
	if want := `"created_at":"2026-12-15T10:00:00-06:00"`; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("entry lacks %s: %s", want, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), ".jpg") {
		t.Errorf("response leaks the file path: %s", rec.Body.String())
	}
	rec = env.post(env.token, skuFields(testSKU, "23", pngOf(t, 10, 10, 9)))
	env.want(rec, http.StatusCreated)
	byAdmin := decodeBody[skuEntryJSON](t, rec)
	if byAdmin.SavedBy != "Administrador" || strings.Contains(rec.Body.String(), adminEmail) {
		t.Errorf("admin entry = %s", rec.Body.String())
	}

	for who, token := range map[string]string{"employee": env.empToken, "admin": env.token} {
		rec := env.get(skusPath+"?q="+testSKU, token)
		env.want(rec, http.StatusOK)
		if got := decodeBody[skuLookupJSON](t, rec); got.HistoryCount != 4 || !sameSKUEntry(got.Latest, byAdmin) {
			t.Errorf("%s lookup = %+v", who, got)
		}

		rec = env.get(skusPath+"/"+testSKU+"/history", token)
		env.want(rec, http.StatusOK)
		items := decodeBody[skuHistoryJSON](t, rec).Items
		var ages []string
		for _, it := range items {
			ages = append(ages, it.AgeStatus)
		}
		if got := strings.Join(ages, ","); got != "today,today,yesterday,older" || !sameSKUEntry(items[1], byEmp) {
			t.Errorf("%s history = %+v", who, items)
		}

		rec = env.get(byEmp.PhotoURL, token)
		env.want(rec, http.StatusOK)
		cfg, format, err := image.DecodeConfig(rec.Body)
		if err != nil || format != "jpeg" || cfg.Width != 1280 || cfg.Height != 640 {
			t.Errorf("%s photo = %s %dx%d, %v", who, format, cfg.Width, cfg.Height, err)
		}
		for k, v := range map[string]string{"Content-Type": "image/jpeg", "X-Content-Type-Options": "nosniff", "Cache-Control": "no-store"} {
			if got := rec.Header().Get(k); got != v {
				t.Errorf("%s = %q, want %q", k, got, v)
			}
		}
	}
}

// TestSKURoutesDoNotOverlap uses a SKU equal to the id of its entry.
func TestSKURoutesDoNotOverlap(t *testing.T) {
	env := newSKUEnv(t, nil)
	env.want(env.post(env.empToken, skuFields("1", "5", pngOf(t, 4, 4, 1))), http.StatusCreated)

	rec := env.get(skusPath+"/1/history", env.empToken)
	env.want(rec, http.StatusOK)
	if items := decodeBody[skuHistoryJSON](t, rec).Items; len(items) != 1 || items[0].ID != 1 {
		t.Errorf("history = %+v", items)
	}
	rec = env.get(skusPath+"/1/photo", env.empToken)
	env.want(rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("photo content type = %q", ct)
	}
	env.want(env.get(skusPath+"/1", env.empToken), http.StatusNotFound)
	env.want(env.get(skusPath+"/2/photo", env.empToken), http.StatusNotFound)
	env.want(env.get(skusPath+"?q=2", env.empToken), http.StatusNotFound)
	rec = env.get(skusPath+"/2/history", env.empToken)
	env.want(rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"items":[]}` {
		t.Errorf("empty history = %s", got)
	}
	for _, path := range []string{"", "?q=", "?q=abc", "?q=" + strings.Repeat("1", 33), "/abc/history"} {
		env.want(env.get(skusPath+path, env.empToken), http.StatusBadRequest)
	}
}

func TestSKUHistoryCountIsNotCapped(t *testing.T) {
	env := newSKUEnv(t, nil)
	const total = maxSKUHistory + 3
	if _, err := env.pool.Exec(context.Background(),
		"INSERT INTO sku_entries (sku, price, photo_path, saved_by) SELECT $1::text, n, 'skus/x.jpg', 'Andrea' FROM generate_series(1, $2::int) n",
		testSKU, total); err != nil {
		t.Fatal(err)
	}
	rec := env.get(skusPath+"?q="+testSKU, env.empToken)
	env.want(rec, http.StatusOK)
	if got := decodeBody[skuLookupJSON](t, rec).HistoryCount; got != total {
		t.Errorf("history_count = %d, want %d", got, total)
	}
	rec = env.get(skusPath+"/"+testSKU+"/history", env.empToken)
	env.want(rec, http.StatusOK)
	if got := len(decodeBody[skuHistoryJSON](t, rec).Items); got != maxSKUHistory {
		t.Errorf("history has %d items, want %d", got, maxSKUHistory)
	}
}

func TestSKUNeedsALiveSessionAndCSRF(t *testing.T) {
	env := newSKUEnv(t, nil)
	fields := skuFields(testSKU, "1", pngOf(t, 4, 4, 1))
	env.want(env.post(env.empToken, fields), http.StatusCreated)
	gets := []string{skusPath + "?q=" + testSKU, skusPath + "/" + testSKU + "/history", skusPath + "/1/photo"}

	env.want(env.post("", fields), http.StatusUnauthorized)
	for _, path := range gets {
		env.want(env.get(path, ""), http.StatusUnauthorized)
	}
	for _, token := range []string{env.empToken, env.token} {
		env.want(do(t, env.h, env.capture(token, false, fields)), http.StatusForbidden)
		cross := env.capture(token, true, fields)
		cross.Header.Set("Origin", "https://evil.example")
		env.want(do(t, env.h, cross), http.StatusForbidden)
	}

	// Deactivating the employee closes the section although the session lives.
	env.emp.Active = false
	if _, err := env.st.UpdateEmployee(context.Background(), nil, env.emp); err != nil {
		t.Fatal(err)
	}
	env.want(env.post(env.empToken, fields), http.StatusUnauthorized)
	for _, path := range gets {
		env.want(env.get(path, env.empToken), http.StatusUnauthorized)
	}
	if rows, photos := env.counts(); rows != 1 || photos != 1 {
		t.Errorf("stored %d entries and %d photos, want 1 and 1", rows, photos)
	}
}

func TestSKUAuthorComesOnlyFromTheSession(t *testing.T) {
	env := newSKUEnv(t, nil)
	ctx := context.Background()
	other, err := env.st.CreateEmployee(ctx, nil, store.Employee{ZoneID: env.emp.ZoneID, DisplayName: "Beto", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	otherID := strconv.FormatInt(other.ID, 10)
	fields := skuFields(testSKU, "1", pngOf(t, 4, 4, 1))

	for _, forged := range []formField{{"saved_by", "Beto"}, {"employee_id", otherID}, {"created_at", "2020-01-01"}} {
		for _, body := range [][]formField{append([]formField{forged}, fields...), append(fields[:3:3], forged)} {
			env.want(env.post(env.empToken, body), http.StatusBadRequest)
		}
	}
	if rows, photos := env.counts(); rows != 0 || photos != 0 {
		t.Fatalf("forged forms stored %d entries and %d photos", rows, photos)
	}

	r := env.capture(env.empToken, true, fields)
	r.URL.RawQuery = "saved_by=Beto&employee_id=" + otherID
	rec := do(t, env.h, r)
	env.want(rec, http.StatusCreated)
	e, err := env.st.SKUEntry(ctx, decodeBody[skuEntryJSON](t, rec).ID)
	if err != nil || e.SavedBy != "Andrea" || e.EmployeeID == nil || *e.EmployeeID != env.emp.ID {
		t.Errorf("entry = %+v, %v", e, err)
	}
}

func TestSKUCreateRejections(t *testing.T) {
	env := newSKUEnv(t, func(d *Deps) { d.SKULimit = 100 })
	photo := pngOf(t, 4, 4, 1)
	tooBig := append(bytes.Clone(photo), make([]byte, MaxUploadBytes)...)
	for name, tc := range map[string]struct {
		fields []formField
		status int
	}{
		"letters in the sku":   {skuFields("12a", "1", photo), http.StatusBadRequest},
		"sku of 33 digits":     {skuFields(strings.Repeat("1", 33), "1", photo), http.StatusBadRequest},
		"sku over the field":   {skuFields(strings.Repeat("1", 500), "1", photo), http.StatusBadRequest},
		"negative price":       {skuFields("1", "-1", photo), http.StatusBadRequest},
		"three decimals":       {skuFields("1", "1.999", photo), http.StatusBadRequest},
		"over numeric(12,2)":   {skuFields("1", "10000000000", photo), http.StatusBadRequest},
		"price NaN":            {skuFields("1", "NaN", photo), http.StatusBadRequest},
		"no price":             {[]formField{{"sku", "1"}, {"photo", string(photo)}}, http.StatusBadRequest},
		"no photo":             {[]formField{{"sku", "1"}, {"price", "1"}}, http.StatusBadRequest},
		"empty photo":          {skuFields("1", "1", nil), http.StatusBadRequest},
		"repeated sku":         {append(skuFields("1", "1", photo), formField{"sku", "2"}), http.StatusBadRequest},
		"photo is text":        {skuFields("1", "1", []byte("hola, no soy una imagen")), http.StatusUnsupportedMediaType},
		"photo over 10 MB":     {skuFields("1", "1", tooBig), http.StatusRequestEntityTooLarge},
		"body over the limit":  {skuFields("1", "1", append(tooBig, make([]byte, multipartSlack)...)), http.StatusRequestEntityTooLarge},
		"photo over 8000 px":   {skuFields("1", "1", pngHeader(8001, 10)), http.StatusRequestEntityTooLarge},
		"photo of 64 Mpx":      {skuFields("1", "1", pngHeader(8000, 8000)), http.StatusRequestEntityTooLarge},
		"photo without pixels": {skuFields("1", "1", pngHeader(100, 100)), http.StatusUnsupportedMediaType},
	} {
		if rec := env.post(env.empToken, tc.fields); rec.Code != tc.status {
			t.Errorf("%s: status %d, want %d (%s)", name, rec.Code, tc.status, rec.Body.String())
		}
	}
	r := env.req(http.MethodPost, skusPath, env.empToken, true)
	r.Body = io.NopCloser(strings.NewReader(`{"sku":"1"}`))
	r.Header.Set("Content-Type", "application/json")
	env.want(do(t, env.h, r), http.StatusBadRequest)
	if rows, photos := env.counts(); rows != 0 || photos != 0 {
		t.Errorf("rejections stored %d entries and %d photos", rows, photos)
	}
}

func TestSKUCreateLimitPerPerson(t *testing.T) {
	env := newSKUEnv(t, func(d *Deps) { d.SKULimit = 2 })
	fields := skuFields("1", "1", pngOf(t, 4, 4, 1))
	for range 2 {
		env.want(env.post(env.empToken, fields), http.StatusCreated)
	}
	rec := env.post(env.empToken, fields)
	env.want(rec, http.StatusTooManyRequests)
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 without Retry-After")
	}
	// Someone else, even an admin with the same numeric id, has their own count.
	env.want(env.post(env.token, fields), http.StatusCreated)
	env.clock.Advance(time.Hour)
	env.want(env.post(env.empToken, fields), http.StatusCreated)
}

func TestSKUFailedInsertLeavesNoPhoto(t *testing.T) {
	env := newSKUEnv(t, nil)
	if _, err := env.pool.Exec(context.Background(), "ALTER TABLE sku_entries RENAME TO sku_entries_gone"); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{env.empToken, env.token} {
		rec := env.post(token, skuFields("1", "1", pngOf(t, 4, 4, 1)))
		env.want(rec, http.StatusInternalServerError)
		if body := decodeBody[errorBody](t, rec); body.Error != msgInternal {
			t.Errorf("error = %q", body.Error)
		}
	}
	if n := env.photos(); n != 0 {
		t.Errorf("%d orphan photos", n)
	}
}
