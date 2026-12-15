package telegram

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ardoger/dailyworktime/internal/store"
)

// sentMsg is something the bot sent through the fake client.
type sentMsg struct {
	chatID   int64
	text     string
	keyboard [][]Button
	photo    string
	size     int
}

// fakeClient records what the bot sends and serves the files it downloads:
// no network.
type fakeClient struct {
	mu        sync.Mutex
	sent      []sentMsg
	answers   map[string]string
	files     map[string][]byte
	downloads int
}

func newFakeClient() *fakeClient {
	return &fakeClient{answers: map[string]string{}, files: map[string][]byte{}}
}

func (f *fakeClient) SendText(_ context.Context, chatID int64, text string, keyboard [][]Button) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentMsg{chatID: chatID, text: text, keyboard: keyboard})
	return nil
}

func (f *fakeClient) SendPhoto(_ context.Context, chatID int64, fileName string, data io.Reader, caption string) error {
	b, err := io.ReadAll(data)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentMsg{chatID: chatID, text: caption, photo: fileName, size: len(b)})
	return nil
}

func (f *fakeClient) AnswerCallback(_ context.Context, callbackID, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[callbackID] = text
	return nil
}

func (f *fakeClient) Download(_ context.Context, fileID string, maxBytes int64) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.downloads++
	data, ok := f.files[fileID]
	if !ok {
		return nil, os.ErrNotExist
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrFileTooLarge
	}
	return data, nil
}

// to returns the messages sent to chatID since the last call to reset.
func (f *fakeClient) to(chatID int64) []sentMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []sentMsg
	for _, m := range f.sent {
		if m.chatID == chatID {
			out = append(out, m)
		}
	}
	return out
}

func (f *fakeClient) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = nil
}

func (f *fakeClient) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

// fakeRenders serves one PNG for the published weeks.
type fakeRenders struct {
	dir       string
	published map[time.Time]bool
}

const fakeRenderName = "0123456789abcdef0123456789abcdef.png"

func newFakeRenders(t *testing.T, weeks ...time.Time) *fakeRenders {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, fakeRenderName), []byte("png bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeRenders{dir: dir, published: map[time.Time]bool{}}
	for _, w := range weeks {
		f.published[w] = true
	}
	return f
}

func (f *fakeRenders) EnsureEmployee(_ context.Context, week time.Time, _ int64) (string, error) {
	if !f.published[week] {
		return "", store.ErrNotFound
	}
	return fakeRenderName, nil
}

func (f *fakeRenders) Open(name string) (*os.File, error) {
	return os.Open(filepath.Join(f.dir, filepath.Base(name)))
}

// last is the last message, failing the test if there is none.
func last(t *testing.T, msgs []sentMsg) sentMsg {
	t.Helper()
	if len(msgs) == 0 {
		t.Fatal("no message sent")
	}
	return msgs[len(msgs)-1]
}

// button finds the data of the button labelled text.
func button(t *testing.T, m sentMsg, text string) string {
	t.Helper()
	for _, row := range m.keyboard {
		for _, b := range row {
			if b.Text == text {
				return b.Data
			}
		}
	}
	t.Fatalf("no button %q in %+v", text, m.keyboard)
	return ""
}

// labels lists the button texts of a message.
func labels(m sentMsg) []string {
	var out []string
	for _, row := range m.keyboard {
		for _, b := range row {
			out = append(out, b.Text)
		}
	}
	return out
}

func hasLabel(m sentMsg, text string) bool { return slices.Contains(labels(m), text) }

// prefix is the fixed start of a message with format verbs.
func prefix(format string) string {
	if i := strings.IndexByte(format, '%'); i >= 0 {
		return format[:i]
	}
	return format
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
