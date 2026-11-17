package main

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/ipn/store/mem"
	"tailscale.com/tsnet"
	"tailscale.com/types/logger"
)

// node is a running tsnet server plus the pieces of its status we use.
type node struct {
	srv *tsnet.Server
	st  *ipnstate.Status
	lc  *local.Client
}

// startNode creates and brings up the ephemeral tsnet node. The server is
// registered for cleanup before Up so a failure on any later path still logs
// the node out (letting headscale reap it).
func startNode(ctx context.Context, cfg *Config, verbose bool, clean *cleanupList) (*node, error) {
	logf := logger.Logf(func(string, ...any) {})
	if verbose {
		logf = log.Printf
	}
	// tsnet's user-facing log (the "tsnet starting with hostname …" and
	// "LocalBackend state is …" lines) is noise for a non-interactive tool:
	// interactive login is not a supported path. Keep it silent unless -v.
	userLogf := logger.Logf(func(string, ...any) {})
	if verbose {
		userLogf = log.Printf
	}

	srv := &tsnet.Server{
		Hostname:      cfg.Name,
		ControlURL:    cfg.Control,
		AuthKey:       cfg.AuthKey,
		Ephemeral:     true,
		Dir:           filepath.Join(cfg.StateDir, cfg.Name),
		Logf:          logf,
		UserLogf:      userLogf,
		AdvertiseTags: cfg.Tags,
	}
	clean.add(func() { srv.Close() })

	// tsnet refuses an in-memory store unless the node is Ephemeral, and the
	// node identity is throwaway anyway.
	store, err := mem.New(log.Printf, "")
	if err != nil {
		return nil, fmt.Errorf("in-memory state store: %w", err)
	}
	srv.Store = store

	upCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	st, err := srv.Up(upCtx)
	if err != nil {
		return nil, annotateUpError(err, cfg.Tags)
	}
	lc, err := srv.LocalClient()
	if err != nil {
		return nil, fmt.Errorf("LocalClient: %w", err)
	}
	return &node{srv: srv, st: st, lc: lc}, nil
}

// ephemeralKeyHint is appended to name-collision errors: a node that stays
// registered after a clean exit is the signature of a non-ephemeral preauth
// key. tailgate keeps no node identity (in-memory store), so the key must be
// ephemeral.
const ephemeralKeyHint = `  If this happens on the *second* run of a name that the first run released cleanly,
  your preauth key is probably not ephemeral — nodes then stay registered and keep
  the name. Check with:
    headscale preauthkeys list    # Ephemeral must be true
  and mint one with:
    headscale preauthkeys create --user <you> --ephemeral --reusable --expiration 1y`

// annotateUpError surfaces the tag-mismatch failure verbatim plus the hint for
// minting a correctly-tagged key.
func annotateUpError(err error, tags []string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "are invalid or not permitted") {
		return fmt.Errorf("%s\n  hint: the preauth key must carry the requested tags; create one with:\n  headscale preauthkeys create --tags %s", msg, strings.Join(tags, ","))
	}
	return err
}
