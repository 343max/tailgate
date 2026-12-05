package cli

import (
	"flag"
	"strings"
	"testing"

	"github.com/343max/tailgate/internal/model"
)

func parseAccess(t *testing.T, args ...string) (model.AccessPolicy, error) {
	t.Helper()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var a accessFlags
	a.bind(fs)
	if err := fs.Parse(args); err != nil {
		return model.AccessPolicy{}, err
	}
	return a.policy()
}

func TestAccessPolicy(t *testing.T) {
	p, err := parseAccess(t, "--allow-me")
	if err != nil || p.Mode != model.AccessMe {
		t.Fatalf("me: %v %v", p, err)
	}
	p, err = parseAccess(t, "--allow-users", "a@example.com,b@example.com", "--allow-users", "A@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if p.Mode != model.AccessUsers || strings.Join(p.Users, ",") != "a@example.com,b@example.com" {
		t.Fatalf("users = %v", p)
	}
	p, err = parseAccess(t, "--allow-tailnet")
	if err != nil || p.Mode != model.AccessEveryone {
		t.Fatalf("tailnet: %v %v", p, err)
	}
}

func TestAccessPolicyRejects(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"--allow-me", "--allow-tailnet"},
		{"--allow-users"},
	} {
		if _, err := parseAccess(t, args...); err == nil {
			t.Fatalf("args %v: expected error", args)
		}
	}
}

func TestPermuteFlags(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	name := fs.String("name", "", "")
	me := fs.Bool("allow-me", false, "")
	flags, positional := permuteFlags(fs, []string{"5173", "--name", "x", "--allow-me"})
	if err := fs.Parse(flags); err != nil {
		t.Fatal(err)
	}
	if *name != "x" || !*me || len(positional) != 1 || positional[0] != "5173" {
		t.Fatalf("name=%q me=%v pos=%v", *name, *me, positional)
	}
}
