package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Ardoger/dailyworktime/internal/config"
	"github.com/Ardoger/dailyworktime/internal/extract"
	"github.com/Ardoger/dailyworktime/internal/schedule"
)

// maxExtractFile bounds the image read by the extract subcommand.
const maxExtractFile = 50 << 20

// runExtract prints, as JSON, the grid detected in a local image with the
// default rules: a manual check of the extractor without the database.
func runExtract(ctx context.Context, _ config.Config, args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: dailyworktime extract IMAGE")
	}
	f, err := os.Open(filepath.Clean(args[0])) // #nosec G304 G703 -- the operator names a local image on the command line
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxExtractFile+1))
	if err != nil {
		return err
	}
	if len(data) > maxExtractFile {
		return fmt.Errorf("%s is larger than %d MB", args[0], maxExtractFile>>20)
	}
	img, err := extract.Decode(data)
	if err != nil {
		return err
	}
	grid, err := extract.GridExtractor{}.Extract(ctx, img, schedule.DefaultRules())
	if err != nil {
		return err
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(grid)
}
