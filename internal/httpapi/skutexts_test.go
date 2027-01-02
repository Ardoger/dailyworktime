package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func textsPath(sku string) string { return skusPath + "/" + sku + "/texts" }

func textsBody(t *testing.T, description, comTitle string) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{"description": description, "com_title": comTitle})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (e *skuEnv) putTexts(token, sku, description, comTitle string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.call(http.MethodPut, textsPath(sku), token, textsBody(e.t, description, comTitle))
}

func TestSKUTextsInEveryResponse(t *testing.T) {
	env := newSKUEnv(t, nil)
	photo := pngOf(t, 4, 4, 1)
	rec := env.post(env.empToken, append(skuFields("756234010", "5", photo), formField{"description", "  Playera   azul "}))
	env.want(rec, http.StatusCreated)
	if e := decodeBody[skuEntryJSON](t, rec); e.Description != "Playera azul" || e.ComTitle != "" || e.Zone != "ropa" {
		t.Errorf("created = %+v", e)
	}
	rec = env.putTexts(env.empToken, "756234010", " Playera\xc2\xa0 roja ", "Playera Niño\n")
	env.want(rec, http.StatusOK)
	if got, want := decodeBody[skuProductJSON](t, rec), (skuProductJSON{"756234010", "Playera roja", "Playera Niño", "ropa"}); got != want {
		t.Errorf("updated = %+v, want %+v", got, want)
	}

	// Captured again without a description, or with a blank one, it keeps both texts.
	for _, fields := range [][]formField{skuFields("756234010", "6", photo), append(skuFields("756234010", "7", photo), formField{"description", "  "})} {
		rec = env.post(env.token, fields)
		env.want(rec, http.StatusCreated)
		if e := decodeBody[skuEntryJSON](t, rec); e.Description != "Playera roja" || e.ComTitle != "Playera Niño" {
			t.Errorf("captured again = %+v", e)
		}
	}
	for _, path := range []string{skusPath + "?q=756234010", skuListPath, skusPath + "/756234010/history"} {
		rec := env.get(path, env.empToken)
		env.want(rec, http.StatusOK)
		if want := `"description":"Playera roja","com_title":"Playera Niño","zone":"ropa"`; !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s lacks %s: %s", path, want, rec.Body.String())
		}
	}
	// Both texts can be emptied.
	env.want(env.putTexts(env.token, "756234010", "", ""), http.StatusOK)
	if e := env.list(env.empToken, "").Items[0]; e.Description != "" || e.ComTitle != "" {
		t.Errorf("emptied = %+v", e)
	}
}

func TestSKUTextsValidation(t *testing.T) {
	env := newSKUEnv(t, nil)
	env.seed("1", env.clock.Now())
	longest := strings.Repeat("ñ", 200)
	env.want(env.putTexts(env.empToken, "1", longest, "  "+longest+"  "), http.StatusOK)

	for name, tc := range map[string]struct {
		sku, body string
		status    int
	}{
		"missing sku":           {"2", textsBody(t, "a", "b"), http.StatusNotFound},
		"letters in the sku":    {"1a", textsBody(t, "a", "b"), http.StatusBadRequest},
		"sku of 33 digits":      {strings.Repeat("1", 33), textsBody(t, "a", "b"), http.StatusBadRequest},
		"description too long":  {"1", textsBody(t, longest+"a", ""), http.StatusBadRequest},
		"title too long":        {"1", textsBody(t, "", longest+"a"), http.StatusBadRequest},
		"NUL":                   {"1", textsBody(t, "a\x00b", ""), http.StatusBadRequest},
		"line break":            {"1", textsBody(t, "", "a\nb"), http.StatusBadRequest},
		"without com_title":     {"1", `{"description":"a"}`, http.StatusBadRequest},
		"null description":      {"1", `{"description":null,"com_title":""}`, http.StatusBadRequest},
		"zone is not writable":  {"1", `{"description":"a","com_title":"b","zone":"udi"}`, http.StatusBadRequest},
		"not JSON":              {"1", "description=a", http.StatusBadRequest},
		"body over the maximum": {"1", textsBody(t, strings.Repeat("a", maxSKUTextsBody), ""), http.StatusRequestEntityTooLarge},
	} {
		rec := env.call(http.MethodPut, textsPath(tc.sku), env.empToken, tc.body)
		if rec.Code != tc.status {
			t.Errorf("%s: status %d, want %d (%s)", name, rec.Code, tc.status, rec.Body.String())
		}
	}
	if e := env.list(env.empToken, "").Items[0]; e.Description != longest || e.ComTitle != longest {
		t.Errorf("a refused change was stored: %+v", e)
	}

	// The form applies the same rules to its description.
	photo := pngOf(t, 4, 4, 1)
	for _, extra := range [][]formField{
		{{"description", longest + "a"}},
		{{"description", strings.Repeat("a", 5000)}},
		{{"description", "a\x00b"}},
		{{"description", "a\xff"}},
		{{"description", "a"}, {"description", "b"}},
		{{"com_title", "a"}},
		{{"zone", "udi"}},
	} {
		if rec := env.post(env.empToken, append(skuFields("3", "1", photo), extra...)); rec.Code != http.StatusBadRequest {
			t.Errorf("form with %.40q = %d, want 400", extra, rec.Code)
		}
	}
	if rows, photos := env.counts(); rows != 1 || photos != 0 {
		t.Errorf("refused forms left %d entries and %d photos", rows, photos)
	}
}

func TestSKUTextsSessionCSRFAndAudit(t *testing.T) {
	env := newSKUEnv(t, nil)
	env.seed("1", env.clock.Now())
	env.want(env.putTexts("", "1", "a", "b"), http.StatusUnauthorized)
	env.want(env.get(skusPath+"/zones", ""), http.StatusUnauthorized)
	for _, token := range []string{env.empToken, env.token} {
		env.want(do(t, env.h, env.req(http.MethodPut, textsPath("1"), token, false)), http.StatusForbidden)
		cross := env.req(http.MethodPut, textsPath("1"), token, true)
		cross.Header.Set("Origin", "https://evil.example")
		env.want(do(t, env.h, cross), http.StatusForbidden)
	}

	env.want(env.putTexts(env.empToken, "1", "del colaborador", ""), http.StatusOK)
	env.want(env.putTexts(env.token, "1", "del admin", "título"), http.StatusOK)
	env.want(env.putTexts(env.token, "2", "no existe", ""), http.StatusNotFound)
	log, err := env.st.AuditLog(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var audited int
	for _, a := range log {
		if a.Action != "sku.texts" {
			continue
		}
		audited++
		if a.AdminID == nil || a.Target != "sku_product:1" || !strings.Contains(string(a.Detail), "del admin") || !strings.Contains(string(a.Detail), "título") {
			t.Errorf("audit = %+v %s", a, a.Detail)
		}
	}
	if audited != 1 {
		t.Errorf("%d sku.texts audits, want 1", audited)
	}

	env.emp.Active = false
	if _, err := env.st.UpdateEmployee(context.Background(), nil, env.emp); err != nil {
		t.Fatal(err)
	}
	env.want(env.putTexts(env.empToken, "1", "a", "b"), http.StatusUnauthorized)
	env.want(env.get(skusPath+"/zones", env.empToken), http.StatusUnauthorized)
}

func TestSKUTextsLimitPerPerson(t *testing.T) {
	env := newSKUEnv(t, func(d *Deps) { d.SKULimit = 2 })
	env.seed("1", env.clock.Now())
	for range 2 {
		env.want(env.putTexts(env.empToken, "1", "a", "b"), http.StatusOK)
	}
	rec := env.putTexts(env.empToken, "1", "a", "b")
	env.want(rec, http.StatusTooManyRequests)
	if rec.Header().Get("Retry-After") == "" {
		t.Error("429 without Retry-After")
	}
	// The captures, and the other people, have their own count.
	env.want(env.post(env.empToken, skuFields("1", "1", pngOf(t, 4, 4, 1))), http.StatusCreated)
	env.want(env.putTexts(env.token, "1", "a", "b"), http.StatusOK)
}

func TestSKUListFilters(t *testing.T) {
	env := newSKUEnv(t, nil)
	rec := env.get(skusPath+"/zones", env.empToken)
	env.want(rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"items":[]}` {
		t.Errorf("zones without products = %s", got)
	}

	// From the oldest to the newest: 51 to 56 alternate a montable and a ball,
	// and the same words are in other zones.
	now := env.clock.Now().Add(-time.Hour)
	seed := func(sku, description, comTitle string) {
		t.Helper()
		now = now.Add(time.Minute)
		env.seed(sku, now)
		if _, err := env.st.UpdateSKUTexts(context.Background(), nil, sku, description, comTitle); err != nil {
			t.Fatal(err)
		}
	}
	for i := 51; i <= 56; i++ {
		if i%2 == 0 {
			seed(strconv.Itoa(i), "Balón", "")
		} else {
			seed(strconv.Itoa(i), "Carro", "Montable Eléctrico")
		}
	}
	seed("756234010", "montable", "")
	seed("912345678", "MONTABLE", "")
	seed("1369742", "Montable electrico", "")

	// pages walks the whole list, capturing again one SKU already seen.
	pages := func(filter string) string {
		t.Helper()
		var skus []string
		for query := "?limit=1" + filter; ; {
			p := env.list(env.empToken, query)
			if len(p.Items) > 0 {
				skus = append(skus, skusOf(p.Items))
			}
			if p.Next == nil || len(skus) > 20 {
				return strings.Join(skus, ",")
			}
			if len(skus) == 1 {
				now = now.Add(time.Minute)
				env.seed(skus[0], now)
			}
			query = "?limit=1" + filter + "&before=" + *p.Next
		}
	}
	for _, tc := range []struct{ filter, want string }{
		{"&zone=5", "56,55,54,53,52,51"},
		{"&zone=5&text=montable", "55,53,51"},
		{"&text=MONTABLE&zone=5", "55,53,51"}, // 55 was captured again: still one row
		{"&text=" + url.QueryEscape("eléctrico montable"), "55,1369742,53,51"},
		{"&zone=ropa", "756234010"},
		{"&zone=udi&text=mont", "912345678"},
		{"&zone=udi&text=balon", ""},
		{"&zone=7", ""},
		{"&text=" + url.QueryEscape("%"), ""},
	} {
		if got := pages(tc.filter); got != tc.want {
			t.Errorf("%s = %s, want %s", tc.filter, got, tc.want)
		}
	}

	rec = env.get(skusPath+"/zones", env.token)
	env.want(rec, http.StatusOK)
	if got, want := strings.TrimSpace(rec.Body.String()), `{"items":[{"zone":"1","total":1},{"zone":"5","total":6},{"zone":"ropa","total":1},{"zone":"udi","total":1}]}`; got != want {
		t.Errorf("zones = %s, want %s", got, want)
	}
	// The search by number is still exact.
	env.want(env.get(skusPath+"?q=5", env.empToken), http.StatusNotFound)
	env.want(env.get(skusPath+"?q=montable", env.empToken), http.StatusBadRequest)

	for _, query := range []string{
		"zone=", "zone=10", "zone=Ropa", "zone=x", "zone=" + url.QueryEscape("5\n"), "zone=" + url.QueryEscape("٥"),
		"text=" + strings.Repeat("a", maxSKUQuery+1), "text=a%00b", "text=%FF",
	} {
		if rec := env.get(skuListPath+"?"+query, env.empToken); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", query, rec.Code)
		}
	}
	env.want(env.get(skuListPath+"?text="+url.QueryEscape(strings.Repeat("ñ", maxSKUQuery)), env.empToken), http.StatusOK)
}
