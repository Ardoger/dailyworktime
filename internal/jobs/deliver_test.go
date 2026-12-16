package jobs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/Ardoger/dailyworktime/internal/mail"
	"github.com/Ardoger/dailyworktime/internal/store"
)

var deliverWeek = time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)

// fakeStore keeps the deliveries in memory.
type fakeStore struct {
	emails map[int64]store.EmailRecipient
	chats  map[int64]int64
	hash   string
	sent   map[string]string // channel/employee -> hash of the last sent image
	rows   map[string]*store.Delivery
	nextID int64
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		emails: map[int64]store.EmailRecipient{},
		chats:  map[int64]int64{},
		hash:   "hash-1",
		sent:   map[string]string{},
		rows:   map[string]*store.Delivery{},
	}
}

func key(channel string, employeeID int64) string {
	return channel + "/" + strconv.FormatInt(employeeID, 10)
}

func (f *fakeStore) ClaimDelivery(_ context.Context, scheduleID, employeeID int64, channel string) (store.Delivery, error) {
	d, ok := f.rows[key(channel, employeeID)]
	if !ok || d.Status == store.DeliverySent || d.Status == store.DeliverySkipped {
		return store.Delivery{}, store.ErrNotFound
	}
	d.Attempts++
	return *d, nil
}

func (f *fakeStore) FinishDelivery(_ context.Context, id int64, status, hash, errText string, _ time.Time) error {
	for k, d := range f.rows {
		if d.ID == id {
			d.Status, d.Error = status, errText
			if status == store.DeliverySent {
				f.sent[k] = hash
			}
		}
	}
	return nil
}

func (f *fakeStore) ApprovedTelegramChats(_ context.Context, ids []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	for _, id := range ids {
		if c, ok := f.chats[id]; ok {
			out[id] = c
		}
	}
	return out, nil
}

func (f *fakeStore) EmailRecipients(_ context.Context, ids []int64) (map[int64]store.EmailRecipient, error) {
	out := map[int64]store.EmailRecipient{}
	for _, id := range ids {
		if r, ok := f.emails[id]; ok {
			out[id] = r
		}
	}
	return out, nil
}

func (f *fakeStore) LastSentHash(_ context.Context, _ time.Time, employeeID int64, channel string) (string, error) {
	if h, ok := f.sent[key(channel, employeeID)]; ok {
		return h, nil
	}
	return "", store.ErrNotFound
}

func (f *fakeStore) Render(context.Context, time.Time, int64) (store.Render, error) {
	return store.Render{ContentHash: f.hash}, nil
}

func (f *fakeStore) QueueDeliveries(_ context.Context, _ int64, ids []int64, channel string) error {
	for _, id := range ids {
		if _, ok := f.rows[key(channel, id)]; !ok {
			f.nextID++
			f.rows[key(channel, id)] = &store.Delivery{ID: f.nextID, EmployeeID: id, Channel: channel, Status: store.DeliveryPending}
		}
	}
	return nil
}

// fakeRenderer serves a PNG file.
type fakeRenderer struct{ path string }

func (r fakeRenderer) EnsureEmployee(context.Context, time.Time, int64) (string, error) {
	return filepath.Base(r.path), nil
}

func (r fakeRenderer) Open(string) (*os.File, error) { return os.Open(r.path) }

type fakeMailer struct {
	sent []mail.Message
	err  error
}

func (m *fakeMailer) Send(_ context.Context, msg mail.Message) error {
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, msg)
	return nil
}

type fakeTelegram struct{ photos int }

func (f *fakeTelegram) SendPhoto(context.Context, int64, string, io.Reader, string) error {
	f.photos++
	return nil
}

var pngBytes = []byte("\x89PNG\r\n\x1a\nfake-image")

func newWorker(t *testing.T, st *fakeStore, m mail.Sender, tg Sender) *deliverWorker {
	t.Helper()
	path := filepath.Join(t.TempDir(), "p.png")
	if err := os.WriteFile(path, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return &deliverWorker{
		store:    st,
		renderer: fakeRenderer{path: path},
		sender:   tg,
		mailer:   m,
		now:      time.Now,
		logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func runEmail(t *testing.T, w *deliverWorker, st *fakeStore, id int64) error {
	t.Helper()
	if err := st.QueueDeliveries(t.Context(), 1, []int64{id}, store.ChannelEmail); err != nil {
		t.Fatal(err)
	}
	job := &river.Job[DeliverArgs]{Args: DeliverArgs{
		ScheduleID: 1, WeekStart: deliverWeek.Format(time.DateOnly), EmployeeID: id, Channel: store.ChannelEmail,
	}}
	return w.Work(t.Context(), job)
}

func TestDeliverEmailSendsEmbeddedAndAttachedPNG(t *testing.T) {
	st := newFakeStore()
	st.emails[1] = store.EmailRecipient{Email: "ana@example.org", Name: "Ana <b>Pérez</b>"}
	mailer := &fakeMailer{}
	w := newWorker(t, st, mailer, nil)

	if err := runEmail(t, w, st, 1); err != nil {
		t.Fatal(err)
	}
	if len(mailer.sent) != 1 {
		t.Fatalf("sent %d e-mails, want 1", len(mailer.sent))
	}
	m := mailer.sent[0]
	if m.To != "ana@example.org" || !bytes.Equal(m.Image, pngBytes) {
		t.Errorf("to %q, image %q", m.To, m.Image)
	}
	if m.ImageName == "" || !strings.Contains(m.HTML, "cid:"+m.ImageName) || m.AttachName == "" {
		t.Errorf("image not embedded and attached: %+v", m)
	}
	if strings.Contains(m.HTML, "<b>") || !strings.Contains(m.HTML, "&lt;b&gt;") {
		t.Errorf("name not escaped in the body: %s", m.HTML)
	}
	if st.rows[key(store.ChannelEmail, 1)].Status != store.DeliverySent {
		t.Errorf("status = %s", st.rows[key(store.ChannelEmail, 1)].Status)
	}
}

func TestDeliverEmailSkipsWithoutAddressOrOptIn(t *testing.T) {
	st := newFakeStore() // nobody is in emails: no address or no opt-in
	mailer := &fakeMailer{}
	w := newWorker(t, st, mailer, nil)

	if err := runEmail(t, w, st, 1); err != nil {
		t.Fatal(err)
	}
	if len(mailer.sent) != 0 {
		t.Fatal("mailed someone without address or consent")
	}
	if got := st.rows[key(store.ChannelEmail, 1)]; got.Status != store.DeliverySkipped || got.Error != reasonNoEmail {
		t.Errorf("delivery = %+v", got)
	}
}

func TestDeliverEmailIsIdempotentAndResendsChanged(t *testing.T) {
	st := newFakeStore()
	st.emails[1] = store.EmailRecipient{Email: "ana@example.org", Name: "Ana"}
	mailer := &fakeMailer{}
	w := newWorker(t, st, mailer, nil)

	if err := runEmail(t, w, st, 1); err != nil {
		t.Fatal(err)
	}
	// The same job again finds the delivery sent and does nothing.
	if err := runEmail(t, w, st, 1); err != nil {
		t.Fatal(err)
	}
	if len(mailer.sent) != 1 {
		t.Fatalf("sent %d, want 1 after a repeated job", len(mailer.sent))
	}

	// A new version with the same image is skipped, not mailed again.
	delete(st.rows, key(store.ChannelEmail, 1))
	if err := runEmail(t, w, st, 1); err != nil {
		t.Fatal(err)
	}
	if len(mailer.sent) != 1 || st.rows[key(store.ChannelEmail, 1)].Status != store.DeliverySkipped {
		t.Fatalf("same image mailed again: %d sent", len(mailer.sent))
	}

	// A new version with another image is mailed.
	delete(st.rows, key(store.ChannelEmail, 1))
	st.hash = "hash-2"
	if err := runEmail(t, w, st, 1); err != nil {
		t.Fatal(err)
	}
	if len(mailer.sent) != 2 {
		t.Fatalf("sent %d, want 2 after the image changed", len(mailer.sent))
	}
}

func TestReachableKeepsOnlyChangedWithOptIn(t *testing.T) {
	st := newFakeStore()
	st.emails[1] = store.EmailRecipient{Email: "a@example.org", Name: "A"}
	st.emails[2] = store.EmailRecipient{Email: "b@example.org", Name: "B"}
	st.chats[3] = 30

	// Employee 2 did not change: it is not in the list handed over.
	got, err := reachable(t.Context(), st, []int64{1, 3, 4}, store.ChannelEmail)
	if err != nil || !slices.Equal(got, []int64{1}) {
		t.Fatalf("e-mail reachable = %v, %v; want [1]", got, err)
	}
	got, err = reachable(t.Context(), st, []int64{1, 3, 4}, store.ChannelTelegram)
	if err != nil || !slices.Equal(got, []int64{3}) {
		t.Fatalf("telegram reachable = %v, %v; want [3]", got, err)
	}
}

func TestDeliverEmailFailureIsRecordedWithoutSecret(t *testing.T) {
	st := newFakeStore()
	st.emails[1] = store.EmailRecipient{Email: "ana@example.org", Name: "Ana"}
	mailer := &fakeMailer{err: errors.New("smtp send: 451 try later")}
	w := newWorker(t, st, mailer, nil)

	if err := runEmail(t, w, st, 1); err == nil {
		t.Fatal("a failed send must return an error so River retries")
	}
	if got := st.rows[key(store.ChannelEmail, 1)]; got.Status != store.DeliveryFailed || !strings.Contains(got.Error, "451") {
		t.Errorf("delivery = %+v", got)
	}
}

func TestDeliverCancelsWhenChannelIsOff(t *testing.T) {
	st := newFakeStore()
	tg := &fakeTelegram{}
	w := newWorker(t, st, nil, tg) // e-mail off: no SMTP_HOST

	err := runEmail(t, w, st, 1)
	var cancel *rivertype.JobCancelError
	if !errors.As(err, &cancel) {
		t.Fatalf("err = %v, want a cancelled job", err)
	}
	if tg.photos != 0 {
		t.Error("telegram used for an e-mail job")
	}
}
