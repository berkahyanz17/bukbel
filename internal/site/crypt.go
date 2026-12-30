// Package site builds the encrypted dashboard published to GitHub Pages.
package site

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
)

const (
	// Iterations is the PBKDF2 cost. web/index.html reads it from the file,
	// so it can be raised later without touching the page.
	Iterations = 600_000

	// MinPassphraseLen rejects passphrases that are cheap to brute-force
	// offline. The ciphertext is public, so this is the only real defence.
	MinPassphraseLen = 12

	saltLen = 16
	ivLen   = 12
	keyLen  = 32 // AES-256

	maxIterations = 10_000_000
)

// Envelope is the JSON written to data.enc.json.
type Envelope struct {
	V    int    `json:"v"`
	Iter int    `json:"iter"`
	Salt string `json:"salt"` // base64
	IV   string `json:"iv"`   // base64
	CT   string `json:"ct"`   // base64, ciphertext followed by the GCM tag
}

var b64 = base64.StdEncoding

// Encrypt seals plaintext with a key derived from passphrase using
// PBKDF2-HMAC-SHA256 and AES-256-GCM. A fresh salt and IV are generated
// on every call; an IV is never reused.
func Encrypt(plaintext []byte, passphrase string) (Envelope, error) {
	if len(passphrase) < MinPassphraseLen {
		return Envelope{}, fmt.Errorf("passphrase must be at least %d characters", MinPassphraseLen)
	}
	salt := make([]byte, saltLen)
	iv := make([]byte, ivLen)
	if _, err := rand.Read(salt); err != nil {
		return Envelope{}, fmt.Errorf("random salt: %w", err)
	}
	if _, err := rand.Read(iv); err != nil {
		return Envelope{}, fmt.Errorf("random iv: %w", err)
	}
	gcm, err := newGCM(passphrase, salt, Iterations)
	if err != nil {
		return Envelope{}, err
	}
	ct := gcm.Seal(nil, iv, plaintext, nil)
	return Envelope{
		V:    1,
		Iter: Iterations,
		Salt: b64.EncodeToString(salt),
		IV:   b64.EncodeToString(iv),
		CT:   b64.EncodeToString(ct),
	}, nil
}

// Decrypt reverses Encrypt. Any failure, including a wrong passphrase
// or tampered data, returns the same error.
func Decrypt(e Envelope, passphrase string) ([]byte, error) {
	errBad := errors.New("decrypt failed: wrong passphrase or corrupted data")
	if e.V != 1 || e.Iter < 1 || e.Iter > maxIterations {
		return nil, errors.New("unsupported envelope")
	}
	salt, err1 := b64.DecodeString(e.Salt)
	iv, err2 := b64.DecodeString(e.IV)
	ct, err3 := b64.DecodeString(e.CT)
	if err1 != nil || err2 != nil || err3 != nil || len(iv) != ivLen {
		return nil, errBad
	}
	gcm, err := newGCM(passphrase, salt, e.Iter)
	if err != nil {
		return nil, err
	}
	pt, err := gcm.Open(nil, iv, ct, nil)
	if err != nil {
		return nil, errBad
	}
	return pt, nil
}

func newGCM(passphrase string, salt []byte, iter int) (cipher.AEAD, error) {
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, iter, keyLen)
	if err != nil {
		return nil, fmt.Errorf("derive key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("aes: %w", err)
	}
	return cipher.NewGCM(block)
}
