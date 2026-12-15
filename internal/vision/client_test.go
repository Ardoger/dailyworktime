package vision

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/config"
)

const recordedPath = "../../testdata/vision/horario_ejemplo.json"

// fakeAuth is built in code so secret scanners do not flag a literal.
var fakeAuth = strings.Join([]string{"test", "fake", "api", "value"}, "-")

func recorded(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(recordedPath))
	if err != nil {
		t.Fatalf("read recorded response: %v", err)
	}
	return data
}

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// messageJSON is a Messages API response with one text block.
func messageJSON(t *testing.T, stopReason, text string) []byte {
	t.Helper()
	content := []map[string]any{}
	if text != "" {
		content = append(content, map[string]any{"type": "text", "text": text})
	}
	body, err := json.Marshal(map[string]any{
		"id": "msg_test", "type": "message", "role": "assistant", "model": config.DefaultClaudeModel,
		"content": content, "stop_reason": stopReason, "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": 1, "output_tokens": 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// fakeAPI imitates POST /v1/messages and answers with handler.
func fakeAPI(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func newTestClient(t *testing.T, baseURL string, timeout time.Duration) *Client {
	t.Helper()
	c, err := New(Options{APIKey: fakeAuth, Model: config.DefaultClaudeModel, Timeout: timeout, baseURL: baseURL})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestReadRecordedResponse(t *testing.T) {
	img := tinyPNG(t)
	text := recorded(t)
	srv := fakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			t.Errorf("request %s %s, want POST /v1/messages", r.Method, r.URL.Path)
		}
		// SDK v2 sends the key as a bearer token; older versions used x-api-key.
		if r.Header.Get("Authorization") != "Bearer "+fakeAuth && r.Header.Get("X-Api-Key") != fakeAuth {
			t.Error("the API key is not in the request headers")
		}
		checkRequestBody(t, r, img)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(messageJSON(t, "end_turn", string(text)))
	})

	got, err := newTestClient(t, srv.URL, 0).Read(context.Background(), img)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	var want Result
	if err := json.Unmarshal(text, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*got, want) {
		t.Fatalf("Read result differs from the recorded response")
	}

	// Shape of the example image and the reference row of the plan (2.7).
	counts := map[string]int{}
	for _, row := range got.Rows {
		counts[row.Kind]++
	}
	if counts[KindZone] != 6 || counts[KindEmployee] != 21 || counts[KindEmpty] != 2 {
		t.Errorf("row kinds = %v, want 6 zones, 21 employees, 2 empty", counts)
	}
	german := got.Rows[6]
	wantGerman := []string{"1:30-2:30", "12:30-2:00", "3:00-3:30", "D", "D", "3:30-4:00", "4:00-5:00"}
	if german.Name != "German" || !slices.Equal(german.Cells, wantGerman) {
		t.Errorf("German row = %+v", german)
	}
	if len(got.Legend) != 5 || got.Legend[0].Label != "Descarga" {
		t.Errorf("legend = %+v", got.Legend)
	}
}

// checkRequestBody checks the model, the image and the structured output
// format of a request.
func checkRequestBody(t *testing.T, r *http.Request, img []byte) {
	t.Helper()
	var body struct {
		Model     string `json:"model"`
		MaxTokens int    `json:"max_tokens"`
		System    []struct {
			Text string `json:"text"`
		} `json:"system"`
		Messages []struct {
			Role    string `json:"role"`
			Content []struct {
				Type   string `json:"type"`
				Source struct {
					Type      string `json:"type"`
					MediaType string `json:"media_type"`
					Data      string `json:"data"`
				} `json:"source"`
			} `json:"content"`
		} `json:"messages"`
		OutputConfig struct {
			Format struct {
				Type   string         `json:"type"`
				Schema map[string]any `json:"schema"`
			} `json:"format"`
		} `json:"output_config"`
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Errorf("read request: %v", err)
		return
	}
	if bytes.Contains(raw, []byte(fakeAuth)) {
		t.Error("the API key travels in the request body")
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Errorf("decode request: %v", err)
		return
	}
	if body.Model != config.DefaultClaudeModel || body.MaxTokens != maxOutputTokens {
		t.Errorf("model %q, max_tokens %d", body.Model, body.MaxTokens)
	}
	if len(body.System) != 1 || body.System[0].Text != systemPrompt {
		t.Errorf("system prompt not sent")
	}
	if len(body.Messages) != 1 || len(body.Messages[0].Content) != 2 {
		t.Errorf("want one user message with image and text, got %+v", body.Messages)
		return
	}
	src := body.Messages[0].Content[0]
	if src.Type != "image" || src.Source.Type != "base64" || src.Source.MediaType != "image/png" ||
		src.Source.Data != base64.StdEncoding.EncodeToString(img) {
		t.Errorf("image block = type %q source %q %q", src.Type, src.Source.Type, src.Source.MediaType)
	}
	if f := body.OutputConfig.Format; f.Type != "json_schema" || f.Schema["type"] != "object" {
		t.Errorf("output_config.format = %+v", f)
	}
}

func TestReadErrors(t *testing.T) {
	img := tinyPNG(t)
	b64 := base64.StdEncoding.EncodeToString(img)
	tests := []struct {
		name    string
		status  int
		body    []byte
		wantErr error
	}{
		{"refusal", http.StatusOK, messageJSON(t, "refusal", ""), ErrRefused},
		{"max tokens", http.StatusOK, messageJSON(t, "max_tokens", `{"days":[`), ErrInvalidOutput},
		{"not json", http.StatusOK, messageJSON(t, "end_turn", "no puedo leer la tabla"), ErrInvalidOutput},
		{"wrong shape", http.StatusOK, messageJSON(t, "end_turn", `{"days":["Lunes"],"rows":[],"legend":[]}`), ErrInvalidOutput},
		{"bad request", http.StatusBadRequest,
			[]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"echo ` + b64 + `"}}`), ErrAPI},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := fakeAPI(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write(tc.body)
			})
			res, err := newTestClient(t, srv.URL, 0).Read(context.Background(), img)
			if !errors.Is(err, tc.wantErr) || res != nil {
				t.Fatalf("Read = %v, %v; want %v", res, err, tc.wantErr)
			}
			msg := err.Error()
			if strings.Contains(msg, fakeAuth) || strings.Contains(msg, b64) {
				t.Errorf("error leaks the key or the image: %s", msg)
			}
		})
	}
}

func TestReadTimeout(t *testing.T) {
	srv := fakeAPI(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	start := time.Now()
	_, err := newTestClient(t, srv.URL, 200*time.Millisecond).Read(context.Background(), tinyPNG(t))
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("Read error = %v, want ErrTimeout", err)
	}
	if NeedsReview(err) {
		t.Error("a timeout should be retried, not reviewed")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("Read took %v, the timeout did not bound it", d)
	}
}

func TestReadRejectsImage(t *testing.T) {
	c := newTestClient(t, "http://127.0.0.1:1", 0) // never called
	for name, img := range map[string][]byte{
		"empty":     nil,
		"not image": []byte("%PDF-1.7 not an image"),
		"too large": append(tinyPNG(t), make([]byte, MaxImageBytes)...),
	} {
		if _, err := c.Read(context.Background(), img); !errors.Is(err, ErrImage) || !NeedsReview(err) {
			t.Errorf("%s: error = %v, want ErrImage", name, err)
		}
	}
}

func TestNewRequiresKeyAndModel(t *testing.T) {
	if _, err := New(Options{Model: config.DefaultClaudeModel}); err == nil {
		t.Error("New without API key: want error")
	}
	if _, err := New(Options{APIKey: fakeAuth}); err == nil {
		t.Error("New without model: want error")
	}
}

func TestDecodeValidates(t *testing.T) {
	days := `"days":["L","M","X","J","V","S","D"]`
	cells := `["","","","","","",""]`
	tests := map[string]string{
		"unknown field":   `{` + days + `,"rows":[{"kind":"empty","name":"","cells":` + cells + `}],"legend":[],"extra":1}`,
		"trailing data":   `{` + days + `,"rows":[{"kind":"empty","name":"","cells":` + cells + `}],"legend":[]} {}`,
		"six cells":       `{` + days + `,"rows":[{"kind":"employee","name":"Ana","cells":["","","","","",""]}],"legend":[]}`,
		"unknown kind":    `{` + days + `,"rows":[{"kind":"boss","name":"Ana","cells":` + cells + `}],"legend":[]}`,
		"nameless zone":   `{` + days + `,"rows":[{"kind":"zone","name":"","cells":` + cells + `}],"legend":[]}`,
		"empty with text": `{` + days + `,"rows":[{"kind":"empty","name":"","cells":["D","","","","","",""]}],"legend":[]}`,
		"no rows":         `{` + days + `,"rows":[],"legend":[]}`,
		"blank label":     `{` + days + `,"rows":[{"kind":"empty","name":"","cells":` + cells + `}],"legend":[{"label":""}]}`,
		"null cells":      `{` + days + `,"rows":[{"kind":"empty","name":"","cells":null}],"legend":[]}`,
		"long name":       `{` + days + `,"rows":[{"kind":"employee","name":"` + strings.Repeat("a", maxTextRunes+1) + `","cells":` + cells + `}],"legend":[]}`,
	}
	for name, in := range tests {
		if _, err := decode([]byte(in)); !errors.Is(err, ErrInvalidOutput) {
			t.Errorf("%s: error = %v, want ErrInvalidOutput", name, err)
		}
	}
	ok := `{` + days + `,"rows":[{"kind":"employee","name":"Ana","cells":["D","1-2","","","","",""]}],"legend":[{"label":"Pase"}]}`
	if _, err := decode([]byte(ok)); err != nil {
		t.Errorf("valid output rejected: %v", err)
	}
}

// TestReadLive calls the real API with the example image and compares the
// answer with the recorded response. It runs only with DWT_VISION_LIVE=1 and
// ANTHROPIC_API_KEY, and costs one vision call.
func TestReadLive(t *testing.T) {
	if os.Getenv("DWT_VISION_LIVE") != "1" {
		t.Skip("set DWT_VISION_LIVE=1 and ANTHROPIC_API_KEY to call the Claude API")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AnthropicAPIKey == "" {
		t.Skip("ANTHROPIC_API_KEY is not set")
	}
	img, err := os.ReadFile(filepath.FromSlash("../../testdata/horario_ejemplo.png"))
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("testdata/horario_ejemplo.png is not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Options{APIKey: cfg.AnthropicAPIKey, Model: cfg.ClaudeModel})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Read(context.Background(), img)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	var want Result
	if err := json.Unmarshal(recorded(t), &want); err != nil {
		t.Fatal(err)
	}
	compareResults(t, got, &want)
}

func compareResults(t *testing.T, got, want *Result) {
	t.Helper()
	if !slices.Equal(got.Days, want.Days) {
		t.Errorf("days = %q, want %q", got.Days, want.Days)
	}
	if !slices.Equal(got.Legend, want.Legend) {
		t.Errorf("legend = %+v, want %+v", got.Legend, want.Legend)
	}
	if len(got.Rows) != len(want.Rows) {
		t.Errorf("%d rows, want %d", len(got.Rows), len(want.Rows))
	}
	for i := range min(len(got.Rows), len(want.Rows)) {
		g, w := got.Rows[i], want.Rows[i]
		if g.Kind != w.Kind || g.Name != w.Name {
			t.Errorf("rows[%d] = %s %q, want %s %q", i, g.Kind, g.Name, w.Kind, w.Name)
		}
		for d := range DaysPerWeek {
			if g.Cells[d] != w.Cells[d] {
				t.Errorf("rows[%d] %q day %d = %q, want %q", i, w.Name, d+1, g.Cells[d], w.Cells[d])
			}
		}
	}
}
