// Package sheets is a minimal Google Sheets v4 values client.
package sheets

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"bukbel/internal/auth"
	"bukbel/internal/httpx"
)

const defaultBaseURL = "https://sheets.googleapis.com/v4"

// Client reads and appends rows in one spreadsheet.
type Client struct {
	BaseURL string // default: Sheets API v4
	Doer    httpx.Doer
	Tokens  auth.TokenSource
	SheetID string
}

func (c *Client) base() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return defaultBaseURL
}

// quoteTab makes a tab name safe inside an A1 range.
func quoteTab(tab string) string { return "'" + strings.ReplaceAll(tab, "'", "''") + "'" }

func (c *Client) valuesURL(a1 string) string {
	return c.base() + "/spreadsheets/" + url.PathEscape(c.SheetID) + "/values/" + url.PathEscape(a1)
}

func (c *Client) do(ctx context.Context, method, u string, body any, out any) error {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	build := func() (*http.Request, error) {
		tok, err := c.Tokens.Token(ctx)
		if err != nil {
			return nil, err
		}
		var rd *bytes.Reader
		if raw != nil {
			rd = bytes.NewReader(raw)
		} else {
			rd = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, u, rd)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if raw != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		return req, nil
	}
	return c.Doer.JSON(ctx, build, out)
}

type valueRange struct {
	Values [][]json.RawMessage `json:"values"`
}

// ReadColumn returns every cell of one column (for example "A") of a tab,
// header included. Numbers come back as their raw text.
func (c *Client) ReadColumn(ctx context.Context, tab, col string) ([]string, error) {
	rows, err := c.read(ctx, quoteTab(tab)+"!"+col+":"+col)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if len(r) == 0 {
			out = append(out, "")
			continue
		}
		out = append(out, r[0])
	}
	return out, nil
}

// ReadAll returns every row of a tab, header included. Values are
// unformatted: numbers keep their exact text (25000, not "25,000").
func (c *Client) ReadAll(ctx context.Context, tab string) ([][]string, error) {
	return c.read(ctx, quoteTab(tab))
}

func (c *Client) read(ctx context.Context, a1 string) ([][]string, error) {
	q := url.Values{"majorDimension": {"ROWS"}, "valueRenderOption": {"UNFORMATTED_VALUE"}}
	var vr valueRange
	if err := c.do(ctx, http.MethodGet, c.valuesURL(a1)+"?"+q.Encode(), nil, &vr); err != nil {
		return nil, fmt.Errorf("read %s: %w", a1, err)
	}
	rows := make([][]string, len(vr.Values))
	for i, r := range vr.Values {
		rows[i] = make([]string, len(r))
		for j, cell := range r {
			var s string
			if err := json.Unmarshal(cell, &s); err != nil {
				s = string(cell) // number or bool: keep exact text
			}
			rows[i][j] = s
		}
	}
	return rows, nil
}

// Append adds rows after the last row of a tab. Values are written with
// valueInputOption=RAW, so text from emails is stored as text and can
// never be evaluated as a formula.
func (c *Client) Append(ctx context.Context, tab string, rows [][]any) error {
	if len(rows) == 0 {
		return nil
	}
	q := url.Values{"valueInputOption": {"RAW"}, "insertDataOption": {"INSERT_ROWS"}}
	u := c.valuesURL(quoteTab(tab)+"!A:A") + ":append?" + q.Encode()
	body := map[string]any{"majorDimension": "ROWS", "values": rows}
	if err := c.do(ctx, http.MethodPost, u, body, nil); err != nil {
		return fmt.Errorf("append to %s: %w", tab, err)
	}
	return nil
}

// CellUpdate sets one cell of a tab, for example Cell "G5".
type CellUpdate struct {
	Cell  string
	Value string
}

const maxUpdatesPerCall = 500

// BatchUpdate overwrites single cells. Values are written RAW, like Append.
func (c *Client) BatchUpdate(ctx context.Context, tab string, updates []CellUpdate) error {
	for start := 0; start < len(updates); start += maxUpdatesPerCall {
		end := start + maxUpdatesPerCall
		if end > len(updates) {
			end = len(updates)
		}
		data := make([]map[string]any, 0, end-start)
		for _, u := range updates[start:end] {
			data = append(data, map[string]any{
				"range":  quoteTab(tab) + "!" + u.Cell,
				"values": [][]any{{u.Value}},
			})
		}
		body := map[string]any{"valueInputOption": "RAW", "data": data}
		u := c.base() + "/spreadsheets/" + url.PathEscape(c.SheetID) + "/values:batchUpdate"
		if err := c.do(ctx, http.MethodPost, u, body, nil); err != nil {
			return fmt.Errorf("update %s: %w", tab, err)
		}
	}
	return nil
}
