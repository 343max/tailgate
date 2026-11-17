package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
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
// the control server, auth key, state dir, health addr, and (with --name) a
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

	// 4. Health addr.
	r.checkHealthAddr(cfg.HealthAddr)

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

func maskKey(key string) string {
	const n = 10
	if len(key) < n {
		return key
	}
	return key[:n]
}

func (r *doctorReporter) checkAuthKey(key string, src authKeySource, cfg *Config) {
	shape := "unknown"
	switch {
	case strings.HasPrefix(key, "hskey-"):
		shape = "hskey"
	case strings.HasPrefix(key, "tskey-"):
		shape = "tskey"
	}
	r.line("ok", "auth key", fmt.Sprintf("%s (%s): %s… (len=%d, %s)", src.label, src.category, maskKey(key), len(key), shape))

	if len(cfg.Tags) > 0 {
		r.line("warn", "auth key", fmt.Sprintf("--tag requested (%s): the key must carry those tags — an untagged key is rejected at registration (create one with: headscale preauthkeys create --tags %s)", strings.Join(cfg.Tags, ","), strings.Join(cfg.Tags, ",")))
	}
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

func (r *doctorReporter) checkHealthAddr(addr string) {
	conn, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
	if err != nil {
		r.line("ok", "health addr", fmt.Sprintf("%s: free", addr))
		return
	}
	conn.Close()

	// Something is bound. It is only a failure when it is not a tailgate.
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/readyz")
	if err != nil {
		r.line("FAIL", "health addr", fmt.Sprintf("%s: port busy by a non-tailgate service (GET /readyz: %v)", addr, err))
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
	s := strings.TrimSpace(string(body))
	switch {
	case resp.StatusCode == http.StatusOK && s == "ok":
		r.line("ok", "health addr", fmt.Sprintf("%s: a tailgate is serving here (/readyz -> ok)", addr))
	case resp.StatusCode == http.StatusServiceUnavailable && s == "not ready":
		r.line("ok", "health addr", fmt.Sprintf("%s: a tailgate is here but not ready (/readyz -> %s)", addr, s))
	default:
		r.line("FAIL", "health addr", fmt.Sprintf("%s: port busy by a non-tailgate service (HTTP %d, body %q)", addr, resp.StatusCode, s))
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
	if len(tags) == 0 {
		r.line("ok", "tags", "none (untagged)")
	} else if len(cfg.Tags) == 0 {
		// Tags applied without any --tag request come from the preauth key.
		r.line("ok", "tags", fmt.Sprintf("%s (from the preauthkey)", strings.Join(tags, ",")))
	} else {
		r.line("ok", "tags", fmt.Sprintf("%s (requested with --tag)", strings.Join(tags, ",")))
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
	if len(tags) > 0 && !cfg.Public && len(cfg.Allow) == 0 {
		r.line("warn", "acl", fmt.Sprintf("node is tagged (%s); the default gate admits nobody — pass --allow <login> or --public", strings.Join(tags, ",")))
	}

	// 7. Reaping: the node must actually disappear on logout. A non-ephemeral
	// preauth key leaves it registered, so the next registration gets <name>-1.
	if nameOK {
		r.checkReaping(ctx, cfg, n)
	}
}

// checkReaping verifies the ephemeral node disappears on logout: it closes the
// just-registered node, then re-registers the same name and checks the control
// plane returns the plain name again rather than <name>-1. A <name>-1 means the
// previous node is still holding the name — the signature of a non-ephemeral
// preauth key.
func (r *doctorReporter) checkReaping(ctx context.Context, cfg *Config, n *node) {
	// Close the first node explicitly (it is also in the outer cleanup list;
	// Close is idempotent) so headscale reaps it before we re-register.
	n.srv.Close()

	// Let the logout propagate so an ephemeral reap doesn't race the first
	// re-registration.
	time.Sleep(500 * time.Millisecond)

	deadline := time.Now().Add(5 * time.Second)
	for {
		var clean cleanupList
		n2, err := startNode(ctx, cfg, cfg.Verbose, &clean)
		if err != nil {
			clean.run()
			if time.Now().After(deadline) {
				r.line("warn", "reaping", fmt.Sprintf("could not re-register %q to confirm reaping: %v", cfg.Name, err))
				return
			}
			time.Sleep(250 * time.Millisecond)
			continue
		}
		d2 := strings.TrimSuffix(n2.st.Self.DNSName, ".")
		clean.run()
		if strings.HasPrefix(d2, cfg.Name+".") {
			r.line("ok", "reaping", fmt.Sprintf("ephemeral node %s disappears on logout", cfg.Name))
			return
		}
		r.line("FAIL", "reaping", fmt.Sprintf("node %q is still holding its name after logout (re-registered as %q).\n%s\n  then delete the stale node:\n    headscale nodes list\n    headscale nodes delete -i <id>", cfg.Name, d2, ephemeralKeyHint))
		return
	}
}
