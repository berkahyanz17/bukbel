package pipeline

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"bukbel/internal/category"
	"bukbel/internal/model"
	"bukbel/internal/sheets"
)

var manualNow = time.Date(2027, 1, 1, 9, 0, 0, 0, wib)

func TestParseManualDate(t *testing.T) {
	ok := map[string]string{
		"2026-12-28":           "2026-12-28T12:00:00+07:00",
		"2026-12-28 14:30":     "2026-12-28T14:30:00+07:00",
		"28/12/2026":           "2026-12-28T12:00:00+07:00",
		"2/1/2026":             "2026-01-02T12:00:00+07:00",
		"28-12-2026 09:05":     "2026-12-28T09:05:00+07:00",
		"2026-12-28T14:30:00Z": "2026-12-28T21:30:00+07:00",
		"46384":                "2026-12-28T12:00:00+07:00", // Sheets serial for 2026-12-28
		"46384.5":              "2026-12-28T12:00:00+07:00",
		"46384.75":             "2026-12-28T18:00:00+07:00",
		"":                     "2027-01-01T09:00:00+07:00", // blank means now
	}
	for in, want := range ok {
		got, err := parseManualDate(in, wib, manualNow)
		if err != nil || got.Format(time.RFC3339) != want {
			t.Errorf("parseManualDate(%q) = %v, %v; want %s", in, got, err, want)
		}
	}
	for _, bad := range []string{"yesterday", "2026-13-40", "12", "31/31/2026", "1999-01-01", "2027-06-01", "99999"} {
		if _, err := parseManualDate(bad, wib, manualNow); err == nil {
			t.Errorf("parseManualDate(%q) accepted", bad)
		}
	}
}

func TestParseManualAmount(t *testing.T) {
	ok := map[string]int64{
		"50000": 5000000, "50000.5": 5000050, "1500000": 150000000,
		"1.500.000": 150000000, "Rp 50.000": 5000000, "Rp50.000,50": 5000050,
		"rp. 2.000.000": 200000000, "1.5e+06": 150000000,
	}
	for in, want := range ok {
		if got, err := parseManualAmount(in); err != nil || got != want {
			t.Errorf("parseManualAmount(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "0", "-5000", "1,5,5", "1e400"} {
		if _, err := parseManualAmount(bad); err == nil {
			t.Errorf("parseManualAmount(%q) accepted", bad)
		}
	}
}

func TestParseManualType(t *testing.T) {
	for in, want := range map[string]model.Direction{"": model.Out, "OUT": model.Out, "keluar": model.Out, "in": model.In, " Income ": model.In, "masuk": model.In, "+": model.In} {
		if got, err := parseManualType(in); err != nil || got != want {
			t.Errorf("type %q = %v, %v", in, got, err)
		}
	}
	if _, err := parseManualType("incom"); err == nil {
		t.Error("typo accepted")
	}
}

func manualPipe(t *testing.T, s *editStore) *Pipeline {
	t.Helper()
	p := newEditPipe(t, s)
	cats, err := category.New([]category.Rule{{Match: "tarik tunai", Category: "cash"}})
	if err != nil {
		t.Fatal(err)
	}
	p.Cats = cats
	return p
}

func TestManualRowsAreImportedAndMarked(t *testing.T) {
	s := &editStore{rows: map[string][][]string{
		sheets.TabManual: {
			{"date", "amount", "type", "note", "category", "status", "id"},
			{"2026-12-25", "3500000", "in", "Gaji freelance", "", "", ""},
			{"46384", "200000", "", "Tarik tunai ATM", "", "", ""},
			{"2026-12-26", "abc", "", "bad amount", "", "", ""},
			{"2026-12-20", "10000", "", "old", "", "ok", "manual-9-deadbeef"}, // already imported
			{"", "", "", "", "", "", ""},                                      // blank
			{"2026-12-27", "75000", "out", "Kado", "gift", "", ""},
		},
		sheets.TabTransactions: {{"gmail_id", "timestamp", "amount", "currency", "direction", "merchant", "category", "bank"}},
	}}
	s.tabs = map[string][][]any{sheets.TabTransactions: {{"gmail_id"}}}
	p := manualPipe(t, s)
	res, err := p.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Manual != 3 {
		t.Fatalf("manual = %d", res.Manual)
	}
	rows := s.tabs[sheets.TabTransactions][1:] // after the existing header row
	if len(rows) != 3 {
		t.Fatalf("appended %d rows: %v", len(rows), rows)
	}
	want := []struct {
		merchant, cat, dir string
		amount             int64
	}{
		{"Gaji freelance", "income", "in", 350000000},
		{"Tarik tunai ATM", "cash", "out", 20000000},
		{"Kado", "gift", "out", 7500000},
	}
	for i, w := range want {
		r := rows[i]
		if r[5] != w.merchant || r[6] != w.cat || r[4] != w.dir || r[2] != w.amount || r[7] != "manual" || r[3] != "IDR" {
			t.Errorf("row %d = %v, want %+v", i, r, w)
		}
		if id, _ := r[0].(string); !strings.HasPrefix(id, "manual-") {
			t.Errorf("row %d id = %v", i, r[0])
		}
	}
	marks := map[string]string{}
	for _, m := range s.marks {
		marks[m.Cell] = m.Value
	}
	if marks["F2"] != "ok" || !strings.HasPrefix(marks["G2"], "manual-2-") || marks["F3"] != "ok" || !strings.HasPrefix(marks["G7"], "manual-7-") {
		t.Errorf("marks = %v", marks)
	}
	if !strings.HasPrefix(marks["F4"], "error: amount") || marks["G4"] != "" {
		t.Errorf("bad row marks = %v", marks)
	}
	if _, touched := marks["F5"]; touched {
		t.Error("imported row was touched")
	}
}

func TestManualIsIdempotentAndRetriesErrorsQuietly(t *testing.T) {
	// a crash after writing transactions but before the marks: the id is in
	// transactions, so the row is only marked, never added twice
	first := &editStore{rows: map[string][][]string{
		sheets.TabManual:       {{"date", "amount"}, {"2026-12-25", "1000", "in", "Gaji"}},
		sheets.TabTransactions: {{"gmail_id"}},
	}}
	first.tabs = map[string][][]any{sheets.TabTransactions: {{"gmail_id"}}}
	if _, err := manualPipe(t, first).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	id := ""
	for _, m := range first.marks {
		if m.Cell == "G2" {
			id = m.Value
		}
	}
	if id == "" {
		t.Fatal("no id written")
	}
	s := &editStore{rows: map[string][][]string{
		sheets.TabManual:       {{"date", "amount"}, {"2026-12-25", "1000", "in", "Gaji"}, {"2026-12-26", "oops", "", "x", "", "error: amount \"oops\" is not a number"}},
		sheets.TabTransactions: {{"gmail_id"}},
	}}
	s.tabs = map[string][][]any{sheets.TabTransactions: {{"gmail_id"}, {id}}}
	res, err := manualPipe(t, s).Run(context.Background())
	if err != nil || res.Manual != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	for _, m := range s.marks {
		if m.Cell == "F3" {
			t.Errorf("unchanged error text was rewritten: %+v", m)
		}
	}
	if len(s.tabs[sheets.TabTransactions]) != 2 {
		t.Errorf("duplicate appended: %v", s.tabs[sheets.TabTransactions])
	}
}

func TestManualMissingTabAndDryRun(t *testing.T) {
	s := &editStore{readErr: map[string]error{sheets.TabManual: context.DeadlineExceeded}, rows: map[string][][]string{}}
	if res, err := manualPipe(t, s).Run(context.Background()); err != nil || res.Manual != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	d := &editStore{rows: map[string][][]string{sheets.TabManual: {{"date"}, {"2026-12-25", "5000", "in", "Gaji"}}}}
	p := manualPipe(t, d)
	var out bytes.Buffer
	p.DryRun, p.Out = true, &out
	res, err := p.Run(context.Background())
	if err != nil || res.Manual != 1 || len(d.marks) != 0 || d.appends != 0 {
		t.Fatalf("res=%+v err=%v marks=%v appends=%d", res, err, d.marks, d.appends)
	}
	if !strings.Contains(out.String(), "MANUAL  row 2") {
		t.Errorf("report = %q", out.String())
	}
}
