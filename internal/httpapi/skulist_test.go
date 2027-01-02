package httpapi

import (
	"context"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/store"
)

const skuListPath = skusPath + "/list"

// seed stores an entry of sku captured at, without a photo file.
func (e *skuEnv) seed(sku string, at time.Time) {
	e.t.Helper()
	if _, err := e.st.CreateSKUEntry(context.Background(), nil, store.SKUEntry{
		SKU: sku, Price: "19.9", PhotoPath: "skus/gone.jpg", SavedBy: "Andrea", CreatedAt: at,
	}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *skuEnv) list(token, query string) skuListJSON {
	e.t.Helper()
	rec := e.get(skuListPath+query, token)
	e.want(rec, http.StatusOK)
	return decodeBody[skuListJSON](e.t, rec)
}

func skusOf(items []skuEntryJSON) string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.SKU
	}
	return strings.Join(out, ",")
}

func TestSKUListPages(t *testing.T) {
	env := newSKUEnv(t, nil)
	rec := env.get(skuListPath, env.empToken)
	env.want(rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"items":[],"next":null}` {
		t.Errorf("empty list = %s", got)
	}

	// SKUs 1 to 7, the last one the newest; 4 and 5 tie and 7 has an older capture.
	now := env.clock.Now()
	env.seed("7", now.AddDate(0, 0, -3))
	for i, minutesAgo := range []int{6, 5, 4, 2, 2, 1, 0} {
		env.seed(strconv.Itoa(i+1), now.Add(-time.Duration(minutesAgo)*time.Minute))
	}

	for who, token := range map[string]string{"employee": env.empToken, "admin": env.token} {
		first := env.list(token, "")
		if got := skusOf(first.Items); got != "7,6,5" || first.Next == nil {
			t.Fatalf("%s first page = %s, next %v", who, got, first.Next)
		}
		rec := env.get(skusPath+"?q=7", token)
		env.want(rec, http.StatusOK)
		if latest := decodeBody[skuLookupJSON](t, rec).Latest; !sameSKUEntry(first.Items[0], latest) {
			t.Errorf("%s: listed %+v, lookup gives %+v", who, first.Items[0], latest)
		}
	}
	rec = env.get(skuListPath+"?limit=1", env.empToken)
	for _, want := range []string{`"created_at":"2026-12-15T10:00:00-06:00"`, `"age_status":"today"`, `"price":"19.90"`, `"photo_url":"/api/skus/8/photo"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("list lacks %s: %s", want, rec.Body.String())
		}
	}

	// Between two pages arrive a new SKU and another capture of one already
	// seen: nothing repeats and nothing else is skipped.
	first := env.list(env.empToken, "?limit=3")
	env.seed("8", now.Add(time.Minute))
	env.seed("6", now.Add(2*time.Minute))
	second := env.list(env.empToken, "?limit=3&before="+*first.Next)
	if got := skusOf(second.Items); got != "4,3,2" || second.Next == nil {
		t.Fatalf("second page = %s, next %v", got, second.Next)
	}
	last := env.list(env.empToken, "?limit=3&before="+*second.Next)
	if got := skusOf(last.Items); got != "1" || last.Next != nil {
		t.Errorf("last page = %s, next %v", got, last.Next)
	}
	// A page that ends exactly with the list has nothing after it.
	if all := env.list(env.empToken, "?limit=8"); skusOf(all.Items) != "6,8,7,5,4,3,2,1" || all.Next != nil {
		t.Errorf("whole list = %s, next %v", skusOf(all.Items), all.Next)
	}
}

func TestSKUListNeedsALiveSession(t *testing.T) {
	env := newSKUEnv(t, nil)
	env.want(env.get(skuListPath, ""), http.StatusUnauthorized)
	env.want(env.get(skuListPath, env.empToken), http.StatusOK)
	env.emp.Active = false
	if _, err := env.st.UpdateEmployee(context.Background(), nil, env.emp); err != nil {
		t.Fatal(err)
	}
	env.want(env.get(skuListPath, env.empToken), http.StatusUnauthorized)
}

func TestSKUListRejectsBadParameters(t *testing.T) {
	env := newSKUEnv(t, nil)
	cursor := func(s string) string { return "before=" + base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, query := range []string{
		"limit=", "limit=0", "limit=-1", "limit=abc", "limit=1.5", "limit=" + strconv.Itoa(maxSKUListLimit+1),
		"before=", "before=abc", "before=***", cursor("1"), cursor("1."), cursor("1.0"), cursor("-1.1"), cursor("1.1.1"),
		cursor("1.1 OR 1=1"), cursor("99999999999999999999.1"),
	} {
		if rec := env.get(skuListPath+"?"+query, env.empToken); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", query, rec.Code)
		}
	}
	// The latest cursor that parses is still a date for the database.
	env.want(env.get(skuListPath+"?"+cursor("9223372036854775807.9223372036854775807"), env.empToken), http.StatusOK)
	env.want(env.get(skuListPath+"?limit="+strconv.Itoa(maxSKUListLimit), env.empToken), http.StatusOK)
}
