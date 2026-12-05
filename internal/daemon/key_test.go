package daemon

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/343max/tailgate/internal/model"
)

type fakeKeys struct {
	key string
}

func (f *fakeKeys) Get() (string, error) {
	if f.key == "" {
		return "", errNotFound
	}
	return f.key, nil
}
func (f *fakeKeys) Set(k string) error { f.key = k; return nil }
func (f *fakeKeys) Delete() error      { f.key = ""; return nil }
func (f *fakeKeys) Status() (bool, string, error) {
	if f.key == "" {
		return false, "", nil
	}
	return true, mask(f.key), nil
}

var errNotFound = &notFoundError{}

type notFoundError struct{}

func (*notFoundError) Error() string { return "not found" }

func mask(k string) string {
	if len(k) <= 12 {
		return k
	}
	return k[:12] + "…"
}

func TestDaemonTailnetKeyLifecycle(t *testing.T) {
	dir := shortDir(t)
	socket := filepath.Join(dir, "daemon.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	keys := &fakeKeys{}
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{BaseDir: dir, SocketPath: socket, Owner: "test", Version: "test", Keys: keys})
	}()
	select {
	case err := <-done:
		t.Fatalf("daemon exited early: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	waitForSocket(t, socket)
	c := NewClient(socket)

	// A Tailscale key determines the provider and fixed control URL.
	tsKey := "tskey-auth-" + "0123456789abcdef" + "0123456789abcdef"
	if _, err := c.do(context.Background(), "PUT", "/v1/tailnet", map[string]string{
		"authKey": tsKey,
	}, nil); err != nil {
		t.Fatal(err)
	}
	tn, err := c.Tailnet(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !tn.KeyPresent || tn.Tailnet.Provider != model.ProviderTailscale {
		t.Fatalf("tailnet = %+v", tn)
	}
	if tn.Tailnet.ControlURL != "https://controlplane.tailscale.com" {
		t.Fatalf("control = %q", tn.Tailnet.ControlURL)
	}
	if tn.Tailnet.VerifiedAt.IsZero() == false {
		t.Fatal("a newly saved key must be pending, not verified")
	}

	// A malformed key is rejected and does not replace the stored key.
	if _, err := c.do(context.Background(), "PUT", "/v1/tailnet", map[string]string{
		"authKey": "tskey-client-short",
	}, nil); err == nil {
		t.Fatal("expected format error")
	}
	if keys.key != tsKey {
		t.Fatal("bad key replaced the stored key")
	}

	if _, err := c.do(context.Background(), "DELETE", "/v1/tailnet/key", nil, nil); err != nil {
		t.Fatal(err)
	}
	tn, _ = c.Tailnet(context.Background())
	if tn.KeyPresent || keys.key != "" {
		t.Fatal("key was not removed")
	}

	_ = c.Shutdown(context.Background())
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("daemon did not stop")
	}
}
