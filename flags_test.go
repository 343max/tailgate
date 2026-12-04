package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrintUsageUsesDoubleDashFlags(t *testing.T) {
	var buf bytes.Buffer
	printUsage(&buf)
	out := buf.String()

	for _, want := range []string{"--name", "--control", "-q, --quiet"} {
		if !strings.Contains(out, want) {
			t.Fatalf("printUsage output missing %q", want)
		}
	}

	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "  -name ") {
			t.Fatalf("printUsage contains single-dash flag line %q", line)
		}
	}
}

// isolateConfig points the config file lookup at an empty temp dir so tests do
// not pick up the developer's ~/.config/tailgate/config.
func isolateConfig(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
}

func TestTagDefaultsAndOverrides(t *testing.T) {
	isolateConfig(t)

	cases := []struct {
		name    string
		args    []string
		want    []string
		wantErr string
	}{
		{name: "default tag", args: []string{"8080"}, want: []string{defaultTag}},
		{name: "--tag replaces the default", args: []string{"8080", "--tag", "tag:apps"}, want: []string{"tag:apps"}},
		{name: "repeated --tag", args: []string{"8080", "--tag", "tag:apps", "--tag", "tag:other"}, want: []string{"tag:apps", "tag:other"}},
		{name: "--no-tag", args: []string{"8080", "--no-tag"}, want: nil},
		{name: "--tag with an empty value", args: []string{"8080", "--tag", ""}, want: nil},
		{name: "invalid tag", args: []string{"8080", "--tag", "app:tailgate"}, wantErr: "must look like tag:name"},
		{name: "tag and no-tag", args: []string{"8080", "--tag", "tag:apps", "--no-tag"}, wantErr: "mutually exclusive"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := parseArgs(tc.args)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("parseArgs(%v) error = %v, want one containing %q", tc.args, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseArgs(%v): %v", tc.args, err)
			}
			if got, want := strings.Join(res.cfg.Tags, ","), strings.Join(tc.want, ","); got != want {
				t.Fatalf("tags = %q, want %q", got, want)
			}
		})
	}
}

func TestTagsFromConfigFileAndEnv(t *testing.T) {
	isolateConfig(t)
	path := configFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("tag=tag:apps\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := parseArgs([]string{"8080"})
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if got, want := strings.Join(res.cfg.Tags, ","), "tag:apps"; got != want {
		t.Fatalf("config-file tags = %q, want %q", got, want)
	}

	// env beats the config file, flag beats env.
	t.Setenv("TAILGATE_TAG", "tag:env")
	res, err = parseArgs([]string{"8080", "--tag", "tag:flag"})
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if got, want := strings.Join(res.cfg.Tags, ","), "tag:flag"; got != want {
		t.Fatalf("flag tags = %q, want %q", got, want)
	}

	// TAILGATE_NO_TAG clears whatever the file said.
	t.Setenv("TAILGATE_NO_TAG", "true")
	t.Setenv("TAILGATE_TAG", "")
	res, err = parseArgs([]string{"8080"})
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if len(res.cfg.Tags) != 0 {
		t.Fatalf("tags = %v, want none", res.cfg.Tags)
	}
}

func TestTaggedOpensGate(t *testing.T) {
	if !taggedOpensGate([]string{"tag:tailgate"}, false, nil) {
		t.Fatal("a tagged node with no --allow/--public should open the gate to the ACL")
	}
	for _, tc := range []struct {
		tags   []string
		public bool
		allow  []string
	}{
		{nil, false, nil},                                  // untagged: owner only
		{[]string{"tag:tailgate"}, true, nil},              // explicit --public
		{[]string{"tag:tailgate"}, false, []string{"max"}}, // narrowed by --allow
	} {
		if taggedOpensGate(tc.tags, tc.public, tc.allow) {
			t.Fatalf("taggedOpensGate(%v, %v, %v) = true, want false", tc.tags, tc.public, tc.allow)
		}
	}
}
