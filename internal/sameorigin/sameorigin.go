// Package sameorigin tells what a project sends to itself from what other sites send.
package sameorigin

import (
	"net/http"
	"strings"
)

var protection http.CrossOriginProtection

// Check refuses what a page of another site sends. own is the address of the project: behind a
// proxy that changes the host, nothing else shows that a request comes from there.
func Check(r *http.Request, own string) error {
	from := r.Header.Get("Origin")
	if from != "" && strings.HasPrefix(strings.ToLower(own)+"/", from+"/") {
		return nil
	}
	return protection.Check(r)
}
