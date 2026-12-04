package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// doctorReporter prints ok/warn/FAIL lines and remembers whether anything
// failed so runDoctor can pick the exit code.
type doctorReporter struct {
	failed    int
	controlOK bool
}

func (r *doctorReporter) line(status, check, detail string) {
	if status == "FAIL" {
		r.failed++
	}
	fmt.Printf("%-4s %-13s %s\n", status, check, detail)
}

// runDoctor implements `tailgate doctor [--name N]`: a preflight that checks
// the control server, auth key, state dir, and (with --name) a
// real one-shot registration. It exits 0 unless something failed.
func runDoctor(cfg *Config) int {
	if cfg.Name != "" {
		if err := validateName(cfg.Name); err != nil {
			fmt.Fprintf(os.Stderr, "tailgate: %v\n\n", err)
			printUsage(os.Stderr)
			return 2
		}
	}

	r := &doctorReporter{}
	ctx := context.Background()

	// 1. Control server.
	r.checkControl(ctx, cfg.Control)

	// 2. Auth key (never log the value).
	key, src, err := resolveAuthKeyWithSource(cfg)
	if err != nil {
		r.line("FAIL", "auth key", err.Error())
	} else {
		r.checkAuthKey(key, src, cfg)
	}

	// 3. State dir (and the cert cache for --name, if given).
	r.checkStateDir(cfg.StateDir, cfg.Name)

	// 4. Identity mode: persistent is the default, and it changes what the
	// registration check below proves.
	if cfg.Ephemeral {
		r.line("ok", "mode", "ephemeral: the node is deleted on exit, so the next run registers a new one (no identity on disk); needs an EPHEMERAL preauth key")
	} else {
		r.line("ok", "mode", fmt.Sprintf("persistent: a re-run re-attaches to the same node, name and tailnet IP (state: %s); needs a reusable NON-ephemeral preauth key", filepath.Join(cfg.StateDir, cfg.Name)))
	}

	// 5+6. Name availability and ACL sanity need a real registration.
	if cfg.Name != "" && err == nil && r.controlOK {
		cfg.AuthKey = key
		r.checkNode(ctx, cfg)
	} else if cfg.Name != "" && !r.controlOK {
		r.line("warn", "registration", "skipped: control server check failed")
	}

	fmt.Println()
	if r.failed > 0 {
		fmt.Printf("summary: FAIL (%d failed)\n", r.failed)
		return 1
	}
	fmt.Println("summary: ok")
	return 0
}

func (r *doctorReporter) checkControl(ctx context.Context, control string) {
	u := strings.TrimRight(control, "/") + "/health"
	client := &http.Client{Timeout: 10 * time.Second}
	start := time.Now()
	resp, err := client.Get(u)
	took := time.Since(start)
	if err != nil {
		r.line("FAIL", "control", fmt.Sprintf("%s: %v — this must be the server_url value in your headscale config", u, err))
		return
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		r.line("FAIL", "control", fmt.Sprintf("%s: HTTP %d (expected 200) — this must be the server_url value in your headscale config", u, resp.StatusCode))
		return
	}
	r.controlOK = true
	r.line("ok", "control", fmt.Sprintf("%s -> HTTP %d in %s", u, resp.StatusCode, took.Round(time.Millisecond)))
}

// authKeySource names where an auth key came from, for the doctor report.
type authKeySource struct {
	label    string // e.g. "--authkey-file", "TAILGATE_AUTHKEY"
	category string // flag, env, file, command or config
}

// resolveAuthKeyWithSource mirrors resolveAuthKey's precedence order but also
// reports which source won. It never returns the key's value to the caller's
// output path; only length/shape/mask are derived from it.
func resolveAuthKeyWithSource(cfg *Config) (string, authKeySource, error) {
	envLabel := "TAILGATE_AUTHKEY"
	if _, ok := os.LookupEnv("TAILGATE_AUTHKEY"); !ok {
		if _, ok := os.LookupEnv("TS_AUTHKEY"); ok {
			envLabel = "TS_AUTHKEY"
		}
	}

	type candidate struct {
		src  authKeySource
		mode string
		val  string
	}
	order := []candidate{
		{authKeySource{"--authkey", "flag"}, "literal", cfg.AuthKeyFlag},
		{authKeySource{"--authkey-file", "file"}, "file", cfg.AuthKeyFileFlag},
		{authKeySource{"--authkey-command", "command"}, "command", cfg.AuthKeyCmdFlag},
		{authKeySource{envLabel, "env"}, "literal", cfg.AuthKeyEnv},
		{authKeySource{"TAILGATE_AUTHKEY_FILE", "file"}, "file", cfg.AuthKeyFileEnv},
		{authKeySource{"TAILGATE_AUTHKEY_COMMAND", "command"}, "command", cfg.AuthKeyCmdEnv},
		{authKeySource{"authkey_command (config file)", "config"}, "command", cfg.AuthKeyCmdFile},
	}
	for _, c := range order {
		if strings.TrimSpace(c.val) == "" {
			continue
		}
		key, err := loadAuthKeyValue(c.mode, c.val)
		if err != nil {
			return "", c.src, fmt.Errorf("auth key from %s: %v", c.src.label, err)
		}
		if key != "" {
			return key, c.src, nil
		}
	}
	return "", authKeySource{}, errors.New("no auth key: set --authkey, --authkey-file, --authkey-command, " +
		"TAILGATE_AUTHKEY (or TS_AUTHKEY), TAILGATE_AUTHKEY_FILE, TAILGATE_AUTHKEY_COMMAND, " +
		"or authkey_command in the config file")
}

// maskKey shortens a preauth key to the part `headscale preauthkeys list`
// prints (it shows hskey-auth-<id>-***), so a doctor line can be matched
// against that list by eye. Nothing past the id is ever echoed.
func maskKey(key string) string {
	if parts := strings.SplitN(key, "-", 4); len(parts) == 4 && parts[0] == "hskey" {
		return parts[0] + "-" + parts[1] + "-" + parts[2] + "…"
	}
	const n = 12
	if len(key) <= n {
		return key
	}
	return key[:n] + "…"
}

func (r *doctorReporter) checkAuthKey(key string, src authKeySource, cfg *Config) {
	shape := "unknown"
	switch {
	case strings.HasPrefix(key, "hskey-"):
		shape = "hskey"
	case strings.HasPrefix(key, "tskey-"):
		shape = "tskey"
	}
	r.line("ok", "auth key", fmt.Sprintf("%s (%s): %s (len=%d, %s)", src.label, src.category, maskKey(key), len(key), shape))
}

func (r *doctorReporter) checkStateDir(stateDir, name string) {
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		r.line("FAIL", "state dir", fmt.Sprintf("%s: cannot create: %v", stateDir, err))
		return
	}
	probe := filepath.Join(stateDir, ".tailgate-doctor-write-test")
	if err := os.WriteFile(probe, []byte("x"), 0o600); err != nil {
		r.line("FAIL", "state dir", fmt.Sprintf("%s: not writable: %v", stateDir, err))
		return
	}
	os.Remove(probe)
	r.line("ok", "state dir", fmt.Sprintf("%s: exists and writable", stateDir))

	if name != "" {
		r.describeCertCache(stateDir, name)
	}
}

// describeCertCache reports the tsnet on-disk cert cache for name, if any.
// The MagicDNS base is only known after registration, so glob the certs dir
// and reuse readCertCache for each cached certificate found.
func (r *doctorReporter) describeCertCache(stateDir, name string) {
	dir := filepath.Join(stateDir, name, "certs")
	files, _ := filepath.Glob(filepath.Join(dir, "*.crt"))
	if len(files) == 0 {
		r.line("ok", "state dir", fmt.Sprintf("no cert cache yet for %q (the first run issues one)", name))
		return
	}
	for _, f := range files {
		domain := strings.TrimSuffix(filepath.Base(f), ".crt")
		st := readCertCache(filepath.Join(stateDir, name), domain)
		if !st.Present {
			continue
		}
		switch {
		case st.Expires.IsZero():
			r.line("warn", "state dir", fmt.Sprintf("cert cache %s: present but unparseable", domain))
		case st.valid(time.Now()):
			r.line("ok", "state dir", fmt.Sprintf("cert cache %s: valid until %s", domain, st.Expires.Format(time.RFC3339)))
		default:
			r.line("warn", "state dir", fmt.Sprintf("cert cache %s: expired %s", domain, st.Expires.Format(time.RFC3339)))
		}
	}
}

// checkNode does the real one-shot registration. It intentionally does not
// fetch a certificate: CertDomains being non-empty proves the control plane is
// willing to issue one, and an issuance would cost a Let's Encrypt slot.
func (r *doctorReporter) checkNode(ctx context.Context, cfg *Config) {
	var clean cleanupList
	defer clean.run()

	n, err := startNode(ctx, cfg, cfg.Verbose, &clean)
	if err != nil {
		r.line("FAIL", "registration", err.Error())
		return
	}

	domain := strings.TrimSuffix(n.st.Self.DNSName, ".")
	nameOK := strings.HasPrefix(domain, cfg.Name+".")
	if !nameOK {
		r.line("FAIL", "name", fmt.Sprintf("asked for %q, got %q — a stale node is holding the name (headscale renames collisions to <name>-1). Find it with:\n  headscale nodes list\nand remove it with:\n  headscale nodes delete -i <id>", cfg.Name, domain))
	} else {
		r.line("ok", "name", fmt.Sprintf("registered as %s", domain))
	}

	r.line("ok", "ip", fmt.Sprintf("tailnet IPs: %s", ipsString(n.st.Self.TailscaleIPs)))

	tags := []string{}
	if n.st.Self.Tags != nil {
		tags = n.st.Self.Tags.AsSlice()
	}
	switch {
	case len(tags) == 0 && len(cfg.Tags) > 0:
		// The request was ignored: tags are applied by the preauth key, and
		// this key carries none. An untagged node is owner-gated instead.
		r.line("warn", "tags", fmt.Sprintf("none (untagged) although %s was requested — tags come from the preauth key and this one carries none; the gate is owner-only for this node", strings.Join(cfg.Tags, ",")))
	case len(tags) == 0:
		r.line("ok", "tags", "none (untagged)")
	case len(cfg.Tags) == 0:
		// Tags applied without any tag request come from the preauth key.
		r.line("ok", "tags", fmt.Sprintf("%s (from the preauthkey)", strings.Join(tags, ",")))
	default:
		r.line("ok", "tags", fmt.Sprintf("%s (requested)", strings.Join(tags, ",")))
	}

	switch {
	case len(n.st.CertDomains) == 0:
		r.line("FAIL", "cert domains", "control server offered no certificate domains (is dns.certificates.enabled on headscale?)")
	case !slices.Contains(n.st.CertDomains, domain):
		r.line("FAIL", "cert domains", fmt.Sprintf("CertDomains=%v does not contain %s", n.st.CertDomains, domain))
	default:
		r.line("ok", "cert domains", strings.Join(n.st.CertDomains, ","))
	}

	// 6. ACL sanity: reachability is always ACL-gated, and a tagged node's
	// owner is the synthetic "tagged-devices" user, so the default gate
	// admits nobody.
	r.line("ok", "acl", "reachability from other devices depends on your tailnet ACL")
	switch {
	case cfg.Public:
		r.line("ok", "gate", "--public: every caller the tailnet ACL admits passes")
	case taggedOpensGate(tags, cfg.Public, cfg.Allow):
		r.line("ok", "gate", fmt.Sprintf("node is tagged (%s): every caller the tailnet ACL admits passes (ACL is the policy); narrow it with --allow <login|tag:…>", strings.Join(tags, ",")))
	case len(cfg.Allow) > 0:
		r.line("ok", "gate", fmt.Sprintf("owner + %s", strings.Join(cfg.Allow, ",")))
	default:
		r.line("ok", "gate", "owner only (untagged node, no --allow/--public)")
	}

	// 7. Identity across a restart: a persistent node must come back as the
	// same node with the same tailnet IP (that is what keeps peers' MagicDNS
	// caches valid), an ephemeral one must be gone so the name is free again.
	if nameOK {
		r.checkIdentity(ctx, cfg, n)
	}
}

// checkIdentity proves what the configured mode promises, by closing the
// freshly registered node and registering the same name again:
//
//   - persistent (default): the same node comes back — same node ID, same
//     tailnet IP. That is what keeps a peer's MagicDNS cache and data path
//     valid across a restart, and what stops a name collision from ever
//     forming.
//   - --ephemeral: the node is gone, so the name is free and the next run
//     registers a new node at the plain name instead of <name>-1.
func (r *doctorReporter) checkIdentity(ctx context.Context, cfg *Config, n *node) {
	firstID := n.st.Self.ID
	firstIPs := ipsString(n.st.Self.TailscaleIPs)

	// Close the first node explicitly (it is also in the outer cleanup list;
	// Close is idempotent) so the control plane settles before we re-register.
	n.srv.Close()
	if cfg.Ephemeral {
		// Let the logout propagate so an ephemeral reap doesn't race the first
		// re-registration.
		time.Sleep(500 * time.Millisecond)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		var clean cleanupList
		n2, err := startNode(ctx, cfg, cfg.Verbose, &clean)
		if err != nil {
			clean.run()
			if time.Now().After(deadline) {
				r.line("warn", "identity", fmt.Sprintf("could not re-register %q to confirm the identity mode: %v", cfg.Name, err))
				return
			}
			time.Sleep(250 * time.Millisecond)
			continue
		}
		d2 := strings.TrimSuffix(n2.st.Self.DNSName, ".")
		id2 := n2.st.Self.ID
		ips2 := ipsString(n2.st.Self.TailscaleIPs)
		clean.run()

		switch {
		case !strings.HasPrefix(d2, cfg.Name+"."):
			// Same in both modes: the name is taken by some other node.
			r.line("FAIL", "identity", fmt.Sprintf("the name is held by another node: re-registered as %q instead of %s.\n%s", d2, cfg.Name, staleNodeHint(cfg.Ephemeral)))
			return

		case cfg.Ephemeral:
			r.line("ok", "identity", fmt.Sprintf("ephemeral as configured: the node is gone after exit, so the next run gets %s back", cfg.Name))
			return

		case id2 == firstID && ips2 == firstIPs:
			r.line("ok", "identity", fmt.Sprintf("persistent as configured: same node (%s) and same tailnet IP (%s) after a restart — peers keep their MagicDNS cache and data path", id2, ips2))
			return

		default:
			r.line("FAIL", "identity", fmt.Sprintf("persistent mode did not reuse the node: node ID %s -> %s, IP %s -> %s.\n  The state dir is %s; if it was deleted, a fresh node is expected once.\n  If it persists across restarts, the preauth key is probably ephemeral\n  (headscale reaps ephemeral nodes after node.ephemeral.inactivity_timeout).\n  Check its row in `headscale preauthkeys list`: Ephemeral must be false.", firstID, id2, firstIPs, ips2, filepath.Join(cfg.StateDir, cfg.Name)))
			return
		}
	}
}
