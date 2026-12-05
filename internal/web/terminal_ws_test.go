package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDecodeOutput(t *testing.T) {
	for _, tc := range []struct{ in, want string }{{"hello", "hello"}, {`\033[31m\134\000\377`, "\x1b[31m\\\x00\xff"}, {"é", "é"}} {
		b, err := decodeOutput(tc.in)
		if err != nil || string(b) != tc.want {
			t.Fatalf("%q: %q %v", tc.in, b, err)
		}
	}
	for _, s := range []string{`\`, `\12`, `\888`, `\400`} {
		if _, err := decodeOutput(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}

func TestTerminalOriginProxy(t *testing.T) {
	for _, tc := range []struct {
		name, remote, proto, origin string
		want                        bool
	}{
		{"loopback v4 https", "127.0.0.1:1234", "https", "https://example.com", true},
		{"loopback v6 https", "[::1]:1234", "https", "https://example.com", true},
		{"non-loopback https", "192.0.2.1:1234", "https", "https://example.com", false},
		{"no header", "127.0.0.1:1234", "", "https://example.com", false},
		{"wrong host", "127.0.0.1:1234", "https", "https://evil.com", false},
		{"plain http still ok", "127.0.0.1:1234", "", "http://example.com", true},
	} {
		r := httptest.NewRequest("GET", "http://example.com/api/pane/ws", nil)
		r.RemoteAddr = tc.remote
		r.Header.Set("Origin", tc.origin)
		if tc.proto != "" {
			r.Header.Set("X-Forwarded-Proto", tc.proto)
		}
		if got := terminalOrigin(r); got != tc.want {
			t.Fatalf("%s: got %v", tc.name, got)
		}
	}
}

func TestTerminalWSAuthOrigin(t *testing.T) {
	s := &server{token: "secret"}
	for _, tc := range []struct {
		cookie, origin string
		want           int
	}{
		{"", "http://example.com", 401},
		{"wrong", "http://example.com", 401},
		{"secret", "http://evil.com", 403},
		{"secret", "https://example.com", 403},
		{"secret", "", 403},
		// Same-origin requests pass security checks, then fail pane validation.
		{"secret", "http://example.com", 400},
	} {
		r := httptest.NewRequest("GET", "http://example.com/api/pane/ws?pane=invalid", nil)
		r.Header.Set("Origin", tc.origin)
		if tc.cookie != "" {
			r.AddCookie(&http.Cookie{Name: "tmux_agent", Value: tc.cookie})
		}
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%+v: got %d", tc, w.Code)
		}
	}
}
