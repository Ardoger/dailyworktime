package telegram

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ardoger/dailyworktime/internal/intake"
	"github.com/Ardoger/dailyworktime/internal/store"
	"github.com/Ardoger/dailyworktime/internal/store/storetest"
)

const (
	adminUser  int64 = 9001
	publicURL        = "https://horarios.example.org"
	reviewPath       = publicURL + "/admin/revision/"
)

// botEnv is a bot on a migrated test database with the fake client, a fake
// renderer that has the week of 2026-12-14 published, and an admin whose
// Telegram user is adminUser.
type botEnv struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	st      *store.Store
	client  *fakeClient
	bot     *Bot
	now     time.Time
	adminID int64
	zone    store.Zone
	emps    map[string]store.Employee
	nextID  int
}

func newBotEnv(t *testing.T) *botEnv {
	t.Helper()
	pool := storetest.Pool(t)
	st := store.New(pool)
	ctx := context.Background()
	e := &botEnv{
		t: t, ctx: ctx, pool: pool, st: st, client: newFakeClient(), emps: map[string]store.Employee{},
		// Tuesday 2026-12-15, 09:00 in Mexico City: the week of Monday 14.
		now: time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC),
	}
	clock := func() time.Time { return e.now }

	ad, err := st.CreateAdmin(ctx, "admin@example.org", "$argon2id$"+"test-only")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetAdminTelegramUser(ctx, ad.Email, adminUser); err != nil {
		t.Fatal(err)
	}
	e.adminID = ad.ID
	if e.zone, err = st.CreateZone(ctx, nil, store.Zone{Name: "Zona Telegram", SortOrder: 99, Active: true}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"German", "Andrea"} {
		emp, err := st.CreateEmployee(ctx, nil, store.Employee{ZoneID: e.zone.ID, DisplayName: name, Active: true})
		if err != nil {
			t.Fatal(err)
		}
		e.emps[name] = emp
	}

	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	noJob := func(context.Context, pgx.Tx, int64) error { return nil }
	e.bot = New(Config{
		Client:    e.client,
		Store:     st,
		Uploads:   intake.New(st, noJob, root, clock, quietLogger),
		SKUs:      intake.NewSKUs(st, root, clock, quietLogger),
		Renders:   newFakeRenders(t, time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)),
		PublicURL: publicURL + "/",
		UserLimit: 1000, // TestUserLimit covers the limit; these flows send many updates at once
		Now:       clock,
		Logger:    quietLogger,
	})
	return e
}

func (e *botEnv) say(user int64, text string) []sentMsg {
	e.t.Helper()
	e.client.reset()
	e.bot.Handle(e.ctx, Update{Message: &Message{ChatID: user, Private: true, From: User{ID: user, Name: "Persona"}, Text: text}})
	return e.client.to(user)
}

// press presses a button as user and returns the callback answer.
func (e *botEnv) press(user int64, data string) string {
	e.t.Helper()
	e.client.reset()
	e.nextID++
	id := fmt.Sprintf("cb%d", e.nextID)
	e.bot.Handle(e.ctx, Update{Callback: &Callback{ID: id, From: User{ID: user, Name: "Persona"}, Data: data}})
	e.client.mu.Lock()
	defer e.client.mu.Unlock()
	return e.client.answers[id]
}

func (e *botEnv) linkStatus(id int64) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(e.ctx, "SELECT status FROM telegram_links WHERE id = $1", id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *botEnv) auditCount(action string) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM audit_log WHERE action = $1", action).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// request runs /vincular, picks the zone and then name as user, and returns
// the id of the pending request from the admin's buttons.
func (e *botEnv) request(user int64, name string) int64 {
	e.t.Helper()
	zones := last(e.t, e.say(user, "/vincular"))
	e.press(user, button(e.t, zones, e.zone.Name))
	names := last(e.t, e.client.to(user))
	if names.text != msgPickName {
		e.t.Fatalf("after the zone: %q", names.text)
	}
	e.press(user, button(e.t, names, name))
	if got := last(e.t, e.client.to(user)); !strings.HasPrefix(got.text, prefix(msgRequestSent)) {
		e.t.Fatalf("after the name: %q", got.text)
	}
	notice := last(e.t, e.client.to(adminUser))
	approve := button(e.t, notice, msgApprove)
	if !hasLabel(notice, msgReject) || !strings.Contains(notice.text, name) {
		e.t.Fatalf("admin notice: %+v", notice)
	}
	act, id, ok := parseCallback(approve)
	if !ok || act != actApprove {
		e.t.Fatalf("approve button %q", approve)
	}
	return id
}

func TestLinkFlowApprove(t *testing.T) {
	e := newBotEnv(t)
	const ana int64 = 501

	if got := last(t, e.say(ana, "/start")); got.text != msgHelp {
		t.Errorf("/start for an employee = %q", got.text)
	}
	if got := last(t, e.say(adminUser, "/start")); got.text != msgHelp+msgHelpAdmin {
		t.Errorf("/start for an admin = %q", got.text)
	}
	if got := last(t, e.say(ana, "/horario")); got.text != msgNotLinked {
		t.Errorf("/horario before linking = %q", got.text)
	}

	id := e.request(ana, "German")
	if s := e.linkStatus(id); s != store.LinkPending {
		t.Fatalf("status = %s", s)
	}
	var expires time.Time
	if err := e.pool.QueryRow(e.ctx, "SELECT expires_at FROM telegram_links WHERE id = $1", id).Scan(&expires); err != nil {
		t.Fatal(err)
	}
	if !expires.Equal(e.now.Add(7 * 24 * time.Hour)) {
		t.Errorf("expires_at = %v", expires)
	}
	// One active link per Telegram user: a second /vincular only reminds.
	if got := last(t, e.say(ana, "/vincular")); !strings.HasPrefix(got.text, prefix(msgLinkPending)) || len(got.keyboard) != 0 {
		t.Errorf("second /vincular = %+v", got)
	}
	if got := last(t, e.say(ana, "/horario")); !strings.HasPrefix(got.text, prefix(msgLinkPending)) {
		t.Errorf("/horario while pending = %q", got.text)
	}
	// Pressing a name again (an old keyboard) does not create another request.
	if e.press(ana, "e:"+itoa(e.emps["Andrea"].ID)); !strings.HasPrefix(last(t, e.client.to(ana)).text, prefix(msgLinkPending)) {
		t.Error("old name button made a second request")
	}

	// Someone who is not an admin presses Aprobar (a forwarded or forged button).
	if got := e.press(ana, "a:"+itoa(id)); got != msgNotAllowed {
		t.Errorf("non-admin approve answered %q", got)
	}
	if got := e.press(777, "a:"+itoa(id)); got != msgNotAllowed {
		t.Errorf("stranger approve answered %q", got)
	}
	if s := e.linkStatus(id); s != store.LinkPending || e.auditCount("telegram_link.approve") != 0 {
		t.Fatalf("after non-admin presses: status %s", s)
	}

	if got := e.press(adminUser, "a:"+itoa(id)); got != msgApproved {
		t.Fatalf("admin approve answered %q", got)
	}
	if s := e.linkStatus(id); s != store.LinkApproved || e.auditCount("telegram_link.approve") != 1 {
		t.Fatalf("after approve: status %s, audit %d", s, e.auditCount("telegram_link.approve"))
	}
	if got := last(t, e.client.to(ana)); got.text != fmt.Sprintf(msgLinkOK, "German") {
		t.Errorf("employee notice = %q", got.text)
	}
	if got := e.press(adminUser, "a:"+itoa(id)); got != msgLinkDecided {
		t.Errorf("second approve answered %q", got)
	}
	if got := e.press(adminUser, "r:"+itoa(id)); got != msgLinkDecided {
		t.Errorf("reject after approve answered %q", got)
	}
	if got := e.press(adminUser, "a:987654"); got != msgLinkGone {
		t.Errorf("unknown request answered %q", got)
	}

	// An approved employee is no longer offered.
	zones := last(t, e.say(502, "/vincular"))
	e.press(502, button(t, zones, e.zone.Name))
	if names := last(t, e.client.to(502)); hasLabel(names, "German") || !hasLabel(names, "Andrea") {
		t.Errorf("names offered after approval: %v", labels(names))
	}
	// Forging the button of the approved employee is refused by the store.
	e.press(502, "e:"+itoa(e.emps["German"].ID))
	if got := last(t, e.client.to(502)); got.text != msgNameTaken {
		t.Errorf("forged name button = %q", got.text)
	}
	if got := e.press(502, "z:999999"); got != "" || last(t, e.client.to(502)).text != msgBadButton {
		t.Errorf("unknown zone button = %q", last(t, e.client.to(502)).text)
	}

	// /horario sends this week's PNG; /siguiente has nothing published.
	got := last(t, e.say(ana, "/horario"))
	if got.photo != "zona-telegram-german.png" || got.size == 0 || !strings.Contains(got.text, "14/12/2026") {
		t.Errorf("/horario = %+v", got)
	}
	if got := last(t, e.say(ana, "/siguiente")); got.photo != "" || got.text != msgNoSchedule {
		t.Errorf("/siguiente = %+v", got)
	}

	// /desvincular ends it and /horario asks to link again.
	if got := last(t, e.say(ana, "/desvincular")); got.text != fmt.Sprintf(msgUnlinked, "German") {
		t.Errorf("/desvincular = %q", got.text)
	}
	if s := e.linkStatus(id); s != store.LinkRevoked || e.auditCount("telegram_link.revoke") != 1 {
		t.Errorf("after /desvincular: status %s", s)
	}
	if got := last(t, e.say(ana, "/horario")); got.text != msgNotLinked {
		t.Errorf("/horario after unlinking = %q", got.text)
	}
	if got := last(t, e.say(ana, "/desvincular")); got.text != msgNothingToUnlink {
		t.Errorf("second /desvincular = %q", got.text)
	}
}

func TestLinkRejectAndExpiry(t *testing.T) {
	e := newBotEnv(t)
	const ana, beto int64 = 601, 602

	id := e.request(ana, "Andrea")
	if got := e.press(adminUser, "r:"+itoa(id)); got != msgRejected {
		t.Fatalf("reject answered %q", got)
	}
	if s := e.linkStatus(id); s != store.LinkRejected || e.auditCount("telegram_link.reject") != 1 {
		t.Fatalf("after reject: status %s", s)
	}
	if got := last(t, e.client.to(ana)); got.text != fmt.Sprintf(msgLinkNo, "Andrea") {
		t.Errorf("employee notice = %q", got.text)
	}
	if got := last(t, e.say(ana, "/horario")); got.text != msgNotLinked {
		t.Errorf("/horario after reject = %q", got.text)
	}

	// A request left more than 7 days cannot be approved any more.
	id = e.request(beto, "Andrea")
	e.now = e.now.Add(7*24*time.Hour + time.Minute)
	if got := e.press(adminUser, "a:"+itoa(id)); got != msgLinkExpired {
		t.Fatalf("approve of an expired request answered %q", got)
	}
	if s := e.linkStatus(id); s != store.LinkExpired || e.auditCount("telegram_link.approve") != 0 {
		t.Fatalf("expired request: status %s", s)
	}
	if got := last(t, e.say(beto, "/horario")); got.text != msgNotLinked {
		t.Errorf("/horario after expiry = %q", got.text)
	}
	// The user may ask again.
	if again := e.request(beto, "Andrea"); again == id {
		t.Error("the expired request was reused")
	}
}

func TestLinkRequestExpiresInStore(t *testing.T) {
	e := newBotEnv(t)
	id := e.request(701, "German")
	// An expired request no longer blocks the user, even before anyone
	// pressed its buttons.
	e.now = e.now.Add(8 * 24 * time.Hour)
	if _, err := e.st.ActiveTelegramLink(e.ctx, 701, e.now); err == nil {
		t.Error("expired request still active")
	}
	if again := e.request(701, "German"); again == id {
		t.Error("expired request reused")
	}
	if s := e.linkStatus(id); s != store.LinkExpired {
		t.Errorf("old request status %s", s)
	}
}

// pngImage is a small PNG; each seed gives another width, so another image.
func pngImage(t *testing.T, seed int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4+seed, 3))
	img.Set(0, 0, color.RGBA{R: 200, G: 1, B: 2, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegImage(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (e *botEnv) sendFile(user int64, f *File, asPhoto bool, data []byte) []sentMsg {
	e.t.Helper()
	if data != nil {
		e.client.files[f.ID] = data
		f.Size = int64(len(data))
	}
	m := &Message{ChatID: user, Private: true, From: User{ID: user}}
	if asPhoto {
		m.Photo = f
	} else {
		m.Document = f
	}
	e.client.reset()
	e.bot.Handle(e.ctx, Update{Message: m})
	return e.client.to(user)
}

func (e *botEnv) uploads() (n int, source string) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.ctx,
		"SELECT count(*), coalesce(max(source), '') FROM uploads").Scan(&n, &source); err != nil {
		e.t.Fatal(err)
	}
	return n, source
}

func TestUploadByBot(t *testing.T) {
	e := newBotEnv(t)

	// As a document: accepted, with the link to the review.
	got := last(t, e.sendFile(adminUser, &File{ID: "doc1"}, false, pngImage(t, 1)))
	if !strings.Contains(got.text, reviewPath) || strings.Contains(got.text, prefix(msgPreferFile)) {
		t.Fatalf("document upload = %q", got.text)
	}
	var id int64
	var by int64
	var source string
	if err := e.pool.QueryRow(e.ctx, "SELECT id, source, uploaded_by FROM uploads").Scan(&id, &source, &by); err != nil {
		t.Fatal(err)
	}
	if source != intake.SourceTelegram || by != e.adminID || !strings.Contains(got.text, reviewPath+itoa(id)) {
		t.Errorf("upload %d: source %s, by %d; reply %q", id, source, by, got.text)
	}
	if !strings.Contains(got.text, "14/12/2026") {
		t.Errorf("reply without the week: %q", got.text)
	}

	// As a photo: accepted, with the advice to send it as a file.
	got = last(t, e.sendFile(adminUser, &File{ID: "photo1"}, true, jpegImage(t)))
	if !strings.Contains(got.text, reviewPath) || !strings.HasSuffix(got.text, msgPreferFile) {
		t.Errorf("photo upload = %q", got.text)
	}

	// The same image again is a duplicate pointing to the first upload.
	got = last(t, e.sendFile(adminUser, &File{ID: "doc2"}, false, pngImage(t, 1)))
	if got.text != fmt.Sprintf(msgUploadDup, id, reviewPath+itoa(id)) {
		t.Errorf("duplicate = %q", got.text)
	}

	// A document that is not an image is rejected by its content.
	got = last(t, e.sendFile(adminUser, &File{ID: "doc3"}, false, []byte("MZ\x90\x00 not an image at all")))
	if got.text != msgUploadType {
		t.Errorf("invalid type = %q", got.text)
	}
	// Over 10 MB by the size Telegram reports: not even downloaded.
	before := e.client.downloads
	got = last(t, e.sendFile(adminUser, &File{ID: "big", Size: intake.MaxBytes + 1}, false, nil))
	if got.text != msgUploadTooLarge || e.client.downloads != before {
		t.Errorf("too large = %q (downloads %d -> %d)", got.text, before, e.client.downloads)
	}
	// An image that is too large in pixels.
	if got = last(t, e.sendFile(adminUser, &File{ID: "wide"}, false, widePNG(t))); got.text != msgUploadDims {
		t.Errorf("too wide = %q", got.text)
	}

	// Someone who is neither an admin nor linked cannot send images.
	got = last(t, e.sendFile(501, &File{ID: "doc4"}, false, pngImage(t, 2)))
	if got.text != msgNotLinked {
		t.Errorf("non-admin upload = %q", got.text)
	}
	if n, _ := e.uploads(); n != 2 {
		t.Errorf("uploads stored: %d", n)
	}
}

// TestSKUByBot goes through PostgreSQL; sku_test.go covers the cases without it.
func TestSKUByBot(t *testing.T) {
	e := newBotEnv(t)
	const ana int64 = 801
	e.client.files["p"] = jpegImage(t)
	photo := func(user int64, caption string) string {
		t.Helper()
		e.client.reset()
		e.bot.Handle(e.ctx, Update{Message: &Message{
			ChatID: user, Private: true, From: User{ID: user}, Photo: &File{ID: "p"}, Caption: caption,
		}})
		return last(t, e.client.to(user)).text
	}
	e.press(adminUser, "a:"+itoa(e.request(ana, "German")))
	if got := photo(ana, "517262 $1,299.50"); got != fmt.Sprintf(msgSKUDone, "517262", "1299.50", "German") {
		t.Errorf("employee = %q", got)
	}
	if _, err := e.st.UpdateSKUTexts(e.ctx, nil, "517262", "Silla montable", "Montable eléctrico"); err != nil {
		t.Fatal(err)
	}
	if got := photo(adminUser, "SKU 517262 1300"); got != fmt.Sprintf(msgSKUDone, "517262", "1300.00", "Administrador") {
		t.Errorf("admin = %q", got)
	}
	entries, err := e.st.SKUHistory(e.ctx, "517262", 10)
	if err != nil || len(entries) != 2 {
		t.Fatalf("%d entries, %v", len(entries), err)
	}
	// Capturing it again keeps the texts of the product.
	if p := entries[0]; p.Description != "Silla montable" || p.ComTitle != "Montable eléctrico" || p.Zone != "5" {
		t.Errorf("product after the second capture = %+v", p)
	}
	if n, _ := e.uploads(); n != 0 || e.auditCount("sku.create") != 1 {
		t.Errorf("%d uploads, %d audited", n, e.auditCount("sku.create"))
	}
}

// widePNG has a header claiming 9000 × 1 pixels: the dimensions are checked
// from the header, before decoding.
func widePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 9000, 1))
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestUploadLimitPerAdmin(t *testing.T) {
	e := newBotEnv(t)
	for i := range DefaultUploadLimit {
		got := last(t, e.sendFile(adminUser, &File{ID: "d" + itoa(int64(i))}, false, pngImage(t, 10+i)))
		if !strings.Contains(got.text, reviewPath) {
			t.Fatalf("upload %d = %q", i, got.text)
		}
	}
	got := last(t, e.sendFile(adminUser, &File{ID: "extra"}, false, pngImage(t, 99)))
	if got.text != msgUploadLimit {
		t.Errorf("upload over the hourly limit = %q", got.text)
	}
	if n, _ := e.uploads(); n != DefaultUploadLimit {
		t.Errorf("uploads stored: %d", n)
	}
}

func TestFailedDownloadsDoNotSpendTheUploadLimit(t *testing.T) {
	e := newBotEnv(t)
	// Files the fake client cannot download: Telegram failed to hand them over.
	for i := range DefaultUploadLimit + 2 {
		got := last(t, e.sendFile(adminUser, &File{ID: "gone" + itoa(int64(i)), Size: 100}, false, nil))
		if got.text != msgUploadFailed {
			t.Fatalf("failed download %d = %q", i, got.text)
		}
	}
	got := last(t, e.sendFile(adminUser, &File{ID: "ok"}, false, pngImage(t, 42)))
	if !strings.Contains(got.text, reviewPath) {
		t.Errorf("upload after failed downloads = %q, want the review link", got.text)
	}
	if n, _ := e.uploads(); n != 1 {
		t.Errorf("uploads stored: %d", n)
	}
}
