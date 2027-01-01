package site

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 25, 17, 0, 0, 0, time.FixedZone("WIB", 7*3600))

func row(id, ts, amount, cur, dir, merchant, cat string) []string {
	return []string{id, ts, amount, cur, dir, merchant, cat, "demo"}
}

func TestPayloadFromRows(t *testing.T) {
	rows := [][]string{
		{"gmail_id", "timestamp", "amount", "currency", "direction", "merchant", "category", "bank"},
		row("a", "2026-12-20T14:36:00+07:00", "2500000", "IDR", "out", "KAI Access", "transport"),
		row("b", "2026-12-19T09:00:00+07:00", "2.5e+06", "idr", "in", "Parent", "income"),
		row("c", "2026-12-18T09:00:00+07:00", "100", "USD", "out", "Elsewhere", "shopping"),
		row("d", "not a time", "100", "IDR", "out", "X", "x"),
		row("e", "2026-12-18T09:00:00+07:00", "-5", "IDR", "out", "X", "x"),
		row("f", "2026-12-18T09:00:00+07:00", "100", "IDR", "sideways", "X", "x"),
		row("g", "2026-12-18T09:00:00+07:00", "12.5", "IDR", "out", "X", "x"),
		{"short", "row"},
		{},
		{""},
	}
	p, st, err := PayloadFromRows(rows, now)
	if err != nil {
		t.Fatal(err)
	}
	if p.Currency != "IDR" || p.Scale != 100 || p.Digits != 0 || p.V != 1 {
		t.Errorf("payload header = %+v", p)
	}
	if p.Generated != "2026-12-25T17:00:00+07:00" {
		t.Errorf("generated = %q", p.Generated)
	}
	if len(p.Tx) != 2 || p.Tx[0].A != 2500000 || p.Tx[1].A != 2500000 || p.Tx[1].D != "in" {
		t.Errorf("tx = %+v", p.Tx)
	}
	if st.Rows != 8 || st.Included != 2 || st.OtherCurrency != 1 || st.BadRows != 5 {
		t.Errorf("stats = %+v", st)
	}
}

func TestDigitsByCurrency(t *testing.T) {
	rows := [][]string{row("a", "2026-12-20T14:36:00+07:00", "1999", "USD", "out", "Shop", "x")}
	p, _, _ := PayloadFromRows(rows, now)
	if p.Currency != "USD" || p.Digits != 2 {
		t.Errorf("got %+v", p)
	}
}

func TestEmptySheetStillBuilds(t *testing.T) {
	p, st, err := PayloadFromRows(nil, now)
	if err != nil || len(p.Tx) != 0 || st.Included != 0 || p.Tx == nil {
		t.Fatalf("p=%+v st=%+v err=%v", p, st, err)
	}
	b, _ := json.Marshal(p)
	if !strings.Contains(string(b), `"tx":[]`) {
		t.Errorf("tx must encode as [] not null: %s", b)
	}
}

type fakeReader struct {
	rows [][]string
	err  error
}

func (f fakeReader) ReadAll(context.Context, string) ([][]string, error) { return f.rows, f.err }

func TestBuildWritesOnlyCiphertext(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dist")
	rd := fakeReader{rows: [][]string{
		{"gmail_id"},
		row("a", "2026-12-20T14:36:00+07:00", "2500000", "IDR", "out", "SecretMerchantName", "transport"),
	}}
	index := []byte("<html>page</html>")
	const pw = "correct horse battery staple"
	st, err := Build(context.Background(), rd, dir, pw, now, index, WithSheetURL("SHEET_ID_123"), WithRepo("me/bukbel-test"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Included != 1 {
		t.Errorf("stats = %+v", st)
	}
	for _, name := range []string{"index.html", "data.enc.json", ".nojekyll", "robots.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("missing %s", name)
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		for _, leak := range []string{"SecretMerchantName", "2500000", "transport", "2026-12-20", "SHEET_ID_123", "me/bukbel-test"} {
			if strings.Contains(string(b), leak) {
				t.Errorf("%s leaks %q", e.Name(), leak)
			}
		}
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "index.html")); string(got) != string(index) {
		t.Error("index.html was altered")
	}

	var env Envelope
	b, _ := os.ReadFile(filepath.Join(dir, "data.enc.json"))
	if err := json.Unmarshal(b, &env); err != nil {
		t.Fatal(err)
	}
	plain, err := Decrypt(env, pw)
	if err != nil {
		t.Fatal(err)
	}
	var p Payload
	if err := json.Unmarshal(plain, &p); err != nil || len(p.Tx) != 1 || p.Tx[0].M != "SecretMerchantName" || p.SheetURL != "https://docs.google.com/spreadsheets/d/SHEET_ID_123/edit" || p.Repo != "me/bukbel-test" {
		t.Errorf("payload = %+v err=%v", p, err)
	}
}

func TestBuildGuards(t *testing.T) {
	ctx := context.Background()
	if _, err := Build(ctx, fakeReader{}, "", "correct horse battery staple", now, nil); err == nil {
		t.Error("empty out dir must be refused")
	}
	if _, err := Build(ctx, fakeReader{}, "/", "correct horse battery staple", now, nil); err == nil {
		t.Error("root out dir must be refused")
	}
	dir := t.TempDir()
	called := false
	rd := readerFunc(func() ([][]string, error) { called = true; return nil, nil })
	if _, err := Build(ctx, rd, dir, "short", now, nil); err == nil {
		t.Error("short passphrase must be refused")
	}
	if called {
		t.Error("a weak passphrase must be rejected before reading the sheet")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Error("nothing may be written on failure")
	}
	if _, err := Build(ctx, fakeReader{err: errors.New("403")}, filepath.Join(dir, "d"), "correct horse battery staple", now, nil); err == nil {
		t.Error("read error must propagate")
	}
}

type readerFunc func() ([][]string, error)

func (f readerFunc) ReadAll(context.Context, string) ([][]string, error) { return f() }

func TestWithRepoIgnoresJunk(t *testing.T) {
	for _, bad := range []string{"", "nope", "a/b/c", "a b/c", "x/y;rm", "../x", "a/b?x=1"} {
		var p Payload
		WithRepo(bad)(&p)
		if p.Repo != "" {
			t.Errorf("WithRepo(%q) kept %q", bad, p.Repo)
		}
	}
	var p Payload
	WithRepo(" me/bukbel.x-1 ")(&p)
	if p.Repo != "me/bukbel.x-1" {
		t.Errorf("repo = %q", p.Repo)
	}
}
