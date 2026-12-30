package pipeline

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"bukbel/internal/category"
	"bukbel/internal/gmail"
	"bukbel/internal/httpx"
	"bukbel/internal/parser"
)

// TestBNIHTMLThroughRealPipeline sends an HTML-only BNI email (reconstructed
// and redacted) through the real Gmail decoding, the default parsers and the
// pipeline, to check that the HTML-to-text step and the BNI parser agree
// about the two-column layout.
func TestBNIHTMLThroughRealPipeline(t *testing.T) {
	htmlBody, err := os.ReadFile("../parser/testdata/bni_qris.html")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := os.ReadFile("../../config/categories.json")
	if err != nil {
		t.Fatal(err)
	}
	cats, err := category.Load(strings.NewReader(string(rules)))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := parser.Default()
	if err != nil {
		t.Fatal(err)
	}

	msg := map[string]any{
		"id": "bni1", "internalDate": "1766463700000",
		"payload": map[string]any{
			"mimeType": "text/html",
			"headers": []map[string]string{
				{"name": "Authentication-Results", "value": "mx.google.com; dkim=pass header.i=@bni.co.id; spf=pass; dmarc=pass"},
				{"name": "From", "value": "\"wondr@bni.co.id\" <wondr@bni.co.id>"},
				{"name": "Subject", "value": "Transaksi berhasil!"},
			},
			"body": map[string]string{"data": base64.RawURLEncoding.EncodeToString(htmlBody)},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users/me/messages" {
			json.NewEncoder(w).Encode(map[string]any{"messages": []map[string]string{{"id": "bni1"}}})
			return
		}
		json.NewEncoder(w).Encode(msg)
	}))
	defer srv.Close()

	s := &fakeStore{}
	p := &Pipeline{
		Mail:    &gmail.Client{BaseURL: srv.URL, Doer: httpx.Doer{MaxAttempts: 1}, Tokens: tok("x")},
		Store:   s,
		Parsers: reg, Cats: cats, Label: "bukbel", Lookback: 30, Loc: wib,
	}
	res, err := p.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 1 || res.Unparsed != 0 {
		t.Fatalf("res = %+v; unparsed tab = %v", res, s.tabs["unparsed"])
	}
	row := s.tabs["transactions"][1]
	want := []any{"bni1", "2026-12-23T11:00:56+07:00", int64(1400000), "IDR", "out", "Warung Contoh, KOTA", "food", "bni-wondr"}
	for i := range want {
		if row[i] != want[i] {
			t.Errorf("col %d = %v, want %v", i, row[i], want[i])
		}
	}
}
