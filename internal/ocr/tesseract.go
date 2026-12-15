package ocr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// waitDelay is how long a killed run may keep its pipes open.
	waitDelay = 2 * time.Second
	// maxOutput bounds what a run may print; one cell's TSV is a few hundred bytes.
	maxOutput = 1 << 20
	maxStderr = 4 << 10
)

// Confidence policy. Tesseract gives each word a confidence from 0 to 100;
// under minWordConf the reading is doubtful, and so is a schedule cell that
// does not look like PLAN 2.2.
const (
	minWordConf = 75
	// doubtful is the confidence given to a doubtful reading; it is under
	// vision.LowConfidence, so the review flags it.
	doubtful = 0.3
)

// cellChars are the characters of a schedule cell besides the status letters.
const cellChars = "0123456789:-/"

// tsvArgs ask for the TSV output (with word confidences) through variables:
// the "tsv" config file is not in every tessdata folder.
var tsvArgs = []string{"-c", "tessedit_create_tsv=1", "-c", "tessedit_create_txt=0"}

// textArgs read names, zones, days and legend labels: one line of Spanish.
var textArgs = append([]string{"--psm", "7", "--dpi", "300", "-l", "spa"}, tsvArgs...)

// cellArgs read a schedule cell: one line restricted to digits, separators
// and the letters of the configured status codes.
func cellArgs(statuses map[string]bool) []string {
	wl := []rune(cellChars)
	for code := range statuses {
		for _, c := range code {
			// Status codes are letters and digits (schedule.ValidStatusCode);
			// only ASCII goes into the argument.
			// Upper case only: with both cases Tesseract may double a
			// letter ("Vv"); the rules engine ignores the case anyway.
			if c < utf8.RuneSelf && (unicode.IsLetter(c) || unicode.IsDigit(c)) {
				wl = append(wl, unicode.ToUpper(c))
			}
		}
	}
	slices.Sort(wl)
	wl = slices.Compact(wl)
	args := []string{"--psm", "7", "--dpi", "300", "-l", "eng", "-c", "tessedit_char_whitelist=" + string(wl)}
	return append(args, tsvArgs...)
}

// run feeds one PNG to Tesseract on stdin and returns its TSV output. There
// is no shell: the binary gets fixed arguments, and the run is killed when
// the timeout or ctx ends.
func (r *Reader) run(ctx context.Context, png []byte, args []string) ([]byte, error) {
	rctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	argv := append(slices.Clip(r.prefix), "stdin", "stdout")
	argv = append(argv, args...)
	// #nosec G204 -- the binary is TESSERACT_PATH or tesseract from PATH, resolved once at
	// startup; the arguments are constants plus status letters checked to be ASCII letters.
	cmd := exec.CommandContext(rctx, r.path, argv...)
	cmd.Stdin = bytes.NewReader(png)
	stdout := &capped{max: maxOutput}
	stderr := &capped{max: maxStderr}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// One thread per run: the reader already runs several at a time.
	cmd.Env = append(os.Environ(), "OMP_THREAD_LIMIT=1")
	cmd.WaitDelay = waitDelay

	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case rctx.Err() != nil:
		return nil, fmt.Errorf("%w (%s)", ErrTimeout, r.timeout)
	case errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("%w: %v", ErrNotInstalled, err)
	case err != nil:
		return nil, fmt.Errorf("%w: %v: %s", ErrFailed, err, strings.TrimSpace(stderr.buf.String()))
	case stdout.over:
		return nil, fmt.Errorf("%w: output longer than %d bytes", ErrFailed, maxOutput)
	}
	return stdout.buf.Bytes(), nil
}

// capped keeps the first max bytes written and drops the rest.
type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	n := len(p)
	if room := c.max - c.buf.Len(); room < n {
		c.over = true
		p = p[:max(room, 0)]
	}
	c.buf.Write(p)
	return n, nil
}

// word is one word of Tesseract's TSV output.
type word struct {
	text string
	conf float64
}

// parseTSV returns the words (level 5 rows) of a TSV output, in order. The
// columns are level, page_num, block_num, par_num, line_num, word_num, left,
// top, width, height, conf and text.
func parseTSV(out []byte) ([]word, error) {
	if !utf8.Valid(out) {
		return nil, fmt.Errorf("%w: output is not UTF-8", ErrFailed)
	}
	var words []word
	header := false
	for line := range strings.SplitSeq(string(out), "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		header = header || f[0] == "level"
		if len(f) < 12 || f[0] != "5" {
			continue
		}
		conf, err := strconv.ParseFloat(f[10], 64)
		if err != nil {
			return nil, fmt.Errorf("%w: unexpected confidence %q", ErrFailed, f[10])
		}
		text := strings.TrimSpace(strings.Join(f[11:], " "))
		if conf < 0 || text == "" {
			continue
		}
		words = append(words, word{text: text, conf: conf})
	}
	// Plain text instead of TSV would otherwise read as nothing.
	if !header && strings.TrimSpace(string(out)) != "" {
		return nil, fmt.Errorf("%w: output is not TSV", ErrFailed)
	}
	return words, nil
}

// joinWords joins the words with spaces. The confidence, from 0 to 1, is the
// lowest word's, and doubtful at most when that is under minWordConf. No
// words gives "" with confidence 0.
func joinWords(words []word) (string, float64) {
	if len(words) == 0 {
		return "", 0
	}
	texts := make([]string, len(words))
	low := 100.0
	for i, w := range words {
		texts[i] = w.text
		low = min(low, w.conf)
	}
	conf := min(max(low/100, 0), 1)
	if low < minWordConf {
		conf = min(conf, doubtful)
	}
	return strings.Join(texts, " "), conf
}
