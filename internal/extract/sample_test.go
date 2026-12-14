package extract

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

// The sample images are local only (not in git): these tests skip without them.
const (
	samplePath = "../../testdata/horario_ejemplo.png"
	// sampleCropPath has the legend cut at the right edge of the image.
	sampleCropPath = "../../testdata/horario_ejemplo_recorte.png"
)

// sampleKinds is the table of the sample image: the header, then Zona 2 with
// 7 people and 2 empty rows, Zona 1 with 5, Optica 2, Telefonia 4, Auxiliar 1
// and Bodeguita 2.
var sampleKinds = func() []RowKind {
	kinds := []RowKind{RowHeader}
	zone := func(people, empty int) {
		kinds = append(kinds, RowZone)
		for range people {
			kinds = append(kinds, RowEmployee)
		}
		for range empty {
			kinds = append(kinds, RowEmpty)
		}
	}
	zone(7, 2)
	zone(5, 0)
	zone(2, 0)
	zone(4, 0)
	zone(1, 0)
	zone(2, 0)
	return kinds
}()

// Row indexes of the sample (header = 0).
const (
	rowEmmanuel  = 3
	rowAndrea    = 5
	rowFernando  = 6
	rowGerman    = 7
	rowLuz       = 12
	rowJessica   = 18
	rowAngelOpt  = 19
	rowOswaldo   = 22
	rowAlejandro = 29
)

var sampleCells = []struct {
	name    string
	row     int
	day     schedule.Day
	mutator string
}{
	{"German martes", rowGerman, schedule.Tuesday, "descarga"},
	{"Fernando martes", rowFernando, schedule.Tuesday, "inventario"},
	{"Emmanuel lunes (D)", rowEmmanuel, schedule.Monday, "inventario"},
	{"Andrea lunes", rowAndrea, schedule.Monday, "fondos"},
	{"Oswaldo martes", rowOswaldo, schedule.Tuesday, "pase"},
	{"Ángel (Optica) lunes", rowAngelOpt, schedule.Monday, "etiquetas"},
	{"Luz jueves", rowLuz, schedule.Thursday, "inventario"},
	{"Emmanuel martes", rowEmmanuel, schedule.Tuesday, "etiquetas"},
	{"Alejandro martes", rowAlejandro, schedule.Tuesday, "descarga"},
	{"German lunes", rowGerman, schedule.Monday, ""},
	{"German miércoles", rowGerman, schedule.Wednesday, ""},
	{"Luz lunes", rowLuz, schedule.Monday, ""},
	{"Andrea martes (D)", rowAndrea, schedule.Tuesday, ""},
	{"Oswaldo lunes (D)", rowOswaldo, schedule.Monday, ""},
}

func loadSample(t *testing.T, path string) *Grid {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, fs.ErrNotExist) {
		t.Skipf("%s is not here (local only)", path)
	}
	if err != nil {
		t.Fatal(err)
	}
	img, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	g, err := GridExtractor{}.Extract(context.Background(), img, schedule.DefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestExtractSample(t *testing.T) {
	g := loadSample(t, samplePath)
	defer logGridOnFailure(t, g)
	checkSampleTable(t, g)

	want := []string{"descarga", "etiquetas", "pase", "inventario", "fondos"}
	if len(g.Legend) != len(want) {
		t.Fatalf("legend = %d entries, want %d", len(g.Legend), len(want))
	}
	for i, code := range want {
		if g.Legend[i].Mutator != code || g.Legend[i].Label.Empty() {
			t.Errorf("legend %d = %q (label %v), want %q", i, g.Legend[i].Mutator, g.Legend[i].Label, code)
		}
	}
}

// TestExtractSampleCrop reads the sample whose legend is cut at the edge.
func TestExtractSampleCrop(t *testing.T) {
	g := loadSample(t, sampleCropPath)
	defer logGridOnFailure(t, g)
	checkSampleTable(t, g)
}

func checkSampleTable(t *testing.T, g *Grid) {
	t.Helper()
	if len(g.Rows) != len(sampleKinds) {
		t.Fatalf("rows = %d, want %d (header + %d)", len(g.Rows), len(sampleKinds), len(sampleKinds)-1)
	}
	for i, want := range sampleKinds {
		if g.Rows[i].Kind != want {
			t.Errorf("row %d kind = %s, want %s", i, g.Rows[i].Kind, want)
		}
	}
	for _, c := range sampleCells {
		got := g.Rows[c.row].Days[c.day-1]
		if got.Mutator != c.mutator {
			t.Errorf("%s = %q (%s, %.2f), want %q", c.name, got.Mutator, got.ColorHex, got.Confidence, c.mutator)
		}
	}
	for d, c := range g.Rows[rowJessica].Days {
		if c.Mutator != "" || !c.HasText {
			t.Errorf("Jessica day %d = %q has_text %v, want white with text", d+1, c.Mutator, c.HasText)
		}
	}
	if name := g.Rows[rowGerman].Name; isWhite(mustHex(t, name.ColorHex).lab()) || !name.HasText {
		t.Errorf("German's name cell = %s, want colored with text", name.ColorHex)
	}
}
