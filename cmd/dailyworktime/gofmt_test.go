package main

import (
	"bytes"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestSourcesAreGofmtFormatted mirrors the gofmt step of the CI, so the
// local suite catches unformatted Go files too.
func TestSourcesAreGofmtFormatted(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			// Like the go tool: dot and underscore directories (the local
			// _ref copy) are not part of the module; node_modules is npm's.
			if path != root && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		src, err := os.ReadFile(path) // #nosec G304 -- walks the repository's own sources
		if err != nil {
			return err
		}
		// A Windows checkout may turn LF into CRLF; the repository has LF.
		src = bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
		out, err := format.Source(src)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		if !bytes.Equal(src, out) {
			t.Errorf("%s is not gofmt-formatted; it should read:\n%s", path, firstDiff(src, out))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// firstDiff shows the differing lines (up to the first line gofmt adds or
// removes) and what gofmt wants there.
func firstDiff(got, want []byte) string {
	g := strings.Split(string(got), "\n")
	w := strings.Split(string(want), "\n")
	var b strings.Builder
	for i := range min(len(g), len(w)) {
		if g[i] != w[i] {
			b.WriteString("line " + strconv.Itoa(i+1) + "\n  have: " + strings.ReplaceAll(g[i], "\t", "→") +
				"\n  want: " + strings.ReplaceAll(w[i], "\t", "→") + "\n")
		}
	}
	if len(g) != len(w) {
		b.WriteString("(line count differs)")
	}
	return b.String()
}
