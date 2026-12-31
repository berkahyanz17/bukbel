// Package category maps merchant text to a spending category.
package category

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Uncategorized is used when no rule matches.
const Uncategorized = "uncategorized"

// Rule says: if the merchant contains Match (case-insensitive), the
// category is Category. First matching rule wins.
type Rule struct {
	Match    string `json:"match"`
	Category string `json:"category"`
}

// Categorizer applies an ordered list of rules.
type Categorizer struct {
	rules []Rule
}

// Load reads a JSON array of rules.
func Load(r io.Reader) (*Categorizer, error) {
	var rules []Rule
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rules); err != nil {
		return nil, fmt.Errorf("decode category rules: %w", err)
	}
	return New(rules)
}

// New validates and normalizes rules.
func New(rules []Rule) (*Categorizer, error) {
	out := make([]Rule, 0, len(rules))
	for i, r := range rules {
		m, c := normalize(r.Match), strings.TrimSpace(r.Category)
		if m == "" || c == "" {
			return nil, fmt.Errorf("rule %d: match and category must be non-empty", i)
		}
		if strings.EqualFold(c, "income") {
			return nil, errors.New(`category "income" is reserved`)
		}
		out = append(out, Rule{Match: m, Category: c})
	}
	return &Categorizer{rules: out}, nil
}

// Categorize returns the category for a merchant string.
func (c *Categorizer) Categorize(merchant string) string {
	m := normalize(merchant)
	if m == "" {
		return Uncategorized
	}
	for _, r := range c.rules {
		if strings.Contains(m, r.Match) {
			return r.Category
		}
	}
	return Uncategorized
}

func normalize(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// Prepend returns a Categorizer in which extra rules are tried before this
// one's, so they win. Both sets are already normalized and validated.
func (c *Categorizer) Prepend(extra []Rule) (*Categorizer, error) {
	pre, err := New(extra)
	if err != nil {
		return nil, err
	}
	rules := append(append([]Rule{}, pre.rules...), c.rules...)
	return &Categorizer{rules: rules}, nil
}
