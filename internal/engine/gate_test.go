package engine

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tailcfg"
)

const ownerID tailcfg.UserID = 42

func okWhois(w *apitype.WhoIsResponse) whoisFunc {
	return func(context.Context, string) (*apitype.WhoIsResponse, error) { return w, nil }
}

func errWhois() whoisFunc {
	return func(context.Context, string) (*apitype.WhoIsResponse, error) {
		return nil, errors.New("whois failed")
	}
}

func userCaller(id tailcfg.UserID, login string) *apitype.WhoIsResponse {
	return &apitype.WhoIsResponse{
		UserProfile: &tailcfg.UserProfile{ID: id, LoginName: login, DisplayName: "Display", ProfilePicURL: "pic"},
		Node:        &tailcfg.Node{},
	}
}

func taggedCaller(tags ...string) *apitype.WhoIsResponse {
	return &apitype.WhoIsResponse{Node: &tailcfg.Node{Tags: tags}}
}

func TestGateDecisions(t *testing.T) {
	cases := []struct {
		name    string
		public  bool
		allow   []string
		whois   whoisFunc
		want    int
		bodyHas string
	}{
		{"public passes even when whois fails", true, nil, errWhois(), 200, ""},
		{"allow-login", false, []string{"bob@example.com"}, okWhois(userCaller(1, "bob@example.com")), 200, ""},
		{"allow-login-case-insensitive", false, []string{"bob@example.com"}, okWhois(userCaller(1, "BOB@example.com")), 200, ""},
		{"allow-tag", false, []string{"tag:ci"}, okWhois(taggedCaller("tag:ci")), 200, ""},
		{"allow-tag-mismatch", false, []string{"tag:ci"}, okWhois(taggedCaller("tag:other")), 403, "tag:other"},
		{"allow-adds-to-owner", false, []string{"bob@example.com"}, okWhois(userCaller(ownerID, "max@example.com")), 200, ""},
		{"allow-and-stranger", false, []string{"bob@example.com"}, okWhois(userCaller(1, "mallory@example.com")), 403, "mallory@example.com"},
		{"owner", false, nil, okWhois(userCaller(ownerID, "max@example.com")), 200, ""},
		{"stranger", false, nil, okWhois(userCaller(1, "mallory@example.com")), 403, "mallory@example.com"},
		{"whois-error", false, nil, errWhois(), 403, ""},
		{"whois-nil", false, nil, okWhois(nil), 403, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newGate(tc.public, tc.allow, ownerID, tc.whois)
			called := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true })
			h := g.wrap(next)

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "http://x/", nil)
			req.RemoteAddr = "100.1.2.3:1234"
			h.ServeHTTP(rec, req)

			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusOK && !called {
				t.Fatal("next handler was not called on allow")
			}
			if tc.want == http.StatusForbidden && called {
				t.Fatal("next handler was called on deny")
			}
			if tc.bodyHas != "" && !strings.Contains(rec.Body.String(), tc.bodyHas) {
				t.Fatalf("body %q does not contain %q", rec.Body.String(), tc.bodyHas)
			}
		})
	}
}

func TestGateDropsSpoofedHeadersAndInjectsIdentity(t *testing.T) {
	who := &apitype.WhoIsResponse{
		UserProfile: &tailcfg.UserProfile{ID: ownerID, LoginName: "max@example.com", DisplayName: "Max", ProfilePicURL: "pic"},
		Node:        &tailcfg.Node{Tags: []string{"tag:ci", "tag:apps"}},
	}
	g := newGate(false, nil, ownerID, okWhois(who))

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, h := range tailscaleHeaders {
			w.Header().Set(h, r.Header.Get(h))
		}
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://x/", nil)
	req.RemoteAddr = "100.1.2.3:1234"
	req.Header.Set("Tailscale-User-Login", "evil@example.com")
	req.Header.Set("Tailscale-Node-Tags", "tag:evil")
	g.wrap(next).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := rec.Header()
	if v := got.Get("Tailscale-User-Login"); v != "max@example.com" {
		t.Errorf("Tailscale-User-Login = %q, want max@example.com (spoofed value not dropped?)", v)
	}
	if v := got.Get("Tailscale-User-Name"); v != "Max" {
		t.Errorf("Tailscale-User-Name = %q, want Max", v)
	}
	if v := got.Get("Tailscale-User-Profile-Pic"); v != "pic" {
		t.Errorf("Tailscale-User-Profile-Pic = %q, want pic", v)
	}
	if v := got.Get("Tailscale-Node-Tags"); v != "tag:ci,tag:apps" {
		t.Errorf("Tailscale-Node-Tags = %q, want tag:ci,tag:apps", v)
	}
}
