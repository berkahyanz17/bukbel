package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// LoadDotEnv reads KEY=VALUE lines from path and calls setenv for each key
// that lookup reports as unset, so real environment variables always win.
// A missing file is not an error. Supported: blank lines, # comments, an
// optional "export " prefix, and one pair of matching single or double
// quotes around the value. No escapes or variable expansion: backslashes
// (Windows paths) stay as written.
func LoadDotEnv(path string, lookup func(string) (string, bool), setenv func(k, v string) error) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if n == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" || strings.ContainsAny(k, " \t") {
			// Never echo the line: it may hold a secret.
			return fmt.Errorf("%s line %d: expected KEY=VALUE", path, n)
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		if _, set := lookup(k); set {
			continue
		}
		if err := setenv(k, v); err != nil {
			return err
		}
	}
	return sc.Err()
}

// ResolveKeyFile fills ServiceAccountKey from the file named by
// GOOGLE_SA_KEY_FILE when GOOGLE_SA_KEY_JSON is empty.
func (c *Config) ResolveKeyFile(readFile func(string) ([]byte, error)) error {
	if strings.TrimSpace(c.ServiceAccountKey) != "" || c.ServiceAccountKeyFile == "" {
		return nil
	}
	b, err := readFile(c.ServiceAccountKeyFile)
	if err != nil {
		return fmt.Errorf("read GOOGLE_SA_KEY_FILE: %w", err)
	}
	c.ServiceAccountKey = string(b)
	return nil
}
