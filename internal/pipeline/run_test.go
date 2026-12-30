package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"bukbel/internal/category"
	"bukbel/internal/gmail"
	"bukbel/internal/parser"
	"bukbel/internal/sheets"
)

var wib = time.FixedZone("WIB", 7*3600)

type fakeMail struct {
	order    []string // newest first
	msgs     map[string]*gmail.Message
	failGet  map[string]bool
	getCalls []string
	query    string
}

func (f *fakeMail) ListIDs(_ context.Context, q string, limit int) ([]string, error) {
	f.query = q
	if len(f.order) > limit {
		return f.order[:limit], nil
	}
	return f.order, nil
}

func (f *fakeMail) Get(_ context.Context, id string) (*gmail.Message, error) {
	f.getCalls = append(f.getCalls, id)
	if f.failGet[id] {
		return nil, errors.New("boom")
	}
	return f.msgs[id], nil
}

type fakeStore struct {
	tabs    map[string][][]any
	appends int
}

func (s *fakeStore) ReadColumn(_ context.Context, tab, _ string) ([]string, error) {
	var out []string
	for _, r := range s.tabs[tab] {
		out = append(out, fmt.Sprint(r[0]))
	}
	return out, nil
}

func (s *fakeStore) Append(_ context.Context, tab string, rows [][]any) error {
	if s.tabs == nil {
		s.tabs = map[string][][]any{}
	}
	s.tabs[tab] = append(s.tabs[tab], rows...)
	s.appends++
	return nil
}

func msg(id, from string, auth bool, received time.Time, text string) *gmail.Message {
	return &gmail.Message{ID: id, From: from, FromAddr: from, Subject: "s-" + id, Received: received,
		Text: text, DKIMPass: auth, DMARCPass: auth}
}

func pay(date, amount, merchant string) string {
	return fmt.Sprintf("Payment successful\nDate: %s\nAmount: IDR %s\nMerchant: %s\n", date, amount, merchant)
}

func newPipe(t *testing.T, m *fakeMail, s *fakeStore) *Pipeline {
	t.Helper()
	reg, err := parser.NewRegistry(parser.Demo{})
	if err != nil {
		t.Fatal(err)
	}
	cats, err := category.Load(strings.NewReader(`[{"match":"kai","category":"transport"}]`))
	if err != nil {
		t.Fatal(err)
	}
	return &Pipeline{Mail: m, Store: s, Parsers: reg, Cats: cats, Label: "bukbel", Lookback: 30, Loc: wib}
}

func day(d int) time.Time { return time.Date(2026, 12, d, 12, 0, 0, 0, time.UTC) }

func TestHappyPathOrderCategoriesAndHeaders(t *testing.T) {
	m := &fakeMail{
		order: []string{"c", "b", "a"}, // newest first
		msgs: map[string]*gmail.Message{
			"a": msg("a", parser.DemoSender, true, day(18), pay("18 Dec 2026 09:00", "25,000.00", "KAI Access")),
			"b": msg("b", parser.DemoSender, true, day(19), "Transfer received\nAmount: IDR 3,500,000.00\nFrom: Parent\n"),
			"c": msg("c", parser.DemoSender, true, day(20), pay("20 Dec 2026 14:36", "99,000.00", "Mystery Shop")),
		},
	}
	s := &fakeStore{}
	res, err := newPipe(t, m, s).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 3 || res.Processed != 3 || res.Listed != 3 {
		t.Errorf("res = %+v", res)
	}
	if m.query != "label:bukbel newer_than:30d" {
		t.Errorf("query = %q", m.query)
	}
	rows := s.tabs[sheets.TabTransactions]
	if len(rows) != 4 || rows[0][0] != "gmail_id" {
		t.Fatalf("rows = %v", rows)
	}
	wantIDs := []string{"a", "b", "c"} // oldest first
	wantCat := []string{"transport", "income", "uncategorized"}
	for i := 0; i < 3; i++ {
		if rows[i+1][0] != wantIDs[i] || rows[i+1][6] != wantCat[i] {
			t.Errorf("row %d = %v", i, rows[i+1])
		}
	}
	if rows[1][1] != "2026-12-18T09:00:00+07:00" || rows[1][2] != int64(2500000) || rows[1][7] != "demo" {
		t.Errorf("row 1 = %v", rows[1])
	}
	// the demo income email has no Date line: the received time is used
	if rows[2][1] != day(19).In(wib).Format(time.RFC3339) || rows[2][4] != "in" {
		t.Errorf("income row = %v", rows[2])
	}
}

func TestSecondRunFetchesNothing(t *testing.T) {
	m := &fakeMail{order: []string{"a", "b"}, msgs: map[string]*gmail.Message{
		"a": msg("a", parser.DemoSender, true, day(18), pay("18 Dec 2026 09:00", "1,000.00", "KAI")),
		"b": msg("b", parser.DemoSender, true, day(19), "Your OTP is 1"),
	}}
	s := &fakeStore{}
	p := newPipe(t, m, s)
	if _, err := p.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	m.getCalls, s.appends = nil, 0
	res, err := p.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.getCalls) != 0 || s.appends != 0 || res.Known != 2 || res.Added != 0 {
		t.Errorf("gets=%v appends=%d res=%+v", m.getCalls, s.appends, res)
	}
	if len(s.tabs[sheets.TabSkipped]) != 2 { // header + the OTP
		t.Errorf("skipped = %v", s.tabs[sheets.TabSkipped])
	}
}

func TestUnparsedCases(t *testing.T) {
	m := &fakeMail{
		order: []string{"spoof", "other", "garbled", "zero"},
		msgs: map[string]*gmail.Message{
			"spoof":   msg("spoof", parser.DemoSender, false, day(20), pay("20 Dec 2026 14:36", "1,000.00", "X")),
			"other":   msg("other", "someone@else.example", true, day(20), "hi"),
			"garbled": msg("garbled", parser.DemoSender, true, day(20), "Payment successful\nnothing useful"),
			"zero":    msg("zero", parser.DemoSender, true, day(20), pay("20 Dec 2026 14:36", "0.00", "X")),
		},
	}
	s := &fakeStore{}
	res, err := newPipe(t, m, s).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Unparsed != 4 || res.Added != 0 {
		t.Fatalf("res = %+v", res)
	}
	if _, ok := s.tabs[sheets.TabTransactions]; ok {
		t.Error("nothing should be written to transactions")
	}
	reasons := map[string]string{}
	for _, r := range s.tabs[sheets.TabUnparsed][1:] {
		reasons[r[0].(string)] = r[4].(string)
	}
	checks := map[string]string{
		"spoof":   "authentication failed",
		"other":   "no parser for sender someone@else.example",
		"garbled": "amount line not found",
		"zero":    "amount must be positive",
	}
	for id, want := range checks {
		if !strings.Contains(reasons[id], want) {
			t.Errorf("%s: reason %q lacks %q", id, reasons[id], want)
		}
	}
}

func TestFetchFailureIsRetried(t *testing.T) {
	m := &fakeMail{
		order:   []string{"bad", "ok"},
		failGet: map[string]bool{"bad": true},
		msgs:    map[string]*gmail.Message{"ok": msg("ok", parser.DemoSender, true, day(20), pay("20 Dec 2026 10:00", "5,000.00", "KAI"))},
	}
	s := &fakeStore{}
	p := newPipe(t, m, s)
	res, err := p.Run(context.Background())
	if err == nil || res.Failed != 1 || res.Added != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	m.failGet = nil
	m.msgs["bad"] = msg("bad", parser.DemoSender, true, day(19), pay("19 Dec 2026 10:00", "7,000.00", "KAI"))
	m.getCalls = nil
	if res, err = p.Run(context.Background()); err != nil || res.Added != 1 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if strings.Join(m.getCalls, ",") != "bad" {
		t.Errorf("second run should fetch only the failed one, got %v", m.getCalls)
	}
}

func TestMaxNewCapDrainsOverRuns(t *testing.T) {
	m := &fakeMail{order: []string{"c", "b", "a"}, msgs: map[string]*gmail.Message{}}
	for i, id := range []string{"a", "b", "c"} {
		m.msgs[id] = msg(id, parser.DemoSender, true, day(10+i), pay(fmt.Sprintf("%d Dec 2026 10:00", 10+i), "1,000.00", "KAI"))
	}
	s := &fakeStore{}
	p := newPipe(t, m, s)
	p.MaxNew = 2
	res, _ := p.Run(context.Background())
	if res.Added != 2 {
		t.Fatalf("first run = %+v", res)
	}
	res, _ = p.Run(context.Background())
	if res.Added != 1 {
		t.Fatalf("second run = %+v", res)
	}
	if got := len(s.tabs[sheets.TabTransactions]); got != 4 {
		t.Errorf("rows = %d, want header + 3", got)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	m := &fakeMail{order: []string{"a"}, msgs: map[string]*gmail.Message{
		"a": msg("a", parser.DemoSender, true, day(20), pay("20 Dec 2026 10:00", "5,000.00", "KAI Access")),
	}}
	s := &fakeStore{}
	p := newPipe(t, m, s)
	var out bytes.Buffer
	p.DryRun, p.Out = true, &out
	res, err := p.Run(context.Background())
	if err != nil || s.appends != 0 || res.Added != 0 {
		t.Fatalf("res=%+v err=%v appends=%d", res, err, s.appends)
	}
	if !strings.Contains(out.String(), `"KAI Access" transport`) {
		t.Errorf("report = %q", out.String())
	}
}

func TestGuards(t *testing.T) {
	p := newPipe(t, &fakeMail{}, &fakeStore{})
	p.Label = `x" OR in:anywhere`
	if _, err := p.Run(context.Background()); err == nil {
		t.Error("unsafe label must be rejected")
	}
	p = newPipe(t, &fakeMail{}, &fakeStore{})
	p.Parsers, _ = parser.NewRegistry()
	if _, err := p.Run(context.Background()); err == nil {
		t.Error("empty registry must be an error")
	}
	p = newPipe(t, &fakeMail{}, &fakeStore{})
	p.Label, p.Lookback = "My Bank/Alerts", 0
	m := p.Mail.(*fakeMail)
	if _, err := p.Run(context.Background()); err != nil || m.query != "label:My-Bank-Alerts" {
		t.Errorf("query = %q err=%v", m.query, err)
	}
}
