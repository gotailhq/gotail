package admin

import (
	"strings"
	"testing"
)

func TestLoginLimiterKeysHoldNoEmailAddresses(t *testing.T) {
	key := accountKey("Someone@Example.test")
	if key == "" {
		t.Fatal("accountKey returned nothing")
	}
	if strings.Contains(key, "someone") || strings.Contains(key, "@") || strings.Contains(key, "example") {
		t.Fatalf("accountKey(%q) = %q, which still carries the address", "Someone@Example.test", key)
	}
	// Case and surrounding space must not make two keys out of one account.
	if accountKey(" Someone@Example.test ") != key {
		t.Error("accountKey is not case- and space-insensitive")
	}
}
