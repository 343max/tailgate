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
	defaultControl    = "https://headscale.343max.de"
	defaultHealthAddr = "127.0.0.1:8099"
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
	HTTPRedirect     bool
	HealthAddr       string
	UpstreamInsecure bool
	Quiet            bool
	Verbose          bool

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
	cfg.Allow = append(cfg.Allow, m["allow"]...)
	cfg.Tags = append(cfg.Tags, m["tag"]...)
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
	if v, ok := os.LookupEnv("TAILGATE_PUBLIC"); ok {
		cfg.Public = envBool(v)
	}
	if v, ok := os.LookupEnv("TAILGATE_HTTP_REDIRECT"); ok {
		cfg.HTTPRedirect = envBool(v)
	}
	if v, ok := os.LookupEnv("TAILGATE_HEALTH_ADDR"); ok {
		cfg.HealthAddr = v
	}
	if v, ok := os.LookupEnv("TAILGATE_UPSTREAM_INSECURE"); ok {
		cfg.UpstreamInsecure = envBool(v)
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
