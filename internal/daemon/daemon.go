// Package daemon runs the app-owned Tailgate supervisor and its Unix-socket
// HTTP API.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/343max/tailgate/internal/engine"
	"github.com/343max/tailgate/internal/keychain"
	"github.com/343max/tailgate/internal/state"
)

const ProtocolVersion = 1

// Config controls one daemon process.
type Config struct {
	BaseDir    string
	SocketPath string
	Owner      string
	ParentPID  int
	Version    string
	Verbose    bool
	Keys       KeyStore // optional for tests
}

// KeyStore is the Keychain surface the daemon needs.
type KeyStore interface {
	Get() (string, error)
	Set(string) error
	Delete() error
	Status() (bool, string, error)
}

func DefaultConfig() Config {
	dir, _ := state.DefaultDir()
	return Config{
		BaseDir:    dir,
		SocketPath: filepath.Join(dir, "daemon.sock"),
		Owner:      "app",
		Version:    "dev",
	}
}

type Daemon struct {
	cfg     Config
	store   *state.Store
	keys    KeyStore
	mgr     *engine.Manager
	hub     *hub
	srv     *http.Server
	ln      net.Listener
	lock    *os.File
	warn    []string
	started time.Time
	once    sync.Once
	done    chan struct{}

	keyMu      sync.RWMutex
	keyPresent bool
	keyMasked  string
	keyErr     string
}

// Run starts the daemon and blocks until ctx is cancelled or a client asks it
// to shut down.
func Run(ctx context.Context, cfg Config) error {
	if cfg.BaseDir == "" {
		cfg.BaseDir, _ = state.DefaultDir()
	}
	if cfg.SocketPath == "" {
		cfg.SocketPath = filepath.Join(cfg.BaseDir, "daemon.sock")
	}
	if cfg.Owner == "" {
		cfg.Owner = "app"
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	if err := os.MkdirAll(cfg.BaseDir, 0o700); err != nil {
		return fmt.Errorf("daemon: create base dir: %w", err)
	}

	lock, err := acquireLock(filepath.Join(cfg.BaseDir, "daemon.lock"))
	if err != nil {
		return fmt.Errorf("daemon: another instance is already running: %w", err)
	}
	defer releaseLock(lock)

	store, err := state.Open(cfg.BaseDir)
	if err != nil {
		return err
	}
	exe, _ := os.Executable()
	keys := cfg.Keys
	if keys == nil {
		keys = keychain.New(keychain.WithTrustedPaths(exe, "/usr/bin/security"))
	}

	d := &Daemon{
		cfg:     cfg,
		store:   store,
		keys:    keys,
		hub:     newHub(),
		started: time.Now(),
		done:    make(chan struct{}),
	}
	mgr, warnings, err := engine.NewManager(store, keys, cfg.BaseDir, func(ev engine.Event) {
		d.hub.publish(ev)
		if cfg.Verbose && ev.Error != "" {
			log.Printf("%s %s: %s", ev.Type, ev.Name, ev.Error)
		}
	})
	if err != nil {
		return fmt.Errorf("daemon: load state: %w", err)
	}
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	defer lifeCancel()
	mgr.SetLifetimeContext(lifeCtx)
	d.mgr = mgr
	d.warn = warnings
	d.refreshKeyStatus()
	for _, w := range warnings {
		log.Printf("tailgate: %s", w)
	}

	_ = os.Remove(cfg.SocketPath)
	rawLn, err := net.Listen("unix", cfg.SocketPath)
	if err != nil {
		return fmt.Errorf("daemon: listen %s: %w", cfg.SocketPath, err)
	}
	if err := os.Chmod(cfg.SocketPath, 0o600); err != nil {
		rawLn.Close()
		return fmt.Errorf("daemon: chmod socket: %w", err)
	}
	d.ln = &authListener{Listener: rawLn}

	d.srv = &http.Server{
		Handler:           d.routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := d.srv.Serve(d.ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
			log.Printf("tailgate daemon: serve: %v", err)
		}
	}()

	if cfg.ParentPID > 0 {
		go d.watchParent(cfg.ParentPID)
	}
	go d.mgr.Restore()

	select {
	case <-ctx.Done():
	case <-d.done:
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	d.srv.SetKeepAlivesEnabled(false)
	_ = rawLn.Close()
	lifeCancel()
	_ = d.srv.Shutdown(shutdownCtx)
	d.mgr.Shutdown()
	_ = os.Remove(cfg.SocketPath)
	return nil
}

func (d *Daemon) refreshKeyStatus() {
	present, masked, err := d.keys.Status()
	d.keyMu.Lock()
	d.keyPresent = present
	d.keyMasked = masked
	d.keyErr = ""
	if err != nil {
		d.keyErr = err.Error()
	}
	d.keyMu.Unlock()
}

func (d *Daemon) keyStatus() (bool, string, string) {
	d.keyMu.RLock()
	defer d.keyMu.RUnlock()
	return d.keyPresent, d.keyMasked, d.keyErr
}

func (d *Daemon) requestShutdown() {
	d.once.Do(func() { close(d.done) })
}

func (d *Daemon) watchParent(pid int) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-d.done:
			return
		case <-t.C:
			if err := syscall.Kill(pid, 0); err != nil {
				log.Printf("tailgate daemon: parent %d is gone; shutting down", pid)
				d.requestShutdown()
				return
			}
		}
	}
}

// authListener rejects connections from a different uid.
type authListener struct {
	net.Listener
}

func (l *authListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if !peerAllowed(c) {
			_ = c.Close()
			continue
		}
		return c, nil
	}
}

func acquireLock(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func releaseLock(f *os.File) {
	if f == nil {
		return
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}
