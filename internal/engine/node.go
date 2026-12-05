package engine

import (
	"context"
	"fmt"
	"github.com/343max/tailgate/internal/config"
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

// startNode creates and brings up the tsnet node. The server is registered for
// cleanup before Up so a failure on any later path still shuts it down.
//
// By default the node keeps its identity across runs: tsnet's on-disk store in
// Dir holds the node key, so a restart re-attaches to the same node and the
// control plane hands back the same name and tailnet IP. That is what makes a
// second run immediately usable — peers still have the node in their netmap and
// their resolver cache, instead of resolving a name that was just deleted (or a
// stale A record pointing at the previous run's dead IP).
//
// With cfg.Ephemeral the identity is throwaway instead: an in-memory store (the
// only kind tsnet allows for ephemeral nodes) and a logout on shutdown, which
// makes headscale delete the node so the next run's name is free.
func startNode(ctx context.Context, cfg *config.Config, verbose bool, clean *cleanupList) (*node, error) {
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
		Ephemeral:     cfg.Ephemeral,
		Dir:           filepath.Join(cfg.StateDir, cfg.Name),
		Logf:          logf,
		UserLogf:      userLogf,
		AdvertiseTags: cfg.Tags,
	}
	clean.add(func() { srv.Close() })

	if cfg.Ephemeral {
		// tsnet refuses an in-memory store unless the node is Ephemeral, and
		// an ephemeral node's identity is throwaway anyway: keeping it on disk
		// would only resurrect a node the control plane has already deleted.
		store, err := mem.New(log.Printf, "")
		if err != nil {
			return nil, fmt.Errorf("in-memory state store: %w", err)
		}
		srv.Store = store
	}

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

// staleNodeHint is appended to name-collision errors. What a taken name means
// depends on the mode: a persistent identity only collides with a node that is
// genuinely still registered under that name, while an ephemeral node collides
// with whatever the control plane has not reaped yet — most often a node left
// behind by a non-ephemeral key.
func staleNodeHint(ephemeral bool) string {
	if !ephemeral {
		return `  tailgate reuses one node identity per name (state dir <state-dir>/<name>), so a
  collision means a *different* node already owns the name: a leftover from an
  earlier --ephemeral run, or a second tailgate using the same --name from
  another --state-dir (e.g. another machine or container).
  Delete the stale node:
    headscale nodes list
    headscale nodes delete -i <id>`
	}
	return `  If this happens on the *second* run of a name that the first run released cleanly,
  your preauth key is probably not ephemeral — nodes then stay registered and keep
  the name. Check the row for the key printed above:
    headscale preauthkeys list    # Ephemeral must be true
  and mint one with:
    headscale preauthkeys create --user <you> --ephemeral --reusable --expiration 1y`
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
