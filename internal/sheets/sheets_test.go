package sheets

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"bukbel/internal/httpx"
	"bukbel/internal/model"
)

type fixedToken string

func (f fixedToken) Token(context.Context) (string, error) { return string(f), nil }

func newClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, Tokens: fixedToken("T"), Doer: httpx.Doer{MaxAttempts: 1}, SheetID: "SID"}
}

func TestReadColumn(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/spreadsheets/SID/values/'transactions'!A:A" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer T" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		if r.URL.Query().Get("valueRenderOption") != "UNFORMATTED_VALUE" {
			t.Error("must request unformatted values")
		}
		w.Write([]byte(`{"values":[["message_id"],["a@x"],[],["b@x"]]}`))
	})
	got, err := c.ReadColumn(context.Background(), "transactions", "A")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"message_id", "a@x", "", "b@x"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestReadColumnEmptySheet(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"range":"x"}`)) })
	got, err := c.ReadColumn(context.Background(), "transactions", "A")
	if err != nil || len(got) != 0 {
		t.Fatalf("got=%v err=%v", got, err)
	}
}

func TestReadAllKeepsNumbersExact(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"values":[["id","2026-12-20T10:00:00+07:00",25000,"IDR",true,1.5]]}`))
	})
	got, err := c.ReadAll(context.Background(), "transactions")
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"id", "2026-12-20T10:00:00+07:00", "25000", "IDR", "true", "1.5"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestAppendUsesRAW(t *testing.T) {
	var gotBody map[string]any
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, ":append") {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("valueInputOption") != "RAW" || q.Get("insertDataOption") != "INSERT_ROWS" {
			t.Errorf("query = %v", q)
		}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &gotBody)
		w.Write([]byte(`{}`))
	})
	rows := [][]any{{"id", int64(25000), "=HYPERLINK(\"http://evil\")"}}
	if err := c.Append(context.Background(), "it's tab", rows); err != nil {
		t.Fatal(err)
	}
	vals := gotBody["values"].([]any)[0].([]any)
	if vals[1].(float64) != 25000 || vals[2] != `=HYPERLINK("http://evil")` {
		t.Errorf("body = %v", gotBody)
	}
}

func TestAppendNoRowsMakesNoRequest(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected request") })
	if err := c.Append(context.Background(), "x", nil); err != nil {
		t.Fatal(err)
	}
}

func TestQuoteTab(t *testing.T) {
	if got := quoteTab("it's"); got != "'it''s'" {
		t.Errorf("got %s", got)
	}
}

func TestAppendError(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no access", http.StatusForbidden) })
	err := c.Append(context.Background(), "transactions", [][]any{{"a"}})
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v", err)
	}
}

func TestRows(t *testing.T) {
	loc := time.FixedZone("WIB", 7*3600)
	tx := model.Transaction{
		GmailID: "id@x", Time: time.Date(2026, 12, 20, 14, 36, 0, 0, loc), Amount: 25000,
		Currency: "IDR", Direction: model.Out, Merchant: "KAI Access", Category: "transport", Bank: "demo",
	}
	row := TransactionRow(tx)
	if len(row) != len(TransactionsHeader) {
		t.Fatalf("row has %d cols, header has %d", len(row), len(TransactionsHeader))
	}
	if row[0] != "id@x" || row[1] != "2026-12-20T14:36:00+07:00" || row[2] != int64(25000) || row[4] != "out" {
		t.Errorf("row = %v", row)
	}
	long := strings.Repeat("é", 300)
	u := UnparsedRow("id", time.Unix(0, 0).UTC(), "from", long, "bad")
	if len(u) != len(UnparsedHeader) || len(u[3].(string)) > maxCell {
		t.Errorf("unparsed row = %v", u)
	}
}

func TestBatchUpdate(t *testing.T) {
	var bodies []map[string]any
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/spreadsheets/SID/values:batchUpdate" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		w.Write([]byte(`{}`))
	})
	ups := make([]CellUpdate, 0, 501)
	for i := 0; i < 501; i++ {
		ups = append(ups, CellUpdate{Cell: "G2", Value: "=HYPERLINK(1)"})
	}
	if err := c.BatchUpdate(context.Background(), "transactions", ups); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 {
		t.Fatalf("calls = %d, want 2 (500 + 1)", len(bodies))
	}
	if bodies[0]["valueInputOption"] != "RAW" {
		t.Error("must write RAW so text is never a formula")
	}
	first := bodies[0]["data"].([]any)[0].(map[string]any)
	if first["range"] != "'transactions'!G2" {
		t.Errorf("range = %v", first["range"])
	}
}
