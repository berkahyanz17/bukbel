package parser

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"bukbel/internal/model"
)

// DemoSender is on the reserved ".invalid" top-level domain, so no real
// email can ever come from it.
const DemoSender = "notif@demobank.invalid"

// Demo is a fake bank used by tests and as a template for real parsers.
// It is not registered by Default.
//
// Email layout it understands:
//
//	Payment successful          (or: Transfer received)
//	Date: 20 Dec 2026 14:36
//	Amount: IDR 25,000.00
//	Merchant: KAI Access        (or: From: Some Person)
type Demo struct{}

var (
	reDemoDate     = regexp.MustCompile(`(?m)^Date:\s*(\d{1,2} [A-Za-z]{3} \d{4} \d{2}:\d{2})\s*$`)
	reDemoAmount   = regexp.MustCompile(`(?m)^Amount:\s*([A-Z]{3})\s+([\d.,]+)\s*$`)
	reDemoMerchant = regexp.MustCompile(`(?m)^(?:Merchant|From):\s*(.+?)\s*$`)
)

func (Demo) Name() string      { return "demo" }
func (Demo) Senders() []string { return []string{DemoSender} }

func (Demo) Parse(in Input, loc *time.Location) (Result, error) {
	var dir model.Direction
	switch {
	case strings.Contains(in.Text, "OTP"):
		return Result{}, Skip("one-time password")
	case strings.Contains(in.Text, "Payment successful"):
		dir = model.Out
	case strings.Contains(in.Text, "Transfer received"):
		dir = model.In
	default:
		return Result{}, errors.New("demo: unrecognised template")
	}
	am := reDemoAmount.FindStringSubmatch(in.Text)
	if am == nil {
		return Result{}, errors.New("demo: amount line not found")
	}
	amount, err := ParseAmount(am[2], FormatUS, 2)
	if err != nil {
		return Result{}, fmt.Errorf("demo: amount: %w", err)
	}
	res := Result{Amount: amount, Currency: am[1], Direction: dir}
	if m := reDemoMerchant.FindStringSubmatch(in.Text); m != nil {
		res.Merchant = m[1]
	}
	if d := reDemoDate.FindStringSubmatch(in.Text); d != nil {
		t, err := time.ParseInLocation("2 Jan 2006 15:04", d[1], loc)
		if err != nil {
			return Result{}, errors.New("demo: date does not parse")
		}
		res.Time = t
	}
	return res, nil
}
