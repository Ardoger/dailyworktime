package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
)

var keyRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// utf8BOM is what Windows editors may put at the start of the file.
const utf8BOM = "\xef\xbb\xbf"

// LoadDotEnv sets the variables of the file at path that are not already in
// the environment, so real variables (Docker, the shell) always win. A
// missing file is not an error.
func LoadDotEnv(path string) error {
	f, err := os.Open(path) // #nosec G304 -- the path is fixed by the caller, not user input
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	vars, err := ParseDotEnv(f)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, kv := range vars {
		if _, set := os.LookupEnv(kv[0]); set {
			continue
		}
		if err := os.Setenv(kv[0], kv[1]); err != nil {
			return fmt.Errorf("set %s: %w", kv[0], err)
		}
	}
	return nil
}

// ParseDotEnv reads KEY=VALUE lines in order. Blank lines and lines starting
// with # are skipped, an optional "export " prefix is allowed and a value
// wrapped in matching single or double quotes loses them. There is no
// variable expansion nor escape handling. Errors name the line, never its
// content, which may hold a secret.
func ParseDotEnv(r io.Reader) ([][2]string, error) {
	var out [][2]string
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if n == 1 {
			line = strings.TrimPrefix(line, utf8BOM)
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || !keyRE.MatchString(key) {
			return nil, fmt.Errorf("line %d: expected KEY=VALUE", n)
		}
		out = append(out, [2]string{key, parseValue(value)})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	return out, nil
}

// parseValue unquotes a quoted value (a trailing comment after the closing
// quote is ignored) and, for an unquoted one, drops an inline comment: a "#"
// preceded by whitespace. A "#" glued to the value (a#b) stays part of it.
func parseValue(raw string) string {
	value := strings.TrimSpace(raw)
	if value != "" && (value[0] == '"' || value[0] == '\'') {
		if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
			rest := strings.TrimSpace(value[end+2:])
			if rest == "" || strings.HasPrefix(rest, "#") {
				return value[1 : end+1]
			}
		}
		return value
	}
	for i := 0; i < len(value); i++ {
		if value[i] == '#' && (i == 0 || value[i-1] == ' ' || value[i-1] == '\t') {
			return strings.TrimSpace(value[:i])
		}
	}
	return value
}
