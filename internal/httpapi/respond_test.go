package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type sample struct {
	Name string `json:"name"`
	Age  int    `json:"age"`
}

func decodeHandler(limit int64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var s sample
		if !decodeJSONLimit(w, r, &s, limit) {
			return
		}
		writeJSON(w, http.StatusOK, s)
	}
}

func TestDecodeJSON(t *testing.T) {
	for name, tc := range map[string]struct {
		body   string
		limit  int64
		status int
	}{
		"valid":         {`{"name":"Ana","age":30}`, DefaultMaxBodyBytes, http.StatusOK},
		"unknown field": {`{"name":"Ana","role":"admin"}`, DefaultMaxBodyBytes, http.StatusBadRequest},
		"wrong type":    {`{"age":"thirty"}`, DefaultMaxBodyBytes, http.StatusBadRequest},
		"syntax":        {`{"name":`, DefaultMaxBodyBytes, http.StatusBadRequest},
		"empty":         {``, DefaultMaxBodyBytes, http.StatusBadRequest},
		"two values":    {`{"name":"a"}{"name":"b"}`, DefaultMaxBodyBytes, http.StatusBadRequest},
		"trailing junk": {`{"name":"a"} x`, DefaultMaxBodyBytes, http.StatusBadRequest},
		"huge":          {`{"name":"` + strings.Repeat("a", int(DefaultMaxBodyBytes)) + `"}`, DefaultMaxBodyBytes, http.StatusRequestEntityTooLarge},
		"over limit":    {`{"name":"abcdefghij"}`, 8, http.StatusRequestEntityTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			decodeHandler(tc.limit)(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body)))
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.status, rec.Body.String())
			}
			if tc.status == http.StatusOK {
				return
			}
			body := decodeBody[errorBody](t, rec)
			if body.Error != msgBadRequest && body.Error != msgTooLarge {
				t.Errorf("error = %q, want a generic message", body.Error)
			}
			// No decoder internals (field names, offsets, Go types) reach the client.
			for _, leak := range []string{"role", "json:", "int", "offset"} {
				if strings.Contains(body.Error, leak) {
					t.Errorf("error %q leaks %q", body.Error, leak)
				}
			}
		})
	}
}

func TestDecodeJSONDefaultLimit(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var s sample
		if decodeJSON(w, r, &s) {
			w.WriteHeader(http.StatusNoContent)
		}
	})
	big := `{"name":"` + strings.Repeat("a", int(DefaultMaxBodyBytes)+1) + `"}`
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(big)))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", rec.Code)
	}
}

func TestInternalErrorIsGeneric(t *testing.T) {
	rec := httptest.NewRecorder()
	writeInternalError(rec, httptest.NewRequest(http.MethodGet, "/api/x", nil), errors.New(`pq: relation "secret_table" does not exist`))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if body := decodeBody[errorBody](t, rec); body.Error != msgInternal {
		t.Errorf("body = %s", rec.Body.String())
	}
}
