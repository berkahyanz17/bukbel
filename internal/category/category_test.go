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

func TestPrependWins(t *testing.T) {
	base, _ := New([]Rule{{Match: "warteg", Category: "food"}})
	merged, err := base.Prepend([]Rule{{Match: "Warteg X", Category: "meals"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := merged.Categorize("WARTEG x tegal"); got != "meals" {
		t.Errorf("got %q", got)
	}
	if got := merged.Categorize("warteg y"); got != "food" {
		t.Errorf("got %q", got)
	}
	if got := base.Categorize("warteg x"); got != "food" {
		t.Errorf("Prepend must not change the original: %q", got)
	}
	if _, err := base.Prepend([]Rule{{Match: "a", Category: "income"}}); err == nil {
		t.Error("reserved category must be rejected")
	}
}
