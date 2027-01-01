package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bukbel/internal/category"
	"bukbel/internal/model"
	"bukbel/internal/parser"
	"bukbel/internal/sheets"
)

// Columns of the manual tab (0-based).
const (
	mDate = iota
	mAmount
	mType
	mNote
	mCategory
	mStatus
	mID
)

const manualBank = "manual"

// manual imports rows you typed into the "manual" tab (income, cash
// withdrawals, anything that never reaches your email) into transactions.
//
// A row counts as imported once column G holds its id, so editing an
// imported row later changes nothing (fix it in the transactions tab). A row
// that cannot be read gets "error: ..." in column F and is retried every run.
// A missing tab is not an error: the feature is simply off.
func (p *Pipeline) manual(ctx context.Context, ed Editor, cats *category.Categorizer, now time.Time, log *slog.Logger) (int, error) {
	rows, err := ed.ReadAll(ctx, sheets.TabManual)
	if err != nil {
		log.Info("no usable manual tab; skipping manual entries", "err", err)
		return 0, nil
	}
	known := map[string]bool{}
	col, err := p.Store.ReadColumn(ctx, sheets.TabTransactions, "A")
	if err != nil {
		return 0, err
	}
	for _, v := range col {
		if v != "" {
			known[v] = true
		}
	}
	cur := "IDR"
	if all, err := ed.ReadAll(ctx, sheets.TabTransactions); err == nil {
		cur = dominantCurrency(all, cur)
	}

	var (
		txs []model.Transaction
		ups []sheets.CellUpdate
	)
	mark := func(rowNum int, status, id string, old []string) {
		if get(old, mStatus) != status {
			ups = append(ups, sheets.CellUpdate{Cell: fmt.Sprintf("F%d", rowNum), Value: status})
		}
		if id != "" {
			ups = append(ups, sheets.CellUpdate{Cell: fmt.Sprintf("G%d", rowNum), Value: id})
		}
	}
	for i, r := range rows {
		n := i + 1
		if i == 0 && strings.EqualFold(strings.TrimSpace(get(r, mDate)), "date") {
			continue // header
		}
		if get(r, mID) != "" {
			continue // already imported
		}
		if blankRow(r) {
			continue
		}
		tx, err := parseManualRow(r, n, cats, p.Loc, now, cur)
		if err != nil {
			log.Warn("manual row not imported", "row", n, "reason", err.Error())
			mark(n, "error: "+err.Error(), "", r)
			continue
		}
		if known[tx.GmailID] {
			// a crash between writing transactions and marking the row
			mark(n, "ok", tx.GmailID, r)
			continue
		}
		txs = append(txs, *tx)
		mark(n, "ok", tx.GmailID, r)
		if p.DryRun && p.Out != nil {
			fmt.Fprintf(p.Out, "MANUAL  row %d %s %d %s %s %q %s\n",
				n, tx.Time.Format(time.RFC3339), tx.Amount, tx.Currency, tx.Direction, tx.Merchant, tx.Category)
		}
	}
	if p.DryRun {
		return len(txs), nil
	}
	if len(txs) > 0 {
		var out [][]any
		if len(col) == 0 {
			out = append(out, sheets.TransactionsHeader)
		}
		for _, t := range txs {
			out = append(out, sheets.TransactionRow(t))
		}
		// transactions first: if the marks fail, the next run finds the ids
		// in transactions and only marks the rows
		if err := p.Store.Append(ctx, sheets.TabTransactions, out); err != nil {
			return 0, err
		}
	}
	if len(ups) > 0 {
		if err := ed.BatchUpdate(ctx, sheets.TabManual, ups); err != nil {
			return len(txs), err
		}
	}
	return len(txs), nil
}

func get(r []string, i int) string {
	if i < len(r) {
		return strings.TrimSpace(r[i])
	}
	return ""
}

func blankRow(r []string) bool {
	for i := mDate; i <= mCategory; i++ {
		if get(r, i) != "" {
			return false
		}
	}
	return true
}

func dominantCurrency(rows [][]string, def string) string {
	counts := map[string]int{}
	best, bestN := def, 0
	for i, r := range rows {
		if i == 0 || len(r) < 4 || r[0] == "" {
			continue
		}
		c := strings.ToUpper(strings.TrimSpace(r[3]))
		if c == "" {
			continue
		}
		counts[c]++
		if counts[c] > bestN || (counts[c] == bestN && c < best) {
			best, bestN = c, counts[c]
		}
	}
	return best
}

func parseManualRow(r []string, rowNum int, cats *category.Categorizer, loc *time.Location, now time.Time, cur string) (*model.Transaction, error) {
	when, err := parseManualDate(get(r, mDate), loc, now)
	if err != nil {
		return nil, err
	}
	amount, err := parseManualAmount(get(r, mAmount))
	if err != nil {
		return nil, err
	}
	dir, err := parseManualType(get(r, mType))
	if err != nil {
		return nil, err
	}
	note := get(r, mNote)
	if note == "" {
		note = "manual entry"
	}
	note = clipText(note, 200)
	cat := clipText(get(r, mCategory), 60)
	if cat == "" {
		if dir == model.In {
			cat = "income"
		} else {
			cat = cats.Categorize(note)
		}
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%d|%s|%s|%s", rowNum, when.Format(time.RFC3339), amount, dir, note, cat)))
	return &model.Transaction{
		GmailID:   "manual-" + strconv.Itoa(rowNum) + "-" + hex.EncodeToString(sum[:4]),
		Time:      when,
		Amount:    amount,
		Currency:  cur,
		Direction: dir,
		Merchant:  note,
		Category:  cat,
		Bank:      manualBank,
	}, nil
}

func clipText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

func parseManualType(s string) (model.Direction, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "out", "expense", "spend", "keluar", "pengeluaran", "-":
		return model.Out, nil
	case "in", "income", "masuk", "pemasukan", "pendapatan", "+":
		return model.In, nil
	}
	return "", fmt.Errorf("type %q: use in or out", s)
}

var (
	plainNumber = regexp.MustCompile(`^\d+(\.\d{1,2})?$`)
	serialRe    = regexp.MustCompile(`^\d+(\.\d+)?$`)
	currencyTag = regexp.MustCompile(`(?i)^(rp\.?|idr)\s*`)
)

func parseManualAmount(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("amount is empty")
	}
	s = currencyTag.ReplaceAllString(s, "")
	var (
		v   int64
		err error
	)
	switch {
	case plainNumber.MatchString(s):
		v, err = parser.ParseAmount(s, parser.FormatUS, 2)
	case strings.ContainsAny(s, "eE") && !strings.ContainsAny(s, ",") && strings.Count(s, ".") <= 1:
		f, ferr := strconv.ParseFloat(s, 64)
		if ferr != nil || f > 1e13 || f < -1e13 {
			return 0, fmt.Errorf("amount %q is not a number", s)
		}
		v = int64(math.Round(f * 100))
	default:
		v, err = parser.ParseAmount(s, parser.FormatID, 2)
	}
	if err != nil {
		return 0, fmt.Errorf("amount %q is not a number", s)
	}
	if v <= 0 {
		return 0, fmt.Errorf("amount must be above zero; use the type column for in or out")
	}
	return v, nil
}

var dateLayouts = []struct {
	layout string
	hasClk bool
}{
	{"2006-1-2", false}, {"2006-1-2 15:04", true}, {"2006-1-2 15:04:05", true}, {"2006-1-2T15:04", true},
	{"2/1/2006", false}, {"2/1/2006 15:04", true}, {"2/1/2006 15:04:05", true},
	{"2-1-2006", false}, {"2-1-2006 15:04", true},
}

// parseManualDate reads the date cell. Sheets hands over a real date as a
// serial number (days since 1899-12-30), text stays text. A date without a
// clock time gets 12:00, so it cannot slip into another day or month. A blank
// cell means "now".
func parseManualDate(s string, loc *time.Location, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	var when time.Time
	switch {
	case s == "":
		when = now.In(loc)
	case serialRe.MatchString(s):
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || f < 20000 || f > 80000 {
			return time.Time{}, fmt.Errorf("date %q is not a date", s)
		}
		secs := int64(math.Round(f * 86400))
		w := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).Add(time.Duration(secs) * time.Second)
		if secs%86400 == 0 {
			when = time.Date(w.Year(), w.Month(), w.Day(), 12, 0, 0, 0, loc)
		} else {
			when = time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, loc)
		}
	default:
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			when = t.In(loc)
			break
		}
		ok := false
		for _, l := range dateLayouts {
			t, err := time.ParseInLocation(l.layout, s, loc)
			if err != nil {
				continue
			}
			if !l.hasClk {
				t = time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, loc)
			}
			when, ok = t, true
			break
		}
		if !ok {
			return time.Time{}, fmt.Errorf("date %q: use 2026-12-28 or 28/12/2026", s)
		}
	}
	if when.Year() < 2000 || when.After(now.Add(48*time.Hour)) {
		return time.Time{}, fmt.Errorf("date %s looks wrong (too old or in the future)", when.Format("2006-01-02"))
	}
	return when, nil
}
