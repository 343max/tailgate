package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tailcfg"
)

// whoisFunc resolves a tailnet caller's identity from its remote address.
type whoisFunc func(ctx context.Context, remoteAddr string) (*apitype.WhoIsResponse, error)

// tailscaleHeaders are the identity headers the gate injects; inbound copies of
// these are always dropped first so callers cannot spoof them.
var tailscaleHeaders = []string{
	"Tailscale-User-Login",
	"Tailscale-User-Name",
	"Tailscale-User-Profile-Pic",
	"Tailscale-Node-Tags",
}

// gate enforces the identity policy. The default is closed: only the node's
// own owner passes. --allow replaces that default; --public opens it to
// everyone the tailnet ACL already admits.
type gate struct {
	public  bool
	allow   []string
	ownerID tailcfg.UserID
	whois   whoisFunc
}

func newGate(public bool, allow []string, ownerID tailcfg.UserID, whois whoisFunc) *gate {
	return &gate{public: public, allow: allow, ownerID: ownerID, whois: whois}
}

func (g *gate) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, h := range tailscaleHeaders {
			r.Header.Del(h)
		}

		if g.public {
			next.ServeHTTP(w, r)
			return
		}

		who, err := g.whois(r.Context(), r.RemoteAddr)
		if err != nil || who == nil {
			// A WhoIs failure is always a 403, never an allow or a 500.
			http.Error(w, "forbidden: could not verify caller identity", http.StatusForbidden)
			return
		}
		if !g.allowed(who) {
			http.Error(w, fmt.Sprintf("forbidden: %s is not allowed", callerLabel(who)), http.StatusForbidden)
			return
		}
		injectIdentityHeaders(r.Header, who)
		next.ServeHTTP(w, r)
	})
}

// allowed decides whether a caller may pass. When --allow entries are present
// they fully replace the owner default; otherwise only the owner passes.
func (g *gate) allowed(who *apitype.WhoIsResponse) bool {
	if len(g.allow) > 0 {
		for _, entry := range g.allow {
			if matchesAllow(entry, who) {
				return true
			}
		}
		return false
	}
	return who.UserProfile != nil && who.UserProfile.ID == g.ownerID
}

func matchesAllow(entry string, who *apitype.WhoIsResponse) bool {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return false
	}
	if strings.HasPrefix(entry, "tag:") {
		if who.Node != nil {
			for _, t := range who.Node.Tags {
				if t == entry {
					return true
				}
			}
		}
		return false
	}
	return who.UserProfile != nil && strings.EqualFold(who.UserProfile.LoginName, entry)
}

// injectIdentityHeaders sets the caller identity headers for a user caller
// (and the node tags for any caller that has them).
func injectIdentityHeaders(h http.Header, who *apitype.WhoIsResponse) {
	if who.UserProfile != nil {
		h.Set("Tailscale-User-Login", who.UserProfile.LoginName)
		h.Set("Tailscale-User-Name", who.UserProfile.DisplayName)
		h.Set("Tailscale-User-Profile-Pic", who.UserProfile.ProfilePicURL)
	}
	if who.Node != nil {
		h.Set("Tailscale-Node-Tags", strings.Join(who.Node.Tags, ","))
	}
}

// callerLabel names a caller for the 403 body: a login, tag:..., or "unknown".
func callerLabel(who *apitype.WhoIsResponse) string {
	if who == nil {
		return "unknown"
	}
	if who.UserProfile != nil && who.UserProfile.LoginName != "" {
		return who.UserProfile.LoginName
	}
	if who.Node != nil && len(who.Node.Tags) > 0 {
		return "tag:" + strings.Join(who.Node.Tags, ",")
	}
	return "unknown"
}
