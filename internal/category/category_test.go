package category

import (
	"strings"
	"testing"
)

func TestCategorize(t *testing.T) {
	c, err := Load(strings.NewReader(`[
	  {"match": "indomaret", "category": "grocery"},
	  {"match": "Kopi", "category": "food"},
	  {"match": "kopi kenangan hq", "category": "never"}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]string{
		"INDOMARET JKT 0123":    "grocery",
		"  kopi   kenangan  ":   "food",
		"Kopi Kenangan HQ":      "food", // first match wins
		"Some Unknown Merchant": Uncategorized,
		"":                      Uncategorized,
		"   ":                   Uncategorized,
	}
	for in, want := range tests {
		if got := c.Categorize(in); got != want {
			t.Errorf("Categorize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	bad := []string{
		`not json`,
		`[{"match": "", "category": "x"}]`,
		`[{"match": "x", "category": ""}]`,
		`[{"match": "x", "category": "income"}]`,
		`[{"match": "x", "category": "y", "extra": 1}]`,
	}
	for _, in := range bad {
		if _, err := Load(strings.NewReader(in)); err == nil {
			t.Errorf("expected error for %s", in)
		}
	}
}
