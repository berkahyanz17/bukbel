package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"bukbel/internal/httpx"
)

// OAuth turns a long-lived refresh token (from the one-time consent flow)
// into short-lived access tokens. Used for Gmail.
type OAuth struct {
	ClientID     string
	ClientSecret string
	RefreshToken string
	TokenURL     string // default: Google's token endpoint
	Doer         httpx.Doer
	Now          func() time.Time // for tests

	mu  sync.Mutex
	tok string
	exp time.Time
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
}

// Token implements TokenSource.
func (o *OAuth) Token(ctx context.Context) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := nowOr(o.Now)
	if o.tok != "" && now.Add(skew).Before(o.exp) {
		return o.tok, nil
	}
	endpoint := o.TokenURL
	if endpoint == "" {
		endpoint = defaultTokenURL
	}
	build := func() (*http.Request, error) {
		form := url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {o.RefreshToken},
			"client_id":     {o.ClientID},
			"client_secret": {o.ClientSecret},
		}
		req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return req, nil
	}
	var tr tokenResponse
	if err := o.Doer.JSON(ctx, build, &tr); err != nil {
		var se *httpx.StatusError
		if errors.As(err, &se) && strings.Contains(se.Body, "invalid_grant") {
			return "", errors.New("gmail refresh token rejected (invalid_grant): if the OAuth app is in Testing mode, " +
				"tokens expire after 7 days; set it to In production and authorize again")
		}
		return "", fmt.Errorf("refresh gmail token: %w", err)
	}
	if tr.AccessToken == "" {
		return "", errors.New("refresh gmail token: empty access_token")
	}
	o.tok = tr.AccessToken
	o.exp = now.Add(time.Duration(tr.ExpiresIn) * time.Second)
	return o.tok, nil
}
