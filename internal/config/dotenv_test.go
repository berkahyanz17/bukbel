package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")
	body := "\ufeff# comment\n\nSHEET_ID = abc\nexport GMAIL_LABEL='my label'\nGOOGLE_SA_KEY_FILE=\"C:\\Users\\A B\\key.json\"\nTZ=UTC\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	lookup := func(k string) (string, bool) { v, ok := map[string]string{"TZ": "Asia/Jakarta"}[k]; return v, ok }
	set := func(k, v string) error { got[k] = v; return nil }
	if err := LoadDotEnv(p, lookup, set); err != nil {
		t.Fatal(err)
	}
	if got["SHEET_ID"] != "abc" || got["GMAIL_LABEL"] != "my label" {
		t.Errorf("got %v", got)
	}
	if got["GOOGLE_SA_KEY_FILE"] != `C:\Users\A B\key.json` {
		t.Errorf("path = %q", got["GOOGLE_SA_KEY_FILE"])
	}
	if _, ok := got["TZ"]; ok {
		t.Error("existing env var must win over .env")
	}
}

func TestLoadDotEnvMissingAndBad(t *testing.T) {
	set := func(k, v string) error { return nil }
	lookup := func(string) (string, bool) { return "", false }
	if err := LoadDotEnv(filepath.Join(t.TempDir(), "nope"), lookup, set); err != nil {
		t.Fatalf("missing file: %v", err)
	}
	p := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(p, []byte("this is a secret without equals\n"), 0o600)
	err := LoadDotEnv(p, lookup, set)
	if err == nil || contains(err.Error(), "secret") {
		t.Fatalf("want error without echoing the line, got %v", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestResolveKeyFile(t *testing.T) {
	read := func(string) ([]byte, error) { return []byte(`{"k":1}`), nil }
	c := Config{ServiceAccountKeyFile: "x"}
	if err := c.ResolveKeyFile(read); err != nil || c.ServiceAccountKey != `{"k":1}` {
		t.Fatalf("%v %q", err, c.ServiceAccountKey)
	}
	c = Config{ServiceAccountKey: "inline", ServiceAccountKeyFile: "x"}
	c.ResolveKeyFile(read)
	if c.ServiceAccountKey != "inline" {
		t.Error("inline JSON must win")
	}
}
