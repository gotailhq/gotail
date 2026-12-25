package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
)

// secretKeyBytes is the number of random bytes in a secret key.
const secretKeyBytes = 64

// newSecretKey returns a random secret that needs no escaping in Go, in a shell or in an
// .env file.
func newSecretKey() (string, error) {
	raw := make([]byte, secretKeyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generating a secret key: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// runSecret prints a new secret key and nothing else, so that a script can use it.
func runSecret(w io.Writer) error {
	key, err := newSecretKey()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, key)
	return err
}
