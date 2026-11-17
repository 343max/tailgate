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
func startNode(ctx context.Context, cfg *Config, verbose, quiet bool, clean *cleanupList) (*node, error) {
	logf := logger.Logf(func(string, ...any) {})
	if verbose {
		logf = log.Printf
	}
	userLogf := logger.Logf(log.Printf)
	if quiet {
		userLogf = func(string, ...any) {}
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
