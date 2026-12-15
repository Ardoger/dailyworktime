package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/extract"
)

func TestExtractCommandErrors(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"extract"}, &out, &errOut); code != 1 {
		t.Errorf("extract without image = %d", code)
	}
	if code := run([]string{"extract", filepath.Join(t.TempDir(), "missing.png")}, &out, &errOut); code != 1 {
		t.Errorf("extract of a missing file = %d", code)
	}

	// A blank image has no table.
	path := filepath.Join(t.TempDir(), "blank.png")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 50, 50))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"extract", path}, &out, &errOut); code != 1 || out.Len() != 0 {
		t.Errorf("extract of a blank image = %d, %q", code, out.String())
	}
}

// TestExtractCommandSample prints the grid of the local sample image; it
// skips when the image is not here (it is not in git).
func TestExtractCommandSample(t *testing.T) {
	path := filepath.Join("..", "..", "testdata", "horario_ejemplo.png")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		t.Skip("testdata/horario_ejemplo.png is not here (local only)")
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"extract", path}, &out, &errOut); code != 0 {
		t.Fatalf("extract = %d (stderr %q)", code, errOut.String())
	}
	var g extract.Grid
	if err := json.Unmarshal(out.Bytes(), &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Rows) != 30 || len(g.Legend) != 5 || !strings.Contains(out.String(), `"mutator": "descarga"`) {
		t.Errorf("grid has %d rows and %d legend entries", len(g.Rows), len(g.Legend))
	}
}
