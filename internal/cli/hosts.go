package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/343max/tailgate/internal/daemon"
	"github.com/343max/tailgate/internal/model"
)

func runHosts(args []string) int {
	if len(args) == 0 {
		return usageError("hosts needs a subcommand: list, add, start, stop, restart, access, rm, url, logs")
	}
	switch args[0] {
	case "list":
		return hostsList(args[1:])
	case "add":
		return hostsAdd(args[1:])
	case "start":
		return hostsStart(args[1:])
	case "stop":
		return hostsStop(args[1:])
	case "restart":
		return hostsRestart(args[1:])
	case "access":
		return hostsAccess(args[1:])
	case "rm":
		return hostsRemove(args[1:])
	case "url":
		return hostsURL(args[1:])
	case "logs":
		return hostsLogs(args[1:])
	default:
		return usageError(fmt.Sprintf("unknown hosts subcommand %q", args[0]))
	}
}

func hostsList(args []string) int {
	fs := flag.NewFlagSet("tailgate hosts list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c, err := appClient()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hosts, err := c.Hosts(ctx)
	if err != nil {
		return fail(err)
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"hosts": hosts})
		return 0
	}
	if len(hosts) == 0 {
		fmt.Println("no saved hosts")
		return 0
	}
	fmt.Printf("%-24s %-22s %-10s %-10s %s\n", "NAME", "UPSTREAM", "ACCESS", "STATE", "URL")
	for _, v := range hosts {
		fmt.Printf("%-24s %-22s %-10s %-10s %s\n",
			v.Host.Name, v.Host.Upstream, accessString(v.Host.Access), string(v.Status.Phase), v.Status.URL)
	}
	return 0
}

func hostsAdd(args []string) int {
	fs := flag.NewFlagSet("tailgate hosts add", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var access accessFlags
	access.bind(fs)
	start := fs.Bool("start", false, "")
	noRedirect := fs.Bool("no-http-redirect", false, "")
	insecure := fs.Bool("upstream-insecure", false, "")
	flags, positional := permuteFlags(fs, args)
	if err := fs.Parse(flags); err != nil {
		return 2
	}
	if len(positional) != 2 {
		return usageError("hosts add needs <name> and <upstream>")
	}
	name, upstream := positional[0], positional[1]
	if err := model.ValidateName(name); err != nil {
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
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req := daemon.HostAdd{
		Name:             name,
		Upstream:         upstream,
		Access:           policy,
		HTTPRedirect:     boolPtr(!*noRedirect),
		UpstreamInsecure: *insecure,
		Start:            false,
	}
	if err := c.AddHost(ctx, req); err != nil {
		return fail(fmt.Errorf("tailgate: %v", err))
	}
	if *start {
		st, err := c.StartHost(ctx, name, true)
		if err != nil {
			return fail(fmt.Errorf("tailgate: %v", err))
		}
		if u := hostURL(st, name); u != "" {
			fmt.Println(u)
		}
		return 0
	}
	fmt.Printf("added %s (stopped)\n", name)
	return 0
}

func hostsStart(args []string) int {
	return simpleHostAction("start", args)
}

func hostsStop(args []string) int {
	return simpleHostAction("stop", args)
}

func hostsRestart(args []string) int {
	return simpleHostAction("restart", args)
}

func simpleHostAction(action string, args []string) int {
	fs := flag.NewFlagSet("tailgate hosts "+action, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		return usageError("hosts " + action + " needs one host name")
	}
	name := fs.Arg(0)
	c, err := appClient()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	switch action {
	case "start":
		st, err := c.StartHost(ctx, name, true)
		if err != nil {
			return fail(fmt.Errorf("tailgate: %v", err))
		}
		if u := hostURL(st, name); u != "" {
			fmt.Println(u)
		}
	case "stop":
		if err := c.StopHost(ctx, name); err != nil {
			return fail(fmt.Errorf("tailgate: %v", err))
		}
		fmt.Printf("stopped %s\n", name)
	case "restart":
		st, err := c.RestartHost(ctx, name)
		if err != nil {
			return fail(fmt.Errorf("tailgate: %v", err))
		}
		if u := hostURL(st, name); u != "" {
			fmt.Println(u)
		}
	}
	return 0
}

func hostsAccess(args []string) int {
	fs := flag.NewFlagSet("tailgate hosts access", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var access accessFlags
	access.bind(fs)
	flags, positional := permuteFlags(fs, args)
	if err := fs.Parse(flags); err != nil {
		return 2
	}
	if len(positional) != 1 {
		return usageError("hosts access needs one host name")
	}
	policy, err := access.policy()
	if err != nil {
		return usageError(err.Error())
	}
	c, err := appClient()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.SetAccess(ctx, positional[0], policy); err != nil {
		return fail(fmt.Errorf("tailgate: %v", err))
	}
	fmt.Printf("%s access: %s\n", positional[0], accessString(policy))
	return 0
}

func hostsRemove(args []string) int {
	fs := flag.NewFlagSet("tailgate hosts rm", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	forget := fs.Bool("forget", false, "")
	yes := fs.Bool("yes", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		return usageError("hosts rm needs one host name")
	}
	name := fs.Arg(0)
	if !*yes {
		if !confirm(fmt.Sprintf("Remove host %s%s?", name, map[bool]string{true: " and delete its local identity"}[*forget])) {
			return fail(fmt.Errorf("tailgate: aborted; pass --yes to remove"))
		}
	}
	c, err := appClient()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.DeleteHost(ctx, name, *forget); err != nil {
		return fail(fmt.Errorf("tailgate: %v", err))
	}
	fmt.Printf("removed %s\n", name)
	return 0
}

func hostsURL(args []string) int {
	fs := flag.NewFlagSet("tailgate hosts url", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		return usageError("hosts url needs one host name")
	}
	name := fs.Arg(0)
	c, err := appClient()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hosts, err := c.Hosts(ctx)
	if err != nil {
		return fail(err)
	}
	for _, v := range hosts {
		if v.Host.Name != name {
			continue
		}
		if v.Status.URL != "" {
			fmt.Println(v.Status.URL)
			return 0
		}
		st, err := c.Status(ctx)
		if err != nil {
			return fail(err)
		}
		if st.Tailnet.MagicDNSSuffix != "" {
			fmt.Printf("https://%s.%s/\n", name, st.Tailnet.MagicDNSSuffix)
			return 0
		}
		return fail(fmt.Errorf("tailgate: no URL yet; start the host and complete key verification"))
	}
	return fail(fmt.Errorf("tailgate: no host named %q", name))
}

func hostsLogs(args []string) int {
	fs := flag.NewFlagSet("tailgate hosts logs", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	follow := fs.Bool("f", false, "")
	followLong := fs.Bool("follow", false, "")
	tail := fs.Int("tail", 200, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		return usageError("hosts logs needs one host name")
	}
	name := fs.Arg(0)
	c, err := appClient()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	defer cancel()
	if *follow || *followLong {
		err := c.FollowLogs(ctx, name, func(line string) { fmt.Println(line) })
		if err != nil && ctx.Err() == nil {
			return fail(err)
		}
		return 0
	}
	lines, err := c.Logs(ctx, name, *tail)
	if err != nil {
		return fail(err)
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return 0
}

func runStatus(args []string) int {
	fs := flag.NewFlagSet("tailgate status", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c, err := appClient()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := c.Status(ctx)
	if err != nil {
		return fail(err)
	}
	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(st)
		return 0
	}
	t := st.Tailnet
	fmt.Printf("daemon:   %s (pid %d, protocol %d)\n", st.Owner, st.PID, st.Protocol)
	if t.Provider == "" {
		fmt.Println("tailnet:  not configured")
	} else {
		fmt.Printf("tailnet:  %s (%s)\n", t.Name, t.MagicDNSSuffix)
		if t.UserLogin != "" {
			fmt.Printf("user:     %s (%s)\n", t.UserDisplayName, t.UserLogin)
		}
		fmt.Printf("control:  %s\n", t.ControlURL)
	}
	if st.KeyPresent {
		fmt.Printf("key:      configured (%s)\n", st.KeyMasked)
	} else {
		fmt.Println("key:      missing")
	}
	if st.KeyError != "" {
		fmt.Printf("key error: %s\n", st.KeyError)
	}
	if len(st.Hosts) == 0 {
		fmt.Println("hosts:    none")
	} else {
		fmt.Println("hosts:")
		for _, v := range st.Hosts {
			fmt.Printf("  %-22s %-10s %s\n", v.Host.Name, v.Status.Phase, v.Status.URL)
		}
	}
	if len(st.Sessions) > 0 {
		fmt.Println("sessions:")
		for _, s := range st.Sessions {
			fmt.Printf("  %-22s %-10s %s\n", s.Name, s.Status.Phase, s.Status.URL)
		}
	}
	if len(st.Warnings) > 0 {
		for _, w := range st.Warnings {
			fmt.Printf("warning:  %s\n", w)
		}
	}
	return 0
}

func hostURL(st daemon.Status, name string) string {
	for _, v := range st.Hosts {
		if v.Host.Name == name {
			return v.Status.URL
		}
	}
	return ""
}

func accessString(p model.AccessPolicy) string {
	switch p.Mode {
	case model.AccessMe:
		return "me"
	case model.AccessEveryone:
		return "tailnet"
	case model.AccessUsers:
		return "users:" + strings.Join(p.Users, ",")
	default:
		return string(p.Mode)
	}
}

func boolPtr(v bool) *bool { return &v }

func confirm(prompt string) bool {
	fi, err := os.Stdin.Stat()
	if err != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
		return false
	}
	fmt.Fprintf(os.Stderr, "%s [y/N] ", prompt)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	line = strings.TrimSpace(strings.ToLower(line))
	return line == "y" || line == "yes"
}
