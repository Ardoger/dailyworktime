package store_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

func noEnqueue(context.Context, pgx.Tx, int64) error { return nil }

func extractingUpload(t *testing.T, st *store.Store, seed string) store.Upload {
	t.Helper()
	ctx := context.Background()
	sum := sha256.Sum256([]byte(seed))
	now := time.Now()
	up, err := st.CreateUpload(ctx, store.Upload{
		Source: "web", UploadedAt: now, FilePath: "uploads/0123456789abcdef0123456789abcdef.png",
		ContentType: "image/png", SizeBytes: 10, Width: 2, Height: 2, SHA256: sum[:],
		WeekStart: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
	}, now.Add(-time.Hour), noEnqueue)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.TransitionUpload(ctx, up.ID, []string{store.UploadQueued}, store.UploadExtracting, ""); err != nil {
		t.Fatal(err)
	}
	return up
}

func TestCompleteExtraction(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	up := extractingUpload(t, st, "extraction")

	zones, err := st.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	zoneID := zones[0].ID
	emp, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: zoneID, DisplayName: "German", Active: true})
	if err != nil {
		t.Fatal(err)
	}

	// Text read from the image is stored as data, whatever it looks like.
	const xss = "<img src=x onerror=alert(1)>"
	const sqlish = "' OR 1=1 --"
	conf := 0.42
	entry, start, end := 510, 750, 840
	cells := func(first store.UploadCell) []store.UploadCell {
		out := []store.UploadCell{first}
		for d := 2; d <= 7; d++ {
			out = append(out, store.UploadCell{Day: d, RawText: "D", DraftKind: "rest", StatusCode: "D", Note: "Descanso (D)", Warnings: []string{}})
		}
		return out
	}
	want := store.Extraction{
		Warnings: []string{"La cuadrícula tiene 3 filas y el texto leído 2: revisa que cada fila quedó con su nombre y sus celdas."},
		Rows: []store.UploadRow{
			{Index: 0, Kind: "zone", RawName: "Zona 2", ZoneName: zones[0].Name, ZoneID: &zoneID, Warnings: []string{}},
			{
				Index: 1, Kind: "employee", RawName: "German", ZoneName: zones[0].Name, ZoneID: &zoneID, EmployeeID: &emp.ID,
				Warnings: []string{},
				Cells: cells(store.UploadCell{
					Day: 1, RawText: "12:30-2:00", ColorHex: "#F4B183", MutatorCode: "descarga", Confidence: &conf,
					DraftKind: "work", Entry: &entry, LunchStart: &start, LunchEnd: &end, Note: "Descarga",
					Warnings: []string{"Color dudoso (confianza 0.42): confirma el mutador."},
				}),
			},
			{
				Index: 2, Kind: "employee", RawName: xss, ZoneName: zones[0].Name, ZoneID: &zoneID, Proposal: "new_employee",
				Warnings: []string{"Colaborador nuevo: «" + xss + "»"},
				Cells:    cells(store.UploadCell{Day: 1, RawText: sqlish, ParseError: "no se reconoce", Warnings: []string{}}),
			},
		},
		Conflicts: []store.UploadConflict{{
			ZoneName: zones[0].Name, ZoneID: &zoneID, Day: 4, Kind: "rest_limit",
			Employees: []string{"German", xss}, Detail: "German y " + xss + " (2 > 1)",
		}},
	}
	if err := st.CompleteExtraction(ctx, up.ID, want); err != nil {
		t.Fatal(err)
	}

	got, err := st.UploadExtraction(ctx, up.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stored extraction =\n%+v\nwant\n%+v", got, want)
	}
	u, err := st.Upload(ctx, up.ID)
	if err != nil || u.Status != store.UploadReview {
		t.Fatalf("upload = %+v, %v; want review", u, err)
	}

	// Only an upload being extracted can complete.
	if err := st.CompleteExtraction(ctx, up.ID, want); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("second CompleteExtraction = %v, want ErrNotFound", err)
	}
	if _, err := st.UploadExtraction(ctx, 999999); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("UploadExtraction(missing) = %v, want ErrNotFound", err)
	}
}

func TestCompleteExtractionRejectsUnknownMutator(t *testing.T) {
	st := store.New(storetest.Pool(t))
	ctx := context.Background()
	up := extractingUpload(t, st, "unknown mutator")

	err := st.CompleteExtraction(ctx, up.ID, store.Extraction{Rows: []store.UploadRow{{
		Index: 0, Kind: "employee", RawName: "Ana",
		Cells: []store.UploadCell{{Day: 1, RawText: "1-2", MutatorCode: "nope"}},
	}}})
	if !errors.Is(err, store.ErrInvalidRef) {
		t.Fatalf("CompleteExtraction = %v, want ErrInvalidRef", err)
	}
	u, err := st.Upload(ctx, up.ID)
	if err != nil || u.Status != store.UploadExtracting {
		t.Errorf("upload = %+v, %v; want it still extracting", u, err)
	}
}
