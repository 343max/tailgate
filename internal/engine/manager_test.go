package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/343max/tailgate/internal/model"
	"github.com/343max/tailgate/internal/state"
)

type fakeKeys struct {
	key string
	err error
}

func (f fakeKeys) Get() (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if f.key == "" {
		return "", errors.New("not found")
	}
	return f.key, nil
}
func (f fakeKeys) Status() (bool, string, error) {
	if f.err != nil {
		return false, "", f.err
	}
	return f.key != "", "masked", nil
}
func (f fakeKeys) Delete() error { return nil }

func TestManagerHostLifecycleWithoutKey(t *testing.T) {
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := NewManager(store, fakeKeys{}, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}

	h := model.Host{Name: "karaoke-app", Upstream: "5173", Access: model.AccessPolicy{Mode: model.AccessMe}, HTTPRedirect: true}
	if err := m.AddHost(h, false); err != nil {
		t.Fatal(err)
	}
	hosts := m.Hosts()
	if len(hosts) != 1 || hosts[0].DesiredRunning {
		t.Fatalf("hosts = %+v", hosts)
	}

	if err := m.SetAccess("karaoke-app", model.AccessPolicy{Mode: model.AccessUsers, Users: []string{" Max@example.com ", "max@example.com"}}); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Host("karaoke-app")
	if got.Access.Mode != model.AccessUsers || len(got.Access.Users) != 1 || got.Access.Users[0] != "Max@example.com" {
		t.Fatalf("access = %+v", got.Access)
	}

	if err := m.StartHost(context.Background(), "karaoke-app"); err == nil {
		t.Fatal("start without key should fail")
	}
	got, _ = m.Host("karaoke-app")
	if got.LastPhase != model.PhaseError || got.LastError == "" {
		t.Fatalf("host after failed start = %+v", got)
	}

	if err := m.RemoveHost("karaoke-app", false); err != nil {
		t.Fatal(err)
	}
	if len(m.Hosts()) != 0 {
		t.Fatal("host was not removed")
	}
}

func TestManagerRejectsBadAccess(t *testing.T) {
	store, _ := state.Open(t.TempDir())
	m, _, _ := NewManager(store, fakeKeys{}, t.TempDir(), nil)
	h := model.Host{Name: "x", Upstream: "1", Access: model.AccessPolicy{Mode: model.AccessUsers}}
	if err := m.AddHost(h, false); err == nil {
		t.Fatal("expected access validation error")
	}
}

func TestApplyRegistrationTailnetGuard(t *testing.T) {
	store, _ := state.Open(t.TempDir())
	m, _, _ := NewManager(store, fakeKeys{key: "tskey-auth-x"}, t.TempDir(), nil)
	if err := m.SetTailnet(model.TailnetProfile{
		ControlURL: "https://controlplane.tailscale.com", Provider: model.ProviderTailscale,
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.AddHost(model.Host{Name: "a", Upstream: "1", Access: model.AccessPolicy{Mode: model.AccessMe}, HTTPRedirect: true}, false); err != nil {
		t.Fatal(err)
	}
	if err := m.applyRegistration("a", "", StartResult{TailnetName: "one.github", MagicDNSSuffix: "one.ts.net"}); err != nil {
		t.Fatal(err)
	}
	if err := m.AddHost(model.Host{Name: "b", Upstream: "2", Access: model.AccessPolicy{Mode: model.AccessMe}, HTTPRedirect: true}, false); err != nil {
		t.Fatal(err)
	}
	err := m.applyRegistration("a", "", StartResult{TailnetName: "two.github", MagicDNSSuffix: "two.ts.net"})
	if err == nil {
		t.Fatal("expected a different-tailnet guard while another saved host exists")
	}

	// Removing the other saved host allows the switch.
	if err := m.RemoveHost("b", false); err != nil {
		t.Fatal(err)
	}
	if err := m.applyRegistration("a", "", StartResult{TailnetName: "two.github", MagicDNSSuffix: "two.ts.net"}); err != nil {
		t.Fatal(err)
	}
	if got := m.Tailnet(); got.Name != "two.github" || got.MagicDNSSuffix != "two.ts.net" {
		t.Fatalf("tailnet = %+v", got)
	}
}
