// Package cli is the user-facing client of the running Tailgate app. It never
// starts a daemon; every command fails cleanly when the app is not running.
package cli

import (
	"context"
	"fmt"
	"os"
	"runtime/debug"
	"time"

	"github.com/343max/tailgate/internal/daemon"
)

const appNotRunning = "tailgate: Tailgate.app is not running. Launch Tailgate.app and try again."

func Run(args []string) int {
	if len(args) == 0 {
		printUsage(os.Stderr)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		printUsage(os.Stdout)
		return 0
	case "serve":
		return runServe(args[1:])
	case "hosts":
		return runHosts(args[1:])
	case "status":
		return runStatus(args[1:])
	case "version":
		fmt.Printf("tailgate %s (protocol %d)\n", version(), daemon.ProtocolVersion)
		return 0
	case "daemon":
		return runDaemon(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "tailgate: unknown command %q\n\n", args[0])
		printUsage(os.Stderr)
		return 2
	}
}

// Version is the release version, injected at build time with -ldflags.
// Local development builds keep the "dev" default.
var Version = "dev"

func version() string {
	if Version != "" && Version != "dev" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

// appClient connects to the app-owned daemon and verifies its protocol.
func appClient() (*daemon.Client, error) {
	c, err := daemon.DefaultClient()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	h, err := c.Health(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s", appNotRunning)
	}
	if h.Protocol != daemon.ProtocolVersion {
		return nil, fmt.Errorf("tailgate: daemon protocol %d does not match CLI protocol %d; restart Tailgate", h.Protocol, daemon.ProtocolVersion)
	}
	return c, nil
}

func usageError(msg string) int {
	fmt.Fprintf(os.Stderr, "tailgate: %s\n\n", msg)
	printUsage(os.Stderr)
	return 2
}

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "%v\n", err)
	return 1
}
