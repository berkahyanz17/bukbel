package parser

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Format describes how a bank writes numbers.
type Format struct {
	Thousands rune
	Decimal   rune
}

var (
	// FormatID is the Indonesian style: 1.500.000,00
	FormatID = Format{Thousands: '.', Decimal: ','}
	// FormatUS is the English style: 1,500,000.00
	FormatUS = Format{Thousands: ',', Decimal: '.'}
)

var errNoAmount = errors.New("no amount found")

// ParseAmount turns text like "Rp 1.500.000,00" or "IDR 25,000.00" into
// an integer count of minor units (minorDigits decimal places, 2 for
// cents). The caller picks the Format; it is never guessed, because
// "1.500" means 1500 in one style and 1.5 in the other.
//
// It is strict on purpose. A malformed grouping such as "1.50" in the
// Indonesian style is an error, not a guess. Amounts keep their sign.
func ParseAmount(s string, f Format, minorDigits int) (int64, error) {
	if f.Thousands == f.Decimal || minorDigits < 0 || minorDigits > 6 {
		return 0, errors.New("invalid number format")
	}
	s = strings.TrimSpace(s)
	i := strings.IndexFunc(s, isDigit)
	if i < 0 {
		return 0, errNoAmount
	}
	neg := strings.Contains(s[:i], "-")
	s = s[i:]
	end := strings.LastIndexFunc(s, isDigit)
	if end < 0 {
		return 0, errNoAmount
	}
	s = s[:end+1]

	intPart, frac := s, ""
	if k := strings.IndexRune(s, f.Decimal); k >= 0 {
		intPart, frac = s[:k], s[k+1:]
	}
	if frac != "" && !allDigits(frac) {
		return 0, fmt.Errorf("bad decimals in %q", s)
	}
	if len(frac) > minorDigits {
		return 0, fmt.Errorf("too many decimals in %q", s)
	}

	groups := strings.Split(intPart, string(f.Thousands))
	for n, g := range groups {
		if !allDigits(g) {
			return 0, fmt.Errorf("bad digits in %q", s)
		}
		if len(groups) > 1 {
			if n == 0 && len(g) > 3 {
				return 0, fmt.Errorf("bad grouping in %q", s)
			}
			if n > 0 && len(g) != 3 {
				return 0, fmt.Errorf("bad grouping in %q", s)
			}
		}
	}
	whole := strings.Join(groups, "")
	if len(whole) > 15 {
		return 0, fmt.Errorf("amount too large: %q", s)
	}
	frac += strings.Repeat("0", minorDigits-len(frac))
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse %q: %w", s, err)
	}
	if neg {
		n = -n
	}
	return n, nil
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isDigit(r) {
			return false
		}
	}
	return true
}
