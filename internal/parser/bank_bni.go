package parser

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"bukbel/internal/model"
)

// BNI parses "Transaksi berhasil!" emails from wondr by BNI.
//
// Supported so far: QRIS payments (money out). Other transaction types from
// the same sender (transfers, top-ups, incoming money) have not been seen
// yet, so they return an error and land in the unparsed tab on purpose.
// Send a redacted example of each type to add it.
type BNI struct{}

const bniSender = "wondr@bni.co.id"

var (
	reBNIGreeting = regexp.MustCompile(`(?m)^Hai,\s*(.+?)\s*$`)
	reBNIDate     = regexp.MustCompile(`Tanggal\s+(\d{1,2})\s+([A-Za-z]+)\s+(\d{4})`)
	reBNITime     = regexp.MustCompile(`Waktu\s+(\d{1,2}:\d{2}(?::\d{2})?)\s*(WIB|WITA|WIT)?`)
	reBNITotal    = regexp.MustCompile(`(?s)Detail pembayaran.*?Total\s+Rp\s*([\d.,]+)`)
	reBNIType     = regexp.MustCompile(`bayar pakai QRIS|Jenis transaksi\s+QRIS`)
)

func (BNI) Name() string      { return "bni-wondr" }
func (BNI) Senders() []string { return []string{bniSender} }

// Parse extracts a QRIS payment. Error texts are fixed strings.
func (BNI) Parse(in Input, loc *time.Location) (Result, error) {
	text := in.Text
	if !reBNIType.MatchString(text) {
		return Result{}, errors.New("bni: unsupported transaction type (only QRIS payments are handled)")
	}
	m := reBNITotal.FindStringSubmatch(text)
	if m == nil {
		return Result{}, errors.New("bni: total amount not found")
	}
	amount, err := ParseAmount(m[1], FormatID, 2)
	if err != nil {
		return Result{}, errors.New("bni: total amount is not a valid number")
	}
	merchant := bniMerchant(text)
	if merchant == "" {
		return Result{}, errors.New("bni: recipient not found")
	}
	when, err := bniTime(text, loc)
	if err != nil {
		return Result{}, err
	}
	return Result{Time: when, Amount: amount, Currency: "IDR", Direction: model.Out, Merchant: merchant}, nil
}

// bniMerchant returns the recipient's name, the first line under "Penerima".
//
// In the HTML the recipient and the payer ("Sumber dana") sit in two table
// columns, so after HTML-to-text conversion the payer's name is glued to
// the end of the recipient's line. The payer's name is known from the
// "Hai, <name>" greeting, so it is cut off the end.
func bniMerchant(text string) string {
	i := strings.Index(text, "Penerima")
	if i < 0 {
		return ""
	}
	lines := strings.Split(text[i+len("Penerima"):], "\n")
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
	if cand == "" || cand == "Sumber dana" || strings.HasPrefix(cand, "Tanggal") {
		return ""
	}
	if g := reBNIGreeting.FindStringSubmatch(text); g != nil {
		name := g[1]
		if len(cand) > len(name) && strings.EqualFold(cand[len(cand)-len(name):], name) {
			cand = strings.TrimSpace(cand[:len(cand)-len(name)])
		}
	}
	return cand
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
