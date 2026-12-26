package auth

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	for _, c := range []struct{ name, peer, header, want string }{
		{"proxy on this machine", "127.0.0.1:5000", "203.0.113.7", "203.0.113.7"},
		{"proxy in the Docker network", "172.20.0.5:5000", "203.0.113.7", "203.0.113.7"},
		{"header from a stranger", "198.51.100.1:5000", "203.0.113.7", "198.51.100.1"},
		{"no header", "172.20.0.5:5000", "", "172.20.0.5"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/auth/code", nil)
			r.RemoteAddr = c.peer
			if c.header != "" {
				r.Header.Set("X-Real-IP", c.header)
			}
			if got := clientIP(r); got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}
