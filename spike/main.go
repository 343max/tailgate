// Command spike answers the two phase-0 questions for tailgate:
//
//  1. Does a tsnet node register against headscale, get marked ephemeral, and
//     receive a real Let's Encrypt cert from the control plane?
//  2. Does the resulting https://<name>.<base>/ actually work over the tailnet,
//     with a publicly-trusted chain?
//
// It answers (2) without needing a second device: a second ephemeral tsnet node
// in the same process dials the first one through the tailnet.
//
//	go run ./spike -name spike        # self-check, then keep serving
//	go run ./spike -name spike -hold=false
//
// Run it twice: the second run should reuse the cached certificate.
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/ipn/store/mem"
	"tailscale.com/tsnet"
)

func main() {
	var (
		name    = flag.String("name", "spike", "node name (also the first label of the URL)")
		control = flag.String("control", "https://headscale.343max.de", "control server URL")
		state   = flag.String("state-dir", "", "state dir; <state>/<name>/certs holds the cert cache")
		tags    = flag.String("tag", "", "comma-separated tags to advertise, e.g. tag:apps")
		hold    = flag.Bool("hold", true, "keep serving after the self-check (Ctrl+C to stop)")
		verbose = flag.Bool("v", false, "verbose tsnet logs on stderr")
	)
	flag.Parse()

	authkey := os.Getenv("TS_AUTHKEY")
	if authkey == "" {
		fatalf("TS_AUTHKEY is not set")
	}
	if *state == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			fatalf("state dir: %v", err)
		}
		*state = filepath.Join(dir, "tailgate")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logf := func(string, ...any) {}
	if *verbose {
		logf = log.Printf
	}

	banner("1. register ephemeral node %q against %s", *name, *control)
	srv := &tsnet.Server{
		Hostname:      *name,
		ControlURL:    *control,
		AuthKey:       authkey,
		Ephemeral:     true,
		Dir:           filepath.Join(*state, *name),
		Logf:          logf,
		UserLogf:      log.Printf,
		AdvertiseTags: splitTags(*tags),
	}
	store, err := mem.New(log.Printf, "")
	if err != nil {
		fatalf("mem store: %v", err)
	}
	srv.Store = store // in-memory: only allowed for Ephemeral nodes; node identity is throwaway

	upCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	st, err := srv.Up(upCtx)
	cancel()
	if err != nil {
		fatalf("Up: %v", err)
	}
	defer srv.Close()
	cleaners = append(cleaners, func() { srv.Close() })

	domain := strings.TrimSuffix(st.Self.DNSName, ".")
	ok("up: DNSName=%s ips=%v", domain, st.Self.TailscaleIPs)
	ok("magicdns=%v certdomains=%v tags=%v", st.CurrentTailnet.MagicDNSEnabled, st.CertDomains, st.Self.Tags)
	if !strings.HasPrefix(domain, *name+".") {
		fatalf("name mismatch: asked for %q, got %q (headscale renames collisions to name-1)", *name, domain)
	}
	if len(st.CertDomains) == 0 {
		fatalf("no CertDomains: the control server does not offer node certs (dns.certificates.enabled?)")
	}

	lc, err := srv.LocalClient()
	if err != nil {
		fatalf("LocalClient: %v", err)
	}

	banner("2. certificate for %s", domain)
	// Compare the on-disk cache before/after: identical bytes means CertPair
	// returned the cached pair instead of talking to Let's Encrypt.
	cacheFile := filepath.Join(srv.Dir, "certs", domain+".crt")
	cachedBefore, _ := os.ReadFile(cacheFile)
	start := time.Now()
	certPEM, _, err := lc.CertPair(ctx, domain)
	took := time.Since(start).Round(time.Millisecond)
	cachedAfter, _ := os.ReadFile(cacheFile)
	if err != nil {
		if wait, isRL := local.RateLimitRetryAfter(err); isRL {
			fatalf("cert: rate limited, retry after %s: %v", wait, err)
		}
		fatalf("cert: %v", err)
	}
	leaf := parseLeaf(certPEM)
	ok("serial %s", leaf.SerialNumber)
	ok("cert in %s: issuer=%q subject=%q notBefore=%s notAfter=%s (%s left)",
		took, leaf.Issuer.CommonName, leaf.Subject.CommonName,
		leaf.NotBefore.Format(time.RFC3339), leaf.NotAfter.Format(time.RFC3339),
		time.Until(leaf.NotAfter).Round(time.Hour))
	ok("cache file %s (%d bytes)", cacheFile, len(cachedAfter))
	if len(cachedBefore) > 0 && bytes.Equal(cachedBefore, cachedAfter) {
		ok("=> CACHE HIT: cert in %s, nothing was issued", took)
	} else {
		ok("=> freshly issued in %s (previous cache: %d bytes)", took, len(cachedBefore))
	}

	banner("3. serve https on :443 via tsnet")
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		who, werr := lc.WhoIs(r.Context(), r.RemoteAddr)
		identity, tags := "-", "-"
		if werr == nil && who != nil {
			identity, tags = whoLogin(who), strings.Join(whoTags(who), ",")
		}
		fmt.Fprintf(w, "tailgate spike\nnode      %s\nhost      %s\nremote    %s\nidentity  %s\ntags      %s\nproto     %s\n",
			domain, r.Host, r.RemoteAddr, identity, tags, r.Proto)
	})
	rawLn, err := srv.Listen("tcp", ":443")
	if err != nil {
		fatalf("Listen: %v", err)
	}
	// ServeTLS + an explicit GetCertificate (instead of ListenTLS) so the server
	// advertises h2: ListenTLS builds a tls.Config without NextProtos, which
	// silently pins every client to HTTP/1.1.
	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         &tls.Config{GetCertificate: lc.GetCertificate},
	}
	go func() {
		if err := httpSrv.ServeTLS(rawLn, "", ""); err != nil && err != http.ErrServerClosed {
			log.Printf("serve: %v", err)
		}
	}()
	defer httpSrv.Close()
	ok("listening on https://%s/ (tailnet only)", domain)

	banner("4. self-check: a second ephemeral node fetches https://%s/", domain)
	cliName := *name + "-cli"
	cli := &tsnet.Server{
		Hostname:   cliName,
		ControlURL: *control,
		AuthKey:    authkey,
		Ephemeral:  true,
		Dir:        filepath.Join(*state, cliName),
		Logf:       logf,
		UserLogf:   log.Printf,
	}
	cliStore, err := mem.New(log.Printf, "")
	if err != nil {
		fatalf("mem store: %v", err)
	}
	cli.Store = cliStore
	cliUpCtx, cancel2 := context.WithTimeout(ctx, 90*time.Second)
	cliSt, err := cli.Up(cliUpCtx)
	cancel2()
	if err != nil {
		fatalf("client node Up: %v", err)
	}
	defer cli.Close()
	cleaners = append(cleaners, func() { cli.Close() })
	ok("client node %s up (%v)", strings.TrimSuffix(cliSt.Self.DNSName, "."), cliSt.Self.TailscaleIPs)

	client := &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			ForceAttemptHTTP2: true,
			// Everything goes through the client node's userspace tailnet stack,
			// so this exercises MagicDNS, WireGuard/DERP, TLS and the proxy.
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return cli.Dial(ctx, network, addr)
			},
			TLSClientConfig: &tls.Config{ServerName: domain},
		},
	}
	start = time.Now()
	resp, err := client.Get("https://" + domain + "/")
	if err != nil {
		fatalf("fetch: %v", err)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fatalf("fetch: HTTP %d: %s", resp.StatusCode, body)
	}
	took = time.Since(start).Round(time.Millisecond)
	ok("HTTP %s %s in %s (chain, hostname and root store all verified)", resp.Proto, resp.Status, took)
	ok("TLS %s, cert issued by %q", tls.VersionName(resp.TLS.Version), servedIssuer(resp.TLS))

	fmt.Printf("\n    %s\n\n", indent(string(body), "    "))

	if !*hold {
		banner("PASS — self-check complete")
		cleanup()
		return
	}
	banner("PASS — holding: https://%s/  (Ctrl+C to stop)", domain)
	<-ctx.Done()
	cleanup()
	fmt.Println()
}

func splitTags(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func whoLogin(w *apitype.WhoIsResponse) string {
	if w.UserProfile != nil {
		return w.UserProfile.LoginName
	}
	return "-"
}

func whoTags(w *apitype.WhoIsResponse) []string {
	if w.Node != nil {
		return w.Node.Tags
	}
	return nil
}

func parseLeaf(certPEM []byte) *x509.Certificate {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		fatalf("cert: not PEM")
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		fatalf("cert: %v", err)
	}
	return leaf
}

func servedIssuer(cs *tls.ConnectionState) string {
	if cs == nil || len(cs.PeerCertificates) == 0 {
		return "-"
	}
	return cs.PeerCertificates[0].Issuer.CommonName
}

func indent(s, pad string) string {
	return strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n"+pad), " ")
}

func banner(format string, args ...any) { fmt.Printf("\n== "+format+"\n", args...) }
func ok(format string, args ...any)     { fmt.Printf("   "+format+"\n", args...) }

// cleaners run before any exit path, so a failure still logs the node out and
// lets headscale reap it (a node left behind holds the name for the next run).
var cleaners []func()

func cleanup() {
	for i := len(cleaners) - 1; i >= 0; i-- {
		cleaners[i]()
	}
	cleaners = nil
}

func fatalf(format string, args ...any) {
	fmt.Printf("   FAIL "+format+"\n", args...)
	cleanup()
	os.Exit(1)
}
