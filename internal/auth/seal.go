// Package auth signs a player in with Lichess (OAuth 2 authorization code flow
// with PKCE) and protects what that leaves behind: the access token and the
// session and login cookies (D78, D79).
package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
)

// Sealer encrypts with AES-256-GCM, which also detects any change to the
// ciphertext.
type Sealer struct{ aead cipher.AEAD }

// NewSealer takes the 32-byte key from ZZ_TOKEN_KEY.
func NewSealer(key []byte) (*Sealer, error) {
	if len(key) != 32 {
		return nil, errors.New("the token key must be 32 bytes (AES-256)")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead}, nil
}

// Seal returns a random nonce followed by the ciphertext. owner is authenticated
// but not stored: opening needs the same value, so one user's token row cannot
// be copied onto another's.
func (s *Sealer) Seal(plain []byte, owner string) []byte {
	nonce := make([]byte, s.aead.NonceSize(), s.aead.NonceSize()+len(plain)+s.aead.Overhead())
	rand.Read(nonce) // never fails from Go 1.24 on: it ends the program instead
	return s.aead.Seal(nonce, nonce, plain, []byte(owner))
}

// Open reverses Seal. The error says nothing about the content.
func (s *Sealer) Open(sealed []byte, owner string) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n {
		return nil, errSealed
	}
	plain, err := s.aead.Open(nil, sealed[:n], sealed[n:], []byte(owner))
	if err != nil {
		return nil, errSealed
	}
	return plain, nil
}

var errSealed = errors.New("cannot decrypt: wrong key or changed data")
