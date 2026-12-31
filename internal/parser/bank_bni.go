package parser

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"bukbel/internal/model"
)

// BNI parses transaction emails from wondr by BNI.
//
// Supported (all money out): QRIS payments, transfers, e-wallet top-ups and
// Virtual Account payments. The amount is the "Total", so admin fees count.
// The e-wallet Quick Access activation notice is skipped (not a
// transaction). Incoming money and any other type have not been seen yet, so
// they return an error and land in the unparsed tab on purpose. Send a
// redacted example of a new type to add it.
type BNI struct{}

const bniSender = "wondr@bni.co.id"

var (
	reBNIGreeting = regexp.MustCompile(`(?m)^[ \t]*Hai,[ \t]*(.+?)[ \t]*$`)
	reBNIDate     = regexp.MustCompile(`Tanggal\s+(\d{1,2})[\s-]+([A-Za-z]+)[\s-]+(\d{4})`)
	reBNITime     = regexp.MustCompile(`Waktu\s+(\d{1,2}:\d{2}(?::\d{2})?)\s*(WIB|WITA|WIT)?`)
	reBNITotal    = regexp.MustCompile(`(?m)\bTotal\s+Rp\s*([\d.,]+)`)
	reBNIQRIS     = regexp.MustCompile(`bayar pakai QRIS|Jenis transaksi\s+QRIS`)
	reBNIVA       = regexp.MustCompile(`pembayaran pakai Virtual Account`)
	reBNITopup    = regexp.MustCompile(`(?i)top-up e-Wallet`)
	reBNITransfer = regexp.MustCompile(`(?i)\btransfer uang\b`)
	reBNIQuick    = regexp.MustCompile(`(?i)e-Wallet Quick Access`)
	reBNIWallet   = regexp.MustCompile(`(?m)^[ \t]*([^\n•]{2,30}?)[ \t]*•`)
)

func (BNI) Name() string      { return "bni-wondr" }
func (BNI) Senders() []string { return []string{bniSender} }

// Parse extracts a payment. Error texts are fixed strings.
func (BNI) Parse(in Input, loc *time.Location) (Result, error) {
	text := in.Text
	var kind string
	switch {
	case reBNIQuick.MatchString(text) && !reBNITotal.MatchString(text):
		return Result{}, Skip("bni: e-wallet quick access notice")
	case reBNIQRIS.MatchString(text):
		kind = "qris"
	case reBNIVA.MatchString(text):
		kind = "va"
	case reBNITopup.MatchString(text):
		kind = "topup"
	case reBNITransfer.MatchString(text):
		kind = "transfer"
	default:
		return Result{}, errors.New("bni: unsupported transaction type")
	}
	m := reBNITotal.FindStringSubmatch(text)
	if m == nil {
		return Result{}, errors.New("bni: total amount not found")
	}
	amount, err := ParseAmount(m[1], FormatID, 2)
	if err != nil {
		return Result{}, errors.New("bni: total amount is not a valid number")
	}
	var merchant string
	switch kind {
	case "qris":
		merchant = bniBlock(text, "Penerima")
	case "transfer":
		if n := bniBlock(text, "Penerima"); n != "" {
			merchant = "Transfer ke " + n
		}
	case "va":
		if n := bniBlock(text, "Tujuan"); n != "" {
			merchant = "VA " + n
		}
	case "topup":
		merchant = "Top-up e-Wallet"
		if w := bniWallet(text); w != "" {
			merchant = "Top-up " + w
		}
	}
	if merchant == "" {
		return Result{}, errors.New("bni: recipient not found")
	}
	when, err := bniTime(text, loc)
	if err != nil {
		return Result{}, err
	}
	return Result{Time: when, Amount: amount, Currency: "IDR", Direction: model.Out, Merchant: merchant}, nil
}

// bniWallet returns the e-wallet name ("GoPay") from the line under the
// recipient, which looks like "GoPay • 62*******0000".
func bniWallet(text string) string {
	i := strings.Index(text, "Penerima")
	if i < 0 {
		return ""
	}
	if m := reBNIWallet.FindStringSubmatch(text[i:]); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// bniBlock returns the name under a heading ("Penerima" or "Tujuan"): the
// first line after it.
//
// In the HTML the recipient and the payer ("Sumber dana") sit in two table
// columns, so after HTML-to-text conversion the payer's name is glued to
// the end of the recipient's line. The payer's name is known from the
// "Hai, <name>" greeting, so it is cut off the end. The same name can also
// follow a dash inside a Virtual Account label ("PELNI-<payer>"), and a
// lone trailing dash is dropped ("NAME -").
func bniBlock(text, heading string) string {
	i := strings.Index(text, heading)
	if i < 0 {
		return ""
	}
	lines := strings.Split(text[i+len(heading):], "\n")
	cand := ""
	if first := strings.TrimSpace(lines[0]); first != "" && first != "Sumber dana" {
		cand = first
	} else {
		for _, l := range lines[1:] {
			if l = strings.TrimSpace(l); l != "" {
				cand = l
				break
			}
		}
	}
	cand = strings.Join(strings.Fields(cand), " ")
	if cand == "" || cand == "Sumber dana" || strings.HasPrefix(cand, "Tanggal") {
		return ""
	}
	if g := reBNIGreeting.FindStringSubmatch(text); g != nil {
		name := g[1]
		cand = cutSuffixFold(cand, name)
		cand = cutSuffixFold(cand, name) // "LABEL-<payer>" left after the glued copy
	}
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(cand), "-"))
}

// cutSuffixFold removes name from the end of s, ignoring case, but only
// when something is left before it.
func cutSuffixFold(s, name string) string {
	if len(s) > len(name) && strings.EqualFold(s[len(s)-len(name):], name) {
		return strings.TrimRight(strings.TrimSpace(s[:len(s)-len(name)]), "- ")
	}
	return s
}

var idMonths = map[string]time.Month{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "mei": 5, "may": 5, "jun": 6,
	"jul": 7, "agu": 8, "aug": 8, "sep": 9, "okt": 10, "oct": 10, "nov": 11, "des": 12, "dec": 12,
}

// bniTime reads "Tanggal 23 Des 2026" and "Waktu 11:00:56 WIB". A missing
// date or time is not an error (the pipeline then uses the received time);
// a malformed one is.
func bniTime(text string, loc *time.Location) (time.Time, error) {
	d := reBNIDate.FindStringSubmatch(text)
	t := reBNITime.FindStringSubmatch(text)
	if d == nil || t == nil {
		return time.Time{}, nil
	}
	word := strings.ToLower(d[2])
	if len(word) < 3 {
		return time.Time{}, errors.New("bni: month does not parse")
	}
	month, ok := idMonths[word[:3]]
	if !ok {
		return time.Time{}, errors.New("bni: month does not parse")
	}
	var day, year int
	fmt.Sscanf(d[1], "%d", &day)
	fmt.Sscanf(d[3], "%d", &year)
	var h, mi, s int
	if n, _ := fmt.Sscanf(t[1], "%d:%d:%d", &h, &mi, &s); n < 2 {
		return time.Time{}, errors.New("bni: time does not parse")
	}
	zone := loc
	switch t[2] {
	case "WIB":
		zone = time.FixedZone("WIB", 7*3600)
	case "WITA":
		zone = time.FixedZone("WITA", 8*3600)
	case "WIT":
		zone = time.FixedZone("WIT", 9*3600)
	}
	if day < 1 || day > 31 || h > 23 || mi > 59 || s > 59 {
		return time.Time{}, errors.New("bni: date or time out of range")
	}
	when := time.Date(year, month, day, h, mi, s, 0, zone)
	if when.Day() != day { // e.g. 31 Nov rolled over
		return time.Time{}, errors.New("bni: date or time out of range")
	}
	return when, nil
}
