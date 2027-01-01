// Package pipeline ties Gmail, the parsers and the sheet together.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"time"

	"bukbel/internal/category"
	"bukbel/internal/gmail"
	"bukbel/internal/model"
	"bukbel/internal/parser"
	"bukbel/internal/sheets"
)

const (
	defaultListLimit = 1000 // newest messages considered per run
	defaultMaxNew    = 100  // new messages processed per run; the rest wait
)

// MailSource is the part of the Gmail client the pipeline needs.
type MailSource interface {
	ListIDs(ctx context.Context, query string, limit int) ([]string, error)
	Get(ctx context.Context, id string) (*gmail.Message, error)
}

// Store is the part of the Sheets client the pipeline needs.
type Store interface {
	ReadColumn(ctx context.Context, tab, col string) ([]string, error)
	Append(ctx context.Context, tab string, rows [][]any) error
}

// Pipeline runs one sync.
type Pipeline struct {
	Mail    MailSource
	Store   Store
	Parsers *parser.Registry
	Cats    *category.Categorizer

	Label     string
	Lookback  int // days; 0 means no limit
	ListLimit int // default 1000
	MaxNew    int // default 100
	Loc       *time.Location

	DryRun bool
	Out    io.Writer // dry-run report lines; nil discards
	Log    *slog.Logger
}

// Result counts what a run did.
type Result struct {
	Listed        int // messages matching the label
	Known         int // already in the sheet, not fetched
	Processed     int // fetched and handled
	Added         int // rows appended to transactions
	Unparsed      int
	Skipped       int
	Failed        int // fetch errors; retried next run
	Recategorized int // old uncategorized rows given a category by your rules
	Manual        int // rows imported from the manual tab
}

type unparsedRec struct {
	id       string
	received time.Time
	from     string
	subject  string
	reason   string
}

type skippedRec struct {
	id       string
	received time.Time
	reason   string
}

var labelRe = regexp.MustCompile(`^[A-Za-z0-9 _./-]{1,100}$`)

func buildQuery(label string, lookback int) (string, error) {
	if !labelRe.MatchString(label) {
		return "", errors.New("GMAIL_LABEL may only contain letters, digits, space, _ . / -")
	}
	l := strings.NewReplacer(" ", "-", "/", "-").Replace(label)
	q := "label:" + l
	if lookback > 0 {
		q += fmt.Sprintf(" newer_than:%dd", lookback)
	}
	return q, nil
}

// Run fetches labeled emails that are not in the sheet yet, parses them
// and appends the results. Safe to rerun: Gmail message ids in column A of
// the transactions, unparsed and skipped tabs are the dedup key, and new
// emails are never fetched twice.
func (p *Pipeline) sync(ctx context.Context) (Result, error) {
	var res Result
	if p.Parsers == nil || p.Parsers.Len() == 0 {
		return res, errors.New("no bank parsers are registered")
	}
	if p.Cats == nil {
		return res, errors.New("no category rules loaded")
	}
	log := p.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	query, err := buildQuery(p.Label, p.Lookback)
	if err != nil {
		return res, err
	}

	known := map[string]bool{}
	needHeader := map[string]bool{}
	headers := map[string][]any{
		sheets.TabTransactions: sheets.TransactionsHeader,
		sheets.TabUnparsed:     sheets.UnparsedHeader,
		sheets.TabSkipped:      sheets.SkippedHeader,
	}
	for _, tab := range []string{sheets.TabTransactions, sheets.TabUnparsed, sheets.TabSkipped} {
		col, err := p.Store.ReadColumn(ctx, tab, "A")
		if err != nil {
			return res, fmt.Errorf("read tab %q (does it exist, and is the sheet shared with the service account?): %w", tab, err)
		}
		needHeader[tab] = len(col) == 0
		for _, v := range col {
			if v != "" && v != headers[tab][0] {
				known[v] = true
			}
		}
	}

	limit := p.ListLimit
	if limit <= 0 {
		limit = defaultListLimit
	}
	maxNew := p.MaxNew
	if maxNew <= 0 {
		maxNew = defaultMaxNew
	}
	ids, err := p.Mail.ListIDs(ctx, query, limit)
	if err != nil {
		return res, err
	}
	res.Listed = len(ids)
	var fresh []string // newest first, as listed
	for _, id := range ids {
		if known[id] {
			res.Known++
			continue
		}
		fresh = append(fresh, id)
	}
	if len(fresh) > maxNew {
		log.Info("more new emails than the per-run cap; the rest wait for the next run", "new", len(fresh), "cap", maxNew)
		fresh = fresh[:maxNew]
	}

	var (
		txs  []model.Transaction
		unp  []unparsedRec
		skp  []skippedRec
		last error
	)
	for _, id := range fresh {
		m, err := p.Mail.Get(ctx, id)
		if err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			log.Warn("fetch failed; will retry next run", "id", id, "err", err)
			res.Failed++
			last = err
			continue
		}
		res.Processed++
		tx, u, s := p.handle(m, log)
		switch {
		case tx != nil:
			txs = append(txs, *tx)
		case u != nil:
			unp = append(unp, *u)
		case s != nil:
			skp = append(skp, *s)
		}
	}
	res.Unparsed, res.Skipped = len(unp), len(skp)

	// chronological order in the sheet, whatever order Gmail returned
	sort.SliceStable(txs, func(i, j int) bool { return txs[i].Time.Before(txs[j].Time) })
	sort.SliceStable(unp, func(i, j int) bool { return unp[i].received.Before(unp[j].received) })
	sort.SliceStable(skp, func(i, j int) bool { return skp[i].received.Before(skp[j].received) })

	if p.DryRun {
		p.report(txs, unp, skp)
	} else {
		// Transactions first: if we crash before the other tabs, those
		// emails are simply processed again next run.
		var rows [][]any
		for _, t := range txs {
			rows = append(rows, sheets.TransactionRow(t))
		}
		if err := p.write(ctx, sheets.TabTransactions, rows, needHeader, headers); err != nil {
			return res, err
		}
		res.Added = len(txs)

		rows = nil
		for _, u := range unp {
			rows = append(rows, sheets.UnparsedRow(u.id, u.received, u.from, u.subject, u.reason))
		}
		if err := p.write(ctx, sheets.TabUnparsed, rows, needHeader, headers); err != nil {
			return res, err
		}
		rows = nil
		for _, s := range skp {
			rows = append(rows, sheets.SkippedRow(s.id, s.received, s.reason))
		}
		if err := p.write(ctx, sheets.TabSkipped, rows, needHeader, headers); err != nil {
			return res, err
		}
	}

	log.Info("sync finished", "listed", res.Listed, "known", res.Known, "processed", res.Processed,
		"added", res.Added, "unparsed", res.Unparsed, "skipped", res.Skipped, "failed", res.Failed, "dry_run", p.DryRun)
	if res.Failed > 0 {
		return res, fmt.Errorf("%d message(s) could not be fetched (will retry next run): %w", res.Failed, last)
	}
	return res, nil
}

// handle turns one email into exactly one of: a transaction, an unparsed
// record, or a skipped record.
func (p *Pipeline) handle(m *gmail.Message, log *slog.Logger) (*model.Transaction, *unparsedRec, *skippedRec) {
	received := m.Received
	if received.IsZero() {
		received = m.Date
	}
	bad := func(reason string) (*model.Transaction, *unparsedRec, *skippedRec) {
		log.Warn("email not parsed", "id", m.ID, "reason", reason)
		return nil, &unparsedRec{id: m.ID, received: received, from: m.From, subject: m.Subject, reason: reason}, nil
	}

	// A From address alone can be forged. Gmail's own authentication
	// verdict must show DKIM or DMARC passing for the sender's domain.
	if !m.DKIMPass && !m.DMARCPass {
		return bad("sender authentication failed (neither DKIM nor DMARC passed)")
	}
	ps, ok := p.Parsers.Lookup(m.FromAddr)
	if !ok {
		return bad("no parser for sender " + m.FromAddr)
	}
	r, err := ps.Parse(parser.Input{
		From: m.FromAddr, Subject: m.Subject, Text: m.Text, Date: m.Date, Received: m.Received,
	}, p.Loc)
	if err != nil {
		if errors.Is(err, parser.ErrSkip) {
			return nil, nil, &skippedRec{id: m.ID, received: received, reason: err.Error()}
		}
		return bad(ps.Name() + ": " + err.Error())
	}
	if r.Amount <= 0 {
		return bad(ps.Name() + ": amount must be positive")
	}
	if strings.TrimSpace(r.Currency) == "" {
		return bad(ps.Name() + ": currency missing")
	}
	if r.Direction != model.Out && r.Direction != model.In {
		return bad(ps.Name() + ": direction missing")
	}
	when := r.Time
	if when.IsZero() {
		when = received
	}
	if when.IsZero() {
		return bad(ps.Name() + ": no timestamp available")
	}
	cat := "income"
	if r.Direction == model.Out {
		cat = p.Cats.Categorize(r.Merchant)
	}
	return &model.Transaction{
		GmailID:   m.ID,
		Time:      when.In(p.Loc),
		Amount:    r.Amount,
		Currency:  strings.ToUpper(strings.TrimSpace(r.Currency)),
		Direction: r.Direction,
		Merchant:  strings.TrimSpace(r.Merchant),
		Category:  cat,
		Bank:      ps.Name(),
	}, nil, nil
}

// write appends rows to a tab, adding the header first when the tab has none.
func (p *Pipeline) write(ctx context.Context, tab string, rows [][]any, needHeader map[string]bool, headers map[string][]any) error {
	if len(rows) == 0 {
		return nil
	}
	if needHeader[tab] {
		rows = append([][]any{headers[tab]}, rows...)
	}
	return p.Store.Append(ctx, tab, rows)
}

// report prints what a dry run would write. It includes merchant text, so
// it goes to Out (stdout when run by hand), never to the log.
func (p *Pipeline) report(txs []model.Transaction, unp []unparsedRec, skp []skippedRec) {
	if p.Out == nil {
		return
	}
	for _, t := range txs {
		fmt.Fprintf(p.Out, "TX      %s %s %d %s %s %q %s [%s]\n",
			t.GmailID, t.Time.Format(time.RFC3339), t.Amount, t.Currency, t.Direction, t.Merchant, t.Category, t.Bank)
	}
	for _, u := range unp {
		fmt.Fprintf(p.Out, "UNPARSE %s from=%q subject=%q reason=%s\n", u.id, u.from, u.subject, u.reason)
	}
	for _, s := range skp {
		fmt.Fprintf(p.Out, "SKIP    %s %s\n", s.id, s.reason)
	}
}
