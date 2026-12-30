// Package gmail is a read-only Gmail REST client (scope gmail.readonly).
// It can list and fetch messages and nothing else: no send, label, modify
// or delete calls exist here, so fetching never changes read/unread state.
package gmail

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bukbel/internal/auth"
	"bukbel/internal/httpx"
)

const defaultBaseURL = "https://gmail.googleapis.com/gmail/v1"

// Client talks to the Gmail API.
type Client struct {
	BaseURL string // default: Gmail API v1
	Doer    httpx.Doer
	Tokens  auth.TokenSource
}

// Message is a fetched email, reduced to what parsers need.
type Message struct {
	ID        string    // Gmail's own id
	MessageID string    // RFC 822 Message-ID without <>, the dedup key
	From      string    // raw From header, decoded
	FromAddr  string    // lowercased address only
	Subject   string    // decoded
	Date      time.Time // Date header (zero if unparseable)
	Received  time.Time // when Gmail received it
	Text      string    // plain text body

	// Taken from the Authentication-Results header Gmail adds on receipt
	// (the topmost one). Parsers' callers should require one of these so a
	// spoofed "bank" email cannot inject fake transactions.
	DKIMPass  bool
	SPFPass   bool
	DMARCPass bool
}

type header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type payload struct {
	MimeType string   `json:"mimeType"`
	Filename string   `json:"filename"`
	Headers  []header `json:"headers"`
	Body     struct {
		Data string `json:"data"`
	} `json:"body"`
	Parts []payload `json:"parts"`
}

func (p *payload) header(name string) string {
	for _, h := range p.Headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

type rawMessage struct {
	ID           string  `json:"id"`
	InternalDate string  `json:"internalDate"`
	Payload      payload `json:"payload"`
}

type listResponse struct {
	Messages []struct {
		ID string `json:"id"`
	} `json:"messages"`
	NextPageToken string `json:"nextPageToken"`
}

func (c *Client) base() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return defaultBaseURL
}

func (c *Client) get(ctx context.Context, u string, out any) error {
	build := func() (*http.Request, error) {
		tok, err := c.Tokens.Token(ctx)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		return req, nil
	}
	return c.Doer.JSON(ctx, build, out)
}

// ListIDs returns up to limit message ids matching a Gmail search query
// (for example `label:bukbel`), newest first.
func (c *Client) ListIDs(ctx context.Context, query string, limit int) ([]string, error) {
	if limit < 1 {
		return nil, errors.New("limit must be positive")
	}
	var ids []string
	page := ""
	for len(ids) < limit {
		q := url.Values{"q": {query}, "maxResults": {strconv.Itoa(min(limit-len(ids), 100))}}
		if page != "" {
			q.Set("pageToken", page)
		}
		var lr listResponse
		if err := c.get(ctx, c.base()+"/users/me/messages?"+q.Encode(), &lr); err != nil {
			return nil, fmt.Errorf("list messages: %w", err)
		}
		for _, m := range lr.Messages {
			ids = append(ids, m.ID)
		}
		if lr.NextPageToken == "" {
			break
		}
		page = lr.NextPageToken
	}
	if len(ids) > limit {
		ids = ids[:limit]
	}
	return ids, nil
}

// Get fetches and decodes one message.
func (c *Client) Get(ctx context.Context, id string) (*Message, error) {
	var rm rawMessage
	u := c.base() + "/users/me/messages/" + url.PathEscape(id) + "?format=full"
	if err := c.get(ctx, u, &rm); err != nil {
		return nil, fmt.Errorf("get message %s: %w", id, err)
	}
	return convert(&rm), nil
}

var reAuth = func(k string) *regexp.Regexp { return regexp.MustCompile(`(?i)\b` + k + `=pass\b`) }

var (
	reDKIM  = reAuth("dkim")
	reSPF   = reAuth("spf")
	reDMARC = reAuth("dmarc")
	dec     = decoder()
)

func convert(rm *rawMessage) *Message {
	p := &rm.Payload
	m := &Message{ID: rm.ID, Text: bodyText(p)}

	m.MessageID = strings.Trim(strings.TrimSpace(p.header("Message-ID")), "<>")
	if m.MessageID == "" {
		m.MessageID = "gmail:" + rm.ID
	}
	m.From = decodeHeader(p.header("From"))
	m.FromAddr = strings.ToLower(strings.TrimSpace(m.From))
	if a, err := mail.ParseAddress(p.header("From")); err == nil {
		m.FromAddr = strings.ToLower(a.Address)
	}
	m.Subject = decodeHeader(p.header("Subject"))
	if t, err := mail.ParseDate(p.header("Date")); err == nil {
		m.Date = t
	}
	if ms, err := strconv.ParseInt(rm.InternalDate, 10, 64); err == nil {
		m.Received = time.UnixMilli(ms)
	}
	// First Authentication-Results header only: Gmail prepends its own, and
	// any later ones may have been written by the sender.
	for _, h := range p.Headers {
		if strings.EqualFold(h.Name, "Authentication-Results") {
			m.DKIMPass = reDKIM.MatchString(h.Value)
			m.SPFPass = reSPF.MatchString(h.Value)
			m.DMARCPass = reDMARC.MatchString(h.Value)
			break
		}
	}
	return m
}
