package gmail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bukbel/internal/httpx"
)

type fixedToken string

func (f fixedToken) Token(context.Context) (string, error) { return string(f), nil }

func b64u(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func TestHTMLToText(t *testing.T) {
	in := `<html><head><style>p{color:red}</style></head><body>
	<!-- hidden -->
	<table><tr><td>Amount</td><td>Rp&nbsp;25.000</td></tr>
	<tr><td>Merchant</td><td>KAI &amp; Co</td></tr></table>
	<p>Thank   you<br>bye</p><script>alert(1)</script></body></html>`
	want := "Amount Rp 25.000\nMerchant KAI & Co\nThank you\nbye"
	if got := htmlToText(in); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestDecodeCharset(t *testing.T) {
	if got := decodeCharset([]byte{0x63, 0x61, 0x66, 0xe9}, "iso-8859-1"); got != "café" {
		t.Errorf("latin1 = %q", got)
	}
	if got := decodeCharset([]byte("héllo"), "utf-8"); got != "héllo" {
		t.Errorf("utf8 = %q", got)
	}
	if got := decodeCharset([]byte{0x68, 0xff, 0x69}, ""); !strings.Contains(got, "h") || !strings.Contains(got, "i") {
		t.Errorf("invalid = %q", got)
	}
}

func TestDecodeDataPadding(t *testing.T) {
	for _, s := range []string{"aGk", "aGk=", "aGVsbG8", "aGVsbG8="} {
		if _, err := decodeData(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestConvertHTMLOnly(t *testing.T) {
	rm := &rawMessage{
		ID:           "abc",
		InternalDate: "1766307600000",
		Payload: payload{
			MimeType: "multipart/alternative",
			Headers: []header{
				{Name: "Authentication-Results", Value: "mx.google.com; dkim=pass header.i=@bank.example; spf=pass; dmarc=pass (p=REJECT)"},
				{Name: "Authentication-Results", Value: "evil; dkim=fail; dmarc=fail"},
				{Name: "Message-ID", Value: "<id-1@bank.example>"},
				{Name: "From", Value: `"Bank Notif" <Notif@Bank.Example>`},
				{Name: "Subject", Value: "=?UTF-8?B?UGVtYmF5YXJhbiBiZXJoYXNpbCDinIU=?="},
				{Name: "Date", Value: "Sun, 21 Dec 2026 10:00:00 +0700"},
			},
			Parts: []payload{
				{MimeType: "text/html", Body: struct {
					Data string `json:"data"`
				}{Data: b64u("<p>Rp 25.000</p>")}},
				{MimeType: "application/pdf", Filename: "x.pdf", Body: struct {
					Data string `json:"data"`
				}{Data: b64u("ignored")}},
			},
		},
	}
	m := convert(rm)
	if m.MessageID != "id-1@bank.example" || m.FromAddr != "notif@bank.example" {
		t.Errorf("ids: %q %q", m.MessageID, m.FromAddr)
	}
	if m.Subject != "Pembayaran berhasil ✅" {
		t.Errorf("subject = %q", m.Subject)
	}
	if m.Text != "Rp 25.000" {
		t.Errorf("text = %q", m.Text)
	}
	if !m.DKIMPass || !m.SPFPass || !m.DMARCPass {
		t.Errorf("auth flags = %v %v %v (must come from first header)", m.DKIMPass, m.SPFPass, m.DMARCPass)
	}
	if m.Date.IsZero() || m.Received.IsZero() {
		t.Error("dates not parsed")
	}
}

func TestConvertPrefersPlainAndFallsBackID(t *testing.T) {
	rm := &rawMessage{ID: "zzz", Payload: payload{
		MimeType: "multipart/alternative",
		Parts: []payload{
			{MimeType: "text/plain", Body: struct {
				Data string `json:"data"`
			}{Data: b64u("plain wins")}},
			{MimeType: "text/html", Body: struct {
				Data string `json:"data"`
			}{Data: b64u("<b>html loses</b>")}},
		},
	}}
	m := convert(rm)
	if m.Text != "plain wins" {
		t.Errorf("text = %q", m.Text)
	}
	if m.MessageID != "gmail:zzz" {
		t.Errorf("fallback id = %q", m.MessageID)
	}
	if m.DMARCPass || m.DKIMPass {
		t.Error("no auth header means no pass flags")
	}
}

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, Tokens: fixedToken("T"), Doer: httpx.Doer{MaxAttempts: 1}}
}

func TestListIDsPagination(t *testing.T) {
	var calls int
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer T" {
			t.Errorf("auth header = %q", r.Header.Get("Authorization"))
		}
		if r.URL.Path != "/users/me/messages" || r.URL.Query().Get("q") != "label:bukbel" {
			t.Errorf("url = %s", r.URL)
		}
		if r.URL.Query().Get("pageToken") == "" {
			json.NewEncoder(w).Encode(map[string]any{
				"messages":      []map[string]string{{"id": "a"}, {"id": "b"}},
				"nextPageToken": "p2",
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"messages": []map[string]string{{"id": "c"}, {"id": "d"}}})
	})
	ids, err := c.ListIDs(context.Background(), "label:bukbel", 3)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ids, ",") != "a,b,c" || calls != 2 {
		t.Errorf("ids=%v calls=%d", ids, calls)
	}
}

func TestListIDsEmpty(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"resultSizeEstimate":0}`)) })
	ids, err := c.ListIDs(context.Background(), "label:bukbel", 10)
	if err != nil || len(ids) != 0 {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
}

func TestGetOnlyReadsAndErrors(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s; the client must be read-only", r.Method)
		}
		if r.URL.Path == "/users/me/messages/missing" {
			http.Error(w, `{"error":{"code":404}}`, http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("format") != "full" {
			t.Errorf("format = %q", r.URL.Query().Get("format"))
		}
		json.NewEncoder(w).Encode(map[string]any{
			"id": "m1", "internalDate": "1766307600000",
			"payload": map[string]any{
				"mimeType": "text/plain",
				"headers":  []map[string]string{{"name": "Message-Id", "value": "<q@x>"}},
				"body":     map[string]string{"data": b64u("hello")},
			},
		})
	})
	m, err := c.Get(context.Background(), "m1")
	if err != nil || m.Text != "hello" || m.MessageID != "q@x" {
		t.Fatalf("m=%+v err=%v", m, err)
	}
	if _, err := c.Get(context.Background(), "missing"); err == nil {
		t.Fatal("expected error for 404")
	}
}
