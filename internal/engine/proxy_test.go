package engine

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseUpstream(t *testing.T) {
	cases := []struct {
		in   string
		want string
		err  bool
	}{
		// Accepted forms.
		{"8080", "http://127.0.0.1:8080", false},
		{"127.0.0.1:8080", "http://127.0.0.1:8080", false},
		{"localhost:3000", "http://localhost:3000", false},
		{"http://app:3000", "http://app:3000", false},
		{"https://x:8443", "https://x:8443", false},
		{"https://x:8443/with/path", "https://x:8443/with/path", false},

		// Rejections.
		{"", "", true},
		{"foo", "", true},                // no scheme, no port
		{"127.0.0.1", "", true},          // host but no port
		{"127.0.0.1:notaport", "", true}, // non-numeric port
		{"70000", "", true},              // out-of-range port
		{"ftp://x:21", "", true},         // unsupported scheme
		{"http://", "", true},            // scheme but no host
		{"://missing-scheme", "", true},  // empty scheme
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			u, err := parseUpstream(tc.in)
			if tc.err {
				if err == nil {
					t.Fatalf("parseUpstream(%q) = %v, want error", tc.in, u)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseUpstream(%q) error: %v", tc.in, err)
			}
			if got := u.String(); got != tc.want {
				t.Fatalf("parseUpstream(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRedirectHandlerPreservesPathAndQuery(t *testing.T) {
	h := redirectHandler("ta-core.ts.43v.de")
	req := httptest.NewRequest(http.MethodGet, "http://ta-core.ts.43v.de/some/path?x=1&y=2", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want 301", rec.Code)
	}
	want := "https://ta-core.ts.43v.de/some/path?x=1&y=2"
	if got := rec.Header().Get("Location"); got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}
}

func TestRedirectHandlerRoot(t *testing.T) {
	h := redirectHandler("ta-core.ts.43v.de")
	req := httptest.NewRequest(http.MethodGet, "http://ta-core.ts.43v.de/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want 301", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != "https://ta-core.ts.43v.de/" {
		t.Fatalf("Location = %q, want https://ta-core.ts.43v.de/", got)
	}
}
