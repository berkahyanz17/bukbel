package parser

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"bukbel/internal/model"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBNIQRIS(t *testing.T) {
	wib := time.FixedZone("WIB", 7*3600)
	tests := []struct {
		file     string
		merchant string
		amount   int64
		when     time.Time
	}{
		// recipient and payer in two table columns: payer name glued to the line
		{"bni_qris_sidebyside.txt", "Warung Contoh, KOTA", 1400000, time.Date(2026, 12, 23, 11, 0, 56, 0, wib)},
		// recipient block first, payer block after
		{"bni_qris_stacked.txt", "TOKO CONTOH", 3845300, time.Date(2026, 12, 23, 17, 23, 51, 0, wib)},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			// the zone argument must not matter when the email says WIB
			r, err := BNI{}.Parse(Input{Text: fixture(t, tt.file)}, time.UTC)
			if err != nil {
				t.Fatal(err)
			}
			if r.Merchant != tt.merchant || r.Amount != tt.amount || r.Currency != "IDR" || r.Direction != model.Out {
				t.Errorf("got %+v", r)
			}
			if !r.Time.Equal(tt.when) {
				t.Errorf("time = %v, want %v", r.Time, tt.when)
			}
		})
	}
}

func TestBNIUsesTotalNotNominal(t *testing.T) {
	text := strings.Replace(fixture(t, "bni_qris_sidebyside.txt"), "Total Rp14.000", "Total Rp14.500", 1)
	r, err := BNI{}.Parse(Input{Text: text}, time.UTC)
	if err != nil || r.Amount != 1450000 {
		t.Errorf("r=%+v err=%v", r, err)
	}
}

func TestBNIMonthsAndZones(t *testing.T) {
	base := fixture(t, "bni_qris_stacked.txt")
	cases := []struct {
		date, clock string
		want        time.Time
	}{
		{"5 Agu 2026", "08:05:09 WIB", time.Date(2026, 8, 5, 8, 5, 9, 0, time.FixedZone("", 7*3600))},
		{"17 Agustus 2026", "10:00 WITA", time.Date(2026, 8, 17, 10, 0, 0, 0, time.FixedZone("", 8*3600))},
		{"1 Mei 2026", "23:59:59 WIT", time.Date(2026, 5, 1, 23, 59, 59, 0, time.FixedZone("", 9*3600))},
		{"9 Okt 2026", "07:00:00", time.Date(2026, 10, 9, 7, 0, 0, 0, time.UTC)}, // no zone: configured loc
		{"31 Jan 2027", "00:00:01 WIB", time.Date(2027, 1, 31, 0, 0, 1, 0, time.FixedZone("", 7*3600))},
	}
	for _, c := range cases {
		text := strings.Replace(base, "Tanggal 23 Des 2026", "Tanggal "+c.date, 1)
		text = strings.Replace(text, "Waktu 17:23:51 WIB", "Waktu "+c.clock, 1)
		r, err := BNI{}.Parse(Input{Text: text}, time.UTC)
		if err != nil {
			t.Errorf("%s %s: %v", c.date, c.clock, err)
			continue
		}
		if !r.Time.Equal(c.want) {
			t.Errorf("%s %s: got %v want %v", c.date, c.clock, r.Time, c.want)
		}
	}
}

func TestBNIMissingDateFallsBack(t *testing.T) {
	text := strings.Replace(fixture(t, "bni_qris_stacked.txt"), "Tanggal 23 Des 2026\n", "", 1)
	r, err := BNI{}.Parse(Input{Text: text}, time.UTC)
	if err != nil || !r.Time.IsZero() {
		t.Errorf("r=%+v err=%v", r, err)
	}
}

func TestBNIErrors(t *testing.T) {
	base := fixture(t, "bni_qris_stacked.txt")
	cases := map[string]string{
		"not qris":        strings.NewReplacer("bayar pakai QRIS", "kirim uang", "Jenis transaksi QRIS", "Jenis transaksi TRANSFER").Replace(base),
		"no total":        strings.Replace(base, "Total Rp38.453", "", 1),
		"bad total":       strings.Replace(base, "Total Rp38.453", "Total Rp38.45", 1),
		"no recipient":    strings.Replace(base, "Penerima", "", 1),
		"bad month":       strings.Replace(base, "23 Des 2026", "23 Xyz 2026", 1),
		"impossible date": strings.Replace(base, "23 Des 2026", "31 Nov 2026", 1),
		"bad hour":        strings.Replace(base, "17:23:51", "25:00:00", 1),
		"empty":           "",
	}
	for name, text := range cases {
		_, err := BNI{}.Parse(Input{Text: text}, time.UTC)
		if err == nil {
			t.Errorf("%s: expected an error", name)
			continue
		}
		// errors are fixed strings: nothing from the email may leak into them
		for _, secret := range []string{"TOKO CONTOH", "NAMA PENGGUNA", "38.453"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: error %q contains email text", name, err)
			}
		}
	}
}

func TestBNIRegistered(t *testing.T) {
	r, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := r.Lookup("wondr@bni.co.id"); !ok || p.Name() != "bni-wondr" {
		t.Error("BNI parser must be in the default registry")
	}
	if _, ok := r.Lookup("wondr@bni.co.id.evil.example"); ok {
		t.Error("lookup must be exact")
	}
}

func TestBNIOtherTypes(t *testing.T) {
	wib := time.FixedZone("WIB", 7*3600)
	tests := []struct {
		file     string
		merchant string
		amount   int64
		when     time.Time
	}{
		{"bni_transfer.txt", "Transfer ke BUDI CONTOH", 4650000, time.Date(2026, 12, 23, 12, 38, 56, 0, wib)},
		{"bni_transfer_stacked.txt", "Transfer ke SITI CONTOH", 10250000, time.Date(2027, 1, 5, 9, 15, 0, 0, wib)},
		{"bni_topup.txt", "Top-up GoPay", 3000000, time.Date(2026, 12, 16, 14, 42, 14, 0, wib)},
		{"bni_va.txt", "VA KAPAL CONTOH", 32420000, time.Date(2026, 12, 20, 17, 11, 0, 0, wib)},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			r, err := BNI{}.Parse(Input{Text: fixture(t, tt.file)}, time.UTC)
			if err != nil {
				t.Fatal(err)
			}
			if r.Merchant != tt.merchant || r.Amount != tt.amount || r.Currency != "IDR" || r.Direction != model.Out {
				t.Errorf("got %+v", r)
			}
			if !r.Time.Equal(tt.when) {
				t.Errorf("time = %v, want %v", r.Time, tt.when)
			}
		})
	}
}

func TestBNIQuickAccessIsSkipped(t *testing.T) {
	_, err := BNI{}.Parse(Input{Text: fixture(t, "bni_ewallet_quick.txt")}, time.UTC)
	if !errors.Is(err, ErrSkip) {
		t.Fatalf("err = %v, want a skip", err)
	}
}

func TestBNIUnknownTypeStillUnparsed(t *testing.T) {
	text := "Terima uang berhasil!\nHai, NAMA PENGGUNA\nKamu baru aja menerima uang\nTotal Rp10.000\n"
	_, err := BNI{}.Parse(Input{Text: text}, time.UTC)
	if err == nil || errors.Is(err, ErrSkip) || strings.Contains(err.Error(), "NAMA") {
		t.Fatalf("err = %v", err)
	}
}
