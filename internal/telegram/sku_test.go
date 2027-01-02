package telegram

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/Ardoger/dailyworktime/internal/intake"
	"github.com/Ardoger/dailyworktime/internal/store"
)

func TestParseCaption(t *testing.T) {
	for _, tc := range []struct {
		caption, sku, price string
	}{
		{"517262 1299", "517262", "1299"},
		{"517262 $1,299.50", "517262", "1299.50"},
		{"SKU 517262 1299", "517262", "1299"},
		{"/sku 517262 1299", "517262", "1299"},
		{"sku 517262 $1299.5", "517262", "1299.5"},
		{"/SKU@ElBot 517262 1,299", "517262", "1299"},
		{"  517262\n$19.90 ", "517262", "19.90"},
		{"517262 1299", "517262", "1299"},
		{"7501055300075 0", "7501055300075", "0"},
		{"SKU 14 20", "14", "20"},
		{"SKU 007 0.50", "007", "0.50"},
		{"12345 9,999,999,999.99", "12345", "9999999999.99"},
		{strings.Repeat("9", 32) + " 1", strings.Repeat("9", 32), "1"},
	} {
		kind, sku, price := parseCaption(tc.caption)
		if kind != captionSKU || sku != tc.sku || price != tc.price {
			t.Errorf("parseCaption(%q) = %d, %q, %q", tc.caption, kind, sku, price)
		}
	}
}

// badCaptions try to be a product but are malformed or ambiguous.
var badCaptions = []string{
	// Starts with SKU or /sku.
	"SKU", "/sku", "/sku@ElBot", "sku 517262", "SKU 1299.50", "SKU abc 1299", "SKU: 517262 1299", "SKU517262 1299",
	"/sku517262 1299", "/skus 517262 1299", "SKU 517262 1299 pesos", "SKU 517262 1299 1399", "sku horario semanal",
	"SKU 517262 -1299", "SKU 517262 mil", "SKU 517 262 1299", "SKU " + strings.Repeat("9", 33) + " 1",
	// Ambiguous prices.
	"517262 1,50", "517262 1.299", "517262 1.299,50", "517262 12,99.50", "517262 1299,50", "517262 1,2999",
	"517262 0012", "517262 1299.", "517262 .50", "517262 $", "517262 $ 1299", "517262 10000000000", "517262 1e3",
	// Without the prefix.
	"517262", "1299", "$1299", "$1299 517262", "19.90", "517 262 1299", "517262 1299 1399", "517262, 1299", "517262-1299",
	"517262/1299", "#517262 1299", "517262 precio 1299", "precio 1299 de 517262", "mi sku 517262 1299", "SUK 517262 1299",
	"517262 ٣٤", "‎517262 1299",
	// Could be days of a week.
	"14 20", "2026 12", "14 12 2026",
}

// scheduleCaptions do not try to be a product.
var scheduleCaptions = []string{
	"", "  \n", "Horario", "Semana del 14 al 20 de diciembre de 2026", "14 al 20 dic", "14/12/2026", "14-12-2026 - 20-12-2026",
	"2026-12-14", "14/12 - 20/12", "14-20", "14 – 20", "Horario 20261214", "horario_14122026.png", "Semana 51", "📅", "Zona 3 y 4",
}

func TestParseCaptionRejects(t *testing.T) {
	for _, c := range badCaptions {
		if kind, sku, price := parseCaption(c); kind != captionBadSKU || sku != "" || price != "" {
			t.Errorf("parseCaption(%q) = %d, %q, %q; want a bad SKU", c, kind, sku, price)
		}
	}
	for _, c := range scheduleCaptions {
		if kind, _, _ := parseCaption(c); kind != captionOther {
			t.Errorf("parseCaption(%q) = %d, want not a product", c, kind)
		}
	}
}

// Telegram users of skuEnv.
const (
	linkedUser   int64 = 11
	pendingUser  int64 = 12
	inactiveUser int64 = 13
	strangerUser int64 = 14
)

// fakeStore answers who each user is; any other method panics.
type fakeStore struct {
	Store
	err     error
	entries []store.SKUEntry
}

func (f *fakeStore) AdminByTelegramUserID(_ context.Context, id int64) (store.Admin, error) {
	if id == adminUser {
		return store.Admin{ID: 3}, f.err
	}
	return store.Admin{}, store.ErrNotFound
}

func (f *fakeStore) ActiveTelegramLink(_ context.Context, id int64, _ time.Time) (store.TelegramLink, error) {
	l := store.TelegramLink{EmployeeID: id, TelegramUserID: id, Status: store.LinkApproved, EmployeeName: "Lola", ZoneName: "Norte"}
	switch id {
	case linkedUser, inactiveUser:
		return l, f.err
	case pendingUser:
		l.Status = store.LinkPending
		return l, nil
	}
	return store.TelegramLink{}, store.ErrNotFound
}

func (f *fakeStore) Employee(_ context.Context, id int64) (store.Employee, error) {
	return store.Employee{ID: id, DisplayName: "Lola", Active: id != inactiveUser}, nil
}

func (f *fakeStore) CreateSKUEntry(_ context.Context, _ *int64, e store.SKUEntry) (store.SKUEntry, error) {
	e.ID = int64(len(f.entries) + 1)
	f.entries = append(f.entries, e)
	return e, nil
}

// fakeUploads counts the images taken as a weekly schedule.
type fakeUploads struct{ n int }

func (f *fakeUploads) Create(_ context.Context, _ []byte, source string, adminID int64) (store.Upload, error) {
	if source != intake.SourceTelegram || adminID != 3 {
		return store.Upload{}, errors.New("unexpected source or admin")
	}
	f.n++
	return store.Upload{ID: 77, WeekStart: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)}, nil
}

// skuEnv is a bot without a database; the file "p" is a valid photo.
type skuEnv struct {
	t       *testing.T
	client  *fakeClient
	st      *fakeStore
	uploads *fakeUploads
	root    *os.Root
	bot     *Bot
	now     time.Time
	logs    bytes.Buffer
}

func newSKUEnv(t *testing.T) *skuEnv {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	e := &skuEnv{
		t: t, client: newFakeClient(), st: &fakeStore{}, uploads: &fakeUploads{}, root: root,
		now: time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC),
	}
	clock := func() time.Time { return e.now }
	logger := slog.New(slog.NewTextHandler(&e.logs, nil))
	e.client.files["p"] = jpegImage(t)
	e.bot = New(Config{
		Client: e.client, Store: e.st, Uploads: e.uploads, SKUs: intake.NewSKUs(e.st, root, clock, logger),
		PublicURL: publicURL, UserLimit: 1000, UploadLimit: 1000, Now: clock, Logger: logger,
	})
	e.bot.albums.wait = time.Millisecond
	return e
}

// send handles m as a private message of user and returns the last answer.
func (e *skuEnv) send(user int64, m Message) string {
	e.t.Helper()
	m.ChatID, m.From.ID, m.Private = user, user, true
	e.client.reset()
	e.bot.Handle(context.Background(), Update{Message: &m})
	return last(e.t, e.client.to(user)).text
}

// expect checks what has been downloaded, saved and taken as a schedule so far.
func (e *skuEnv) expect(what string, downloads, entries, uploads int) {
	e.t.Helper()
	if e.client.downloads != downloads || len(e.st.entries) != entries || e.uploads.n != uploads {
		e.t.Errorf("%s: %d downloads, %d entries, %d uploads; want %d, %d, %d", what,
			e.client.downloads, len(e.st.entries), e.uploads.n, downloads, entries, uploads)
	}
	photos, err := fs.ReadDir(e.root.FS(), intake.SKUDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		e.t.Fatal(err)
	}
	if len(photos) != entries {
		e.t.Errorf("%s: %d photos on disk, want %d", what, len(photos), entries)
	}
}

func TestSKUPhotoIsSaved(t *testing.T) {
	e := newSKUEnv(t)
	got := e.send(linkedUser, Message{Photo: &File{ID: "p"}, Caption: "517262 $1,299.50"})
	if got != fmt.Sprintf(msgSKUDone, "517262", "1299.50", "Lola") {
		t.Errorf("employee photo = %q", got)
	}
	got = e.send(adminUser, Message{Document: &File{ID: "p"}, Caption: "/sku 517262 1299"})
	if got != fmt.Sprintf(msgSKUDone, "517262", "1299", "Administrador") {
		t.Errorf("admin file = %q", got)
	}
	e.expect("both", 2, 2, 0)
	if id := e.st.entries[0].EmployeeID; id == nil || *id != linkedUser {
		t.Errorf("author = %v", id)
	}
	if logs := e.logs.String(); strings.Contains(logs, "517262") || strings.Contains(logs, "1299") || strings.Contains(logs, "Lola") {
		t.Errorf("the logs tell the capture: %s", logs)
	}
}

func TestAdminScheduleImageKeepsItsFlow(t *testing.T) {
	e := newSKUEnv(t)
	done := fmt.Sprintf(msgUploadDone, 77, "14/12/2026", "20/12/2026", reviewPath+"77")
	for i, c := range scheduleCaptions {
		if got := e.send(adminUser, Message{Document: &File{ID: "p"}, Caption: c}); got != done {
			t.Errorf("file with caption %q = %q", c, got)
		}
		if got := e.send(adminUser, Message{Photo: &File{ID: "p"}, Caption: c}); got != done+msgPreferFile {
			t.Errorf("photo with caption %q = %q", c, got)
		}
		e.expect(c, 2*i+2, 0, 2*i+2)
	}
}

func TestBadSKUCaptionIsNeverASchedule(t *testing.T) {
	e := newSKUEnv(t)
	for _, c := range badCaptions {
		if got := e.send(adminUser, Message{Document: &File{ID: "p"}, Caption: c}); got != msgSKUBadCaption+msgSKUFormat+msgSKUNotSchedule {
			t.Errorf("admin, %q = %q", c, got)
		}
		if got := e.send(linkedUser, Message{Photo: &File{ID: "p"}, Caption: c}); got != msgSKUBadCaption+msgSKUFormat {
			t.Errorf("employee, %q = %q", c, got)
		}
	}
	e.expect("bad captions", 0, 0, 0)
}

func TestEmployeeImageIsNeverASchedule(t *testing.T) {
	e := newSKUEnv(t)
	for _, c := range scheduleCaptions {
		if got := e.send(linkedUser, Message{Photo: &File{ID: "p"}, Caption: c}); got != msgSKUFormat {
			t.Errorf("%q = %q", c, got)
		}
	}
	e.expect("employee", 0, 0, 0)
}

func TestSKUNeedsAnApprovedLink(t *testing.T) {
	e := newSKUEnv(t)
	for user, want := range map[int64]string{
		strangerUser: msgNotLinked,
		inactiveUser: msgNotLinked,
		pendingUser:  fmt.Sprintf(msgLinkPending, "Lola", "Norte"),
	} {
		for _, c := range []string{"517262 1299", "SKU mal", ""} {
			if got := e.send(user, Message{Photo: &File{ID: "p"}, Caption: c}); got != want {
				t.Errorf("user %d, %q = %q", user, c, got)
			}
		}
	}
	// Not knowing who it is refuses too.
	e.st.err = errors.New("database down")
	for _, user := range []int64{adminUser, linkedUser} {
		if got := e.send(user, Message{Photo: &File{ID: "p"}, Caption: "517262 1299"}); got != msgInternal {
			t.Errorf("user %d without database = %q", user, got)
		}
	}
	e.expect("not allowed", 0, 0, 0)
}

func TestSKULimits(t *testing.T) {
	e := newSKUEnv(t)
	good := Message{Photo: &File{ID: "p"}, Caption: "517262 1299"}

	// Size: by what Telegram reports nothing is downloaded, and the download is capped.
	if got := e.send(linkedUser, Message{Photo: &File{ID: "p", Size: intake.MaxBytes + 1}, Caption: good.Caption}); got != msgUploadTooLarge {
		t.Errorf("too large = %q", got)
	}
	e.expect("too large", 0, 0, 0)
	e.client.files["big"] = make([]byte, intake.MaxBytes+1)
	if got := e.send(linkedUser, Message{Photo: &File{ID: "big"}, Caption: good.Caption}); got != msgUploadTooLarge {
		t.Errorf("too large without a size = %q", got)
	}
	// Failed downloads and files that are not images.
	if got := e.send(linkedUser, Message{Photo: &File{ID: "gone"}, Caption: good.Caption}); got != msgUploadFailed {
		t.Errorf("failed download = %q", got)
	}
	e.client.files["exe"] = []byte("MZ\x90\x00 not an image at all")
	if got := e.send(linkedUser, Message{Document: &File{ID: "exe"}, Caption: good.Caption}); got != msgUploadType {
		t.Errorf("not an image = %q", got)
	}
	e.expect("rejected files", 3, 0, 0)

	// Rate: the file that was not an image spent one.
	for i := range DefaultSKULimit - 1 {
		if got := e.send(linkedUser, good); !strings.HasPrefix(got, prefix(msgSKUDone)) {
			t.Fatalf("capture %d = %q", i, got)
		}
	}
	if got := e.send(linkedUser, good); got != msgSKULimit {
		t.Errorf("over the limit = %q", got)
	}
	e.expect("over the limit", DefaultSKULimit+2, DefaultSKULimit-1, 0)
	if got := e.send(adminUser, good); !strings.HasPrefix(got, prefix(msgSKUDone)) {
		t.Errorf("another user = %q", got)
	}
	e.now = e.now.Add(time.Hour)
	if got := e.send(linkedUser, good); !strings.HasPrefix(got, prefix(msgSKUDone)) {
		t.Errorf("after the hour = %q", got)
	}
}

func TestAlbum(t *testing.T) {
	e := newSKUEnv(t)
	// A schedule album is not a product's.
	if got := e.send(adminUser, Message{Document: &File{ID: "p"}, AlbumID: "weeks"}); !strings.HasPrefix(got, prefix(msgUploadDone)) {
		t.Errorf("schedule album = %q", got)
	}
	e.expect("schedule album", 1, 0, 1)
	// The siblings of a product, valid or not, are not schedules.
	for _, c := range []string{"517262 1299", "SKU mal"} {
		e.send(adminUser, Message{Photo: &File{ID: "p"}, Caption: c, AlbumID: c})
		if got := e.send(adminUser, Message{Photo: &File{ID: "p"}, AlbumID: c}); got != msgSKUAlbum {
			t.Errorf("sibling of %q = %q", c, got)
		}
	}
	e.expect("product albums", 2, 1, 1)
}

// The photo without caption may be handled before the one that has it.
func TestAlbumWaitsForItsCaption(t *testing.T) {
	e := newSKUEnv(t)
	e.bot.albums.wait = 300 * time.Millisecond
	time.AfterFunc(20*time.Millisecond, func() {
		e.bot.albums.note(&Message{Caption: "517262 1299", AlbumID: "late"})
	})
	if got := e.send(adminUser, Message{Photo: &File{ID: "p"}, AlbumID: "late"}); got != msgSKUAlbum {
		t.Errorf("photo before its caption = %q", got)
	}
	e.expect("late caption", 0, 0, 0)
}

func TestSKUTextWithoutPhotoAndHelp(t *testing.T) {
	e := newSKUEnv(t)
	for text, want := range map[string]string{
		"/sku 517262 1299": msgSKUFormat,
		"/sku":             msgSKUFormat,
		"517262 1299":      msgSKUFormat,
		"hola":             msgUnknown,
	} {
		if got := e.send(strangerUser, Message{Text: text}); got != want {
			t.Errorf("%q = %q", text, got)
		}
	}
	for _, cmd := range []string{"/start", "/ayuda"} {
		if got := e.send(linkedUser, Message{Text: cmd}); !strings.Contains(got, msgSKUFormat) {
			t.Errorf("%s does not explain the SKU format: %q", cmd, got)
		}
		if got := e.send(adminUser, Message{Text: cmd}); got != msgHelp+msgHelpAdmin {
			t.Errorf("%s for an admin = %q", cmd, got)
		}
	}
	e.expect("text only", 0, 0, 0)
}

func TestFromModelReadsCaption(t *testing.T) {
	u, ok := fromModel(&models.Update{Message: &models.Message{
		From: &models.User{ID: 7}, Chat: models.Chat{ID: 7, Type: "private"}, Caption: "517262 1299", MediaGroupID: "g",
		Photo: []models.PhotoSize{{FileID: "small"}, {FileID: "large", FileSize: 9}},
	}})
	if !ok || u.Message == nil {
		t.Fatal("update refused")
	}
	if m := u.Message; m.Caption != "517262 1299" || m.AlbumID != "g" || m.Text != "" || !m.Private || m.Photo == nil || m.Photo.ID != "large" {
		t.Errorf("message = %+v", m)
	}
}
