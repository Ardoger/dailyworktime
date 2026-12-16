// Package telegram is the bot (PLAN 9): employees link their account with an
// admin's approval and ask for their schedule PNG; admins approve the links
// and send the weekly image. It runs on long polling (no webhook, nothing
// exposed). The Telegram API sits behind Client, so the handlers are tested
// with a fake and no network.
package telegram

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/Ardoger/dailyworktime/internal/intake"
	"github.com/Ardoger/dailyworktime/internal/store"
)

// Defaults of Config.
const (
	// LinkTTL is how long a link request waits for an admin (SEGURIDAD 14).
	LinkTTL = 7 * 24 * time.Hour
	// DefaultUserLimit is messages and button presses per minute and user
	// (SEGURIDAD 9).
	DefaultUserLimit = 10
	// DefaultUploadLimit is images per hour and admin, as on the web.
	DefaultUploadLimit = 10
)

// ErrFileTooLarge is returned by Client.Download for a file over the limit.
var ErrFileTooLarge = errors.New("telegram: file over the size limit")

// Button is one inline keyboard button; Data comes back in a Callback.
type Button struct {
	Text string
	Data string
}

// Client is the part of the Telegram Bot API the bot uses.
type Client interface {
	SendText(ctx context.Context, chatID int64, text string, keyboard [][]Button) error
	SendPhoto(ctx context.Context, chatID int64, fileName string, data io.Reader, caption string) error
	AnswerCallback(ctx context.Context, callbackID, text string) error
	// Download returns the file, or ErrFileTooLarge if it has more than
	// maxBytes.
	Download(ctx context.Context, fileID string, maxBytes int64) ([]byte, error)
}

// Update is one incoming update: a message or a button press.
type Update struct {
	Message  *Message
	Callback *Callback
}

// User is who sent an update.
type User struct {
	ID    int64
	IsBot bool
	// Name is the display name and @username, shown to the admins.
	Name string
}

// File is a photo size or document sent to the bot.
type File struct {
	ID   string
	Size int64
}

// Message is a message to the bot. Only private chats are answered.
type Message struct {
	ChatID  int64
	Private bool
	From    User
	Text    string
	// Photo is the largest size of a photo; Document a file sent as such.
	Photo    *File
	Document *File
}

// Callback is the press of an inline button. Data is whatever the client
// sent: it is parsed and checked, never trusted to authorize anything.
type Callback struct {
	ID   string
	From User
	Data string
}

// Renderer gives the PNG of an employee's published week (a *render.Service).
type Renderer interface {
	EnsureEmployee(ctx context.Context, week time.Time, employeeID int64) (string, error)
	Open(name string) (*os.File, error)
}

// Config are the bot's collaborators.
type Config struct {
	Client  Client
	Store   *store.Store
	Uploads *intake.Service
	Renders Renderer
	// PublicURL builds the links to the review page.
	PublicURL string
	// UserLimit and UploadLimit override the defaults when positive.
	UserLimit, UploadLimit int
	Now                    func() time.Time
	Logger                 *slog.Logger
}

// Bot handles the updates.
type Bot struct {
	client    Client
	st        *store.Store
	uploads   *intake.Service
	renders   Renderer
	publicURL string
	perUser   *limiter
	perAdmin  *limiter
	now       func() time.Time
	logger    *slog.Logger
}

// New builds the bot.
func New(c Config) *Bot {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.UserLimit <= 0 {
		c.UserLimit = DefaultUserLimit
	}
	if c.UploadLimit <= 0 {
		c.UploadLimit = DefaultUploadLimit
	}
	return &Bot{
		client:    c.Client,
		st:        c.Store,
		uploads:   c.Uploads,
		renders:   c.Renders,
		publicURL: strings.TrimRight(c.PublicURL, "/"),
		perUser:   newLimiter(c.UserLimit, time.Minute, c.Now),
		perAdmin:  newLimiter(c.UploadLimit, time.Hour, c.Now),
		now:       c.Now,
		logger:    c.Logger,
	}
}

// Handle answers one update. Messages from bots and from groups or channels
// are ignored, and every user is limited to UserLimit updates per minute.
func (b *Bot) Handle(ctx context.Context, u Update) {
	switch {
	case u.Message != nil:
		m := u.Message
		if m.From.IsBot || !m.Private || m.From.ID <= 0 {
			return
		}
		if ok, warn := b.perUser.allow(m.From.ID); !ok {
			if warn {
				b.send(ctx, m.ChatID, msgSlowDown, nil)
			}
			return
		}
		if m.Photo != nil || m.Document != nil {
			b.image(ctx, m)
			return
		}
		b.command(ctx, m)
	case u.Callback != nil:
		c := u.Callback
		if c.From.IsBot || c.From.ID <= 0 {
			return
		}
		if ok, _ := b.perUser.allow(c.From.ID); !ok {
			b.answer(ctx, c.ID, msgSlowDown)
			return
		}
		b.callback(ctx, c)
	}
}

// send writes to a chat; a failure is only logged (the error never holds
// the token: see apiClient).
func (b *Bot) send(ctx context.Context, chatID int64, text string, keyboard [][]Button) {
	if err := b.client.SendText(ctx, chatID, text, keyboard); err != nil {
		b.logger.WarnContext(ctx, "telegram: send message", "chat_id", chatID, "error", err)
	}
}

func (b *Bot) answer(ctx context.Context, callbackID, text string) {
	if err := b.client.AnswerCallback(ctx, callbackID, text); err != nil {
		b.logger.WarnContext(ctx, "telegram: answer callback", "error", err)
	}
}
