// Package auth fetches Google OAuth access tokens.
package auth

import (
	"context"
	"time"
)

// TokenSource returns a valid access token, refreshing it when needed.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

const (
	defaultTokenURL = "https://oauth2.googleapis.com/token"
	// refresh a minute early so a token never expires mid-request
	skew = time.Minute
)

func nowOr(f func() time.Time) time.Time {
	if f != nil {
		return f()
	}
	return time.Now()
}
