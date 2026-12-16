package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/jobs"
	"github.com/Ardoger/dailyworktime/internal/render"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// sentPhoto is a picture the fake sender was asked to send.
type sentPhoto struct {
	chat    int64
	name    string
	caption string
	size    int
}

// fakeSender records the pictures and fails the first `failures` calls with
// an error that carries a token-looking text, as a library error could.
type fakeSender struct {
	mu       sync.Mutex
	sent     []sentPhoto
	calls    int
	failures int
	leak     string
}

func (f *fakeSender) SendPhoto(_ context.Context, chat int64, name string, data io.Reader, caption string) error {
	b, err := io.ReadAll(data)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.failures > 0 {
		f.failures--
		return errors.New("telegram: Post https://api.telegram.org/bot" + f.leak + "/sendPhoto: connection reset")
	}
	f.sent = append(f.sent, sentPhoto{chat: chat, name: name, caption: caption, size: len(b)})
	return nil
}

func (f *fakeSender) photos() []sentPhoto {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentPhoto(nil), f.sent...)
}

// lateRenderer is the jobs.Renderer whose service needs the store, which
// exists only once the environment is built.
type lateRenderer struct {
	svc atomic.Pointer[render.Service]
}

func (l *lateRenderer) EnsureEmployee(ctx context.Context, week time.Time, id int64) (string, error) {
	return l.svc.Load().EnsureEmployee(ctx, week, id)
}

func (l *lateRenderer) Open(name string) (*os.File, error) { return l.svc.Load().Open(name) }

// notified records the links the employees were told about.
type notified struct {
	mu     sync.Mutex
	status []string
}

func (n *notified) NotifyLink(_ context.Context, l store.TelegramLink) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.status = append(n.status, strconv.FormatInt(l.EmployeeID, 10)+":"+l.Status)
}

func (n *notified) got() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.status...)
}

// deliveryEnv is a review environment whose publications also deliver.
type deliveryEnv struct {
	*reviewEnv
	sender *fakeSender
}

func newDeliveryEnv(t *testing.T, failures int) *deliveryEnv {
	t.Helper()
	sender := &fakeSender{failures: failures, leak: "123456789:" + strings.Repeat("A", 35)}
	late := &lateRenderer{}
	env := newReviewEnvWith(t, false, func(c *jobs.Config) {
		c.Renderer, c.Sender = late, sender
	})
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	late.svc.Store(render.NewService(env.st, &pngCapturer{}, root, quietLogger))
	return &deliveryEnv{reviewEnv: env, sender: sender}
}

// link makes the employee a request from Telegram user and approves it
// through the API, as an admin does on the web.
func (e *deliveryEnv) link(emp store.Employee, user, chat int64) {
	e.t.Helper()
	now := e.clock.Now()
	l, err := e.st.RequestTelegramLink(context.Background(), store.TelegramLink{
		EmployeeID: emp.ID, TelegramUserID: user, ChatID: chat, RequestedAt: now, ExpiresAt: now.Add(7 * 24 * time.Hour),
	})
	if err != nil {
		e.t.Fatal(err)
	}
	e.api(http.MethodPost, "/api/admin/links/"+strconv.FormatInt(l.ID, 10)+"/approve", "", http.StatusOK)
}

func (e *deliveryEnv) deliveries(status string) int {
	return e.count("SELECT count(*) FROM deliveries WHERE status = $1", status)
}

// waitDeliveries waits until n deliveries have the status.
func (e *deliveryEnv) waitDeliveries(status string, n int) {
	e.t.Helper()
	for deadline := time.Now().Add(40 * time.Second); e.deliveries(status) != n; {
		if time.Now().After(deadline) {
			e.t.Fatalf("%d deliveries are %s, want %d", e.deliveries(status), status, n)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (e *deliveryEnv) publish() store.Schedule {
	e.t.Helper()
	e.api(http.MethodPost, e.path("/publish"), "", http.StatusAccepted)
	return e.published()
}

// person finds one person of the deliveries answer.
func person(t *testing.T, answer map[string]any, id int64) map[string]any {
	t.Helper()
	for _, p := range dig(t, answer, "people").([]any) {
		if m := p.(map[string]any); m["employee_id"] == float64(id) {
			return m
		}
	}
	t.Fatalf("person %d is not in %v", id, answer)
	return nil
}

func TestPublishDeliversOnlyToLinkedAndChangedPeople(t *testing.T) {
	env := newDeliveryEnv(t, 0)
	env.link(env.german, 501, 9001) // Andrea has no link

	first := env.publish()
	if first.Version != 1 || len(first.ChangedEmployeeIDs) != 2 {
		t.Fatalf("first = %+v", first)
	}
	env.waitDeliveries(store.DeliverySent, 1)
	photos := env.sender.photos()
	if len(photos) != 1 || photos[0].chat != 9001 || photos[0].size == 0 || !strings.HasSuffix(photos[0].name, ".png") {
		t.Fatalf("sent = %+v, want one picture to German's chat", photos)
	}
	if n := env.count("SELECT count(*) FROM deliveries"); n != 1 {
		t.Errorf("deliveries = %d: nothing is queued for who has no link", n)
	}
	answer := env.api(http.MethodGet, "/api/admin/weeks/"+reviewWeek+"/deliveries", "", http.StatusOK)
	if g := person(t, answer, env.german.ID); g["status"] != "sent" || g["attempts"] != float64(1) || g["linked"] != true {
		t.Errorf("German = %v", g)
	}
	if a := person(t, answer, env.andrea.ID); a["status"] != "no_link" || a["changed"] != true || a["linked"] != false {
		t.Errorf("Andrea = %v", a)
	}

	// Andrea links after the publish: still changed, still no notice for this
	// version, and the state says so instead of "no link".
	env.link(env.andrea, 502, 9002)
	answer = env.api(http.MethodGet, "/api/admin/weeks/"+reviewWeek+"/deliveries", "", http.StatusOK)
	if a := person(t, answer, env.andrea.ID); a["status"] != "linked_late" || a["linked"] != true {
		t.Errorf("Andrea after linking = %v", a)
	}

	// The same schedule again: nobody changed, so nobody is notified.
	same := env.publish()
	if same.Version != 2 || len(same.ChangedEmployeeIDs) != 0 {
		t.Fatalf("same = %+v", same)
	}
	answer = env.api(http.MethodGet, "/api/admin/weeks/"+reviewWeek+"/deliveries", "", http.StatusOK)
	if g := person(t, answer, env.german.ID); g["status"] != "unchanged" || g["changed"] != false {
		t.Errorf("German after republishing = %v", g)
	}

	// Only Andrea's Saturday changes, and she is linked by now.
	env.api(http.MethodPut, env.path("/cells"), `{"cells":[{"row":2,"day":6,"text":"D"}]}`, http.StatusOK)
	third := env.publish()
	if len(third.ChangedEmployeeIDs) != 1 || third.ChangedEmployeeIDs[0] != env.andrea.ID {
		t.Fatalf("third = %+v", third)
	}
	env.waitDeliveries(store.DeliverySent, 2)
	photos = env.sender.photos()
	if len(photos) != 2 || photos[1].chat != 9002 {
		t.Fatalf("sent = %+v, want the second picture to Andrea only", photos)
	}
	if n := env.count("SELECT count(*) FROM river_job WHERE kind = 'deliver'"); n != 2 {
		t.Errorf("deliver jobs = %d, want 2", n)
	}
}

func TestDeliveryRetriesAfterAFailureWithoutSecrets(t *testing.T) {
	env := newDeliveryEnv(t, 1)
	env.link(env.german, 501, 9001)
	env.api(http.MethodPost, env.path("/publish"), "", http.StatusAccepted)
	env.published()

	// First try fails: recorded as failed with a short error, no token in it.
	env.waitDeliveries(store.DeliveryFailed, 1)
	var attempts int
	var errText string
	if err := env.pool.QueryRow(context.Background(), "SELECT attempts, error FROM deliveries").Scan(&attempts, &errText); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || !strings.Contains(errText, "falló el envío") || strings.Contains(errText, "123456789") || strings.Contains(errText, "AAAA") {
		t.Errorf("failed delivery: attempts %d, error %q", attempts, errText)
	}

	// River retries it and the second try sends.
	env.waitDeliveries(store.DeliverySent, 1)
	if err := env.pool.QueryRow(context.Background(), "SELECT attempts, error FROM deliveries").Scan(&attempts, &errText); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || errText != "" {
		t.Errorf("after the retry: attempts %d, error %q", attempts, errText)
	}
	if photos := env.sender.photos(); len(photos) != 1 {
		t.Errorf("sent = %+v, want exactly one picture", photos)
	}
}

func TestLinksAPI(t *testing.T) {
	env := newReviewEnv(t, false)
	notes := &notified{}
	env.h = NewRouter(Deps{
		Logger: quietLogger, DB: fakePinger{}, Auth: env.svc, CSRFKey: testKey, Now: env.clock.Now, APILimit: 1 << 20,
		LoginLimit: 100, Config: env.st, Links: notes,
	})
	ctx := context.Background()
	now := env.clock.Now()
	request := func(emp store.Employee, user int64, requested, expires time.Time) int64 {
		l, err := env.st.RequestTelegramLink(ctx, store.TelegramLink{
			EmployeeID: emp.ID, TelegramUserID: user, ChatID: user + 1000, RequestedAt: requested, ExpiresAt: expires,
		})
		if err != nil {
			t.Fatal(err)
		}
		return l.ID
	}
	pending := request(env.german, 501, now, now.Add(time.Hour))
	other := request(env.andrea, 502, now, now.Add(time.Hour))
	path := func(id int64, action string) string {
		return "/api/admin/links/" + strconv.FormatInt(id, 10) + "/" + action
	}

	// Without a session 401; with an employee's session 403.
	employee, _, err := env.svc.CreateSession(ctx, store.SubjectEmployee, env.german.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, rt := range []string{
		"GET /api/admin/links?status=pending", "POST " + path(pending, "approve"), "POST " + path(pending, "reject"),
		"POST " + path(pending, "revoke"), "GET /api/admin/weeks/" + reviewWeek + "/deliveries",
	} {
		method, p, _ := strings.Cut(rt, " ")
		if got := env.call(method, p, "", ""); got.Code != http.StatusUnauthorized {
			t.Errorf("%s without session = %d, want 401", rt, got.Code)
		}
		if got := env.call(method, p, employee, ""); got.Code != http.StatusForbidden {
			t.Errorf("%s as an employee = %d, want 403", rt, got.Code)
		}
	}
	if n := env.count("SELECT count(*) FROM telegram_links WHERE status = 'pending'"); n != 2 {
		t.Fatalf("%d pending links after the refused calls, want 2", n)
	}

	list := env.api(http.MethodGet, "/api/admin/links?status=pending", "", http.StatusOK)
	if got := dig(t, list, "links").([]any); len(got) != 2 || dig(t, got[0], "employee") == "" {
		t.Fatalf("pending = %v", list)
	}
	env.api(http.MethodGet, "/api/admin/links?status=revoked", "", http.StatusBadRequest)

	approved := env.api(http.MethodPost, path(pending, "approve"), "", http.StatusOK)
	if dig(t, approved, "status") != store.LinkApproved || dig(t, approved, "employee") != "German" {
		t.Errorf("approved = %v", approved)
	}
	env.api(http.MethodPost, path(pending, "approve"), "", http.StatusConflict)
	env.api(http.MethodPost, path(pending, "reject"), "", http.StatusConflict)
	env.api(http.MethodPost, path(other, "reject"), "", http.StatusOK)
	env.api(http.MethodPost, path(other+100, "approve"), "", http.StatusNotFound)
	env.api(http.MethodPost, "/api/admin/links/x/approve", "", http.StatusNotFound)

	// An expired request cannot be approved.
	old := request(env.andrea, 503, now.Add(-48*time.Hour), now.Add(-time.Hour))
	env.api(http.MethodPost, path(old, "approve"), "", http.StatusConflict)

	linked := env.api(http.MethodGet, "/api/admin/links?status=approved", "", http.StatusOK)
	if got := dig(t, linked, "links").([]any); len(got) != 1 {
		t.Fatalf("approved = %v", linked)
	}
	env.api(http.MethodPost, path(other, "revoke"), "", http.StatusConflict) // rejected, not active
	revoked := env.api(http.MethodPost, path(pending, "revoke"), "", http.StatusOK)
	if dig(t, revoked, "status") != store.LinkRevoked {
		t.Errorf("revoked = %v", revoked)
	}

	for _, action := range []string{"approve", "reject", "revoke"} {
		if n := env.count("SELECT count(*) FROM audit_log WHERE action = $1", "telegram_link."+action); n != 1 {
			t.Errorf("audit entries of %s = %d, want 1", action, n)
		}
	}
	if n := env.count("SELECT count(*) FROM audit_log WHERE action = 'telegram_link.approve' AND detail->>'via' = 'web'"); n != 1 {
		t.Errorf("the approval is not audited as made on the web")
	}
	want := []string{
		strconv.FormatInt(env.german.ID, 10) + ":approved",
		strconv.FormatInt(env.andrea.ID, 10) + ":rejected",
		strconv.FormatInt(env.german.ID, 10) + ":revoked",
	}
	if got := notes.got(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("employees notified = %v, want %v", got, want)
	}
}
