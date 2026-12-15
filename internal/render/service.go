package render

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ardoger/dailyworktime/internal/schedule"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// Dir is the folder of the PNGs inside STORAGE_DIR.
const Dir = "renders"

// Source is the part of the store the renders need (a *store.Store).
type Source interface {
	PublishedDetail(ctx context.Context, week time.Time) (store.ScheduleDetail, error)
	Zones(ctx context.Context) ([]store.Zone, error)
	Employees(ctx context.Context, f store.EmployeeFilter) ([]store.Employee, error)
	Render(ctx context.Context, week time.Time, employeeID int64) (store.Render, error)
	SaveRender(ctx context.Context, r store.Render) (string, error)
}

// Capturer turns a page into a PNG (a *Browser).
type Capturer interface {
	Capture(ctx context.Context, html []byte) ([]byte, error)
}

// Person is the page of one employee in the published version of a week.
type Person struct {
	EmployeeID int64
	ScheduleID int64
	Page       Page
}

// Service renders and keeps the PNG of each person's published week under
// STORAGE_DIR/renders. A PNG is captured again only when the person's page
// changed: the hash of what it was rendered from is saved with it.
type Service struct {
	src     Source
	capture Capturer
	root    *os.Root
	logger  *slog.Logger
	// mu serializes the renders: one browser, and two requests for the same
	// person never capture it twice.
	mu sync.Mutex
}

// NewService builds the service; root is STORAGE_DIR.
func NewService(src Source, capture Capturer, root *os.Root, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{src: src, capture: capture, root: root, logger: logger}
}

// Week returns the pages of everyone in the newest published version of the
// week, in the order of the image. store.ErrNotFound means nothing is
// published for that week.
func (s *Service) Week(ctx context.Context, week time.Time) ([]Person, error) {
	d, err := s.src.PublishedDetail(ctx, week)
	if err != nil {
		return nil, err
	}
	zones, err := s.src.Zones(ctx)
	if err != nil {
		return nil, err
	}
	emps, err := s.src.Employees(ctx, store.EmployeeFilter{})
	if err != nil {
		return nil, err
	}
	zoneNames := make(map[int64]string, len(zones))
	for _, z := range zones {
		zoneNames[z.ID] = z.Name
	}
	names := make(map[int64]string, len(emps))
	for _, e := range emps {
		names[e.ID] = e.DisplayName
	}

	var updated time.Time
	if d.PublishedAt != nil {
		updated = d.PublishedAt.In(location(d.Rules))
	}
	var order []int64
	days := map[int64][]store.ScheduleDay{}
	zoneOf := map[int64]int64{}
	for _, sd := range d.Days {
		if _, ok := days[sd.EmployeeID]; !ok {
			order = append(order, sd.EmployeeID)
			zoneOf[sd.EmployeeID] = sd.ZoneID
		}
		days[sd.EmployeeID] = append(days[sd.EmployeeID], sd)
	}
	out := make([]Person, 0, len(order))
	for _, id := range order {
		out = append(out, Person{
			EmployeeID: id, ScheduleID: d.ID,
			Page: NewPage(names[id], zoneNames[zoneOf[id]], d.WeekStart, days[id], updated),
		})
	}
	return out, nil
}

// location is the time zone of the rules snapshot; UTC if it has none.
func location(snapshot json.RawMessage) *time.Location {
	var rules schedule.Rules
	if err := json.Unmarshal(snapshot, &rules); err != nil || rules.Timezone == "" {
		return time.UTC
	}
	loc, err := rules.Location()
	if err != nil {
		return time.UTC
	}
	return loc
}

// Person returns the page of one employee in the published week;
// store.ErrNotFound if the week is not published or the employee is not in it.
func (s *Service) Person(ctx context.Context, week time.Time, employeeID int64) (Person, error) {
	people, err := s.Week(ctx, week)
	if err != nil {
		return Person{}, err
	}
	for _, p := range people {
		if p.EmployeeID == employeeID {
			return p, nil
		}
	}
	return Person{}, store.ErrNotFound
}

// ContentHash identifies what a page shows. The publication date is left
// out: a new version that does not change the person's week keeps their
// image, with the date their week last changed.
func ContentHash(p Page) (string, error) {
	p.Updated = time.Time{}
	html, err := HTML(p)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte("width=" + strconv.Itoa(Width) + "\n"))
	h.Write(html)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Ensure returns the file name (inside Dir) of the person's PNG, capturing it
// only when there is none or the page changed since the last capture.
func (s *Service) Ensure(ctx context.Context, p Person) (string, error) {
	hash, err := ContentHash(p.Page)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	week := p.Page.WeekStart
	prev, err := s.src.Render(ctx, week, p.EmployeeID)
	switch {
	case err == nil:
		if prev.ContentHash == hash {
			if _, statErr := s.root.Stat(filepath.Join(Dir, prev.FileName)); statErr == nil {
				return prev.FileName, nil
			}
			s.logger.WarnContext(ctx, "render: file missing, rendering again", "employee_id", p.EmployeeID, "file", prev.FileName)
		}
	case !errors.Is(err, store.ErrNotFound):
		return "", err
	}

	html, err := HTML(p.Page)
	if err != nil {
		return "", err
	}
	png, err := s.capture.Capture(ctx, html)
	if err != nil {
		return "", err
	}
	name, err := s.write(png)
	if err != nil {
		return "", err
	}
	old, err := s.src.SaveRender(ctx, store.Render{
		WeekStart: week, EmployeeID: p.EmployeeID, ScheduleID: p.ScheduleID, ContentHash: hash, FileName: name,
	})
	if err != nil {
		s.removeFile(ctx, name)
		return "", err
	}
	if old != "" {
		s.removeFile(ctx, old)
	}
	s.logger.InfoContext(ctx, "render: image rendered", "week", week.Format(time.DateOnly), "employee_id", p.EmployeeID, "bytes", len(png))
	return name, nil
}

// EnsureEmployee renders, if needed, the PNG of one employee's published
// week and returns its file name.
func (s *Service) EnsureEmployee(ctx context.Context, week time.Time, employeeID int64) (string, error) {
	p, err := s.Person(ctx, week, employeeID)
	if err != nil {
		return "", err
	}
	return s.Ensure(ctx, p)
}

// Open opens a PNG returned by Ensure. The name is checked again so nothing
// outside Dir can be read, and os.Root keeps it inside STORAGE_DIR.
func (s *Service) Open(name string) (*os.File, error) {
	if !validFileName(name) {
		return nil, fmt.Errorf("render: invalid file name %q", name)
	}
	return s.root.Open(filepath.Join(Dir, name))
}

// write saves a PNG under a random name and returns that name.
func (s *Service) write(png []byte) (string, error) {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf) // never fails (crypto/rand)
	name := hex.EncodeToString(buf) + ".png"
	if err := s.root.MkdirAll(Dir, 0o700); err != nil {
		return "", fmt.Errorf("create renders dir: %w", err)
	}
	path := filepath.Join(Dir, name)
	f, err := s.root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("create render: %w", err)
	}
	_, err = f.Write(png)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = s.root.Remove(path)
		return "", fmt.Errorf("write render: %w", err)
	}
	return name, nil
}

func (s *Service) removeFile(ctx context.Context, name string) {
	if !validFileName(name) {
		return
	}
	if err := s.root.Remove(filepath.Join(Dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.logger.WarnContext(ctx, "render: remove old file", "file", name, "error", err)
	}
}

// validFileName accepts only the names write generates.
func validFileName(name string) bool {
	base, ok := strings.CutSuffix(name, ".png")
	if !ok || len(base) != 32 {
		return false
	}
	_, err := hex.DecodeString(base)
	return err == nil && strings.ToLower(base) == base
}

// FileName is the name a person's PNG is downloaded with: "zona-2-german",
// without accents, spaces or path separators; "colaborador" if nothing is
// left.
func FileName(zone, name string) string {
	var b strings.Builder
	dash := false
	for _, r := range schedule.NormalizeName(zone + " " + name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
			continue
		}
		if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimSuffix(b.String(), "-")
	if len(out) > 80 {
		out = strings.TrimSuffix(out[:80], "-")
	}
	if out == "" {
		return "colaborador"
	}
	return out
}
