package main

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/Ardoger/dailyworktime/internal/config"
	"github.com/Ardoger/dailyworktime/internal/ocr"
	"github.com/Ardoger/dailyworktime/internal/vision"
)

func TestTextReaderSelection(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-tesseract")

	// OCR by default; a missing Tesseract does not stop the server.
	r, err := textReader(t.Context(), config.Config{TextReader: config.TextReaderOCR, TesseractPath: missing})
	o, ok := r.(*ocr.Reader)
	if err != nil || !ok || !errors.Is(o.Err(), ocr.ErrNotInstalled) {
		t.Errorf("ocr: %T, %v", r, err)
	}

	// Claude needs a key; without one the OCR reads.
	r, err = textReader(t.Context(), config.Config{TextReader: config.TextReaderClaude, TesseractPath: missing})
	if _, ok := r.(*ocr.Reader); err != nil || !ok {
		t.Errorf("claude without key: %T, %v", r, err)
	}
	key := "test-" + "placeholder"
	r, err = textReader(t.Context(), config.Config{TextReader: config.TextReaderClaude, AnthropicAPIKey: key, ClaudeModel: config.DefaultClaudeModel})
	if _, ok := r.(*vision.Client); err != nil || !ok {
		t.Errorf("claude: %T, %v", r, err)
	}
}
