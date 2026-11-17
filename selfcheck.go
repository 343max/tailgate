package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"tailscale.com/client/local"
)

// runSelfcheck implements `tailgate selfcheck --name N`: an end-to-end proof
// that needs no second device. It starts the tunnel exactly as serve would
// (same node, same cached cert for N) but serves a built-in handler, then
// starts a second ephemeral node named N-cli and fetches https://<N>/ through
// it. Only the server node needs a cert; the client node needs none.
func runSelfcheck(cfg *Config) int {
	if err := validateName(cfg.Name); err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: %v\n\n", err)
		printUsage(os.Stderr)
		return 2
	}

	authkey, err := resolveAuthKey(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: %v\n", err)
		return 1
	}
	cfg.AuthKey = authkey

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var clean cleanupList
	defer clean.run()

	logf := func(format string, a ...any) {
		if !cfg.Quiet {
			fmt.Fprintf(os.Stderr, format+"\n", a...)
		}
	}

	// 1. Server node, exactly as serve.
	n, err := startNode(ctx, cfg, cfg.Verbose, cfg.Quiet, &clean)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: %v\n", err)
		return 1
	}
	domain := strings.TrimSuffix(n.st.Self.DNSName, ".")
	if !strings.HasPrefix(domain, cfg.Name+".") {
		fmt.Fprintf(os.Stderr, "tailgate: name mismatch: asked for %q, got %q — a stale node is likely holding the name (headscale renames collisions to <name>-1). Find it with:\n  headscale nodes list\nand remove it with:\n  headscale nodes delete -i <id>\n", cfg.Name, domain)
		return 1
	}
	if len(n.st.CertDomains) == 0 || !slices.Contains(n.st.CertDomains, domain) {
		fmt.Fprintf(os.Stderr, "tailgate: control server did not offer a certificate for %q (CertDomains=%v; is dns.certificates.enabled on headscale?)\n", domain, n.st.CertDomains)
		return 1
	}

	// Warm the cert. For a name already in the cache this is ~0.7s and costs
	// no Let's Encrypt issuance.
	if _, _, _, err := warmCert(ctx, n.lc, n.srv.Dir, domain, logf); err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: %v\n", err)
		return 1
	}

	rawLn, err := n.srv.Listen("tcp", ":443")
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: listen :443: %v\n", err)
		return 1
	}
	httpSrv := &http.Server{
		Handler:           selfcheckHandler(n.lc),
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         &tls.Config{GetCertificate: n.lc.GetCertificate},
	}
	go func() {
		if err := httpSrv.ServeTLS(rawLn, "", ""); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "tailgate: selfcheck serve: %v\n", err)
		}
	}()
	clean.add(func() { httpSrv.Close() })

	// 2. Client node named N-cli (untagged; it needs no certificate).
	clientCfg := *cfg
	clientCfg.Name = cfg.Name + "-cli"
	clientCfg.Tags = nil
	clientCfg.Allow = nil
	clientCfg.Public = false
	cn, err := startNode(ctx, &clientCfg, cfg.Verbose, cfg.Quiet, &clean)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: client node: %v\n", err)
		return 1
	}

	// 3. Fetch through the client node: plain http.Client over the tailnet
	// dialer, ForceAttemptHTTP2, system roots, real hostname verification.
	client := cn.srv.HTTPClient()
	client.Timeout = 30 * time.Second

	resp, err := client.Get("https://" + domain + "/")
	if err != nil {
		fmt.Printf("FAIL: fetch https://%s/: %v\n", domain, err)
		return 1
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	failed := false
	if resp.StatusCode != http.StatusOK {
		fmt.Printf("FAIL: status %d (want 200)\n", resp.StatusCode)
		failed = true
	} else {
		fmt.Printf("ok: https://%s/ -> HTTP %d\n", domain, resp.StatusCode)
	}

	if !strings.Contains(string(body), "tailgate selfcheck") {
		fmt.Printf("FAIL: body did not match (got %q)\n", strings.TrimSpace(string(body)))
		failed = true
	} else {
		fmt.Printf("ok: body matches (%d bytes)\n", len(body))
	}

	if resp.Proto != "HTTP/2.0" {
		fmt.Printf("FAIL: negotiated %s (want HTTP/2)\n", resp.Proto)
		failed = true
	} else {
		fmt.Printf("ok: protocol HTTP/2\n")
	}

	if resp.TLS == nil {
		fmt.Println("FAIL: no TLS connection state")
		failed = true
	} else {
		fmt.Printf("ok: TLS %s\n", tlsVersionString(resp.TLS.Version))
		if len(resp.TLS.VerifiedChains) == 0 {
			fmt.Println("FAIL: certificate chain not verified")
			failed = true
		} else {
			issuer := resp.TLS.PeerCertificates[0].Issuer
			fmt.Printf("ok: chain verified, issuer CN=%s (O=%s)\n", issuer.CommonName, strings.Join(issuer.Organization, ", "))
		}
	}

	if failed {
		fmt.Println("FAIL")
		return 1
	}
	fmt.Println("PASS")
	return 0
}

// selfcheckHandler answers any path with a small deterministic body carrying
// the Host and, when available, the caller's WhoIs identity.
func selfcheckHandler(lc *local.Client) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := "tailgate selfcheck\n"
		body += "Host: " + r.Host + "\n"
		if who, err := lc.WhoIs(r.Context(), r.RemoteAddr); err == nil && who != nil && who.UserProfile != nil {
			body += "WhoIs: " + who.UserProfile.LoginName + "\n"
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, body)
	})
}

func tlsVersionString(v uint16) string {
	switch v {
	case tls.VersionTLS10:
		return "1.0"
	case tls.VersionTLS11:
		return "1.1"
	case tls.VersionTLS12:
		return "1.2"
	case tls.VersionTLS13:
		return "1.3"
	default:
		return fmt.Sprintf("0x%04x", v)
	}
}
