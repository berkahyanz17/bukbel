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
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bukbel/internal/httpx"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestOAuthRefreshAndCache(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		f := r.PostForm
		if f.Get("grant_type") != "refresh_token" || f.Get("refresh_token") != "rt" ||
			f.Get("client_id") != "cid" || f.Get("client_secret") != "sec" {
			t.Errorf("bad form: %v", f)
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": "tok" + string(rune('0'+hits.Load())), "expires_in": 3600})
	}))
	defer srv.Close()

	clk := &clock{t: time.Unix(1_000_000, 0)}
	o := &OAuth{ClientID: "cid", ClientSecret: "sec", RefreshToken: "rt", TokenURL: srv.URL, Now: clk.now}
	ctx := context.Background()

	a, err := o.Token(ctx)
	if err != nil || a != "tok1" {
		t.Fatalf("first: %q %v", a, err)
	}
	b, _ := o.Token(ctx)
	if b != "tok1" || hits.Load() != 1 {
		t.Errorf("expected cached token, hits=%d", hits.Load())
	}
	clk.t = clk.t.Add(3600*time.Second - 30*time.Second) // inside the skew window
	c, _ := o.Token(ctx)
	if c != "tok2" || hits.Load() != 2 {
		t.Errorf("expected refresh, got %q hits=%d", c, hits.Load())
	}
}

func TestOAuthInvalidGrantHint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error":"invalid_grant","error_description":"Token has been expired or revoked."}`))
	}))
	defer srv.Close()
	o := &OAuth{RefreshToken: "SECRET-RT", TokenURL: srv.URL}
	_, err := o.Token(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Testing mode") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "SECRET-RT") {
		t.Error("error leaks the refresh token")
	}
}

func testKeyJSON(t *testing.T, tokenURI string) ([]byte, *rsa.PublicKey) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	m := map[string]string{"type": "service_account", "client_email": "svc@proj.iam.gserviceaccount.com", "private_key": string(pemKey)}
	if tokenURI != "" {
		m["token_uri"] = tokenURI
	}
	b, _ := json.Marshal(m)
	return b, &k.PublicKey
}

func TestServiceAccountJWT(t *testing.T) {
	keyJSON, pub := testKeyJSON(t, "")
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		r.ParseForm()
		if r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			t.Errorf("grant_type = %q", r.PostForm.Get("grant_type"))
		}
		parts := strings.Split(r.PostForm.Get("assertion"), ".")
		if len(parts) != 3 {
			t.Fatalf("jwt parts = %d", len(parts))
		}
		sig, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
			t.Errorf("signature invalid: %v", err)
		}
		raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var c struct {
			Iss, Scope, Aud string
			Iat, Exp        int64
		}
		json.Unmarshal(raw, &c)
		if c.Iss != "svc@proj.iam.gserviceaccount.com" || c.Scope != "scope-x" || c.Aud != "https://oauth2.googleapis.com/token" {
			t.Errorf("claims = %+v", c)
		}
		if c.Exp-c.Iat != 3600 {
			t.Errorf("lifetime = %d", c.Exp-c.Iat)
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": "sa-tok", "expires_in": 3600})
	}))
	defer srv.Close()

	sa, err := NewServiceAccount(keyJSON, "scope-x")
	if err != nil {
		t.Fatal(err)
	}
	// requests go to the fake server, while the signed aud stays Google's
	sa.Doer = httpx.Doer{HTTP: &http.Client{Transport: redirectTo(srv.URL)}}
	tok, err := sa.Token(context.Background())
	if err != nil || tok != "sa-tok" {
		t.Fatalf("tok=%q err=%v", tok, err)
	}
	if _, err := sa.Token(context.Background()); err != nil || hits.Load() != 1 {
		t.Errorf("expected cache, hits=%d err=%v", hits.Load(), err)
	}
}

// redirectTo rewrites every request to the test server.
type redirectTo string

func (r redirectTo) RoundTrip(req *http.Request) (*http.Response, error) {
	u := string(r)
	req2 := req.Clone(req.Context())
	req2.URL.Scheme = "http"
	req2.URL.Host = strings.TrimPrefix(u, "http://")
	return http.DefaultTransport.RoundTrip(req2)
}

func TestServiceAccountRejectsBadKeys(t *testing.T) {
	good, _ := testKeyJSON(t, "")
	evil, _ := testKeyJSON(t, "https://evil.example.com/token")
	plain, _ := testKeyJSON(t, "http://oauth2.googleapis.com/token")
	cases := map[string][]byte{
		"not json":      []byte("nope"),
		"wrong type":    []byte(`{"type":"authorized_user"}`),
		"bad pem":       []byte(`{"type":"service_account","client_email":"a@b","private_key":"x"}`),
		"evil host":     evil,
		"http scheme":   plain,
		"missing email": []byte(`{"type":"service_account","private_key":"x"}`),
	}
	for name, in := range cases {
		if _, err := NewServiceAccount(in, "s"); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if _, err := NewServiceAccount(good, "s"); err != nil {
		t.Errorf("good key rejected: %v", err)
	}
}
