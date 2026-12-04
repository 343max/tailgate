package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

const (
	defaultControl = "https://headscale.343max.de"
)

// Config holds every resolved setting. Auth key sources are kept separate so
// they can be resolved later in a strict precedence order (flags > env > file).
type Config struct {
	Name             string
	Control          string
	StateDir         string
	Allow            []string
	Public           bool
	Tags             []string
	NoTag            bool // --no-tag / TAILGATE_NO_TAG / no_tag: request no tag
	HTTPRedirect     bool
	UpstreamInsecure bool
	Quiet            bool
	Verbose          bool

	// Ephemeral throws the node identity away on exit: tsnet logs out and
	// headscale deletes the node. It trades a stable name and IP for guaranteed
	// cleanup and needs an ephemeral preauth key. Off by default — a persistent
	// identity re-attaches to the same node (same name, same tailnet IP) on the
	// next run, which is what keeps MagicDNS and the data path warm across
	// restarts (peers cache a peer's A record for a few seconds, and a miss
	// while the node is absent leaves them an NXDOMAIN for ~10s).
	Ephemeral bool

	// AuthKey is the resolved preauth key (set by resolveAuthKey; never logged).
	AuthKey string

	// Auth key, one field per source, resolved by resolveAuthKey.
	AuthKeyFlag     string // --authkey
	AuthKeyFileFlag string // --authkey-file
	AuthKeyCmdFlag  string // --authkey-command
	AuthKeyEnv      string // TAILGATE_AUTHKEY
	AuthKeyFileEnv  string // TAILGATE_AUTHKEY_FILE
	AuthKeyCmdEnv   string // TAILGATE_AUTHKEY_COMMAND
	AuthKeyCmdFile  string // authkey_command in the config file
}

// nameRe matches a valid tailgate node name: lowercase [a-z0-9-], at most 40
// characters, with no leading or trailing hyphen.
var nameRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$`)

// defaultTag is requested for every node unless --tag/TAILGATE_TAG/tag= say
// otherwise or --no-tag is passed. A tagged node belongs to the synthetic
// "tagged-devices" user, so the tailnet ACL — not the owner check — is the
// policy for it (see taggedOpensGate).
const defaultTag = "tag:tailgate"

// tagRe matches a tailscale ACL tag: tag:<lowercase name>.
var tagRe = regexp.MustCompile(`^tag:[a-z0-9][a-z0-9-]*$`)

// validateTags rejects anything that is not a tag:name, so a typo like
// "app:tailgate" fails here instead of at registration time.
func validateTags(tags []string) error {
	for _, t := range tags {
		if !tagRe.MatchString(t) {
			return fmt.Errorf("--tag %q: must look like tag:name (lowercase letters, digits, hyphens), e.g. tag:tailgate", t)
		}
	}
	return nil
}

// cleanTags drops empty entries (--tag "" is how a list-valued flag can be
// emptied by hand).
func cleanTags(tags []string) []string {
	out := tags[:0]
	for _, t := range tags {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func validateName(name string) error {
	if name == "" {
		return errors.New("missing required --name (a lowercase hostname like ta-core)")
	}
	if len(name) > 40 {
		return fmt.Errorf("--name %q: must be at most 40 characters (got %d)", name, len(name))
	}
	if !nameRe.MatchString(name) {
		return fmt.Errorf("--name %q: must be lowercase letters, digits and hyphens, with no leading or trailing hyphen", name)
	}
	return nil
}

// defaultStateDir returns $XDG_STATE_HOME/tailgate, else the platform default.
func defaultStateDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "tailgate")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "tailgate"
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "tailgate")
	}
	return filepath.Join(home, ".local", "state", "tailgate")
}

// configFilePath returns $XDG_CONFIG_HOME/tailgate/config, else ~/.config/tailgate/config.
func configFilePath() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "tailgate", "config")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "tailgate/config"
	}
	return filepath.Join(home, ".config", "tailgate", "config")
}

// loadConfigFile reads a key=value config file. Lines beginning with "#" are
// comments; repeated keys accumulate. A missing file yields a nil map.
func loadConfigFile(path string) (map[string][]string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string][]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		m[k] = append(m[k], v)
	}
	return m, nil
}

func lastValue(m map[string][]string, key string) string {
	vals := m[key]
	if len(vals) == 0 {
		return ""
	}
	return vals[len(vals)-1]
}

func applyFileConfig(cfg *Config, m map[string][]string) {
	if v := lastValue(m, "control"); v != "" {
		cfg.Control = v
	}
	if v := lastValue(m, "state_dir"); v != "" {
		cfg.StateDir = v
	}
	if v := lastValue(m, "authkey_command"); v != "" {
		cfg.AuthKeyCmdFile = v
	}
	if v := lastValue(m, "ephemeral"); v != "" {
		cfg.Ephemeral = envBool(v)
	}
	cfg.Allow = append(cfg.Allow, m["allow"]...)
	if tags, ok := m["tag"]; ok {
		// tag= in the file replaces the built-in default.
		cfg.Tags = append([]string(nil), tags...)
	}
	if v := lastValue(m, "no_tag"); v != "" {
		cfg.NoTag = envBool(v)
	}
}

func applyEnv(cfg *Config) {
	if v, ok := os.LookupEnv("TAILGATE_NAME"); ok {
		cfg.Name = v
	}
	if v, ok := os.LookupEnv("TAILGATE_CONTROL"); ok {
		cfg.Control = v
	}
	if v, ok := os.LookupEnv("TAILGATE_STATE_DIR"); ok {
		cfg.StateDir = v
	}
	if v, ok := os.LookupEnv("TAILGATE_AUTHKEY"); ok {
		cfg.AuthKeyEnv = v
	} else if v, ok := os.LookupEnv("TS_AUTHKEY"); ok {
		// TS_AUTHKEY is the tailscaled-style name used by the earlier spike;
		// accept it as a fallback so existing invocation styles keep working.
		cfg.AuthKeyEnv = v
	}
	if v, ok := os.LookupEnv("TAILGATE_AUTHKEY_FILE"); ok {
		cfg.AuthKeyFileEnv = v
	}
	if v, ok := os.LookupEnv("TAILGATE_AUTHKEY_COMMAND"); ok {
		cfg.AuthKeyCmdEnv = v
	}
	if v, ok := os.LookupEnv("TAILGATE_ALLOW"); ok {
		cfg.Allow = splitList(v)
	}
	if v, ok := os.LookupEnv("TAILGATE_TAG"); ok {
		cfg.Tags = splitList(v)
	}
	if v, ok := os.LookupEnv("TAILGATE_NO_TAG"); ok {
		cfg.NoTag = envBool(v)
	}
	if v, ok := os.LookupEnv("TAILGATE_PUBLIC"); ok {
		cfg.Public = envBool(v)
	}
	if v, ok := os.LookupEnv("TAILGATE_HTTP_REDIRECT"); ok {
		cfg.HTTPRedirect = envBool(v)
	}
	if v, ok := os.LookupEnv("TAILGATE_UPSTREAM_INSECURE"); ok {
		cfg.UpstreamInsecure = envBool(v)
	}
	if v, ok := os.LookupEnv("TAILGATE_EPHEMERAL"); ok {
		cfg.Ephemeral = envBool(v)
	}
	if v, ok := os.LookupEnv("TAILGATE_QUIET"); ok {
		cfg.Quiet = envBool(v)
	}
	if v, ok := os.LookupEnv("TAILGATE_VERBOSE"); ok {
		cfg.Verbose = envBool(v)
	}
}

func envBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// resolveAuthKey picks the first configured auth key source in precedence
// order: flags, then env, then config file. The error names the source that
// failed, or all of them if nothing was configured.
func resolveAuthKey(cfg *Config) (string, error) {
	type source struct {
		name string
		mode string // "literal", "file" or "command"
		val  string
	}
	order := []source{
		{"--authkey", "literal", cfg.AuthKeyFlag},
		{"--authkey-file", "file", cfg.AuthKeyFileFlag},
		{"--authkey-command", "command", cfg.AuthKeyCmdFlag},
		{"TAILGATE_AUTHKEY", "literal", cfg.AuthKeyEnv},
		{"TAILGATE_AUTHKEY_FILE", "file", cfg.AuthKeyFileEnv},
		{"TAILGATE_AUTHKEY_COMMAND", "command", cfg.AuthKeyCmdEnv},
		{"authkey_command (config file)", "command", cfg.AuthKeyCmdFile},
	}
	for _, s := range order {
		if strings.TrimSpace(s.val) == "" {
			continue
		}
		key, err := loadAuthKeyValue(s.mode, s.val)
		if err != nil {
			return "", fmt.Errorf("auth key from %s: %v", s.name, err)
		}
		if key != "" {
			return key, nil
		}
	}
	return "", errors.New("no auth key: set --authkey, --authkey-file, --authkey-command, " +
		"TAILGATE_AUTHKEY (or TS_AUTHKEY), TAILGATE_AUTHKEY_FILE, TAILGATE_AUTHKEY_COMMAND, " +
		"or authkey_command in the config file")
}

func loadAuthKeyValue(mode, val string) (string, error) {
	val = strings.TrimSpace(val)
	switch mode {
	case "literal":
		return val, nil
	case "file":
		data, err := os.ReadFile(val)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(data)), nil
	case "command":
		// Run via sh -c so the secret never appears in argv; only the command
		// string (e.g. "strongbox read tailgate-authkey") is visible.
		out, err := exec.Command("sh", "-c", val).Output()
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				msg := err.Error()
				if line := lastNonEmptyLine(ee.Stderr); line != "" {
					msg += ": " + line
				}
				return "", errors.New(msg + "\n  command: " + val)
			}
			return "", err
		}
		return strings.TrimSpace(string(out)), nil
	default:
		return "", fmt.Errorf("unknown auth key source %q", mode)
	}
}

// lastNonEmptyLine returns the final non-blank line of a command's stderr,
// trimmed and truncated, for inclusion in a diagnostic. The command's stdout is
// deliberately never inspected here (it is the key).
func lastNonEmptyLine(stderr []byte) string {
	lines := strings.Split(strings.TrimRight(string(stderr), "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			if len(line) > 200 {
				line = line[:200] + "\u2026"
			}
			return line
		}
	}
	return ""
}

// portString reports whether s is a valid TCP port number (1-65535).
func portString(s string) bool {
	n, err := strconv.Atoi(s)
	if err != nil {
		return false
	}
	return n >= 1 && n <= 65535
}
