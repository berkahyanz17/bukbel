// Package httpx is a small JSON-over-HTTP helper with retries, shared by
// the auth, gmail and sheets packages.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const maxBody = 16 << 20 // 16 MiB

// StatusError is returned for a non-2xx response that is not retried
// (or is still failing after the last retry).
type StatusError struct {
	Code int
	Body string // truncated
}

func (e *StatusError) Error() string { return fmt.Sprintf("http %d: %s", e.Code, e.Body) }

// Doer sends requests and decodes JSON responses. The zero value works
// (3 attempts, no wait between them); use Default for production.
type Doer struct {
	HTTP        *http.Client
	MaxAttempts int           // total tries, default 3
	Backoff     time.Duration // wait before retry n is Backoff * 2^(n-1)
}

// Default is the production configuration.
func Default() Doer {
	return Doer{HTTP: &http.Client{Timeout: 30 * time.Second}, MaxAttempts: 3, Backoff: 500 * time.Millisecond}
}

// JSON builds a request with build (called once per attempt so bodies can
// be re-sent), sends it, and decodes a 2xx response into out (may be nil).
// Network errors, 429 and 5xx are retried; other statuses are not.
func (d Doer) JSON(ctx context.Context, build func() (*http.Request, error), out any) error {
	attempts := d.MaxAttempts
	if attempts < 1 {
		attempts = 3
	}
	hc := d.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	var last error
	for i := 0; i < attempts; i++ {
		if i > 0 {
			if err := sleep(ctx, d.Backoff<<(i-1)); err != nil {
				return err
			}
		}
		req, err := build()
		if err != nil {
			return err
		}
		resp, err := hc.Do(req.WithContext(ctx))
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = err
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		resp.Body.Close()
		if rerr != nil {
			last = rerr
			continue
		}
		if len(body) > maxBody {
			return errors.New("response too large")
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if out == nil {
				return nil
			}
			if err := json.Unmarshal(body, out); err != nil {
				return fmt.Errorf("decode response: %w", err)
			}
			return nil
		}
		se := &StatusError{Code: resp.StatusCode, Body: truncate(string(body), 300)}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			last = se
			continue
		}
		return se
	}
	return fmt.Errorf("giving up after %d attempts: %w", attempts, last)
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
