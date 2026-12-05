package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/343max/tailgate/internal/daemon"
	"github.com/343max/tailgate/internal/model"
	"tailscale.com/util/qrcodes"
)

func runServe(args []string) int {
	head, child := splitChild(args)

	fs := flag.NewFlagSet("tailgate serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var access accessFlags
	access.bind(fs)
	name := fs.String("name", "", "")
	redirect := fs.Bool("http-redirect", true, "")
	insecure := fs.Bool("upstream-insecure", false, "")
	quiet := fs.Bool("q", false, "")
	quietLong := fs.Bool("quiet", false, "")
	_ = fs.Bool("v", false, "")
	_ = fs.Bool("verbose", false, "")

	flags, positional := permuteFlags(fs, head)
	if err := fs.Parse(flags); err != nil {
		return 2
	}
	if *quietLong {
		*quiet = true
	}
	if len(positional) != 1 {
		return usageError("serve needs exactly one upstream (e.g. 5173, http://app:3000)")
	}
	if *name == "" {
		return usageError("missing --name")
	}
	if err := model.ValidateName(*name); err != nil {
		return usageError(err.Error())
	}
	policy, err := access.policy()
	if err != nil {
		return usageError(err.Error())
	}

	c, err := appClient()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	tn, err := c.Tailnet(ctx)
	cancel()
	if err != nil {
		return fail(err)
	}
	if !tn.KeyPresent {
		return fail(fmt.Errorf("tailgate: no auth key is configured. Add one in Tailgate Settings and try again."))
	}

	req := daemon.HostAdd{
		Name:             *name,
		Upstream:         positional[0],
		Access:           policy,
		HTTPRedirect:     redirect,
		UpstreamInsecure: *insecure,
		Start:            true,
	}
	createCtx, createCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	res, err := c.CreateSession(createCtx, req, true)
	createCancel()
	if err != nil {
		return fail(fmt.Errorf("tailgate: %v", err))
	}
	url := res.Session.Status.URL
	if url == "" {
		return fail(fmt.Errorf("tailgate: session started but the daemon did not report a URL"))
	}

	fmt.Println(url)
	if !*quiet {
		fmt.Fprintln(os.Stderr)
		if _, err := qrcodes.Fprintln(os.Stderr, qrcodes.FormatAuto, url); err != nil {
			fmt.Fprintf(os.Stderr, "tailgate: qr: %v\n", err)
		}
	}

	runCtx, runCancel := context.WithCancel(context.Background())
	defer runCancel()
	if !*quiet {
		go func() {
			_ = c.FollowLogs(runCtx, *name, func(line string) {
				fmt.Fprintln(os.Stderr, line)
			})
		}()
	}
	watchCh := make(chan error, 1)
	go func() { watchCh <- c.WatchSession(runCtx, res.ID) }()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	stopSession := func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = c.DeleteSession(stopCtx, res.ID)
		stopCancel()
	}

	if len(child) > 0 {
		cmd := exec.Command(child[0], child[1:]...)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			stopSession()
			return fail(fmt.Errorf("tailgate: start command: %w", err))
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()

		select {
		case err := <-done:
			stopSession()
			return childExitCode(err)
		case sig := <-sigCh:
			stopSession()
			terminateChild(cmd, done)
			return signalExitCode(sig)
		case err := <-watchCh:
			terminateChild(cmd, done)
			stopSession()
			return sessionEnded(c, err)
		}
	}

	select {
	case sig := <-sigCh:
		stopSession()
		return signalExitCode(sig)
	case err := <-watchCh:
		stopSession()
		return sessionEnded(c, err)
	}
}

// sessionEnded distinguishes "the session was stopped" from "the app went
// away". The latter is an error the user must see.
func sessionEnded(c *daemon.Client, watchErr error) int {
	if watchErr != nil {
		return fail(fmt.Errorf("tailgate: tunnel closed: %v", watchErr))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()
	if _, err := c.Health(ctx); err != nil {
		return fail(fmt.Errorf("tailgate: Tailgate stopped; tunnel closed"))
	}
	fmt.Fprintln(os.Stderr, "session ended")
	return 0
}

func terminateChild(cmd *exec.Cmd, done <-chan error) {
	if cmd.Process == nil {
		return
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
}

func childExitCode(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		if code := ee.ExitCode(); code >= 0 {
			return code
		}
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
	}
	return 1
}

func signalExitCode(sig os.Signal) int {
	if s, ok := sig.(syscall.Signal); ok {
		return 128 + int(s)
	}
	return 130
}
