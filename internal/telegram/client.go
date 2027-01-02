package telegram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

const (
	updateTimeout   = 2 * time.Minute
	downloadTimeout = time.Minute
	retryMin        = 5 * time.Second
	retryMax        = 5 * time.Minute
	maxNameRunes    = 64
	apiFileBase     = "https://api.telegram.org/file/bot"
	redactedMark    = "[redacted]"
)

var errNotConnected = errors.New("telegram: bot not connected yet")

// APIClient is the Client on the real Bot API (github.com/go-telegram/bot),
// receiving updates by long polling. The bot token appears in every API URL,
// so each error that leaves this type has it replaced, and the library's own
// error log goes through the same filter.
type APIClient struct {
	auth   string
	api    atomic.Pointer[bot.Bot]
	http   *http.Client
	logger *slog.Logger
}

// NewAPIClient prepares the client; nothing connects until Run.
func NewAPIClient(botToken string, logger *slog.Logger) *APIClient {
	if logger == nil {
		logger = slog.Default()
	}
	return &APIClient{auth: botToken, http: &http.Client{Timeout: downloadTimeout}, logger: logger}
}

// Run connects and polls until ctx ends, passing each update to handle. A
// failed connection (Telegram unreachable, say) is retried with backoff, so
// the server keeps running without the bot.
func (c *APIClient) Run(ctx context.Context, handle func(context.Context, Update)) {
	wait := retryMin
	for {
		b, err := bot.New(c.auth,
			bot.WithDefaultHandler(func(ctx context.Context, _ *bot.Bot, u *models.Update) { c.dispatch(ctx, u, handle) }),
			bot.WithErrorsHandler(func(err error) { c.logger.Warn("telegram: polling", "error", c.clean(err)) }),
		)
		if err == nil {
			c.api.Store(b)
			c.logger.InfoContext(ctx, "telegram: bot started (long polling)")
			b.Start(ctx) // returns when ctx ends
			return
		}
		c.logger.WarnContext(ctx, "telegram: cannot start the bot; retrying", "error", c.clean(err), "in", wait)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, retryMax)
	}
}

// dispatch converts an update and runs handle with a time limit; a panic in
// a handler is logged instead of stopping the bot.
func (c *APIClient) dispatch(ctx context.Context, u *models.Update, handle func(context.Context, Update)) {
	defer func() {
		if p := recover(); p != nil {
			c.logger.Error("telegram: handler panic", "panic", fmt.Sprint(p))
		}
	}()
	up, ok := fromModel(u)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	handle(ctx, up)
}

// fromModel keeps what the bot uses of an update.
func fromModel(u *models.Update) (Update, bool) {
	if u == nil {
		return Update{}, false
	}
	if m := u.Message; m != nil {
		from, ok := userOf(m.From)
		if !ok {
			return Update{}, false
		}
		msg := &Message{
			ChatID: m.Chat.ID, Private: string(m.Chat.Type) == "private", From: from,
			Text: m.Text, Caption: m.Caption, AlbumID: m.MediaGroupID,
		}
		if n := len(m.Photo); n > 0 {
			largest := m.Photo[n-1]
			msg.Photo = &File{ID: largest.FileID, Size: int64(largest.FileSize)}
		}
		if d := m.Document; d != nil {
			msg.Document = &File{ID: d.FileID, Size: int64(d.FileSize)}
		}
		return Update{Message: msg}, true
	}
	if q := u.CallbackQuery; q != nil {
		from, ok := userOf(q.From)
		if !ok {
			return Update{}, false
		}
		return Update{Callback: &Callback{ID: q.ID, From: from, Data: q.Data}}, true
	}
	return Update{}, false
}

// userOf accepts the sender as a value or a pointer, whichever the models use.
func userOf(v any) (User, bool) {
	var u models.User
	switch x := v.(type) {
	case *models.User:
		if x == nil {
			return User{}, false
		}
		u = *x
	case models.User:
		u = x
	default:
		return User{}, false
	}
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if u.Username != "" {
		name = strings.TrimSpace(name + " @" + u.Username)
	}
	if r := []rune(name); len(r) > maxNameRunes {
		name = string(r[:maxNameRunes])
	}
	return User{ID: u.ID, IsBot: u.IsBot, Name: name}, true
}

func (c *APIClient) connected() (*bot.Bot, error) {
	b := c.api.Load()
	if b == nil {
		return nil, errNotConnected
	}
	return b, nil
}

// SendText sends a plain text message, with inline buttons if any.
func (c *APIClient) SendText(ctx context.Context, chatID int64, text string, keyboard [][]Button) error {
	b, err := c.connected()
	if err != nil {
		return err
	}
	p := &bot.SendMessageParams{ChatID: chatID, Text: text}
	if len(keyboard) > 0 {
		rows := make([][]models.InlineKeyboardButton, len(keyboard))
		for i, row := range keyboard {
			for _, btn := range row {
				rows[i] = append(rows[i], models.InlineKeyboardButton{Text: btn.Text, CallbackData: btn.Data})
			}
		}
		p.ReplyMarkup = &models.InlineKeyboardMarkup{InlineKeyboard: rows}
	}
	_, err = b.SendMessage(ctx, p)
	return c.clean(err)
}

// SendPhoto sends an image with a caption.
func (c *APIClient) SendPhoto(ctx context.Context, chatID int64, fileName string, data io.Reader, caption string) error {
	b, err := c.connected()
	if err != nil {
		return err
	}
	_, err = b.SendPhoto(ctx, &bot.SendPhotoParams{
		ChatID: chatID, Caption: caption, Photo: &models.InputFileUpload{Filename: fileName, Data: data},
	})
	return c.clean(err)
}

// AnswerCallback stops the button's spinner, with a short notice if text is set.
func (c *APIClient) AnswerCallback(ctx context.Context, callbackID, text string) error {
	b, err := c.connected()
	if err != nil {
		return err
	}
	_, err = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{CallbackQueryID: callbackID, Text: text})
	return c.clean(err)
}

// Download fetches a file sent to the bot, reading at most maxBytes.
func (c *APIClient) Download(ctx context.Context, fileID string, maxBytes int64) ([]byte, error) {
	b, err := c.connected()
	if err != nil {
		return nil, err
	}
	f, err := b.GetFile(ctx, &bot.GetFileParams{FileID: fileID})
	if err != nil {
		return nil, c.clean(err)
	}
	if int64(f.FileSize) > maxBytes {
		return nil, ErrFileTooLarge
	}
	if f.FilePath == "" || strings.Contains(f.FilePath, "..") || strings.ContainsAny(f.FilePath, "?#\\") {
		return nil, errors.New("telegram: unexpected file path")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiFileBase+c.auth+"/"+f.FilePath, nil)
	if err != nil {
		return nil, errors.New("telegram: build download request")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.clean(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("telegram: download answered %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, c.clean(err)
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrFileTooLarge
	}
	return data, nil
}

// clean returns err with the bot token replaced; the original is dropped so
// no wrapped *url.Error can print it later.
func (c *APIClient) clean(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(redact(err.Error(), c.auth))
}

// redact replaces every occurrence of the token in s.
func redact(s, botToken string) string {
	if botToken == "" {
		return s
	}
	return strings.ReplaceAll(s, botToken, redactedMark)
}
