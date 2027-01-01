package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"bukbel/internal/category"
	"bukbel/internal/sheets"
)

// editStore adds Editor to fakeStore, with canned tab contents.
type editStore struct {
	fakeStore
	rows    map[string][][]string
	updates []sheets.CellUpdate
	marks   []sheets.CellUpdate // updates to the manual tab
	readErr map[string]error
}

func (s *editStore) ReadAll(_ context.Context, tab string) ([][]string, error) {
	if err := s.readErr[tab]; err != nil {
		return nil, err
	}
	return s.rows[tab], nil
}

func (s *editStore) BatchUpdate(_ context.Context, tab string, ups []sheets.CellUpdate) error {
	switch tab {
	case sheets.TabTransactions:
		s.updates = append(s.updates, ups...)
	case sheets.TabManual:
		s.marks = append(s.marks, ups...)
	default:
		return fmt.Errorf("unexpected tab %q", tab)
	}
	return nil
}

func txRow(id, dir, merchant, cat string) []string {
	return []string{id, "2026-12-01T10:00:00+07:00", "1000", "IDR", dir, merchant, cat, "bank"}
}

func newEditPipe(t *testing.T, s *editStore) *Pipeline {
	t.Helper()
	p := newPipe(t, &fakeMail{}, &s.fakeStore)
	p.Store = s
	return p
}

func TestUserRulesWinAndOldRowsAreRecategorized(t *testing.T) {
	s := &editStore{rows: map[string][][]string{
		sheets.TabCategories: {
			{"match", "category"}, // header is ignored
			{"  Griya ", " grocery "},
			{"bad", "income"}, // reserved: ignored
			{"warteg", "meals"},
		},
		sheets.TabTransactions: {
			{"gmail_id", "timestamp", "amount", "currency", "direction", "merchant", "category", "bank"},
			txRow("a", "out", "GRIYA JATINANGOR", "uncategorized"),
			txRow("b", "out", "Warteg Sudimampir", "food"),     // hand-set or earlier: untouched
			txRow("c", "out", "Mystery Shop", "uncategorized"), // no rule: stays
			txRow("d", "in", "GRIYA PAYBACK", "income"),        // not uncategorized
			txRow("e", "out", "Warteg X", "uncategorized"),     // user rule beats file rules
			txRow("f", "out", "Griya Shop", "My own label"),    // user's label: untouched
			{"short"},
		},
	}}
	p := newEditPipe(t, s)
	res, err := p.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Recategorized != 2 {
		t.Fatalf("recategorized = %d, updates %+v", res.Recategorized, s.updates)
	}
	want := []sheets.CellUpdate{{Cell: "G2", Value: "grocery"}, {Cell: "G6", Value: "meals"}}
	for i, w := range want {
		if s.updates[i] != w {
			t.Errorf("update %d = %+v, want %+v", i, s.updates[i], w)
		}
	}
}

func TestMissingCategoriesTabIsNotFatal(t *testing.T) {
	s := &editStore{
		readErr: map[string]error{sheets.TabCategories: fmt.Errorf("http 400")},
		rows: map[string][][]string{sheets.TabTransactions: {
			{"gmail_id"}, txRow("a", "out", "Indomaret", "uncategorized"),
		}},
	}
	p := newEditPipe(t, s)
	cats, _ := category.New([]category.Rule{{Match: "indomaret", Category: "grocery"}})
	p.Cats = cats
	res, err := p.Run(context.Background())
	if err != nil || res.Recategorized != 1 || s.updates[0].Cell != "G2" {
		t.Fatalf("res=%+v err=%v updates=%+v", res, err, s.updates)
	}
}

func TestDryRunRecategorizeWritesNothing(t *testing.T) {
	s := &editStore{rows: map[string][][]string{
		sheets.TabCategories:   {{"mystery", "fun"}},
		sheets.TabTransactions: {{"gmail_id"}, txRow("a", "out", "Mystery Shop", "uncategorized")},
	}}
	p := newEditPipe(t, s)
	var out bytes.Buffer
	p.DryRun, p.Out = true, &out
	if _, err := p.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.updates) != 0 {
		t.Fatalf("dry run wrote %+v", s.updates)
	}
	if !bytes.Contains(out.Bytes(), []byte("RECAT   G2")) {
		t.Errorf("report = %q", out.String())
	}
}

func TestStoreWithoutEditorStillSyncs(t *testing.T) {
	p := newPipe(t, &fakeMail{}, &fakeStore{})
	if _, err := p.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = time.Now
}
