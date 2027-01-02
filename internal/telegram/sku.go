package telegram

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Ardoger/dailyworktime/internal/intake"
)

const (
	// albumWait is how long a schedule image of an album waits for its
	// siblings: Telegram sends each one as its own update, possibly handled at
	// the same time, and puts the caption in only one of them.
	albumWait = 2 * time.Second
	// albumTTL is how long an album is remembered.
	albumTTL = time.Hour
)

// skuPhoto registers the photo and caption of m as a product capture. The
// caller has already verified that by is who sent it.
func (b *Bot) skuPhoto(ctx context.Context, m *Message, by intake.SKUAuthor) {
	kind, sku, price := parseCaption(m.Caption)
	if kind != captionSKU {
		text := msgSKUFormat
		if kind == captionBadSKU {
			text = msgSKUBadCaption + msgSKUFormat
			if by.AdminID != nil {
				text += msgSKUNotSchedule
			}
		}
		b.send(ctx, m.ChatID, text, nil)
		return
	}
	if b.skus == nil {
		b.internal(ctx, m.ChatID, "skus", errors.New("skus are not configured"))
		return
	}
	data, ok := b.fetch(ctx, m, b.perSKU, msgSKULimit, "")
	if !ok {
		return
	}
	e, err := b.skus.Register(ctx, by, intake.SKUCapture{SKU: sku, Price: price, Photo: data})
	switch {
	case err == nil:
		b.logger.InfoContext(ctx, "telegram: sku entry saved", "entry_id", e.ID)
		b.send(ctx, m.ChatID, fmt.Sprintf(msgSKUDone, e.SKU, e.Price, e.SavedBy), nil)
	case errors.Is(err, intake.ErrSKUAuthor): // deactivated during the download
		b.send(ctx, m.ChatID, msgNotLinked, nil)
	case errors.Is(err, intake.ErrType):
		b.send(ctx, m.ChatID, msgUploadType, nil)
	case errors.Is(err, intake.ErrDimensions):
		b.send(ctx, m.ChatID, msgSKUDims, nil)
	case errors.Is(err, intake.ErrTooLarge):
		b.send(ctx, m.ChatID, msgUploadTooLarge, nil)
	default:
		b.internal(ctx, m.ChatID, "register sku", err)
	}
}

// albums remembers the albums with a product caption, valid or not: their
// other photos arrive without it and must not be taken as schedules.
type albums struct {
	mu   sync.Mutex
	now  func() time.Time
	wait time.Duration
	seen map[string]time.Time
}

func newAlbums(now func() time.Time) *albums {
	return &albums{now: now, wait: albumWait, seen: map[string]time.Time{}}
}

// note records the album of m if its caption is a product's.
func (a *albums) note(m *Message) {
	if m.AlbumID == "" {
		return
	}
	if kind, _, _ := parseCaption(m.Caption); kind == captionOther {
		return
	}
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, at := range a.seen {
		if now.Sub(at) >= albumTTL {
			delete(a.seen, id)
		}
	}
	a.seen[m.AlbumID] = now
}

// ofProduct reports whether m belongs to an album with a product caption,
// giving its siblings a moment to arrive.
func (a *albums) ofProduct(ctx context.Context, m *Message) bool {
	if m.AlbumID == "" {
		return false
	}
	if a.has(m.AlbumID) {
		return true
	}
	select {
	case <-ctx.Done():
	case <-time.After(a.wait):
	}
	return a.has(m.AlbumID)
}

func (a *albums) has(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.seen[id]
	return ok
}
