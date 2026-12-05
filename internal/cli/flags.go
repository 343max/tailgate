package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/343max/tailgate/internal/model"
)

// stringList is a repeatable flag that also splits comma-separated values.
type stringList struct {
	vals []string
	set  bool
}

func (s *stringList) String() string { return strings.Join(s.vals, ",") }

func (s *stringList) Set(v string) error {
	s.set = true
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			s.vals = append(s.vals, p)
		}
	}
	return nil
}

// accessFlags is the required, explicit access choice.
type accessFlags struct {
	me      bool
	tailnet bool
	users   stringList
}

func (a *accessFlags) bind(fs *flag.FlagSet) {
	fs.BoolVar(&a.me, "allow-me", false, "only the node owner may connect")
	fs.BoolVar(&a.tailnet, "allow-tailnet", false, "whole tailnet: anyone the tailnet ACL admits may connect")
	fs.Var(&a.users, "allow-users", "owner plus these logins (repeatable or comma-separated)")
}

func (a *accessFlags) policy() (model.AccessPolicy, error) {
	n := 0
	if a.me {
		n++
	}
	if a.tailnet {
		n++
	}
	if a.users.set {
		n++
	}
	if n != 1 {
		return model.AccessPolicy{}, fmt.Errorf("choose exactly one of --allow-me, --allow-users, --allow-tailnet")
	}
	switch {
	case a.me:
		return model.AccessPolicy{Mode: model.AccessMe}, nil
	case a.tailnet:
		return model.AccessPolicy{Mode: model.AccessEveryone}, nil
	default:
		p := model.AccessPolicy{Mode: model.AccessUsers, Users: a.users.vals}.Normalize()
		if err := p.Validate(); err != nil {
			return model.AccessPolicy{}, err
		}
		return p, nil
	}
}

// permuteFlags separates flags (and their values) from positional arguments,
// so flags may appear on either side of the positional arguments.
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

func splitChild(args []string) (head, child []string) {
	for i, a := range args {
		if a == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `usage:
  tailgate serve [--name N] (--allow-me|--allow-users LIST|--allow-tailnet)
                 [options] <upstream> [-- <command> ...]
  tailgate hosts list [--json]
  tailgate hosts add <name> <upstream> (--allow-me|--allow-users LIST|--allow-tailnet)
                    [--start] [--no-http-redirect] [--upstream-insecure]
  tailgate hosts start|stop|restart <name>
  tailgate hosts access <name> (--allow-me|--allow-users LIST|--allow-tailnet)
  tailgate hosts rm <name> [--forget] [--yes]
  tailgate hosts url <name>
  tailgate hosts logs <name> [-f] [--tail N]
  tailgate status [--json]
  tailgate version

Tailgate is a menu bar app. The CLI is a client of the running app; start
Tailgate.app first. It publishes a local HTTP(S) upstream as browser-trusted
HTTPS on your tailnet at https://<name>.<magic-dns-suffix>/.

The auth key is configured in Tailgate Settings and stored in the macOS
Keychain. The CLI never handles it.

Access is required and explicit:
  --allow-me              only you
  --allow-users a,b       you plus those tailnet logins
  --allow-tailnet         whole tailnet: anyone your tailnet ACL admits

Flags:
  --name string           node name (lowercase [a-z0-9-], <=40 chars)
  --http-redirect         also listen on :80 and 301 to https (default true)
  --upstream-insecure     skip TLS verification for an https:// upstream
  -q, --quiet             print only the URL (no QR or logs)
  -v, --verbose           verbose output where available

Examples:
  tailgate serve --name karaoke-app --allow-me 5173
  tailgate serve --name karaoke-app --allow-users max@example.com 5173 -- bun dev
  tailgate hosts add karaoke-app 5173 --allow-me --start
  tailgate hosts list
  tailgate status
`)
}
