package engine

import (
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/343max/tailgate/internal/model"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tailcfg"
)

// accessGate is the request-time identity policy. The policy can be swapped
// without restarting the listener; every request takes a snapshot.
type accessGate struct {
	mu      sync.RWMutex
	mode    model.AccessMode
	users   map[string]struct{}
	ownerID tailcfg.UserID
	whois   whoisFunc
}

func newAccessGate(policy model.AccessPolicy, ownerID tailcfg.UserID, whois whoisFunc) *accessGate {
	g := &accessGate{ownerID: ownerID, whois: whois}
	g.Set(policy)
	return g
}

// Set replaces the policy atomically.
func (g *accessGate) Set(policy model.AccessPolicy) {
	policy = policy.Normalize()
	users := make(map[string]struct{}, len(policy.Users))
	for _, u := range policy.Users {
		users[strings.ToLower(u)] = struct{}{}
	}
	g.mu.Lock()
	g.mode = policy.Mode
	g.users = users
	g.mu.Unlock()
}

func (g *accessGate) snapshot() (model.AccessMode, map[string]struct{}) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.mode, g.users
}

func (g *accessGate) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, h := range tailscaleHeaders {
			r.Header.Del(h)
		}

		mode, users := g.snapshot()
		if mode == model.AccessEveryone {
			// Still resolve identity so headers can be injected. A WhoIs
			// failure is not fatal for the ACL-admits mode.
			if who, err := g.whois(r.Context(), r.RemoteAddr); err == nil && who != nil {
				injectIdentityHeaders(r.Header, who)
			}
			next.ServeHTTP(w, r)
			return
		}

		who, err := g.whois(r.Context(), r.RemoteAddr)
		if err != nil || who == nil {
			http.Error(w, "forbidden: could not verify caller identity", http.StatusForbidden)
			return
		}
		if !g.allowed(mode, users, who) {
			http.Error(w, fmt.Sprintf("forbidden: %s is not allowed", callerLabel(who)), http.StatusForbidden)
			return
		}
		injectIdentityHeaders(r.Header, who)
		next.ServeHTTP(w, r)
	})
}

func (g *accessGate) allowed(mode model.AccessMode, users map[string]struct{}, who *apitype.WhoIsResponse) bool {
	if who.UserProfile != nil && who.UserProfile.ID == g.ownerID {
		return true
	}
	if mode != model.AccessUsers || who.UserProfile == nil {
		return false
	}
	_, ok := users[strings.ToLower(who.UserProfile.LoginName)]
	return ok
}
