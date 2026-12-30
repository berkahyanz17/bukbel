package parser

import (
	"errors"
	"testing"
	"time"

	"bukbel/internal/model"
)

var (
	jakarta = time.FixedZone("WIB", 7*3600)
	demo    = Demo{}
)

func TestDemoParse(t *testing.T) {
	out := "Payment successful\nDate: 20 Dec 2026 14:36\nAmount: IDR 25,000.00\nMerchant: KAI Access\n"
	r, err := demo.Parse(Input{Text: out}, jakarta)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 20, 14, 36, 0, 0, jakarta)
	if r.Amount != 2500000 || r.Currency != "IDR" || r.Direction != model.Out || r.Merchant != "KAI Access" || !r.Time.Equal(want) {
		t.Errorf("got %+v", r)
	}

	in := "Transfer received\nAmount: IDR 3,500,000.00\nFrom: Parent\n"
	r, err = demo.Parse(Input{Text: in}, jakarta)
	if err != nil || r.Direction != model.In || r.Amount != 350000000 || !r.Time.IsZero() {
		t.Errorf("got %+v err=%v", r, err)
	}
}

func TestDemoErrors(t *testing.T) {
	if _, err := demo.Parse(Input{Text: "Your OTP is 123456"}, jakarta); !errors.Is(err, ErrSkip) {
		t.Errorf("OTP should skip, got %v", err)
	}
	for _, text := range []string{
		"hello",
		"Payment successful\nMerchant: X\n",
		"Payment successful\nAmount: IDR 1,50\n",
		"Payment successful\nDate: 99 Dec 2026 14:36\nAmount: IDR 1,000.00\n",
	} {
		if _, err := demo.Parse(Input{Text: text}, jakarta); err == nil || errors.Is(err, ErrSkip) {
			t.Errorf("%q: expected a parse error, got %v", text, err)
		}
	}
}

func TestRegistry(t *testing.T) {
	r, err := NewRegistry(Demo{})
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := r.Lookup("  NOTIF@demobank.invalid "); !ok || p.Name() != "demo" {
		t.Error("lookup should be case-insensitive and trimmed")
	}
	if _, ok := r.Lookup("notif@demobank.invalid.evil.com"); ok {
		t.Error("lookup must be exact")
	}
	if _, err := NewRegistry(Demo{}, Demo{}); err == nil {
		t.Error("duplicate sender must be rejected")
	}
	d, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Lookup(DemoSender); ok {
		t.Error("the demo parser must not be in the default registry")
	}
}
