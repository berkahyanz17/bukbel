package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"bukbel/internal/category"
	"bukbel/internal/sheets"
)

// Editor is the part of the Sheets client used for the user's category
// rules and for re-categorizing old rows. A Store that lacks it (a test
// fake, say) just skips both features.
type Editor interface {
	ReadAll(ctx context.Context, tab string) ([][]string, error)
	BatchUpdate(ctx context.Context, tab string, updates []sheets.CellUpdate) error
}

// Run syncs new emails, then gives old "uncategorized" rows a category
// when the rules (your categories tab first, then the rules file) now match.
func (p *Pipeline) Run(ctx context.Context) (Result, error) {
	log := p.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	base := p.Cats
	ed, canEdit := p.Store.(Editor)
	if base != nil && canEdit {
		p.Cats = p.withUserRules(ctx, ed, base, log)
		defer func() { p.Cats = base }()
	}
	res, err := p.sync(ctx)
	if base != nil && canEdit && ctx.Err() == nil {
		n, merr := p.manual(ctx, ed, p.Cats, time.Now(), log)
		res.Manual = n
		if merr != nil {
			log.Warn("manual entries failed; they are retried next run", "err", merr)
		} else if n > 0 {
			log.Info("imported manual entries", "rows", n, "dry_run", p.DryRun)
		}
	}
	if base != nil && canEdit && ctx.Err() == nil {
		n, rerr := p.recategorize(ctx, ed, p.Cats)
		res.Recategorized = n
		if rerr != nil {
			log.Warn("could not re-categorize old rows", "err", rerr)
		} else if n > 0 {
			log.Info("re-categorized old rows", "rows", n, "dry_run", p.DryRun)
		}
	}
	return res, err
}

// withUserRules reads the user's "categories" tab (columns: match, category).
// A missing tab or a bad row is logged and ignored; it never fails a sync.
func (p *Pipeline) withUserRules(ctx context.Context, ed Editor, base *category.Categorizer, log *slog.Logger) *category.Categorizer {
	rows, err := ed.ReadAll(ctx, sheets.TabCategories)
	if err != nil {
		log.Info("no usable categories tab; using the rules file only", "err", err)
		return base
	}
	var rules []category.Rule
	for i, r := range rows {
		if len(r) < 2 {
			continue
		}
		m, c := strings.TrimSpace(r[0]), strings.TrimSpace(r[1])
		if m == "" || c == "" || (i == 0 && strings.EqualFold(m, "match")) {
			continue
		}
		rule := category.Rule{Match: m, Category: c}
		if _, err := category.New([]category.Rule{rule}); err != nil {
			log.Warn("ignoring a bad row in the categories tab", "row", i+1)
			continue
		}
		rules = append(rules, rule)
	}
	if len(rules) == 0 {
		return base
	}
	merged, err := base.Prepend(rules)
	if err != nil {
		log.Warn("ignoring the categories tab", "err", err)
		return base
	}
	log.Info("loaded your category rules", "rules", len(rules))
	return merged
}

// Columns of the transactions tab (see sheets.TransactionRow).
const (
	colDirection = 4 // E
	colMerchant  = 5 // F
	colCategory  = 6 // G
)

// recategorize changes only cells whose category is exactly "uncategorized"
// on outgoing rows. Anything you typed or changed yourself is never touched.
func (p *Pipeline) recategorize(ctx context.Context, ed Editor, cats *category.Categorizer) (int, error) {
	rows, err := ed.ReadAll(ctx, sheets.TabTransactions)
	if err != nil {
		return 0, err
	}
	var ups []sheets.CellUpdate
	for i, r := range rows {
		if len(r) <= colCategory || r[colCategory] != category.Uncategorized || r[colDirection] != "out" {
			continue
		}
		if c := cats.Categorize(r[colMerchant]); c != category.Uncategorized {
			ups = append(ups, sheets.CellUpdate{Cell: fmt.Sprintf("G%d", i+1), Value: c})
			if p.DryRun && p.Out != nil {
				fmt.Fprintf(p.Out, "RECAT   G%d %q -> %s\n", i+1, r[colMerchant], c)
			}
		}
	}
	if p.DryRun || len(ups) == 0 {
		return len(ups), nil
	}
	return len(ups), ed.BatchUpdate(ctx, sheets.TabTransactions, ups)
}
