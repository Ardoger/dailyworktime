package intake

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ardoger/dailyworktime/internal/store"
)

var (
	// ErrSKU means the SKU is not 1 to 32 digits.
	ErrSKU = errors.New("invalid sku")
	// ErrPrice means the price is not a decimal from 0 to 9999999999.99 with
	// at most 2 decimals.
	ErrPrice = errors.New("invalid price")
	// ErrSKUText means a product text is over 200 characters or has
	// control characters.
	ErrSKUText = errors.New("invalid sku text")
	// ErrSKUAuthor means the author is missing, deleted or inactive.
	ErrSKUAuthor = errors.New("sku author not found or inactive")
)

// maxSKUText is the longest description or title of a product, in characters.
const maxSKUText = 200

// adminSavedBy signs the entries of the admins: they have no display name and
// their e-mail, which is their login, is not for every employee to see.
const adminSavedBy = "Administrador"

// skuInsertTimeout bounds the insert, which a caller that hangs up does not cancel.
const skuInsertTimeout = 15 * time.Second

var (
	skuRe = regexp.MustCompile(`^[0-9]{1,32}$`)
	// priceRe is what fits in numeric(12,2).
	priceRe = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,2})?$`)
)

// ValidSKU reports whether s is a SKU: 1 to 32 digits.
func ValidSKU(s string) bool { return skuRe.MatchString(s) }

// ValidPrice reports whether s is a price: a decimal with a point, from 0 to
// 9999999999.99 and with at most 2 decimals.
func ValidPrice(s string) bool { return priceRe.MatchString(s) }

// CleanSKUText trims a product text and collapses its runs of spaces. It
// returns ErrSKUText when the result is too long or the text, apart from its
// ends, has control characters.
func CleanSKUText(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
		return "", ErrSKUText
	}
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxSKUText {
		return "", ErrSKUText
	}
	return s, nil
}

// skuStore is the slice of *store.Store the service needs.
type skuStore interface {
	Employee(ctx context.Context, id int64) (store.Employee, error)
	CreateSKUEntry(ctx context.Context, adminID *int64, e store.SKUEntry) (store.SKUEntry, error)
}

// SKUService records product captures. The web and the Telegram bot register
// through it, so both apply the same checks.
type SKUService struct {
	st     skuStore
	root   *os.Root
	now    func() time.Time
	logger *slog.Logger
}

// NewSKUs builds the service; root is STORAGE_DIR and now nil uses time.Now.
func NewSKUs(st skuStore, root *os.Root, now func() time.Time, logger *slog.Logger) *SKUService {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &SKUService{st: st, root: root, now: now, logger: logger}
}

// SKUAuthor is who saves an entry: exactly one of the two, taken by the caller
// from a verified identity (the session or the Telegram link), never from
// what the client sent.
type SKUAuthor struct {
	EmployeeID, AdminID *int64
}

// SKUCapture is what the author sends.
type SKUCapture struct {
	SKU   string
	Price string // decimal with a point, as typed: it never becomes a float
	Photo []byte
	// Description is the product's; empty keeps the one it has.
	Description string
}

// Register validates the capture, saves its optimized photo and inserts the
// entry; if the insert fails the photo is removed. The errors callers answer
// are ErrSKU, ErrPrice, ErrSKUText, ErrSKUAuthor, ErrTooLarge, ErrType and
// ErrDimensions.
func (s *SKUService) Register(ctx context.Context, by SKUAuthor, c SKUCapture) (store.SKUEntry, error) {
	if !ValidSKU(c.SKU) {
		return store.SKUEntry{}, ErrSKU
	}
	if !ValidPrice(c.Price) {
		return store.SKUEntry{}, ErrPrice
	}
	description, err := CleanSKUText(c.Description)
	if err != nil {
		return store.SKUEntry{}, err
	}
	savedBy, err := s.authorName(ctx, by)
	if err != nil {
		return store.SKUEntry{}, err
	}
	path, err := SaveSKUPhoto(s.root, c.Photo)
	if err != nil {
		return store.SKUEntry{}, err
	}
	// A client that hangs up must not cancel the insert halfway: the row could
	// be committed after its photo was removed.
	insertCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), skuInsertTimeout)
	defer cancel()
	e, err := s.st.CreateSKUEntry(insertCtx, by.AdminID, store.SKUEntry{
		SKU: c.SKU, Price: c.Price, PhotoPath: path, EmployeeID: by.EmployeeID, SavedBy: savedBy, CreatedAt: s.now(),
		Description: description,
	})
	if err != nil {
		if rerr := s.root.Remove(filepath.FromSlash(path)); rerr != nil {
			s.logger.WarnContext(ctx, "remove orphan sku photo", "path", path, "error", rerr)
		}
		return store.SKUEntry{}, err
	}
	return e, nil
}

func (s *SKUService) authorName(ctx context.Context, by SKUAuthor) (string, error) {
	if (by.EmployeeID == nil) == (by.AdminID == nil) {
		return "", ErrSKUAuthor
	}
	if by.AdminID != nil {
		return adminSavedBy, nil
	}
	e, err := s.st.Employee(ctx, *by.EmployeeID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !e.Active) {
		return "", ErrSKUAuthor
	}
	return e.DisplayName, err
}
