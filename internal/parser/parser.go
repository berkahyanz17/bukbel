// Package parser turns bank emails into transactions. One Parser per
// sender/template family; the Registry picks one by exact From address.
package parser

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"bukbel/internal/model"
)

// ErrSkip marks an email that is recognised but is not a transaction
// (OTP, promotion, statement notice). Return it with Skip.
var ErrSkip = errors.New("not a transaction")

// Skip returns an error that satisfies errors.Is(err, ErrSkip).
//
// Error text from parsers must be fixed strings about the template, never
// copies of email content: errors are logged and written to the sheet.
func Skip(reason string) error { return fmt.Errorf("%w: %s", ErrSkip, reason) }

// Input is what a parser sees. Text is already plain text.
type Input struct {
	From     string // lowercased address only
	Subject  string
	Text     string
	Date     time.Time // Date header, may be zero
	Received time.Time // when Gmail received it
}

// Result is what a parser extracts. The pipeline adds category, ids and
// timezone handling.
type Result struct {
	Time      time.Time // zero means "use the received time"
	Amount    int64     // positive, minor units
	Currency  string
	Direction model.Direction
	Merchant  string
}

// Parser handles emails from specific sender addresses.
type Parser interface {
	Name() string
	// Senders lists exact From addresses this parser accepts. Matching on
	// the address (not the display name) is part of the security model.
	Senders() []string
	// Parse extracts a transaction. loc is the configured timezone for
	// times written in the email body without an offset.
	Parse(in Input, loc *time.Location) (Result, error)
}

// Registry finds the parser for a sender.
type Registry struct {
	bySender map[string]Parser
}

// NewRegistry rejects empty and duplicate senders.
func NewRegistry(ps ...Parser) (*Registry, error) {
	r := &Registry{bySender: map[string]Parser{}}
	for _, p := range ps {
		if len(p.Senders()) == 0 {
			return nil, fmt.Errorf("parser %q has no senders", p.Name())
		}
		for _, s := range p.Senders() {
			s = strings.ToLower(strings.TrimSpace(s))
			if s == "" {
				return nil, fmt.Errorf("parser %q has an empty sender", p.Name())
			}
			if prev, dup := r.bySender[s]; dup {
				return nil, fmt.Errorf("sender %q claimed by both %q and %q", s, prev.Name(), p.Name())
			}
			r.bySender[s] = p
		}
	}
	return r, nil
}

// Lookup returns the parser for a lowercased From address.
func (r *Registry) Lookup(addr string) (Parser, bool) {
	p, ok := r.bySender[strings.ToLower(strings.TrimSpace(addr))]
	return p, ok
}

// Len is the number of registered sender addresses.
func (r *Registry) Len() int { return len(r.bySender) }

// Default returns the real parsers.
func Default() (*Registry, error) {
	return NewRegistry(BNI{})
}
