package parser

import "testing"

func TestParseAmount(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		f      Format
		digits int
		want   int64
		bad    bool
	}{
		{"id with decimals", "Rp 1.500.000,00", FormatID, 2, 150000000, false},
		{"id no decimals", "Rp1.500.000", FormatID, 0, 1500000, false},
		{"id dotted prefix", "Rp. 25.000", FormatID, 0, 25000, false},
		{"id small", "Rp 500", FormatID, 0, 500, false},
		{"id one decimal", "IDR 1.234,5", FormatID, 2, 123450, false},
		{"us with decimals", "IDR 25,000.00", FormatUS, 2, 2500000, false},
		{"us no separators", "USD 1500000.5", FormatUS, 2, 150000050, false},
		{"us whole as minor 0", "IDR 25,000", FormatUS, 0, 25000, false},
		{"negative", "-Rp 10.000", FormatID, 0, -10000, false},
		{"trailing text", "Rp 10.000 berhasil", FormatID, 0, 10000, false},
		{"zero", "Rp 0", FormatID, 0, 0, false},
		{"ambiguous grouping id", "1.50", FormatID, 0, 0, true},
		{"bad leading group", "1234.567", FormatID, 0, 0, true},
		{"too many decimals", "1.000,123", FormatID, 2, 0, true},
		{"wrong separator style", "1,500.00", FormatID, 2, 0, true},
		{"no digits", "Rp -", FormatID, 0, 0, true},
		{"empty", "", FormatID, 0, 0, true},
		{"huge", "9999999999999999", FormatID, 0, 0, true},
		{"same separators", "1.000", Format{'.', '.'}, 0, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseAmount(tt.in, tt.f, tt.digits)
			if tt.bad {
				if err == nil {
					t.Fatalf("expected error, got %d", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}
}
