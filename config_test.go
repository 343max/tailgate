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
