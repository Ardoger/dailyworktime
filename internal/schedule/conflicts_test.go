package schedule_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/schedule"
)

// Background colors of the example image mapped to mutator codes.
var colorMutator = map[string]string{
	"naranja":      "descarga",
	"rosa":         "etiquetas",
	"amarillo":     "inventario",
	"morado":       "pase",
	"azul celeste": "fondos",
}

// cell writes "text" or "text (color)" as in the fixture.
func cell(s string) schedule.CellInput {
	text, color, ok := strings.Cut(s, " (")
	if !ok {
		return schedule.CellInput{Text: s}
	}
	return schedule.CellInput{Text: text, MutatorCode: colorMutator[strings.TrimSuffix(color, ")")]}
}

func buildRows(t *testing.T, rules schedule.Rules, table [][8]string) []schedule.Row {
	t.Helper()
	rows := make([]schedule.Row, len(table))
	for i, line := range table {
		rows[i].Name = line[0]
		for d := schedule.Monday; d <= schedule.Sunday; d++ {
			r, err := schedule.Evaluate(d, cell(line[d]), rules)
			if err != nil {
				t.Fatalf("%s %s: %v", line[0], d, err)
			}
			rows[i].Days[d-1] = r
		}
	}
	return rows
}

// Zona 2 of the example image (PLAN 2.7).
var zona2 = [][8]string{
	{"Ángel", "D", "3:30-4:00", "3:30-4:00", "11:00-12:30 (naranja)", "D", "11:00-12:30 (naranja)", "12:00-1:00"},
	{"Emmanuel. O", "D (amarillo)", "2:00-3:30 (rosa)", "11:00-12:30 (naranja)", "D", "12:30-2:00 (naranja)", "12:30-1:30", "1:00-2:00"},
	{"Gustavo", "11-12:30 (naranja)", "D", "D", "3:30-4:00", "11:00-12:30 (naranja)", "3:00-3:30", "3:00-3:30"},
	{"Andrea. V", "2:30-3:30 (azul celeste)", "D", "2:00-3:30 (rosa)", "2:00-3:30 (rosa)", "2:00-3:30 (rosa)", "2:00-3:30 (rosa)", "2:00-3:00 (azul celeste)"},
	{"Fernando", "2:30", "1-2 (amarillo)", "12:30-2:00 (naranja)", "12:30-2:00 (naranja)", "D", "1:30-2:30", "3:30-4:00"},
	{"German", "1:30-2:30", "12:30-2:00 (naranja)", "3:00-3:30", "D", "D", "3:30-4:00", "4:00-5:00"},
	{"Ángel Orozco", "12:30-1:30", "11:00-12:30 (naranja)", "D", "D", "3:30-4:00", "3:30-4:00", "11:00-12:30 (naranja)"},
}

func describe(cs []schedule.Conflict) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = fmt.Sprintf("%s | %s | %s | %s", c.Day, c.Label(), strings.Join(c.Employees, "+"), c.Detail)
	}
	return out
}

func diff(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("conflicts:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestZona2Conflicts(t *testing.T) {
	rules := schedule.DefaultRules()
	rows := buildRows(t, rules, zona2)
	got := schedule.ZoneConflicts("Zona 2", rows, rules)
	diff(t, describe(got), []string{
		"Lunes | Comida (posible) | Andrea. V+Fernando | Andrea. V 2:30-3:30 y Fernando 2:30",
		"Martes | Comida | Fernando+German | Fernando 1:00-2:00 y German 12:30-2:00",
		"Miércoles | Comida | Andrea. V+German | Andrea. V 2:00-3:30 y German 3:00-3:30",
		"Jueves | Descansos | Ángel Orozco+Emmanuel. O+German | Ángel Orozco, Emmanuel. O y German (3 > 2)",
		"Viernes | Descansos | Ángel+Fernando+German | Ángel, Fernando y German (3 > 2)",
		"Sábado | Comida | Andrea. V+Fernando | Andrea. V 2:00-3:30 y Fernando 1:30-2:30",
		"Sábado | Comida | Andrea. V+Gustavo | Andrea. V 2:00-3:30 y Gustavo 3:00-3:30",
		"Sábado | Comida | Ángel Orozco+German | Ángel Orozco 3:30-4:00 y German 3:30-4:00",
		"Domingo | Comida | Ángel+Ángel Orozco | Ángel 12:00-1:00 y Ángel Orozco 11:00-12:30",
	})
	for _, c := range got {
		if c.Zone != "Zona 2" {
			t.Errorf("zone = %q", c.Zone)
		}
	}

	// Same input in another order gives the same output.
	reversed := make([]schedule.Row, len(rows))
	for i, r := range rows {
		reversed[len(rows)-1-i] = r
	}
	diff(t, describe(schedule.ZoneConflicts("Zona 2", reversed, rules)), describe(got))
}

func TestConflictsTouchingLunches(t *testing.T) {
	rules := schedule.DefaultRules()
	// Friday of Zona 2: 11:00-12:30, 12:30-2:00, 2:00-3:30, 3:30-4:00 only touch.
	people := []schedule.Person{
		person(t, rules, "Gustavo", schedule.Friday, "11:00-12:30"),
		person(t, rules, "Emmanuel", schedule.Friday, "12:30-2:00"),
		person(t, rules, "Andrea", schedule.Friday, "2:00-3:30"),
		person(t, rules, "Ángel Orozco", schedule.Friday, "3:30-4:00"),
		person(t, rules, "Lucía", schedule.Friday, "4"), // tentative 4:00-5:00 touches 3:30-4:00
	}
	if got := schedule.Conflicts("Zona 2", schedule.Friday, people, rules); len(got) != 0 {
		t.Errorf("touching lunches gave %v", describe(got))
	}
}

func TestConflictsTentative(t *testing.T) {
	rules := schedule.DefaultRules()
	people := []schedule.Person{
		person(t, rules, "Ana", schedule.Monday, "2"),
		person(t, rules, "Beto", schedule.Monday, "2:45-3:15"),
		person(t, rules, "Caro", schedule.Monday, "3:00-4:00"), // touches the end of Ana's 60 min
	}
	diff(t, describe(schedule.Conflicts("Zona 1", schedule.Monday, people, rules)), []string{
		"Lunes | Comida (posible) | Ana+Beto | Ana 2:00 y Beto 2:45-3:15",
		"Lunes | Comida | Beto+Caro | Beto 2:45-3:15 y Caro 3:00-4:00",
	})

	rules.TentativeLunchMinutes = 30
	people = []schedule.Person{
		person(t, rules, "Ana", schedule.Monday, "2"),
		person(t, rules, "Beto", schedule.Monday, "2:45-3:15"),
	}
	diff(t, describe(schedule.Conflicts("Zona 1", schedule.Monday, people, rules)), []string{})
}

func TestConflictsRestLimitByZone(t *testing.T) {
	rules := schedule.DefaultRules()
	rules.ZoneRestLimits = map[string]int{"Optica": 1}
	people := []schedule.Person{
		person(t, rules, "Ricardo", schedule.Wednesday, "D"),
		person(t, rules, "Ángel", schedule.Wednesday, "d"),
		person(t, rules, "Jessica", schedule.Wednesday, "2-4"),
	}
	diff(t, describe(schedule.Conflicts("Optica", schedule.Wednesday, people, rules)), []string{
		"Miércoles | Descansos | Ángel+Ricardo | Ángel y Ricardo (2 > 1)",
	})
	// The global limit (2) still applies to other zones.
	diff(t, describe(schedule.Conflicts("Zona 1", schedule.Wednesday, people, rules)), []string{})
}

func TestConflictsVacationApart(t *testing.T) {
	rules := schedule.DefaultRules()
	rules.Statuses = append(rules.Statuses, schedule.Status{Code: "INC", Name: "Incapacidad", CountsAsRest: true, Active: true})
	people := []schedule.Person{
		person(t, rules, "Juan", schedule.Thursday, "V"),
		person(t, rules, "Pedro", schedule.Thursday, "D"),
		person(t, rules, "Luis", schedule.Thursday, "D"),
		person(t, rules, "Ana", schedule.Thursday, "1-2"),
	}
	// Two rests and one vacation: V does not count, so no conflict.
	diff(t, describe(schedule.Conflicts("Zona 1", schedule.Thursday, people, rules)), []string{})

	people = append(people,
		person(t, rules, "Marta", schedule.Thursday, "inc"),
		person(t, rules, "Beatriz", schedule.Thursday, "v"),
	)
	diff(t, describe(schedule.Conflicts("Zona 1", schedule.Thursday, people, rules)), []string{
		"Jueves | Descansos | Luis+Marta+Pedro | Luis, Marta y Pedro (3 > 2); además: Beatriz y Juan de vacaciones",
	})

	// V configured to count joins the rest list.
	rules.Statuses[1].CountsAsRest = true
	people = people[:4]
	for i := range people {
		people[i] = person(t, rules, people[i].Name, schedule.Thursday, people[i].Day.Text)
	}
	diff(t, describe(schedule.Conflicts("Zona 1", schedule.Thursday, people, rules)), []string{
		"Jueves | Descansos | Juan+Luis+Pedro | Juan, Luis y Pedro (3 > 2)",
	})
}

func TestConflictsIgnoreUnresolvedCells(t *testing.T) {
	rules := schedule.DefaultRules()
	people := []schedule.Person{
		{Name: "Pendiente"}, // cell waiting for review
		person(t, rules, "Ana", schedule.Monday, "1-2"),
	}
	diff(t, describe(schedule.Conflicts("Zona 1", schedule.Monday, people, rules)), []string{})
}

func person(t *testing.T, rules schedule.Rules, name string, day schedule.Day, text string) schedule.Person {
	t.Helper()
	r, err := schedule.Evaluate(day, schedule.CellInput{Text: text}, rules)
	if err != nil {
		t.Fatalf("%s %q: %v", name, text, err)
	}
	return schedule.Person{Name: name, Day: r}
}
