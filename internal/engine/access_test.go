package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/343max/tailgate/internal/model"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tailcfg"
)

func TestAccessGate(t *testing.T) {
	who := func(id tailcfg.UserID, login string) *apitype.WhoIsResponse {
		return &apitype.WhoIsResponse{
			UserProfile: &tailcfg.UserProfile{ID: id, LoginName: login, DisplayName: "D"},
			Node:        &tailcfg.Node{},
		}
	}
	whois := func(w *apitype.WhoIsResponse) whoisFunc {
		return func(context.Context, string) (*apitype.WhoIsResponse, error) { return w, nil }
	}
	cases := []struct {
		name   string
		policy model.AccessPolicy
		caller *apitype.WhoIsResponse
		want   int
	}{
		{"me owner", model.AccessPolicy{Mode: model.AccessMe}, who(ownerID, "max"), 200},
		{"me stranger", model.AccessPolicy{Mode: model.AccessMe}, who(1, "bob"), 403},
		{"users owner", model.AccessPolicy{Mode: model.AccessUsers, Users: []string{"bob"}}, who(ownerID, "max"), 200},
		{"users listed", model.AccessPolicy{Mode: model.AccessUsers, Users: []string{"bob@example.com"}}, who(1, "BOB@example.com"), 200},
		{"users stranger", model.AccessPolicy{Mode: model.AccessUsers, Users: []string{"bob"}}, who(1, "mallory"), 403},
		{"everyone", model.AccessPolicy{Mode: model.AccessEveryone}, who(1, "mallory"), 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newAccessGate(tc.policy, ownerID, whois(tc.caller))
			called := false
			h := g.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "http://x/", nil)
			req.RemoteAddr = "100.1.2.3:1234"
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.want, rec.Body)
			}
			if tc.want == 200 && !called {
				t.Fatal("next not called")
			}
		})
	}
}

func TestAccessGateHotUpdateAndHeaders(t *testing.T) {
	caller := &apitype.WhoIsResponse{
		UserProfile: &tailcfg.UserProfile{ID: 1, LoginName: "max@example.com", DisplayName: "Max", ProfilePicURL: "pic"},
		Node:        &tailcfg.Node{Tags: []string{"tag:ci"}},
	}
	g := newAccessGate(model.AccessPolicy{Mode: model.AccessUsers, Users: []string{"max@example.com"}}, ownerID, func(context.Context, string) (*apitype.WhoIsResponse, error) {
		return caller, nil
	})
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Tailscale-User-Login") != "max@example.com" {
			t.Errorf("login header = %q", r.Header.Get("Tailscale-User-Login"))
		}
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://x/", nil)
	req.RemoteAddr = "100.1.2.3:1234"
	req.Header.Set("Tailscale-User-Login", "evil")
	g.wrap(next).ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	// Hot update to users mode must take effect without rebuilding.
	g.Set(model.AccessPolicy{Mode: model.AccessUsers, Users: []string{"someone-else"}})
	rec = httptest.NewRecorder()
	g.wrap(next).ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("after hot update status = %d, want 403", rec.Code)
	}
}
