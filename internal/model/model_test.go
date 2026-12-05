package model

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAccessPolicyValidate(t *testing.T) {
	tests := []struct {
		name    string
		policy  AccessPolicy
		wantErr bool
	}{
		{"me", AccessPolicy{Mode: AccessMe}, false},
		{"me with users", AccessPolicy{Mode: AccessMe, Users: []string{"alice"}}, true},
		{"everyone", AccessPolicy{Mode: AccessEveryone}, false},
		{"everyone with users", AccessPolicy{Mode: AccessEveryone, Users: []string{"alice"}}, true},
		{"users", AccessPolicy{Mode: AccessUsers, Users: []string{"alice", "bob"}}, false},
		{"users with blank", AccessPolicy{Mode: AccessUsers, Users: []string{"alice", "  "}}, false},
		{"users empty", AccessPolicy{Mode: AccessUsers}, true},
		{"users only blank", AccessPolicy{Mode: AccessUsers, Users: []string{"", "   "}}, true},
		{"unknown mode", AccessPolicy{Mode: "nobody"}, true},
		{"empty mode", AccessPolicy{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.policy.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestAccessPolicyNormalize(t *testing.T) {
	t.Run("trims dedupes case-insensitively and keeps order", func(t *testing.T) {
		p := AccessPolicy{
			Mode:  AccessUsers,
			Users: []string{" Alice ", "bob", "alice", "", "BOB", "Bob", "   "},
		}
		got := p.Normalize()
		want := []string{"Alice", "bob"}
		if !reflect.DeepEqual(got.Users, want) {
			t.Fatalf("Normalize().Users = %#v, want %#v", got.Users, want)
		}
		if got.Mode != AccessUsers {
			t.Fatalf("Normalize().Mode = %q, want %q", got.Mode, AccessUsers)
		}
	})

	t.Run("does not sort", func(t *testing.T) {
		p := AccessPolicy{Mode: AccessUsers, Users: []string{"zoe", "alice", "bob"}}
		got := p.Normalize()
		want := []string{"zoe", "alice", "bob"}
		if !reflect.DeepEqual(got.Users, want) {
			t.Fatalf("Normalize().Users = %#v, want %#v", got.Users, want)
		}
	})

	for _, mode := range []AccessMode{AccessMe, AccessEveryone} {
		t.Run("clears users for "+string(mode), func(t *testing.T) {
			p := AccessPolicy{Mode: mode, Users: []string{"alice"}}
			if got := p.Normalize(); len(got.Users) != 0 {
				t.Fatalf("Normalize().Users = %#v, want empty", got.Users)
			}
		})
	}

	t.Run("all blank becomes empty", func(t *testing.T) {
		p := AccessPolicy{Mode: AccessUsers, Users: []string{"", "  "}}
		if got := p.Normalize(); len(got.Users) != 0 {
			t.Fatalf("Normalize().Users = %#v, want empty", got.Users)
		}
	})
}

func TestValidateName(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{"single letter", "a", false},
		{"single digit", "0", false},
		{"two letters", "ab", false},
		{"hyphen", "ta-core", false},
		{"consecutive hyphens", "a--b", false},
		{"max length", strings.Repeat("a", 40), false},
		{"empty", "", true},
		{"too long", strings.Repeat("a", 41), true},
		{"uppercase", "Tailgate", true},
		{"leading hyphen", "-tailgate", true},
		{"trailing hyphen", "tailgate-", true},
		{"underscore", "ta_core", true},
		{"dot", "ta.core", true},
		{"space", "ta core", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateName(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateName(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
		})
	}
}

func validHost(name string) Host {
	return Host{
		Name:           name,
		Upstream:       "http://127.0.0.1:8080",
		Access:         AccessPolicy{Mode: AccessMe},
		DesiredRunning: true,
		CreatedAt:      testTime,
	}
}

var testTime = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

func TestHostValidate(t *testing.T) {
	tests := []struct {
		name    string
		host    Host
		wantErr bool
	}{
		{"valid", validHost("alpha"), false},
		{"valid with users", Host{
			Name:     "alpha",
			Upstream: "https://example.internal",
			Access:   AccessPolicy{Mode: AccessUsers, Users: []string{"alice"}},
		}, false},
		{"valid with phase", func() Host {
			h := validHost("alpha")
			h.LastPhase = PhaseRunning
			return h
		}(), false},
		{"missing name", func() Host {
			h := validHost("alpha")
			h.Name = ""
			return h
		}(), true},
		{"invalid name", func() Host {
			h := validHost("alpha")
			h.Name = "Alpha"
			return h
		}(), true},
		{"missing upstream", func() Host {
			h := validHost("alpha")
			h.Upstream = ""
			return h
		}(), true},
		{"blank upstream", func() Host {
			h := validHost("alpha")
			h.Upstream = "   "
			return h
		}(), true},
		{"invalid access", func() Host {
			h := validHost("alpha")
			h.Access = AccessPolicy{Mode: AccessUsers}
			return h
		}(), true},
		{"invalid phase", func() Host {
			h := validHost("alpha")
			h.LastPhase = Phase("bogus")
			return h
		}(), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.host.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestTailnetProfileValidate(t *testing.T) {
	tests := []struct {
		name    string
		profile TailnetProfile
		wantErr bool
	}{
		{
			"tailscale control plane",
			TailnetProfile{Provider: ProviderTailscale, ControlURL: "https://controlplane.tailscale.com"},
			false,
		},
		{
			"headscale",
			TailnetProfile{Provider: ProviderHeadscale, ControlURL: "https://headscale.example.com"},
			false,
		},
		{
			"plain http",
			TailnetProfile{Provider: ProviderHeadscale, ControlURL: "http://headscale.local:8080"},
			false,
		},
		{
			"unknown provider",
			TailnetProfile{Provider: "other", ControlURL: "https://example.com"},
			true,
		},
		{
			"empty provider",
			TailnetProfile{ControlURL: "https://example.com"},
			true,
		},
		{
			"missing scheme",
			TailnetProfile{Provider: ProviderTailscale, ControlURL: "controlplane.tailscale.com"},
			true,
		},
		{
			"wrong scheme",
			TailnetProfile{Provider: ProviderHeadscale, ControlURL: "ftp://example.com"},
			true,
		},
		{
			"missing host",
			TailnetProfile{Provider: ProviderHeadscale, ControlURL: "https://"},
			true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.profile.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestTailnetProfileVerified(t *testing.T) {
	if (TailnetProfile{}).Verified() {
		t.Fatal("zero profile reported verified")
	}
	p := TailnetProfile{MagicDNSSuffix: "tailnet.example.com"}
	if p.Verified() {
		t.Fatal("profile without VerifiedAt reported verified")
	}
	p.VerifiedAt = testTime
	if !p.Verified() {
		t.Fatal("profile with suffix and VerifiedAt reported unverified")
	}
	p.MagicDNSSuffix = ""
	if p.Verified() {
		t.Fatal("profile without suffix reported verified")
	}
}

func validState() *State {
	st := NewState()
	st.Tailnet = TailnetProfile{
		ControlURL:     "https://headscale.example.com",
		Provider:       ProviderHeadscale,
		MagicDNSSuffix: "tailnet.example.com",
		VerifiedAt:     testTime,
	}
	st.Hosts = []Host{validHost("alpha")}
	return st
}

func TestStateValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*State)
		wantErr bool
	}{
		{"valid", func(*State) {}, false},
		{"empty hosts", func(s *State) { s.Hosts = nil }, false},
		{"wrong version", func(s *State) { s.Version = 2 }, true},
		{"zero version", func(s *State) { s.Version = 0 }, true},
		{"invalid tailnet", func(s *State) { s.Tailnet.Provider = "other" }, true},
		{"invalid host", func(s *State) { s.Hosts[0].Upstream = "" }, true},
		{"duplicate host names", func(s *State) {
			s.Hosts = append(s.Hosts, validHost("alpha"))
		}, true},
		{"different host names", func(s *State) {
			s.Hosts = append(s.Hosts, validHost("beta"))
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := validState()
			tt.mutate(st)
			err := st.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}

	t.Run("nil state", func(t *testing.T) {
		var st *State
		if err := st.Validate(); err == nil {
			t.Fatal("nil State.Validate() = nil, want error")
		}
	})
}

func TestStateHostAndMutations(t *testing.T) {
	st := validState()

	h, ok := st.Host("alpha")
	if !ok || h == nil || h.Name != "alpha" {
		t.Fatalf("Host(alpha) = %v, %v; want alpha, true", h, ok)
	}
	// The returned pointer must address the slice element.
	h.DesiredRunning = false
	if st.Hosts[0].DesiredRunning {
		t.Fatal("mutating the pointer returned by Host did not change the state")
	}

	updated := validHost("alpha")
	updated.Upstream = "http://127.0.0.1:9090"
	if err := st.UpsertHost(updated); err != nil {
		t.Fatalf("UpsertHost(update) error: %v", err)
	}
	if len(st.Hosts) != 1 || st.Hosts[0].Upstream != updated.Upstream {
		t.Fatalf("UpsertHost(update) left hosts = %#v", st.Hosts)
	}

	if err := st.UpsertHost(validHost("beta")); err != nil {
		t.Fatalf("UpsertHost(append) error: %v", err)
	}
	if len(st.Hosts) != 2 {
		t.Fatalf("UpsertHost(append) left %d hosts, want 2", len(st.Hosts))
	}

	bad := validHost("bad")
	bad.Upstream = ""
	before := len(st.Hosts)
	if err := st.UpsertHost(bad); err == nil {
		t.Fatal("UpsertHost(invalid) = nil, want error")
	}
	if len(st.Hosts) != before {
		t.Fatal("UpsertHost(invalid) modified the state")
	}

	if !st.RemoveHost("alpha") {
		t.Fatal("RemoveHost(alpha) = false, want true")
	}
	if _, ok := st.Host("alpha"); ok {
		t.Fatal("host alpha still present after removal")
	}
	if st.RemoveHost("alpha") {
		t.Fatal("RemoveHost(alpha) second time = true, want false")
	}
	if len(st.Hosts) != 1 || st.Hosts[0].Name != "beta" {
		t.Fatalf("hosts after removal = %#v", st.Hosts)
	}
}

func TestStateCloneIsDeep(t *testing.T) {
	orig := validState()
	orig.Hosts[0].Access = AccessPolicy{Mode: AccessUsers, Users: []string{"alice", "bob"}}

	clone := orig.Clone()
	clone.Tailnet.Name = "clone-tailnet"
	clone.Hosts[0].Name = "beta"
	clone.Hosts[0].Access.Users[0] = "mallory"
	clone.Hosts = append(clone.Hosts, validHost("gamma"))

	if orig.Tailnet.Name != "" {
		t.Fatalf("original tailnet changed via clone: %q", orig.Tailnet.Name)
	}
	if orig.Hosts[0].Name != "alpha" {
		t.Fatalf("original host name changed via clone: %q", orig.Hosts[0].Name)
	}
	if got := orig.Hosts[0].Access.Users[0]; got != "alice" {
		t.Fatalf("original users changed via clone: %q", got)
	}
	if len(orig.Hosts) != 1 {
		t.Fatalf("original hosts length changed via clone: %d", len(orig.Hosts))
	}

	var nilState *State
	if got := nilState.Clone(); got != nil {
		t.Fatalf("nil Clone() = %#v, want nil", got)
	}
}

func TestPhase(t *testing.T) {
	all := []Phase{
		PhaseStopped, PhaseQueued, PhaseStarting, PhaseRegistering,
		PhaseCertifying, PhaseRunning, PhaseStopping, PhaseError,
	}
	for _, p := range all {
		if !p.Valid() {
			t.Fatalf("Phase(%q).Valid() = false, want true", p)
		}
	}
	if Phase("").Valid() {
		t.Fatal("empty phase reported valid")
	}
	if Phase("bogus").Valid() {
		t.Fatal("unknown phase reported valid")
	}

	terminal := map[Phase]bool{
		PhaseStopped:     true,
		PhaseError:       true,
		PhaseQueued:      false,
		PhaseStarting:    false,
		PhaseRegistering: false,
		PhaseCertifying:  false,
		PhaseRunning:     false,
		PhaseStopping:    false,
	}
	for p, want := range terminal {
		if got := p.IsTerminal(); got != want {
			t.Fatalf("Phase(%q).IsTerminal() = %v, want %v", p, got, want)
		}
	}
}
