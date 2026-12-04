package main

import (
	"flag"
	"fmt"
	"io"
	"strings"
)

// usageError marks a CLI usage problem: the message is printed together with
// usage and the process exits with status 2.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usageErrorf(format string, a ...any) error {
	return &usageError{fmt.Sprintf(format, a...)}
}

// stringList is a flag.Value for repeatable flags (--allow, --tag). The first
// Set clears the underlying slice so flags fully replace lower-precedence
// values (env / config file) rather than appending to them.
type stringList struct {
	vals *[]string
	set  bool
}

func (s *stringList) String() string { return strings.Join(*s.vals, ",") }

func (s *stringList) Set(v string) error {
	if !s.set {
		*s.vals = nil
		s.set = true
	}
	*s.vals = append(*s.vals, v)
	return nil
}

type parseResult struct {
	cfg         *Config
	upstreamRaw string
	child       []string
	action      string // "serve", "doctor", "selfcheck", "help"
}

// parseArgs parses flags with precedence flags > env > config file. Flags may
// appear before or after the positional upstream (GNU-style permutation), so
// both "tailgate --name x 8080" and "tailgate 8080 --name x" work.
func parseArgs(args []string) (*parseResult, error) {
	cfg := &Config{
		Control:      defaultControl,
		HTTPRedirect: true,
		StateDir:     defaultStateDir(),
		Tags:         []string{defaultTag},
	}

	fileVals, err := loadConfigFile(configFilePath())
	if err != nil {
		return nil, fmt.Errorf("config file: %w", err)
	}
	applyFileConfig(cfg, fileVals)
	applyEnv(cfg)

	for _, a := range args {
		if a == "--detach" || a == "-detach" {
			return nil, usageErrorf("--detach does not exist: tailgate runs in the foreground")
		}
	}

	// Split off a child command at the first "--".
	head := args
	var child []string
	for i, a := range args {
		if a == "--" {
			head = args[:i]
			child = args[i+1:]
			break
		}
	}

	fs := flag.NewFlagSet("tailgate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}

	var allow stringList
	allow.vals = &cfg.Allow
	var tag stringList
	tag.vals = &cfg.Tags

	fs.StringVar(&cfg.Name, "name", cfg.Name, "")
	fs.StringVar(&cfg.Control, "control", cfg.Control, "")
	fs.StringVar(&cfg.AuthKeyFlag, "authkey", "", "")
	fs.StringVar(&cfg.AuthKeyFileFlag, "authkey-file", "", "")
	fs.StringVar(&cfg.AuthKeyCmdFlag, "authkey-command", "", "")
	fs.StringVar(&cfg.StateDir, "state-dir", cfg.StateDir, "")
	fs.BoolVar(&cfg.Public, "public", cfg.Public, "")
	fs.Var(&allow, "allow", "")
	fs.Var(&tag, "tag", "")
	var noTag bool
	fs.BoolVar(&noTag, "no-tag", cfg.NoTag, "")
	fs.BoolVar(&cfg.HTTPRedirect, "http-redirect", cfg.HTTPRedirect, "")
	fs.BoolVar(&cfg.UpstreamInsecure, "upstream-insecure", cfg.UpstreamInsecure, "")
	fs.BoolVar(&cfg.Ephemeral, "ephemeral", cfg.Ephemeral, "")
	fs.BoolVar(&cfg.Quiet, "q", cfg.Quiet, "")
	fs.BoolVar(&cfg.Quiet, "quiet", cfg.Quiet, "")
	fs.BoolVar(&cfg.Verbose, "v", cfg.Verbose, "")
	fs.BoolVar(&cfg.Verbose, "verbose", cfg.Verbose, "")

	flags, positional := permuteFlags(fs, head)
	if err := fs.Parse(flags); err != nil {
		if err == flag.ErrHelp {
			return &parseResult{action: "help"}, nil
		}
		return nil, usageErrorf("%s", err)
	}

	// Tag precedence, highest first: --tag/--no-tag, then env, then config.
	if tag.set && noTag {
		return nil, usageErrorf("--tag and --no-tag are mutually exclusive")
	}
	switch {
	case tag.set:
		cfg.NoTag = false
	case noTag, cfg.NoTag:
		cfg.NoTag = true
	}
	cfg.Tags = cleanTags(cfg.Tags)
	if cfg.NoTag {
		cfg.Tags = nil
	}
	if err := validateTags(cfg.Tags); err != nil {
		return nil, usageErrorf("%s", err)
	}

	if len(positional) == 0 {
		return nil, usageErrorf("missing upstream (e.g. 8080, 127.0.0.1:8080, http://app:3000)")
	}
	switch positional[0] {
	case "healthcheck":
		// Removed: tailgate has no health endpoint any more. Say so instead of
		// letting the name fall through as an upstream and complaining about a
		// missing --name.
		return nil, usageErrorf("healthcheck was removed: tailgate no longer serves a health endpoint; readiness is the URL line on stdout")
	case "doctor":
		return &parseResult{cfg: cfg, action: "doctor"}, nil
	case "selfcheck":
		return &parseResult{cfg: cfg, action: "selfcheck"}, nil
	}
	if len(positional) > 1 {
		return nil, usageErrorf("unexpected argument %q", positional[1])
	}

	return &parseResult{cfg: cfg, action: "serve", upstreamRaw: positional[0], child: child}, nil
}

// permuteFlags separates flag tokens (and the values they consume) from
// positional arguments, so flags may appear on either side of the positional
// upstream. Unknown flags are left for flag.Parse to reject.
func permuteFlags(fs *flag.FlagSet, args []string) (flags, positional []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-" || !strings.HasPrefix(a, "-") {
			positional = append(positional, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		name, _, hasValue := strings.Cut(name, "=")
		flags = append(flags, a)
		if hasValue {
			continue
		}
		if f := fs.Lookup(name); f != nil {
			if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !bf.IsBoolFlag() {
				if i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
		}
	}
	return flags, positional
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `usage: tailgate [flags] <upstream> [-- <command> ...]
       tailgate doctor [--name N]

Publishes a local host:port as browser-trusted HTTPS on a self-hosted
headscale tailnet. Nothing is published on the host; networking is userspace.

Arguments:
  <upstream>    local address to publish: 8080, 127.0.0.1:8080,
                http://app:3000, or https://x:8443
  -- <cmd...>   run a command and tie its lifetime to the tunnel

Flags:
  --name string
        node name (required, lowercase [a-z0-9-], <=40 chars)
  --control string
        headscale control server URL (default "https://headscale.343max.de")
  --authkey string
        preauth key (literal)
  --authkey-file string
        read the preauth key from a file
  --authkey-command string
        produce the preauth key via sh -c (the secret never appears in argv)
  --state-dir string
        state directory holding the cert cache (default $XDG_STATE_HOME/tailgate)
  --allow value
        allow a login or tag:... (repeatable; adds to the owner)
  --public
        allow every caller the tailnet ACL already admits
  --tag value
        advertise an ACL tag (repeatable; default "tag:tailgate"; the key
        must carry it; a tagged node is gated by the tailnet ACL)
  --no-tag
        request no tag at all (needs a key without tags; untagged nodes
        are gated by their owner)
  --http-redirect
        also listen on :80 and 301 to https (default true)
  --upstream-insecure
        skip TLS verification for an https:// upstream
  --ephemeral
        throw the node identity away on exit (needs an ephemeral preauth
        key); the default is a persistent identity that re-attaches to the
        same node, name and tailnet IP on the next run
  -q, --quiet
        print only the final URL (no progress output or QR code)
  -v, --verbose
        enable verbose tsnet logs

Every flag has a TAILGATE_* environment equivalent (e.g. TAILGATE_NAME,
TAILGATE_CONTROL, TAILGATE_AUTHKEY, TAILGATE_AUTHKEY_FILE,
TAILGATE_AUTHKEY_COMMAND, TAILGATE_STATE_DIR, TAILGATE_ALLOW, TAILGATE_PUBLIC,
TAILGATE_TAG, TAILGATE_NO_TAG, TAILGATE_HTTP_REDIRECT, TAILGATE_UPSTREAM_INSECURE,
TAILGATE_EPHEMERAL, TAILGATE_QUIET, TAILGATE_VERBOSE).
Flags accept one or two leading dashes: --name and -name are the same.
TS_AUTHKEY is also accepted as a fallback for TAILGATE_AUTHKEY.
Precedence: flags > env > config file ($XDG_CONFIG_HOME/tailgate/config).
The built-in control default is https://headscale.343max.de (this tailnet's
own headscale); --control, TAILGATE_CONTROL, or control= in the config file
points tailgate at a different instance.

Examples:
  tailgate --name ta-core 8080
  tailgate --name ta-core 8080 -- bun dev
  tailgate --name ta-core --tag tag:apps --allow max 127.0.0.1:3000

Note: the default tag is tag:tailgate, so a node is gated by your tailnet ACL
("--allow <login|tag:...>" narrows that). An untagged node (--no-tag, needs a
key without tags) is reachable by its owner only.`)
}
