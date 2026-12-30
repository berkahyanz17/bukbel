package pipeline

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"bukbel/internal/category"
	"bukbel/internal/gmail"
	"bukbel/internal/httpx"
	"bukbel/internal/parser"
	"bukbel/internal/sheets"
)

type tok string

func (t tok) Token(context.Context) (string, error) { return string(t), nil }

// TestEndToEndAgainstFakeGoogle runs the real Gmail and Sheets clients and
// the pipeline against local servers that imitate the two APIs.
func TestEndToEndAgainstFakeGoogle(t *testing.T) {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	mkMsg := func(id, auth, body string) map[string]any {
		return map[string]any{
			"id": id, "internalDate": "1766307600000",
			"payload": map[string]any{
				"mimeType": "text/plain",
				"headers": []map[string]string{
					{"name": "Authentication-Results", "value": auth},
					{"name": "From", "value": "Demo Bank <" + parser.DemoSender + ">"},
					{"name": "Subject", "value": "Notification"},
					{"name": "Message-ID", "value": "<" + id + "@demobank.invalid>"},
				},
				"body": map[string]string{"data": enc(body)},
			},
		}
	}
	msgs := map[string]map[string]any{
		"g1": mkMsg("g1", "mx.google.com; dkim=pass; dmarc=pass", pay("20 Dec 2026 14:36", "25,000.00", "KAI Access")),
		"g2": mkMsg("g2", "mx.google.com; dkim=fail; dmarc=fail", pay("20 Dec 2026 15:00", "1,000.00", "Forged")),
		"g3": mkMsg("g3", "mx.google.com; dkim=pass", "Your OTP is 123456"),
	}
	var getCount int
	gmailSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gm" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/users/me/messages" {
			json.NewEncoder(w).Encode(map[string]any{"messages": []map[string]string{{"id": "g3"}, {"id": "g2"}, {"id": "g1"}}})
			return
		}
		getCount++
		id := strings.TrimPrefix(r.URL.Path, "/users/me/messages/")
		json.NewEncoder(w).Encode(msgs[id])
	}))
	defer gmailSrv.Close()

	var mu sync.Mutex
	tabs := map[string][][]any{}
	sheetsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer sh" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/spreadsheets/SID/values/")
		tab := strings.Trim(strings.SplitN(path, "!", 2)[0], "'")
		switch r.Method {
		case http.MethodGet:
			var vals [][]any
			for _, row := range tabs[tab] {
				vals = append(vals, []any{row[0]})
			}
			json.NewEncoder(w).Encode(map[string]any{"values": vals})
		case http.MethodPost:
			if r.URL.Query().Get("valueInputOption") != "RAW" {
				t.Error("append must use RAW")
			}
			var body struct{ Values [][]any }
			json.NewDecoder(r.Body).Decode(&body)
			tabs[tab] = append(tabs[tab], body.Values...)
			w.Write([]byte(`{}`))
		}
	}))
	defer sheetsSrv.Close()

	reg, _ := parser.NewRegistry(parser.Demo{})
	cats, _ := category.Load(strings.NewReader(`[{"match":"kai","category":"transport"}]`))
	doer := httpx.Doer{MaxAttempts: 1}
	p := &Pipeline{
		Mail:    &gmail.Client{BaseURL: gmailSrv.URL, Doer: doer, Tokens: tok("gm")},
		Store:   &sheets.Client{BaseURL: sheetsSrv.URL, Doer: doer, Tokens: tok("sh"), SheetID: "SID"},
		Parsers: reg, Cats: cats, Label: "bukbel", Lookback: 30, Loc: wib,
	}

	res, err := p.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 1 || res.Unparsed != 1 || res.Skipped != 1 {
		t.Fatalf("res = %+v", res)
	}
	tx := tabs[sheets.TabTransactions]
	if len(tx) != 2 || tx[1][0] != "g1" || tx[1][1] != "2026-12-20T14:36:00+07:00" || tx[1][2].(float64) != 2500000 || tx[1][6] != "transport" {
		t.Errorf("transactions = %v", tx)
	}
	if u := tabs[sheets.TabUnparsed]; len(u) != 2 || u[1][0] != "g2" || !strings.Contains(u[1][4].(string), "authentication") {
		t.Errorf("unparsed = %v", u)
	}
	if s := tabs[sheets.TabSkipped]; len(s) != 2 || s[1][0] != "g3" {
		t.Errorf("skipped = %v", s)
	}

	before := getCount
	res, err = p.Run(context.Background())
	if err != nil || res.Known != 3 || res.Added != 0 || getCount != before {
		t.Errorf("rerun: res=%+v err=%v extra gets=%d", res, err, getCount-before)
	}
}
