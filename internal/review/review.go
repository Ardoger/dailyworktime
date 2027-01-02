// Package review merges what the grid extractor and the vision reader found
// in one upload into the rows an admin reviews (PLAN 5, steps 2.4 to 2.6):
// it checks that both agree, matches zones and names with the catalog and
// computes the draft schedule and conflicts with the current rules.
//
// Text read from the image is untrusted data: it is kept as read (only
// control characters are dropped), validated by the rules engine and never
// interpreted as markup. Nothing is discarded: whatever does not fit is
// flagged with a readable warning for the review page.
package review

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/Ardoger/dailyworktime/internal/extract"
	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

// Row kinds (as in upload_rows.kind).
const (
	KindZone     = vision.KindZone
	KindEmployee = vision.KindEmployee
	KindEmpty    = vision.KindEmpty
)

// Proposals the admin confirms or discards in the review; nothing is created
// on its own.
const (
	ProposeZone     = "new_zone"
	ProposeEmployee = "new_employee"
)

// LowConfidence is the color confidence under which a cell's mutator is
// flagged for review.
const LowConfidence = 0.5

// NameDoubtWarning starts the row warning of a name read with low confidence;
// the auto-publish check looks for it.
const NameDoubtWarning = "Nombre dudoso"

// LegendDoubtWarning starts the upload warning of a legend label read with low
// confidence. It is informative: the auto-publish check lets it through, as
// the legend does not change any schedule.
const LegendDoubtWarning = "Leyenda dudosa"

// Row warnings of a row that one of the two readers did not see; the
// auto-publish check looks for them.
const (
	MissingInGridWarning = "Esta fila no aparece en la cuadrícula"
	MissingInTextWarning = "Esta fila no aparece en el texto leído"
)

// Warnings of the whole upload.
const (
	msgNoGrid = "No se detectó la cuadrícula de la imagen: los colores (mutadores) no se leyeron; márcalos en la revisión."
	msgNoText = "No se pudo leer el texto de la imagen: captura los nombres y las celdas en la revisión."
)

// Catalog is what names and zones are matched against.
type Catalog struct {
	Zones     []Zone
	Employees []Employee
	// IncludeInactiveZones keeps the rows of inactive zones in the conflicts;
	// by default they are left out, as they are not published.
	IncludeInactiveZones bool
}

// Ignores reports whether the rows of the zone id stay out of the conflicts:
// the zone exists in the catalog and is inactive.
func (c Catalog) Ignores(zoneID *int64) bool {
	if c.IncludeInactiveZones || zoneID == nil {
		return false
	}
	for _, z := range c.Zones {
		if z.ID == *zoneID {
			return !z.Active
		}
	}
	return false
}

// Zone is a catalog zone.
type Zone struct {
	ID     int64
	Name   string
	Active bool
}

// Employee is a catalog employee; Name is the display name.
type Employee struct {
	ID      int64
	ZoneID  int64
	Name    string
	Aliases []string
	Active  bool
}

// Result is the merged upload.
type Result struct {
	// Warnings concern the whole upload (rows or columns that do not match).
	Warnings  []string
	Rows      []Row
	Conflicts []Conflict
}

// Row is one table row below the header, in image order.
type Row struct {
	Index   int
	Kind    string
	RawName string
	// ZoneName is the catalog name of the row's zone, or the name as read
	// when the zone is unknown. For a zone row it is the row itself.
	ZoneName   string
	ZoneID     *int64
	EmployeeID *int64
	// Proposal is ProposeZone, ProposeEmployee or "".
	Proposal string
	Warnings []string
	// Cells holds the 7 days of an employee row, Monday first; nil for
	// other kinds.
	Cells []Cell

	// Label names the person in conflicts: the catalog name if matched.
	Label string
}

// Cell is one day of an employee row.
type Cell struct {
	Day     schedule.Day
	RawText string
	// ColorHex and MutatorCode come from the grid. Confidence is the lower
	// of the color's and the text's (when the reader measures it, as OCR
	// does); nil when neither was measured.
	ColorHex    string
	MutatorCode string
	Confidence  *float64
	Warnings    []string
	// CorrectedByAdmin marks a cell the admin edited in the review.
	CorrectedByAdmin bool
	// ParseError is the rules engine's reason when the cell cannot be read.
	ParseError string
	// Draft is the computed day; nil when ParseError is set.
	Draft *schedule.DayResult
}

// Conflict is a draft conflict with the catalog id of its zone, if known.
type Conflict struct {
	ZoneID *int64
	schedule.Conflict
}

func (r *Row) warn(format string, a ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, a...))
}

func (c *Cell) warn(format string, a ...any) {
	c.Warnings = append(c.Warnings, fmt.Sprintf(format, a...))
}

// Merge joins the grid (nil when it could not be detected) and the
// transcription (nil when it could not be read) of one image.
func Merge(grid *extract.Grid, read *vision.Result, cat Catalog, rules schedule.Rules) Result {
	var res Result
	warn := func(format string, a ...any) {
		res.Warnings = append(res.Warnings, fmt.Sprintf(format, a...))
	}

	gridRows := tableRows(grid)
	var readRows []vision.Row
	switch {
	case grid == nil:
		warn(msgNoGrid)
	case len(grid.Columns) != extract.Days+2:
		warn("La cuadrícula tiene %d columnas de día; se esperaban %d.", max(len(grid.Columns)-2, 0), extract.Days)
	}
	if read == nil {
		warn(msgNoText)
	} else {
		readRows = read.Rows
		checkDays(read.Days, warn)
		checkConfidence(read, warn)
	}
	if grid != nil && read != nil && len(gridRows) != len(readRows) {
		warn("La cuadrícula tiene %d filas y el texto leído %d: revisa que cada fila quedó con su nombre y sus celdas.",
			len(gridRows), len(readRows))
	}

	for i, p := range align(gridRows, readRows) {
		res.Rows = append(res.Rows, mergeRow(i, p, grid != nil, read != nil))
	}
	matchNames(res.Rows, cat)
	res.Conflicts = draft(res.Rows, rules, cat.Ignores)
	return res
}

// tableRows returns the grid rows below the header.
func tableRows(g *extract.Grid) []extract.Row {
	if g == nil {
		return nil
	}
	rows := g.Rows
	if len(rows) > 0 && rows[0].Kind == extract.RowHeader {
		rows = rows[1:]
	}
	return rows
}

// checkDays compares the day headers read with Lunes … Domingo.
func checkDays(days []string, warn func(string, ...any)) {
	if len(days) != extract.Days {
		warn("El texto leído tiene %d columnas de día; se esperaban %d.", len(days), extract.Days)
		return
	}
	for i, d := range days {
		want := schedule.Day(i + 1).String()
		if schedule.NormalizeName(d) != schedule.NormalizeName(want) {
			warn("La columna %d dice «%s»; se esperaba %s.", i+1, cleanText(d), want)
		}
	}
}

// checkConfidence flags the day headers and legend labels a measuring reader
// (OCR) was unsure of, as the cells are flagged.
func checkConfidence(read *vision.Result, warn func(string, ...any)) {
	for i, c := range read.DayConfidence {
		if c < vision.LowConfidence && i < len(read.Days) {
			warn("Día dudoso (lectura con confianza %.2f): la columna %d dice «%s».", c, i+1, cleanText(read.Days[i]))
		}
	}
	for _, l := range read.Legend {
		if l.Confidence != nil && *l.Confidence < vision.LowConfidence {
			warn(LegendDoubtWarning+" (lectura con confianza %.2f): «%s».", *l.Confidence, cleanText(l.Label))
		}
	}
}

func gridKind(k extract.RowKind) string {
	switch k {
	case extract.RowZone:
		return KindZone
	case extract.RowEmployee:
		return KindEmployee
	default:
		return KindEmpty
	}
}

func kindLabel(kind string) string {
	switch kind {
	case KindZone:
		return "zona"
	case KindEmployee:
		return "colaborador"
	default:
		return "fila vacía"
	}
}

// pair is one merged row: its grid row, its transcribed row, or both.
type pair struct {
	g *extract.Row
	r *vision.Row
}

// align pairs grid and transcribed rows in order. With the same number of
// rows they pair one to one; otherwise the alignment with the fewest kind
// mismatches and unpaired rows wins, and every row is kept.
func align(gs []extract.Row, rs []vision.Row) []pair {
	n, m := len(gs), len(rs)
	mismatch := func(i, j int) int {
		if gridKind(gs[i].Kind) != rs[j].Kind {
			return 1
		}
		return 0
	}
	// cost[i][j] is the cheapest alignment of gs[i:] with rs[j:].
	cost := make([][]int, n+1)
	for i := range cost {
		cost[i] = make([]int, m+1)
	}
	for i := n; i >= 0; i-- {
		for j := m; j >= 0; j-- {
			switch {
			case i == n:
				cost[i][j] = m - j
			case j == m:
				cost[i][j] = n - i
			default:
				cost[i][j] = min(cost[i+1][j+1]+mismatch(i, j), cost[i+1][j]+1, cost[i][j+1]+1)
			}
		}
	}
	out := make([]pair, 0, max(n, m))
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && cost[i][j] == cost[i+1][j+1]+mismatch(i, j):
			out = append(out, pair{g: &gs[i], r: &rs[j]})
			i++
			j++
		case i < n && (j == m || cost[i][j] == cost[i+1][j]+1):
			out = append(out, pair{g: &gs[i]})
			i++
		default:
			out = append(out, pair{r: &rs[j]})
			j++
		}
	}
	return out
}

func mergeRow(index int, p pair, hasGrid, hasRead bool) Row {
	row := Row{Index: index}
	if p.r != nil {
		row.Kind = p.r.Kind
		row.RawName = cleanRaw(p.r.Name, row.warn, "el nombre")
		if c := p.r.NameConfidence; c != nil && *c < vision.LowConfidence && row.RawName != "" {
			row.warn(NameDoubtWarning+" (lectura con confianza %.2f): confirma «%s».", *c, row.RawName)
		}
	} else {
		row.Kind = gridKind(p.g.Kind)
	}
	if p.g != nil && p.r != nil && gridKind(p.g.Kind) != p.r.Kind {
		row.warn("La cuadrícula ve una fila de %s y el texto leído una de %s.", kindLabel(gridKind(p.g.Kind)), kindLabel(p.r.Kind))
	}
	if hasGrid && p.g == nil {
		row.warn(MissingInGridWarning + ": sus colores no se leyeron.")
	}
	if hasRead && p.r == nil {
		row.warn(MissingInTextWarning + ": captura su nombre y sus celdas.")
	}
	if row.Kind != KindEmployee {
		return row
	}

	row.Cells = make([]Cell, extract.Days)
	for d := range row.Cells {
		c := &row.Cells[d]
		c.Day = schedule.Day(d + 1)
		var textConf *float64
		if p.r != nil && d < len(p.r.Cells) {
			c.RawText = cleanRaw(p.r.Cells[d], c.warn, "la celda")
			if d < len(p.r.CellConfidence) {
				textConf = &p.r.CellConfidence[d]
			}
		}
		if textConf != nil && *textConf < vision.LowConfidence {
			// The cell's confidence is the lower of text and color, so the
			// review highlights it either way.
			conf := *textConf
			c.Confidence = &conf
			c.warn("Texto dudoso (lectura con confianza %.2f): confirma lo que dice la celda.", conf)
		}
		if p.g == nil || p.g.Kind != extract.RowEmployee {
			continue
		}
		gc := p.g.Days[d]
		if schedule.ValidColorHex(gc.ColorHex) {
			c.ColorHex = strings.ToUpper(gc.ColorHex)
		}
		c.MutatorCode = gc.Mutator
		conf := gc.Confidence
		if c.Confidence == nil || conf < *c.Confidence {
			c.Confidence = &conf
		}
		if conf < LowConfidence {
			c.warn("Color dudoso (confianza %.2f): confirma el mutador.", conf)
		}
		switch {
		case p.r != nil && gc.HasText && strings.TrimSpace(c.RawText) == "":
			c.warn("La celda tiene texto en la imagen pero no se leyó.")
		case !gc.HasText && strings.TrimSpace(c.RawText) != "":
			c.warn("El texto leído no se ve en la celda de la imagen.")
		}
	}
	return row
}

// cleanRaw drops control and bidi override characters, which no schedule
// text has and which could disguise a name, and warns when it did.
// Everything else stays exactly as read.
func cleanRaw(s string, warn func(string, ...any), what string) string {
	out := cleanText(s)
	if out != s {
		warn("Se quitaron caracteres de control de %s.", what)
	}
	return out
}

func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
}

// matchNames looks up each zone row by name and each employee row by zone
// plus name or alias. Unknown names are proposed, never created.
func matchNames(rows []Row, cat Catalog) {
	zones := map[string][]Zone{}
	for _, z := range cat.Zones {
		key := schedule.NormalizeName(z.Name)
		zones[key] = append(zones[key], z)
	}
	people := map[int64]map[string][]Employee{}
	for _, e := range cat.Employees {
		byName := people[e.ZoneID]
		if byName == nil {
			byName = map[string][]Employee{}
			people[e.ZoneID] = byName
		}
		seen := map[string]bool{}
		for _, name := range append([]string{e.Name}, e.Aliases...) {
			if key := schedule.NormalizeName(name); key != "" && !seen[key] {
				seen[key] = true
				byName[key] = append(byName[key], e)
			}
		}
	}

	var zoneName string
	var zoneID *int64
	inZone := false
	matched := map[int64]int{}
	for i := range rows {
		r := &rows[i]
		switch r.Kind {
		case KindZone:
			inZone = true
			zoneName, zoneID = r.RawName, nil
			key := schedule.NormalizeName(r.RawName)
			switch found := zones[key]; {
			case key == "":
				r.warn("Fila de zona sin nombre.")
			case len(found) == 0:
				r.Proposal = ProposeZone
				r.warn("Zona nueva: «%s» no está en el catálogo; dala de alta o corrige el nombre.", r.RawName)
			default:
				z := found[0]
				zoneName, zoneID = z.Name, &z.ID
				if !z.Active {
					r.warn("La zona %s está inactiva.", z.Name)
				}
			}
			r.ZoneName, r.ZoneID = zoneName, zoneID

		case KindEmployee:
			r.Label = r.RawName
			if !inZone {
				r.warn("Colaborador sin zona: falta una fila de zona encima.")
				continue
			}
			r.ZoneName, r.ZoneID = zoneName, zoneID
			key := schedule.NormalizeName(r.RawName)
			if key == "" {
				r.warn("Colaborador sin nombre.")
				continue
			}
			var found []Employee
			if zoneID != nil {
				found = people[*zoneID][key]
			}
			switch len(found) {
			case 0:
				r.Proposal = ProposeEmployee
				r.warn("Colaborador nuevo: «%s» no está en %s; dalo de alta o elige a quién corresponde.", r.RawName, zoneName)
			case 1:
				e := found[0]
				r.EmployeeID, r.Label = &e.ID, e.Name
				if !e.Active {
					r.warn("%s está inactivo.", e.Name)
				}
				if j, dup := matched[e.ID]; dup {
					r.warn("%s ya aparece en la fila %d.", e.Name, j+1)
				}
				matched[e.ID] = i
			default:
				r.warn("«%s» coincide con %d colaboradores de %s; elige a quién corresponde.", r.RawName, len(found), zoneName)
			}
		}
	}
}

// Redraft computes again the drafts and the conflicts of rows after the admin
// corrected them. Every cell starts clean, so a corrected one does not keep a
// stale reason. The rows of the zones ignores accepts stay out of the conflicts.
func Redraft(rows []Row, rules schedule.Rules, ignores func(zoneID *int64) bool) []Conflict {
	for i := range rows {
		for j := range rows[i].Cells {
			rows[i].Cells[j].ParseError, rows[i].Cells[j].Draft = "", nil
		}
	}
	return draft(rows, rules, ignores)
}

// draft evaluates every employee cell with the rules and computes the
// conflicts of each zone. Cells that cannot be read keep their reason and
// stay out of the conflicts, and so do the rows of the zones ignores accepts
// (their cells are still evaluated, to show them).
func draft(rows []Row, rules schedule.Rules, ignores func(zoneID *int64) bool) []Conflict {
	type group struct {
		name  string
		id    *int64
		weeks []schedule.Row
	}
	var groups []*group
	byKey := map[string]*group{}
	for i := range rows {
		r := &rows[i]
		if r.Kind != KindEmployee {
			continue
		}
		week := schedule.Row{Name: r.Label}
		for d := range r.Cells {
			c := &r.Cells[d]
			res, err := schedule.Evaluate(c.Day, schedule.CellInput{Text: c.RawText, MutatorCode: c.MutatorCode}, rules)
			if err != nil {
				c.ParseError = reason(err)
				continue
			}
			c.Draft = &res
			week.Days[d] = res
		}
		if r.ZoneName == "" || ignores(r.ZoneID) {
			continue
		}
		key := schedule.NormalizeName(r.ZoneName)
		g := byKey[key]
		if g == nil {
			g = &group{name: r.ZoneName, id: r.ZoneID}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.weeks = append(g.weeks, week)
	}
	var out []Conflict
	for _, g := range groups {
		for _, c := range schedule.ZoneConflicts(g.name, g.weeks, rules) {
			out = append(out, Conflict{ZoneID: g.id, Conflict: c})
		}
	}
	return out
}

func reason(err error) string {
	var ce *schedule.CellError
	if errors.As(err, &ce) {
		return ce.Reason
	}
	return err.Error()
}
