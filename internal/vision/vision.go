// Package vision reads the text of the weekly schedule image with Claude.
// It only transcribes: cell texts come back exactly as they look, and the
// rules engine interprets them later.
package vision

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

// Row kinds of the transcription.
const (
	KindZone     = "zone"
	KindEmployee = "employee"
	KindEmpty    = "empty"
)

// DaysPerWeek is the number of day columns of the table.
const DaysPerWeek = 7

// Bounds of a valid transcription, well above any real schedule.
const (
	maxRows        = 300
	maxLegendItems = 50
	maxTextRunes   = 200
)

// Errors of Read. The job decides from them: ErrRefused and ErrInvalidOutput
// leave the upload for review, the others are worth a retry.
var (
	// ErrRefused means Claude stopped with stop_reason "refusal".
	ErrRefused = errors.New("vision: claude refused to transcribe the image")

	// ErrInvalidOutput means the response does not match the schema (bad
	// JSON, wrong shape or truncated at max_tokens).
	ErrInvalidOutput = errors.New("vision: response does not match the schema")

	// ErrTimeout means the call did not finish within the client timeout.
	ErrTimeout = errors.New("vision: request timed out")

	// ErrAPI means the request failed (HTTP status or transport error).
	ErrAPI = errors.New("vision: claude request failed")

	// ErrImage means the image cannot be sent (type or size).
	ErrImage = errors.New("vision: unsupported image")

	// ErrUnavailable means the text reader cannot run on this server (for
	// the OCR reader: Tesseract is missing or fails).
	ErrUnavailable = errors.New("vision: text reader unavailable")
)

// NeedsReview reports whether err means a person has to look at the upload
// instead of retrying the call.
func NeedsReview(err error) bool {
	return errors.Is(err, ErrRefused) || errors.Is(err, ErrInvalidOutput) || errors.Is(err, ErrImage) ||
		errors.Is(err, ErrUnavailable)
}

// Reader transcribes a schedule image. Client (Claude) and ocr.Reader
// implement it; tests inject a fake.
type Reader interface {
	Read(ctx context.Context, img []byte) (*Result, error)
}

// Result is the transcription of one schedule image.
type Result struct {
	// Days are the 7 day headers, left to right.
	Days []string `json:"days"`
	// Rows are the table rows below the header, top to bottom.
	Rows []Row `json:"rows"`
	// Legend lists the color legend labels, top to bottom.
	Legend []LegendItem `json:"legend"`
	// DayConfidence holds how sure a reader that measures it (OCR) is of
	// each day header, from 0 to 1; nil when not measured (Claude).
	DayConfidence []float64 `json:"-"`
}

// Row is one table row: a zone header, an employee or a blank row.
type Row struct {
	Kind  string   `json:"kind"`
	Name  string   `json:"name"`
	Cells []string `json:"cells"`
	// NameConfidence and CellConfidence (one per cell) say how sure a reader
	// that measures it (OCR) is of the text, from 0 to 1; nil when not
	// measured (Claude). Under LowConfidence the review flags it.
	NameConfidence *float64  `json:"-"`
	CellConfidence []float64 `json:"-"`
}

// LegendItem is one label of the color legend.
type LegendItem struct {
	Label string `json:"label"`
	// Confidence is as in Row; nil when not measured.
	Confidence *float64 `json:"-"`
}

// LowConfidence is the text confidence under which what a reader read is
// doubtful and the review flags it.
const LowConfidence = 0.5

// decode parses the model output strictly and validates it.
func decode(data []byte) (*Result, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r Result
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing data after the JSON object", ErrInvalidOutput)
	}
	if err := r.validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	return &r, nil
}

// validate checks what the JSON schema sent to the API cannot express.
func (r *Result) validate() error {
	if len(r.Days) != DaysPerWeek {
		return fmt.Errorf("days has %d items, want %d", len(r.Days), DaysPerWeek)
	}
	for i, d := range r.Days {
		if d == "" {
			return fmt.Errorf("days[%d] is empty", i)
		}
		if err := checkText(d); err != nil {
			return fmt.Errorf("days[%d]: %w", i, err)
		}
	}
	if len(r.Rows) == 0 || len(r.Rows) > maxRows {
		return fmt.Errorf("rows has %d items, want 1 to %d", len(r.Rows), maxRows)
	}
	for i, row := range r.Rows {
		if err := row.validate(); err != nil {
			return fmt.Errorf("rows[%d]: %w", i, err)
		}
	}
	if len(r.Legend) > maxLegendItems {
		return fmt.Errorf("legend has %d items, want at most %d", len(r.Legend), maxLegendItems)
	}
	for i, l := range r.Legend {
		if l.Label == "" {
			return fmt.Errorf("legend[%d] has an empty label", i)
		}
		if err := checkText(l.Label); err != nil {
			return fmt.Errorf("legend[%d]: %w", i, err)
		}
	}
	return nil
}

func (row Row) validate() error {
	if len(row.Cells) != DaysPerWeek {
		return fmt.Errorf("cells has %d items, want %d", len(row.Cells), DaysPerWeek)
	}
	if err := checkText(row.Name); err != nil {
		return fmt.Errorf("name: %w", err)
	}
	for i, c := range row.Cells {
		if err := checkText(c); err != nil {
			return fmt.Errorf("cells[%d]: %w", i, err)
		}
	}
	switch row.Kind {
	case KindZone, KindEmployee:
		if row.Name == "" {
			return fmt.Errorf("%s row without a name", row.Kind)
		}
	case KindEmpty:
		if row.Name != "" {
			return errors.New("empty row with a name")
		}
		for _, c := range row.Cells {
			if c != "" {
				return errors.New("empty row with cell text")
			}
		}
	default:
		return fmt.Errorf("unknown kind %q", row.Kind)
	}
	return nil
}

func checkText(s string) error {
	if !utf8.ValidString(s) {
		return errors.New("invalid UTF-8")
	}
	if utf8.RuneCountInString(s) > maxTextRunes {
		return fmt.Errorf("text longer than %d characters", maxTextRunes)
	}
	return nil
}
