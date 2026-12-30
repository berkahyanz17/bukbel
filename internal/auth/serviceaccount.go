package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"bukbel/internal/httpx"
)

// ServiceAccount signs a JWT with the service account's private key
// (RS256, stdlib crypto only) and exchanges it for an access token.
// Used for Sheets.
type ServiceAccount struct {
	Email    string
	Scope    string
	TokenURI string
	Doer     httpx.Doer
	Now      func() time.Time // for tests

	key *rsa.PrivateKey
	mu  sync.Mutex
	tok string
	exp time.Time
}

type saKey struct {
	Type        string `json:"type"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// NewServiceAccount parses a service account JSON key. Error messages
// never include key material.
func NewServiceAccount(keyJSON []byte, scope string) (*ServiceAccount, error) {
	var k saKey
	if err := json.Unmarshal(keyJSON, &k); err != nil {
		return nil, errors.New("service account key is not valid JSON")
	}
	if k.Type != "service_account" || k.ClientEmail == "" || k.PrivateKey == "" {
		return nil, errors.New("service account key is missing type, client_email or private_key")
	}
	block, _ := pem.Decode([]byte(k.PrivateKey))
	if block == nil {
		return nil, errors.New("service account private_key is not PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("service account private_key is not a valid PKCS#8 key")
	}
	rk, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("service account private_key is not an RSA key")
	}
	uri := k.TokenURI
	if uri == "" {
		uri = defaultTokenURL
	}
	// The signed JWT is sent to this URL, so only accept Google's hosts.
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "https" || (u.Host != "oauth2.googleapis.com" && u.Host != "accounts.google.com") {
		return nil, errors.New("service account token_uri is not a Google https endpoint")
	}
	return &ServiceAccount{Email: k.ClientEmail, Scope: scope, TokenURI: uri, key: rk}, nil
}

// Token implements TokenSource.
func (s *ServiceAccount) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := nowOr(s.Now)
	if s.tok != "" && now.Add(skew).Before(s.exp) {
		return s.tok, nil
	}
	build := func() (*http.Request, error) {
		assertion, err := s.assertion(now)
		if err != nil {
			return nil, err
		}
		form := url.Values{
			"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
			"assertion":  {assertion},
		}
		req, err := http.NewRequest(http.MethodPost, s.TokenURI, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return req, nil
	}
	var tr tokenResponse
	if err := s.Doer.JSON(ctx, build, &tr); err != nil {
		return "", fmt.Errorf("service account token: %w", err)
	}
	if tr.AccessToken == "" {
		return "", errors.New("service account token: empty access_token")
	}
	s.tok = tr.AccessToken
	s.exp = now.Add(time.Duration(tr.ExpiresIn) * time.Second)
	return s.tok, nil
}

func (s *ServiceAccount) assertion(now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(struct {
		Iss   string `json:"iss"`
		Scope string `json:"scope"`
		Aud   string `json:"aud"`
		Iat   int64  `json:"iat"`
		Exp   int64  `json:"exp"`
	}{s.Email, s.Scope, s.TokenURI, now.Unix(), now.Add(time.Hour).Unix()})
	if err != nil {
		return "", err
	}
	input := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", errors.New("sign jwt failed")
	}
	return input + "." + enc.EncodeToString(sig), nil
}
