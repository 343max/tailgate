// Package model holds the shared domain types of the Tailgate macOS app.
// Nothing here touches the network or the filesystem; persistence lives in
// package state.
package model

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// AccessMode selects who may reach a published host.
type AccessMode string

const (
	AccessMe       AccessMode = "me"
	AccessUsers    AccessMode = "users"
	AccessEveryone AccessMode = "everyone"
)

// AccessPolicy is the per-host gate policy. Users is only meaningful for
// AccessUsers; Normalize clears it for the other modes.
type AccessPolicy struct {
	Mode  AccessMode `json:"mode"`
	Users []string   `json:"users,omitempty"`
}

// Validate reports whether the policy is internally consistent.
func (p AccessPolicy) Validate() error {
	switch p.Mode {
	case AccessMe, AccessEveryone:
		if len(p.Users) > 0 {
			return fmt.Errorf("access mode %q must not list users", p.Mode)
		}
	case AccessUsers:
		for _, u := range p.Users {
			if strings.TrimSpace(u) != "" {
				return nil
			}
		}
		return errors.New("access mode \"users\" requires at least one user")
	default:
		return fmt.Errorf("unknown access mode %q", p.Mode)
	}
	return nil
}

// Normalize trims and de-duplicates Users case-insensitively, keeping the
// first spelling and the original order, and clears Users for modes that do
// not use it.
func (p AccessPolicy) Normalize() AccessPolicy {
	if p.Mode == AccessMe || p.Mode == AccessEveryone {
		p.Users = nil
		return p
	}

	seen := make(map[string]bool, len(p.Users))
	users := make([]string, 0, len(p.Users))
	for _, u := range p.Users {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		key := strings.ToLower(u)
		if seen[key] {
			continue
		}
		seen[key] = true
		users = append(users, u)
	}
	p.Users = users
	return p
}

// Phase is the lifecycle state of a host's runtime node.
type Phase string

const (
	PhaseStopped     Phase = "stopped"
	PhaseQueued      Phase = "queued"
	PhaseStarting    Phase = "starting"
	PhaseRegistering Phase = "registering"
	PhaseCertifying  Phase = "certifying"
	PhaseRunning     Phase = "running"
	PhaseStopping    Phase = "stopping"
	PhaseError       Phase = "error"
)

// Valid reports whether p is one of the defined phases. The empty phase is
// not valid; callers use it to mean "unset".
func (p Phase) Valid() bool {
	switch p {
	case PhaseStopped, PhaseQueued, PhaseStarting, PhaseRegistering,
		PhaseCertifying, PhaseRunning, PhaseStopping, PhaseError:
		return true
	default:
		return false
	}
}

// IsTerminal reports whether p is a resting phase with no work in flight.
func (p Phase) IsTerminal() bool {
	return p == PhaseStopped || p == PhaseError
}

// Host is the persisted desired state of one published upstream.
type Host struct {
	Name             string       `json:"name"`
	Upstream         string       `json:"upstream"`
	Access           AccessPolicy `json:"access"`
	HTTPRedirect     bool         `json:"httpRedirect"`
	UpstreamInsecure bool         `json:"upstreamInsecure"`
	DesiredRunning   bool         `json:"desiredRunning"`
	LastPhase        Phase        `json:"lastPhase,omitempty"`
	LastError        string       `json:"lastError,omitempty"`
	CreatedAt        time.Time    `json:"createdAt"`
}

// Validate checks the fields that must be sound before a host is persisted.
func (h Host) Validate() error {
	if err := ValidateName(h.Name); err != nil {
		return fmt.Errorf("host: %w", err)
	}
	if strings.TrimSpace(h.Upstream) == "" {
		return errors.New("host: missing upstream")
	}
	if err := h.Access.Validate(); err != nil {
		return fmt.Errorf("host %q: %w", h.Name, err)
	}
	if h.LastPhase != "" && !h.LastPhase.Valid() {
		return fmt.Errorf("host %q: unknown last phase %q", h.Name, h.LastPhase)
	}
	return nil
}

// Tailnet providers.
const (
	ProviderTailscale = "tailscale"
	ProviderHeadscale = "headscale"
)

// TailnetProfile describes the one tailnet the app is currently attached to.
// The auth key itself is never stored here, only a masked hint for display.
type TailnetProfile struct {
	ControlURL      string    `json:"controlURL"`
	Provider        string    `json:"provider"` // "tailscale" or "headscale"
	Name            string    `json:"name,omitempty"`
	StableID        string    `json:"stableID,omitempty"`
	MagicDNSSuffix  string    `json:"magicDNSSuffix,omitempty"`
	MagicDNSEnabled bool      `json:"magicDNSEnabled,omitempty"`
	UserID          int64     `json:"userID,omitempty"`
	UserLogin       string    `json:"userLogin,omitempty"`
	UserDisplayName string    `json:"userDisplayName,omitempty"`
	UserAvatarURL   string    `json:"userAvatarURL,omitempty"`
	KeyMasked       string    `json:"keyMasked,omitempty"`
	VerifiedAt      time.Time `json:"verifiedAt,omitempty"`
	LastError       string    `json:"lastError,omitempty"`
}

// Validate checks the provider and control URL. Tailscale's public control
// plane and a self-hosted headscale both use an http(s) URL; no host is
// hard-coded so a custom control server is accepted.
func (p TailnetProfile) Validate() error {
	if p.Provider == "" && p.ControlURL == "" {
		return nil // not configured yet
	}
	switch p.Provider {
	case ProviderTailscale, ProviderHeadscale:
	default:
		return fmt.Errorf("tailnet: unknown provider %q", p.Provider)
	}

	u, err := url.Parse(p.ControlURL)
	if err != nil {
		return fmt.Errorf("tailnet: control URL %q: %w", p.ControlURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("tailnet: control URL %q must be http or https", p.ControlURL)
	}
	if u.Host == "" {
		return fmt.Errorf("tailnet: control URL %q is missing a host", p.ControlURL)
	}
	return nil
}

// Verified reports whether the profile has been checked against the control
// server and has a usable MagicDNS suffix.
func (p TailnetProfile) Verified() bool {
	return !p.VerifiedAt.IsZero() && p.MagicDNSSuffix != ""
}

// CurrentVersion is the schema version written to state.json.
const CurrentVersion = 1

// State is the durable document persisted by the daemon.
type State struct {
	Version int            `json:"version"`
	Tailnet TailnetProfile `json:"tailnet"`
	Hosts   []Host         `json:"hosts"`
}

// NewState returns an empty document at the current schema version.
func NewState() *State {
	return &State{Version: CurrentVersion}
}

// Validate checks the whole document. Host names are compared exactly; the
// name rules already keep them lowercase.
func (s *State) Validate() error {
	if s == nil {
		return errors.New("state is nil")
	}
	if s.Version != CurrentVersion {
		return fmt.Errorf("state: unsupported version %d (want %d)", s.Version, CurrentVersion)
	}
	if err := s.Tailnet.Validate(); err != nil {
		return err
	}
	seen := make(map[string]bool, len(s.Hosts))
	for _, h := range s.Hosts {
		if err := h.Validate(); err != nil {
			return err
		}
		if seen[h.Name] {
			return fmt.Errorf("state: duplicate host name %q", h.Name)
		}
		seen[h.Name] = true
	}
	return nil
}

// Host returns the host with the given name, or nil and false.
func (s *State) Host(name string) (*Host, bool) {
	if s == nil {
		return nil, false
	}
	for i := range s.Hosts {
		if s.Hosts[i].Name == name {
			return &s.Hosts[i], true
		}
	}
	return nil, false
}

// UpsertHost validates h and replaces the host with the same name, or appends
// it. The state is unchanged when validation fails.
func (s *State) UpsertHost(h Host) error {
	if err := h.Validate(); err != nil {
		return err
	}
	if existing, ok := s.Host(h.Name); ok {
		*existing = h
		return nil
	}
	s.Hosts = append(s.Hosts, h)
	return nil
}

// RemoveHost deletes the named host and reports whether it existed.
func (s *State) RemoveHost(name string) bool {
	for i := range s.Hosts {
		if s.Hosts[i].Name != name {
			continue
		}
		copy(s.Hosts[i:], s.Hosts[i+1:])
		s.Hosts[len(s.Hosts)-1] = Host{}
		s.Hosts = s.Hosts[:len(s.Hosts)-1]
		return true
	}
	return false
}

// Clone returns a deep copy so callers can read or mutate a snapshot without
// touching the original.
func (s *State) Clone() *State {
	if s == nil {
		return nil
	}
	out := *s
	if s.Hosts != nil {
		out.Hosts = make([]Host, len(s.Hosts))
		copy(out.Hosts, s.Hosts)
		for i := range out.Hosts {
			out.Hosts[i].Access.Users = append([]string(nil), s.Hosts[i].Access.Users...)
		}
	}
	return &out
}

// Status is the runtime view of one host. It is never persisted.
type Status struct {
	Name           string       `json:"name"`
	Phase          Phase        `json:"phase"`
	URL            string       `json:"url,omitempty"`
	Domain         string       `json:"domain,omitempty"`
	IPs            []string     `json:"ips,omitempty"`
	Access         AccessPolicy `json:"access"`
	DesiredRunning bool         `json:"desiredRunning"`
	Ephemeral      bool         `json:"ephemeral,omitempty"`
	Error          string       `json:"error,omitempty"`
	StartedAt      time.Time    `json:"startedAt,omitempty"`
	CertExpiry     time.Time    `json:"certExpiry,omitempty"`
	CertCached     bool         `json:"certCached,omitempty"`
}

// Session is an ephemeral `tailgate serve` run. It is never persisted.
type Session struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Upstream  string    `json:"upstream"`
	Status    Status    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

// nameRe matches a valid host name: lowercase [a-z0-9-], at most 40
// characters, with no leading or trailing hyphen.
var nameRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$`)

// ValidateName enforces the host naming rules shared with the CLI.
func ValidateName(name string) error {
	if name == "" {
		return errors.New("missing name")
	}
	if len(name) > 40 {
		return fmt.Errorf("name %q: must be at most 40 characters (got %d)", name, len(name))
	}
	if !nameRe.MatchString(name) {
		return fmt.Errorf("name %q: must be lowercase letters, digits and hyphens, with no leading or trailing hyphen", name)
	}
	return nil
}
