package cli

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/343max/tailgate/internal/daemon"
)

// runDaemon is the internal helper the app spawns. It is deliberately not
// listed as a user command; there is no CLI "start the daemon" workflow.
func runDaemon(args []string) int {
	cfg := daemon.DefaultConfig()
	cfg.Version = version()
	socket := ""
	fs := flag.NewFlagSet("tailgate daemon", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	_ = fs.Bool("foreground", true, "")
	fs.StringVar(&cfg.BaseDir, "base-dir", cfg.BaseDir, "")
	fs.StringVar(&socket, "socket", "", "")
	fs.StringVar(&cfg.Owner, "owner", cfg.Owner, "")
	fs.IntVar(&cfg.ParentPID, "parent-pid", 0, "")
	fs.StringVar(&cfg.Version, "version", cfg.Version, "")
	fs.BoolVar(&cfg.Verbose, "verbose", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if socket == "" {
		socket = cfg.BaseDir + "/daemon.sock"
	}
	cfg.SocketPath = socket
	if err := daemon.Run(context.Background(), cfg); err != nil {
		fmt.Fprintf(os.Stderr, "tailgate daemon: %v\n", err)
		return 1
	}
	return 0
}
