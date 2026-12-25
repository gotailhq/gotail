package main

import (
	"crypto/rand"
	"encoding/base64"
)

// secretKeyBytes is the number of random bytes in a secret key.
const secretKeyBytes = 64

// newSecretKey returns a random secret that needs no escaping in Go, in a shell or in an
// .env file.
func newSecretKey() string {
	raw := make([]byte, secretKeyBytes)
	_, _ = rand.Read(raw) // never fails
	return base64.RawURLEncoding.EncodeToString(raw)
}
