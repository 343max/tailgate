package main

import (
	"strings"
	"testing"
)

func TestLoadAuthKeyValueCommandFailureIncludesStderr(t *testing.T) {
	cmd := `echo "boom: vault locked" >&2; exit 7`
	_, err := loadAuthKeyValue("command", cmd)
	if err == nil {
		t.Fatal("loadAuthKeyValue(command) = nil error, want failure")
	}
	msg := err.Error()
	for _, want := range []string{"exit status 7", "boom: vault locked", cmd} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q missing %q", msg, want)
		}
	}
}

func TestLoadAuthKeyValueCommandUsesTrimmedStdout(t *testing.T) {
	key, err := loadAuthKeyValue("command", `printf '  hskey-auth-abc123  \n'`)
	if err != nil {
		t.Fatalf("loadAuthKeyValue(command) error: %v", err)
	}
	if want := "hskey-auth-abc123"; key != want {
		t.Fatalf("key = %q, want %q", key, want)
	}
}

func TestEphemeralModePrecedence(t *testing.T) {
	// config file < env < flag, same as every other setting.
	cfg := &Config{}
	applyFileConfig(cfg, map[string][]string{"ephemeral": {"true"}})
	if !cfg.Ephemeral {
		t.Fatal("ephemeral=true in the config file did not enable ephemeral mode")
	}

	t.Setenv("TAILGATE_EPHEMERAL", "false")
	applyEnv(cfg)
	if cfg.Ephemeral {
		t.Fatal("TAILGATE_EPHEMERAL=false did not override the config file")
	}

	res, err := parseArgs([]string{"8080", "--ephemeral"})
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	if !res.cfg.Ephemeral {
		t.Fatal("--ephemeral did not override TAILGATE_EPHEMERAL=false")
	}
}
