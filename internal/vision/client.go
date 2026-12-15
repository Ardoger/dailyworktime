package vision

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const (
	// DefaultTimeout bounds one Read, the SDK's own retries included.
	DefaultTimeout = 3 * time.Minute
	// MaxImageBytes is the Claude API limit for one image.
	MaxImageBytes = 5 << 20

	maxOutputTokens = 16000
)

// systemPrompt is fixed: the model transcribes, the rules engine interprets.
const systemPrompt = `You transcribe a weekly work schedule table from an image.
Copy every text exactly as it appears: keep accents, punctuation, spacing and letter case.
Do not interpret, correct, complete or invent anything, and ignore cell colors.
A blank cell is an empty string.`

const userPrompt = `Transcribe this schedule.
days: the 7 day headers, left to right.
rows: every row below the header, top to bottom, blank rows included. kind is "zone" for a zone header row,
"employee" for a person and "empty" for a blank row; name is the first column; cells are the 7 day cells.
legend: the labels of the color legend, top to bottom.`

// outputSchema is the JSON schema of the structured output. Counts (7 days,
// 7 cells) are checked in validate: structured outputs do not support
// minItems/maxItems above 1.
var outputSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"days", "rows", "legend"},
	"properties": map[string]any{
		"days": map[string]any{
			"type":        "array",
			"description": "The 7 day column headers, left to right.",
			"items":       map[string]any{"type": "string"},
		},
		"rows": map[string]any{
			"type":        "array",
			"description": "Every table row below the header, top to bottom.",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"kind", "name", "cells"},
				"properties": map[string]any{
					"kind": map[string]any{"type": "string", "enum": []string{KindZone, KindEmployee, KindEmpty}},
					"name": map[string]any{"type": "string", "description": "First column, as written."},
					"cells": map[string]any{
						"type":        "array",
						"description": "The 7 day cells, as written; empty string when blank.",
						"items":       map[string]any{"type": "string"},
					},
				},
			},
		},
		"legend": map[string]any{
			"type":        "array",
			"description": "Color legend labels, top to bottom.",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"label"},
				"properties":           map[string]any{"label": map[string]any{"type": "string"}},
			},
		},
	},
}

// Options configures a Client.
type Options struct {
	// APIKey is ANTHROPIC_API_KEY. It only travels in a request header.
	APIKey string
	// Model is CLAUDE_MODEL.
	Model string
	// Timeout bounds one Read; zero uses DefaultTimeout.
	Timeout time.Duration

	// baseURL points the client at a fake API in tests.
	baseURL string
}

// Client reads schedule images with the Claude Messages API. It never logs:
// errors carry no API key, image data or response body.
type Client struct {
	api     anthropic.Client
	model   string
	timeout time.Duration
}

var _ Reader = (*Client)(nil)

// New builds a Client. Retries beyond the SDK's own belong to River.
func New(o Options) (*Client, error) {
	if o.APIKey == "" {
		return nil, errors.New("vision: ANTHROPIC_API_KEY is required")
	}
	if o.Model == "" {
		return nil, errors.New("vision: CLAUDE_MODEL is required")
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	opts := []option.RequestOption{option.WithAPIKey(o.APIKey)}
	if o.baseURL != "" {
		opts = append(opts, option.WithBaseURL(o.baseURL))
	}
	return &Client{api: anthropic.NewClient(opts...), model: o.Model, timeout: o.Timeout}, nil
}

// Read sends the whole image to Claude and returns its validated
// transcription.
func (c *Client) Read(ctx context.Context, img []byte) (*Result, error) {
	mediaType, err := imageMediaType(img)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	msg, err := c.api.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     anthropic.Model(c.model),
		MaxTokens: maxOutputTokens,
		System:    []anthropic.TextBlockParam{{Text: systemPrompt}},
		Messages: []anthropic.MessageParam{anthropic.NewUserMessage(
			anthropic.NewImageBlockBase64(mediaType, base64.StdEncoding.EncodeToString(img)),
			anthropic.NewTextBlock(userPrompt),
		)},
		OutputConfig: anthropic.OutputConfigParam{
			Format: anthropic.JSONOutputFormatParam{Schema: outputSchema},
		},
	})
	if err != nil {
		return nil, requestError(ctx, err)
	}

	switch msg.StopReason {
	case anthropic.StopReasonRefusal:
		return nil, ErrRefused
	case anthropic.StopReasonMaxTokens:
		return nil, fmt.Errorf("%w: output truncated at max_tokens", ErrInvalidOutput)
	}
	var text strings.Builder
	for _, block := range msg.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return decode([]byte(text.String()))
}

// requestError maps an SDK error to a typed one. API errors keep only their
// status: the SDK error holds the request, image included.
func requestError(ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrTimeout
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		return fmt.Errorf("%w: status %d", ErrAPI, apiErr.StatusCode)
	}
	return fmt.Errorf("%w: %v", ErrAPI, err)
}

// imageMediaType sniffs the image type from its content.
func imageMediaType(img []byte) (string, error) {
	if len(img) == 0 {
		return "", fmt.Errorf("%w: empty", ErrImage)
	}
	if len(img) > MaxImageBytes {
		return "", fmt.Errorf("%w: larger than %d bytes", ErrImage, MaxImageBytes)
	}
	switch t := http.DetectContentType(img); t {
	case "image/png", "image/jpeg", "image/webp":
		return t, nil
	default:
		return "", fmt.Errorf("%w: type %s", ErrImage, t)
	}
}
