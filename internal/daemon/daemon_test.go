package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/343max/tailgate/internal/model"
)

func waitForSocket(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fi, err := os.Stat(path); err == nil && fi.Mode()&os.ModeSocket != 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("socket %s did not appear", path)
}

func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "tg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestDaemonUDSLifecycle(t *testing.T) {
	dir := shortDir(t)
	socket := filepath.Join(dir, "daemon.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{BaseDir: dir, SocketPath: socket, Owner: "test", Version: "test", Keys: &fakeKeys{}})
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("daemon did not stop")
		}
	}()

	waitForSocket(t, socket)
	if fi, err := os.Stat(socket); err != nil {
		t.Fatal(err)
	} else if fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %o, want 600", fi.Mode().Perm())
	}

	c := NewClient(socket)
	h, err := c.Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if h.Protocol != ProtocolVersion || h.Owner != "test" {
		t.Fatalf("health = %+v", h)
	}

	st, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.KeyPresent || len(st.Hosts) != 0 {
		t.Fatalf("initial status = %+v", st)
	}

	if err := c.AddHost(context.Background(), HostAdd{
		Name: "karaoke-app", Upstream: "5173",
		Access: model.AccessPolicy{Mode: model.AccessMe},
	}); err != nil {
		t.Fatal(err)
	}
	hosts, err := c.Hosts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0].Host.Name != "karaoke-app" {
		t.Fatalf("hosts = %+v", hosts)
	}
	if hosts[0].Host.DesiredRunning {
		t.Fatal("hosts add must default to stopped")
	}

	// No key is configured, so a start must fail cleanly rather than panic or
	// leave a runtime behind.
	if _, err := c.StartHost(context.Background(), "karaoke-app", true); err == nil {
		t.Fatal("start without a key should fail")
	}

	if err := c.SetAccess(context.Background(), "karaoke-app", model.AccessPolicy{
		Mode: model.AccessUsers, Users: []string{"max@example.com"},
	}); err != nil {
		t.Fatal(err)
	}
	hosts, _ = c.Hosts(context.Background())
	if hosts[0].Host.Access.Mode != model.AccessUsers {
		t.Fatalf("access = %+v", hosts[0].Host.Access)
	}

	if err := c.DeleteHost(context.Background(), "karaoke-app", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "state.json")); err != nil {
		t.Fatalf("state file: %v", err)
	}

	if err := c.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}
