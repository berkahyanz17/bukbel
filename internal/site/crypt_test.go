package site

import (
	"bytes"
	"strings"
	"testing"
)

const pass = "correct horse battery staple"

func TestRoundTrip(t *testing.T) {
	msg := []byte(`{"tx":[{"a":25000,"m":"KAI Access"}]}`)
	env, err := Encrypt(msg, pass)
	if err != nil {
		t.Fatal(err)
	}
	if env.V != 1 || env.Iter != Iterations {
		t.Errorf("envelope header = %+v", env)
	}
	got, err := Decrypt(env, pass)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, msg) {
		t.Errorf("got %q", got)
	}
}

func TestWrongPassphrase(t *testing.T) {
	env, err := Encrypt([]byte("secret"), pass)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Decrypt(env, pass+"x"); err == nil {
		t.Fatal("wrong passphrase must fail")
	}
}

func TestTamperFails(t *testing.T) {
	env, err := Encrypt([]byte("secret data here"), pass)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := b64.DecodeString(env.CT)
	raw[0] ^= 1
	env.CT = b64.EncodeToString(raw)
	if _, err := Decrypt(env, pass); err == nil {
		t.Fatal("tampered ciphertext must fail")
	}
}

func TestFreshSaltAndIV(t *testing.T) {
	a, _ := Encrypt([]byte("x"), pass)
	b, _ := Encrypt([]byte("x"), pass)
	if a.Salt == b.Salt || a.IV == b.IV || a.CT == b.CT {
		t.Error("salt, IV and ciphertext must differ between calls")
	}
}

func TestShortPassphraseRejected(t *testing.T) {
	if _, err := Encrypt([]byte("x"), strings.Repeat("a", MinPassphraseLen-1)); err == nil {
		t.Fatal("short passphrase must be rejected")
	}
}

func TestBadEnvelope(t *testing.T) {
	env, _ := Encrypt([]byte("x"), pass)
	bad := env
	bad.V = 2
	if _, err := Decrypt(bad, pass); err == nil {
		t.Error("unknown version must fail")
	}
	bad = env
	bad.Iter = maxIterations + 1
	if _, err := Decrypt(bad, pass); err == nil {
		t.Error("absurd iteration count must fail")
	}
	bad = env
	bad.IV = "!!!"
	if _, err := Decrypt(bad, pass); err == nil {
		t.Error("bad base64 must fail")
	}
}
