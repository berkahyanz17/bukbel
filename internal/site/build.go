package site

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"bukbel/internal/sheets"
)

// Amounts are stored in the sheet as hundredths (two decimal places) for
// every currency, so the page always divides by 100.
const storedScale = 100

// RowReader is the part of the Sheets client Build needs.
type RowReader interface {
	ReadAll(ctx context.Context, tab string) ([][]string, error)
}

// Tx is one transaction in the dashboard payload. Field names are the
// contract with web/index.html.
type Tx struct {
	T string `json:"t"` // RFC 3339, already in the configured TZ
	A int64  `json:"a"` // hundredths, positive
	D string `json:"d"` // "out" or "in"
	M string `json:"m"` // merchant
	C string `json:"c"` // category
}

// Payload is the plaintext that gets encrypted.
type Payload struct {
	V         int    `json:"v"`
	Generated string `json:"generated"`
	Currency  string `json:"currency"`
	Scale     int    `json:"scale"`
	Digits    int    `json:"digits"` // decimals to display
	Tx        []Tx   `json:"tx"`
	// SheetURL is the link behind the "Open sheet" button. It travels inside
	// the encrypted payload, so the public page never shows it before unlock.
	SheetURL string `json:"sheet_url,omitempty"`
	// Repo ("owner/name") lets the "Sync now" button start the workflow. Also
	// encrypted, so the page does not reveal it before unlock.
	Repo string `json:"repo,omitempty"`
}

// Option changes how Build works.
type Option func(*Payload)

// WithSheetURL adds an "Open sheet" button for the spreadsheet with this id.
func WithSheetURL(sheetID string) Option {
	return func(p *Payload) {
		if id := strings.TrimSpace(sheetID); id != "" {
			p.SheetURL = "https://docs.google.com/spreadsheets/d/" + url.PathEscape(id) + "/edit"
		}
	}
}

var repoSlug = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*/[A-Za-z0-9_.-]+$`)

// WithRepo enables the dashboard's "Sync now" button for this GitHub
// repository ("owner/name"). Anything that is not a plain slug is ignored,
// so running outside GitHub Actions simply leaves the button out.
func WithRepo(repo string) Option {
	return func(p *Payload) {
		if r := strings.TrimSpace(repo); repoSlug.MatchString(r) && !strings.HasSuffix(r, "/.") && !strings.HasSuffix(r, "/..") {
			p.Repo = r
		}
	}
}

// Stats describes what went into a build. It holds counts only.
type Stats struct {
	Rows          int // data rows read
	Included      int
	BadRows       int // could not be read as a transaction
	OtherCurrency int // dropped: the dashboard shows one currency
	Currency      string
}

// zeroDecimal lists currencies that are shown without decimals.
var zeroDecimal = map[string]bool{"IDR": true, "JPY": true, "KRW": true, "VND": true, "CLP": true, "ISK": true}

// PayloadFromRows converts rows of the transactions tab (header
// included) into a payload.
func PayloadFromRows(rows [][]string, now time.Time) (Payload, Stats, error) {
	var st Stats
	type rec struct {
		tx  Tx
		cur string
	}
	var recs []rec
	counts := map[string]int{}
	for _, r := range rows {
		if len(r) == 0 || r[0] == "" || r[0] == sheets.TransactionsHeader[0] {
			continue
		}
		st.Rows++
		if len(r) < 8 {
			st.BadRows++
			continue
		}
		amount, ok := wholeNumber(r[2])
		dir := r[4]
		_, terr := time.Parse(time.RFC3339, r[1])
		cur := strings.ToUpper(strings.TrimSpace(r[3]))
		if !ok || amount <= 0 || terr != nil || cur == "" || (dir != "out" && dir != "in") {
			st.BadRows++
			continue
		}
		recs = append(recs, rec{Tx{T: r[1], A: amount, D: dir, M: r[5], C: r[6]}, cur})
		counts[cur]++
	}

	// one currency per dashboard: the most used one
	type kv struct {
		cur string
		n   int
	}
	var order []kv
	for c, n := range counts {
		order = append(order, kv{c, n})
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].n != order[j].n {
			return order[i].n > order[j].n
		}
		return order[i].cur < order[j].cur
	})
	p := Payload{V: 1, Generated: now.Format(time.RFC3339), Scale: storedScale, Tx: []Tx{}}
	if len(order) > 0 {
		p.Currency = order[0].cur
	}
	for _, r := range recs {
		if r.cur != p.Currency {
			st.OtherCurrency++
			continue
		}
		p.Tx = append(p.Tx, r.tx)
	}
	if p.Currency == "" {
		p.Currency = "IDR"
	}
	if !zeroDecimal[p.Currency] {
		p.Digits = 2
	}
	st.Included, st.Currency = len(p.Tx), p.Currency
	return p, st, nil
}

// wholeNumber reads an integer that Sheets may have rendered as 2500000
// or 2.5e+06.
func wholeNumber(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f != float64(int64(f)) || f > 1e15 || f < -1e15 {
		return 0, false
	}
	return int64(f), true
}

// Build reads the transactions tab, encrypts the payload and writes the
// static site into outDir: index.html, data.enc.json, .nojekyll and
// robots.txt. Plaintext transaction data exists only in memory.
func Build(ctx context.Context, rd RowReader, outDir, passphrase string, now time.Time, indexHTML []byte, opts ...Option) (Stats, error) {
	if strings.TrimSpace(outDir) == "" || filepath.Clean(outDir) == string(filepath.Separator) {
		return Stats{}, errors.New("refusing to write to an empty or root output directory")
	}
	// fail on a weak passphrase before touching the network
	if len(passphrase) < MinPassphraseLen {
		return Stats{}, fmt.Errorf("SITE_PASSPHRASE must be at least %d characters", MinPassphraseLen)
	}
	rows, err := rd.ReadAll(ctx, sheets.TabTransactions)
	if err != nil {
		return Stats{}, err
	}
	payload, st, err := PayloadFromRows(rows, now)
	if err != nil {
		return st, err
	}
	for _, o := range opts {
		o(&payload)
	}
	plain, err := json.Marshal(payload)
	if err != nil {
		return st, err
	}
	env, err := Encrypt(plain, passphrase)
	if err != nil {
		return st, err
	}
	encoded, err := json.Marshal(env)
	if err != nil {
		return st, err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return st, fmt.Errorf("create %s: %w", outDir, err)
	}
	files := map[string][]byte{
		"index.html":    indexHTML,
		"data.enc.json": encoded,
		".nojekyll":     {},
		"robots.txt":    []byte("User-agent: *\nDisallow: /\n"),
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(outDir, name), b, 0o644); err != nil {
			return st, fmt.Errorf("write %s: %w", name, err)
		}
	}
	return st, nil
}
