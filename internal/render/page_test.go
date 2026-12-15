package render

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

var testWeek = time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)

// germanCells is German's week in the example image (PLAN 2.7).
var germanCells = []schedule.CellInput{
	{Text: "1:30-2:30"},
	{Text: "12:30-2:00", MutatorCode: "descarga"},
	{Text: "3:00-3:30"},
	{Text: "D"},
	{Text: "D"},
	{Text: "3:30-4:00"},
	{Text: "4:00-5:00"},
}

// scheduleDays runs the rules engine on a week of cells and stores the
// result as the publication does.
func scheduleDays(t *testing.T, employeeID, zoneID int64, cells []schedule.CellInput) []store.ScheduleDay {
	t.Helper()
	rules := schedule.DefaultRules()
	out := make([]store.ScheduleDay, len(cells))
	for i, c := range cells {
		res, err := schedule.Evaluate(schedule.Day(i+1), c, rules)
		if err != nil {
			t.Fatalf("day %d %q: %v", i+1, c.Text, err)
		}
		d := store.ScheduleDay{
			EmployeeID: employeeID, ZoneID: zoneID, Date: testWeek.AddDate(0, 0, i), Kind: string(res.Kind),
			StatusCode: res.StatusCode, MutatorCode: res.MutatorCode, Note: res.Note, RawText: c.Text,
		}
		if res.Entry != nil {
			e := int(*res.Entry)
			d.Entry = &e
		}
		if res.Lunch != nil {
			s, e := int(res.Lunch.Start), int(res.Lunch.End)
			d.LunchStart, d.LunchEnd, d.LunchTentative = &s, &e, res.Lunch.Tentative
		}
		out[i] = d
	}
	return out
}

func germanPage(t *testing.T) Page {
	t.Helper()
	loc, err := time.LoadLocation(schedule.DefaultTimezone)
	if err != nil {
		t.Fatal(err)
	}
	updated := time.Date(2026, 12, 13, 17, 5, 0, 0, loc)
	return NewPage("German", "Zona 2", testWeek, scheduleDays(t, 1, 1, germanCells), updated)
}

func TestNewPageGerman(t *testing.T) {
	p := germanPage(t)
	want := []PageDay{
		{Name: "Lunes", Date: "14/12", Entry: "9:00", Lunch: "1:30 – 2:30", Note: noValue},
		{Name: "Martes", Date: "15/12", Entry: "8:30", Lunch: "12:30 – 2:00", Note: "Descarga"},
		{Name: "Miércoles", Date: "16/12", Entry: "10:30", Lunch: "3:00 – 3:30", Note: "Media hora de comida"},
		{Name: "Jueves", Date: "17/12", Entry: noValue, Lunch: noValue, Note: "Descanso (D)", Off: true},
		{Name: "Viernes", Date: "18/12", Entry: noValue, Lunch: noValue, Note: "Descanso (D)", Off: true},
		{Name: "Sábado", Date: "19/12", Entry: "10:30", Lunch: "3:30 – 4:00", Note: "Media hora de comida"},
		{Name: "Domingo", Date: "20/12", Entry: "10:30", Lunch: "4:00 – 5:00", Note: noValue},
	}
	for i, w := range want {
		if p.Days[i] != w {
			t.Errorf("day %d = %+v, want %+v", i+1, p.Days[i], w)
		}
	}
	if got := p.Range(); got != "14 al 20 de diciembre de 2026" {
		t.Errorf("Range = %q", got)
	}
	if got := p.UpdatedText(); got != "13 de diciembre de 2026, 17:05" {
		t.Errorf("UpdatedText = %q", got)
	}
}

func TestPageRangeAcrossMonthsAndYears(t *testing.T) {
	for _, tc := range []struct {
		week time.Time
		want string
	}{
		{time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC), "28 de septiembre al 4 de octubre de 2026"},
		{time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC), "28 de diciembre de 2026 al 3 de enero de 2027"},
	} {
		if got := (Page{WeekStart: tc.week}).Range(); got != tc.want {
			t.Errorf("Range(%s) = %q, want %q", tc.week.Format(time.DateOnly), got, tc.want)
		}
	}
}

func TestNewPageTentativeAndStatus(t *testing.T) {
	cells := []schedule.CellInput{{Text: "2:30"}, {Text: "V"}}
	p := NewPage("Fernando", "Zona 2", testWeek, scheduleDays(t, 2, 1, cells), time.Time{})
	if d := p.Days[0]; d.Lunch != "2:30" || !d.Tentative || d.Entry != "9:00" || d.Off {
		t.Errorf("tentative day = %+v", d)
	}
	if d := p.Days[1]; d.Note != "Vacaciones (V)" || d.Entry != noValue || d.Lunch != noValue || !d.Off {
		t.Errorf("status day = %+v", d)
	}
	// Days missing from the version show dashes.
	if d := p.Days[6]; d.Entry != noValue || d.Note != noValue || !d.Off {
		t.Errorf("missing day = %+v", d)
	}
	html, err := HTML(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<span class="tentative">tentativa</span>`, "Hora de comida tentativa: puede cambiar."} {
		if !bytes.Contains(html, []byte(want)) {
			t.Errorf("HTML lacks %q", want)
		}
	}
	if bytes.Contains(html, []byte("Actualizado")) {
		t.Error("HTML shows an update date without one")
	}
}

// TestHTMLGolden compares German's page (PLAN 2.7) with the reviewed copy in
// testdata. When the file is missing the test writes it and fails, so a new
// golden is always reviewed before it is committed.
func TestHTMLGolden(t *testing.T) {
	html, err := HTML(germanPage(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<h1>German</h1>", `<div class="zone">Zona 2</div>`, "Semana del 14 al 20 de diciembre de 2026",
		"<th>Día</th><th>Entrada</th><th>Hora de comida</th><th>Actividad / Nota</th>",
		`<td class="entry">8:30</td>`, `<td class="lunch">12:30 – 2:00</td>`, `<td class="note">Descarga</td>`,
		`<td class="note">Descanso (D)</td>`, "Actualizado: 13 de diciembre de 2026, 17:05",
	} {
		if !bytes.Contains(html, []byte(want)) {
			t.Errorf("HTML lacks %q", want)
		}
	}
	// Self-contained: no external resources or scripts.
	for _, banned := range []string{"http://", "https://", "<script", "<link", "@import", "url("} {
		if bytes.Contains(html, []byte(banned)) {
			t.Errorf("HTML contains %q", banned)
		}
	}

	path := filepath.Join("testdata", "german.golden.html")
	golden, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, html, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Fatalf("wrote %s: review it and commit it", path)
	}
	if err != nil {
		t.Fatal(err)
	}
	// Git may check the file out with CRLF line ends.
	golden = bytes.ReplaceAll(golden, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(html, golden) {
		t.Errorf("HTML differs from %s:\n%s", path, html)
	}
}

func TestHTMLEscapesNames(t *testing.T) {
	const evil = `<img src=x onerror=alert(1)>`
	days := scheduleDays(t, 1, 1, germanCells)
	days[0].Note = `<script>alert("nota")</script>`
	html, err := HTML(NewPage(evil, `Zona "2" & <b>`, testWeek, days, time.Time{}))
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, raw := range []string{"<img", "<script", "<b>"} {
		if strings.Contains(s, raw) {
			t.Errorf("HTML contains raw %q", raw)
		}
	}
	for _, escaped := range []string{
		"<h1>&lt;img src=x onerror=alert(1)&gt;</h1>",
		"<title>Horario de &lt;img src=x onerror=alert(1)&gt;</title>",
		"&lt;script&gt;alert(&#34;nota&#34;)&lt;/script&gt;",
		"Zona &#34;2&#34; &amp; &lt;b&gt;",
	} {
		if !strings.Contains(s, escaped) {
			t.Errorf("HTML lacks escaped %q", escaped)
		}
	}
}

func TestFileName(t *testing.T) {
	for _, tc := range []struct{ zone, name, want string }{
		{"Zona 2", "German", "zona-2-german"},
		{"Zona 2", "Ángel Orozco", "zona-2-angel-orozco"},
		{"Optica", "Emmanuel. O", "optica-emmanuel-o"},
		{"Zona 1", "../../etc/passwd", "zona-1-etc-passwd"},
		{"Zona 1", `a\b/c:d*e?"f<g>|h`, "zona-1-a-b-c-d-e-f-g-h"},
		{"", "<img src=x>", "img-src-x"},
		{"", "", "colaborador"},
		{"", "日本", "colaborador"},
	} {
		if got := FileName(tc.zone, tc.name); got != tc.want {
			t.Errorf("FileName(%q, %q) = %q, want %q", tc.zone, tc.name, got, tc.want)
		}
	}
	if got := FileName("Zona", strings.Repeat("x", 200)); len(got) > 80 {
		t.Errorf("FileName is %d bytes long", len(got))
	}
}
