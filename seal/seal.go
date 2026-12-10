// Package seal encrypts secrets at rest and signs session cookies, using one server key.
package seal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
)

// Box encrypts and signs with keys derived from the server key.
type Box struct {
	aead    cipher.AEAD
	signKey []byte
}

// New derives an encryption key and a signing key from any secret string.
func New(serverKey string) (*Box, error) {
	if len(serverKey) < 16 {
		return nil, errors.New("server key must be at least 16 characters")
	}
	encKey := derive(serverKey, "golaunch encryption v1")
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead, signKey: derive(serverKey, "golaunch signing v1")}, nil
}

func derive(key, purpose string) []byte {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(purpose))
	return m.Sum(nil)
}

// Encrypt seals plaintext with AES-256-GCM. The random nonce is stored in front of the ciphertext.
func (b *Box) Encrypt(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return b.aead.Seal(nonce, nonce, plaintext, nil), nil
}

// Decrypt opens something Encrypt sealed.
func (b *Box) Decrypt(sealed []byte) ([]byte, error) {
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("sealed value is too short")
	}
	return b.aead.Open(nil, sealed[:n], sealed[n:], nil)
}

// Sign returns a URL-safe signature of data.
func (b *Box) Sign(data string) string {
	m := hmac.New(sha256.New, b.signKey)
	m.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Verify checks a signature made by Sign, in constant time.
func (b *Box) Verify(data, sig string) bool {
	return hmac.Equal([]byte(b.Sign(data)), []byte(sig))
}

// RandomToken returns n random bytes as hex.
func RandomToken(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return hex.EncodeToString(buf)
}

// HashToken hashes an API token for storage. Tokens are long and random, so plain SHA-256 is enough.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
