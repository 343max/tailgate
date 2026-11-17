package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// cleanupList runs registered cleanups in reverse order on every exit path so
// a failure never leaves the tsnet node behind (a hard kill otherwise holds
// the name until headscale's inactivity GC).
type cleanupList struct {
	funcs []func()
}

func (c *cleanupList) add(f func()) { c.funcs = append(c.funcs, f) }

func (c *cleanupList) run() {
	for i := len(c.funcs) - 1; i >= 0; i-- {
		c.funcs[i]()
	}
	c.funcs = nil
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	res, err := parseArgs(args)
	if err != nil {
		var ue *usageError
		if errors.As(err, &ue) {
			fmt.Fprintf(os.Stderr, "tailgate: %s\n\n", ue.msg)
			printUsage(os.Stderr)
			return 2
		}
		fmt.Fprintf(os.Stderr, "tailgate: %s\n", err)
		return 1
	}

	switch res.action {
	case "help":
		printUsage(os.Stdout)
		return 0
	case "doctor":
		return runDoctor(res.cfg)
	case "selfcheck":
		return runSelfcheck(res.cfg)
	case "healthcheck":
		return runHealthcheck(res.cfg.HealthAddr)
	case "serve":
		return runServe(res.cfg, res.upstreamRaw, res.child)
	}
	fmt.Fprintln(os.Stderr, "tailgate: internal error: unknown action")
	return 1
}

func runServe(cfg *Config, upstreamRaw string, child []string) int {
	if err := validateName(cfg.Name); err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: %v\n\n", err)
		printUsage(os.Stderr)
		return 2
	}

	upstream, err := parseUpstream(upstreamRaw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: %v\n", err)
		return 1
	}

	authkey, err := resolveAuthKey(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: %v\n", err)
		return 1
	}
	cfg.AuthKey = authkey

	progressf := func(format string, a ...any) {
		if !cfg.Quiet {
			fmt.Fprintf(os.Stderr, format+"\n", a...)
		}
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Record the first signal so we can exit 128+signum, and cancel ctx so
	// in-flight startup (Up, cert warm) aborts.
	var signum atomic.Int32
	go func() {
		s, ok := <-sigCh
		if !ok {
			return
		}
		if ss, ok := s.(syscall.Signal); ok {
			signum.Store(int32(ss))
		}
		cancel()
	}()

	var clean cleanupList
	defer clean.run()

	// 1. Bring the node up.
	n, err := startNode(ctx, cfg, cfg.Verbose, &clean)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: %v\n", err)
		return 1
	}

	// 2. Validate the DNS name and cert domains.
	domain := strings.TrimSuffix(n.st.Self.DNSName, ".")
	if !strings.HasPrefix(domain, cfg.Name+".") {
		fmt.Fprintf(os.Stderr, "tailgate: name mismatch: asked for %q, got %q — a stale node is likely holding the name (headscale renames collisions to <name>-1). Find it with:\n  headscale nodes list\nand remove it with:\n  headscale nodes delete -i <id>\n%s\n", cfg.Name, domain, ephemeralKeyHint)
		return 1
	}
	if len(n.st.CertDomains) == 0 || !slices.Contains(n.st.CertDomains, domain) {
		fmt.Fprintf(os.Stderr, "tailgate: control server did not offer a certificate for %q (CertDomains=%v; is dns.certificates.enabled on headscale?)\n", domain, n.st.CertDomains)
		return 1
	}
	progressf("node %s (%s)", domain, ipsString(n.st.Self.TailscaleIPs))

	// 3. Warm the certificate.
	state := &healthState{}
	state.running.Store(true)
	leaf, cached, took, err := warmCert(ctx, n.lc, n.srv.Dir, domain, progressf)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: %v\n", err)
		return 1
	}
	state.cert.Store(true)
	if cached {
		progressf("cert cached until %s", leaf.NotAfter.Format(time.RFC3339))
	} else {
		progressf("cert issued in %s (valid until %s)", took.Round(time.Millisecond), leaf.NotAfter.Format(time.RFC3339))
	}

	// A tagged node's owner is the synthetic "tagged-devices" user, so with
	// the default gate it admits nobody. Make that discoverable instead of a
	// silent 403 later.
	var selfTags []string
	if n.st.Self.Tags != nil {
		selfTags = n.st.Self.Tags.AsSlice()
	}
	if len(selfTags) > 0 && !cfg.Public && len(cfg.Allow) == 0 {
		progressf("warning: node is tagged (%s); a tagged node's owner is the synthetic \"tagged-devices\" user,\nso the default gate admits nobody. Pass --allow <login> or --public to let callers in.", strings.Join(selfTags, ","))
	}

	// 4. Start the proxy, redirect and health servers.
	handler := newGate(cfg.Public, cfg.Allow, n.st.Self.UserID, n.lc.WhoIs).wrap(newReverseProxy(upstream, cfg.UpstreamInsecure))

	rawLn, err := n.srv.Listen("tcp", ":443")
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: listen :443: %v\n", err)
		return 1
	}
	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         &tls.Config{GetCertificate: n.lc.GetCertificate},
	}
	go func() {
		if err := httpSrv.ServeTLS(rawLn, "", ""); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "tailgate: serve: %v\n", err)
		}
	}()
	clean.add(func() { httpSrv.Close() })

	if cfg.HTTPRedirect {
		ln80, err := n.srv.Listen("tcp", ":80")
		if err != nil {
			fmt.Fprintf(os.Stderr, "tailgate: listen :80: %v\n", err)
			return 1
		}
		redirSrv := &http.Server{
			Handler:           redirectHandler(domain),
			ReadHeaderTimeout: 10 * time.Second,
		}
		go func() {
			if err := redirSrv.Serve(ln80); err != nil && err != http.ErrServerClosed {
				fmt.Fprintf(os.Stderr, "tailgate: redirect: %v\n", err)
			}
		}()
		clean.add(func() { redirSrv.Close() })
	}

	hsrv, err := startHealthServer(cfg.HealthAddr, state)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: %v\n", err)
		return 1
	}
	clean.add(func() { hsrv.Close() })

	// 5. The single line of stdout.
	fmt.Printf("https://%s/\n", domain)

	// 6. Child command or block until signal.
	if len(child) > 0 {
		return runChild(child, ctx, &signum)
	}
	<-ctx.Done()
	return 128 + int(signum.Load())
}

func ipsString(ips []netip.Addr) string {
	parts := make([]string, len(ips))
	for i, ip := range ips {
		parts[i] = ip.String()
	}
	return strings.Join(parts, ", ")
}

// runChild starts a command with the caller's stdio and cwd intact, then ties
// its lifetime to the tunnel: when it exits we tear down and exit with its
// status; on our own signal we TERM it, wait up to 5s, then KILL it and exit
// 128+signum.
func runChild(argv []string, ctx context.Context, signum *atomic.Int32) int {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: start command: %v\n", err)
		return 1
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case err := <-done:
		fmt.Fprintf(os.Stderr, "command exited with %s\n", describeExit(err))
		return childExitCode(err)
	case <-ctx.Done():
		if cmd.Process != nil {
			cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				cmd.Process.Kill()
				<-done
			}
		}
		fmt.Fprintln(os.Stderr, "shutting down")
		return 128 + int(signum.Load())
	}
}

func describeExit(err error) string {
	if err == nil {
		return "status 0"
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if code := ee.ExitCode(); code >= 0 {
			return fmt.Sprintf("status %d", code)
		}
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return fmt.Sprintf("signal %s", ws.Signal())
		}
		return err.Error()
	}
	return err.Error()
}

func childExitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if code := ee.ExitCode(); code >= 0 {
			return code
		}
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return 1
	}
	return 1
}
