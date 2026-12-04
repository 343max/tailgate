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
// (same node, same cached cert for N, same identity mode) but serves a built-in
// handler, then starts a second node named N-cli and fetches https://<N>/
// through it. Only the server node needs a cert; the client node needs none.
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
	n, err := startNode(ctx, cfg, cfg.Verbose, &clean)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: %v\n", err)
		return 1
	}
	domain := strings.TrimSuffix(n.st.Self.DNSName, ".")
	if !strings.HasPrefix(domain, cfg.Name+".") {
		fmt.Fprintf(os.Stderr, "tailgate: name mismatch: asked for %q, got %q — another node already holds that name (headscale renames collisions to <name>-1). The key in use is %s; find its row in `headscale preauthkeys list`.\n%s\n", cfg.Name, domain, maskKey(cfg.AuthKey), staleNodeHint(cfg.Ephemeral))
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

	// The server handler is wrapped in the real identity gate, so selfcheck
	// proves the same policy serve applies: a caller the gate refuses must
	// fail here too, not silently pass.
	// Same tag policy as serve: a tagged node's owner is tagged-devices, so the
	// tailnet ACL is the policy.
	if n.st.Self.Tags != nil && taggedOpensGate(n.st.Self.Tags.AsSlice(), cfg.Public, cfg.Allow) {
		cfg.Public = true
	}
	gateHandler := newGate(cfg.Public, cfg.Allow, n.st.Self.UserID, n.lc.WhoIs).wrap(selfcheckHandler(n.lc))
	rawLn, err := n.srv.Listen("tcp", ":443")
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: listen :443: %v\n", err)
		return 1
	}
	httpSrv := &http.Server{
		Handler:           gateHandler,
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
	// The probe node follows the configured mode, because the mode has to match
	// the preauth key: registering it with --ephemeral against a reusable
	// non-ephemeral key only *expires* it server-side, so every run would leak
	// another <name>-cli node and the name would drift to <name>-cli-1. In
	// persistent mode the probe is therefore one stable node of its own (state
	// in <state-dir>/<name>-cli), reused by every selfcheck.
	cn, err := startNode(ctx, &clientCfg, cfg.Verbose, &clean)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tailgate: client node: %v\n", err)
		return 1
	}

	// 3. Wait until the server node is in the probe's netmap. tsnet reports
	// Running (with an IP) before the first full netmap has been applied, and a
	// fetch that starts in that window dies with "connect: network is
	// unreachable" because no route matches yet.
	if len(n.st.Self.TailscaleIPs) > 0 {
		want := n.st.Self.TailscaleIPs[0]
		deadline := time.Now().Add(15 * time.Second)
		for {
			if st, err := cn.lc.Status(ctx); err == nil {
				seen := false
				for _, p := range st.Peer {
					if slices.Contains(p.TailscaleIPs, want) {
						seen = true
						break
					}
				}
				if seen {
					break
				}
			}
			if time.Now().After(deadline) {
				fmt.Fprintf(os.Stderr, "tailgate: warning: %s is not in the probe node's netmap after 15s; fetching anyway\n", want)
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
	}

	// 4. Fetch through the client node: plain http.Client over the tailnet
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

	switch resp.StatusCode {
	case http.StatusOK:
		fmt.Printf("ok: https://%s/ -> HTTP %d\n", domain, resp.StatusCode)
		if !strings.Contains(string(body), "tailgate selfcheck") {
			fmt.Printf("FAIL: body did not match (got %q)\n", strings.TrimSpace(string(body)))
			failed = true
		} else {
			fmt.Printf("ok: body matches (%d bytes)\n", len(body))
		}
		if !reportTLS(resp) {
			failed = true
		}
	case http.StatusForbidden:
		// The tunnel, cert and data path all work; the identity gate refused
		// the caller. That is a real policy failure, not a transport failure.
		// Print the transport facts first so a gate denial can't hide a
		// broken tunnel or cert.
		if !reportTLS(resp) {
			failed = true
		}
		reason := strings.TrimPrefix(strings.TrimSpace(string(body)), "forbidden: ")
		fmt.Printf("FAIL: gate denied the caller (%s) — pass --allow <login>, --allow tag:…, or --public to admit them\n", reason)
		failed = true
	default:
		fmt.Printf("FAIL: unexpected status %d\n", resp.StatusCode)
		failed = true
		if !reportTLS(resp) {
			failed = true
		}
	}

	if failed {
		fmt.Println("FAIL")
		return 1
	}
	fmt.Println("PASS")
	return 0
}

// reportTLS prints the protocol, TLS version and certificate-chain facts of a
// completed response and reports whether they all held.
func reportTLS(resp *http.Response) bool {
	ok := true
	if resp.Proto != "HTTP/2.0" {
		fmt.Printf("FAIL: negotiated %s (want HTTP/2)\n", resp.Proto)
		ok = false
	} else {
		fmt.Println("ok: protocol HTTP/2")
	}

	if resp.TLS == nil {
		fmt.Println("FAIL: no TLS connection state")
		ok = false
	} else {
		fmt.Printf("ok: TLS %s\n", tlsVersionString(resp.TLS.Version))
		if len(resp.TLS.VerifiedChains) == 0 {
			fmt.Println("FAIL: certificate chain not verified")
			ok = false
		} else {
			issuer := resp.TLS.PeerCertificates[0].Issuer
			fmt.Printf("ok: chain verified, issuer CN=%s (O=%s)\n", issuer.CommonName, strings.Join(issuer.Organization, ", "))
		}
	}
	return ok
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
