package admin

import (
	"net/http/httptest"
	"testing"
)

func TestTheAddressBehindAProxy(t *testing.T) {
	for _, c := range []struct {
		from      string
		forwarded []string
		want      string
	}{
		{"203.0.113.7:4711", nil, "203.0.113.7"},
		{"203.0.113.7:4711", []string{"198.51.100.1"}, "203.0.113.7"},
		{"127.0.0.1:4711", nil, "127.0.0.1"},
		{"127.0.0.1:4711", []string{"203.0.113.7"}, "203.0.113.7"},
		{"127.0.0.1:4711", []string{"1.2.3.4, 203.0.113.7"}, "203.0.113.7"},
		{"127.0.0.1:4711", []string{"1.2.3.4", "203.0.113.7"}, "203.0.113.7"},
		{"[::1]:4711", []string{"2001:db8::7"}, "2001:db8::7"},
		{"127.0.0.1:4711", []string{"<script>"}, "127.0.0.1"},
		{"127.0.0.1:4711", []string{"2001:db8::7%<script>"}, "2001:db8::7"},
		{"127.0.0.1:4711", []string{"::ffff:203.0.113.7"}, "203.0.113.7"},
		// From the host of a Docker container.
		{"172.18.0.1:4711", nil, "172.18.0.1"},
		{"172.18.0.1:4711", []string{"203.0.113.7"}, "203.0.113.7"},
		{"[fd00::1]:4711", []string{"2001:db8::7"}, "2001:db8::7"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.from
		r.Header["X-Forwarded-For"] = c.forwarded
		if got := clientIP(r); got != c.want {
			t.Errorf("from %s, forwarded for %q: %s, want %s", c.from, c.forwarded, got, c.want)
		}
	}
}
