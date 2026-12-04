package main

import (
	"crypto/tls"
	"os"
	"testing"
)

func TestMaskKey(t *testing.T) {
	if got, want := maskKey("hskey-auth-0123456789ab-"+"f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0"), "hskey-auth-0123456789ab…"; got != want {
		t.Fatalf("maskKey = %q, want %q", got, want)
	}
	if got, want := maskKey("short"), "short"; got != want {
		t.Fatalf("maskKey(short) = %q, want %q", got, want)
	}
	if got, want := maskKey(""), ""; got != want {
		t.Fatalf("maskKey(\"\") = %q, want %q", got, want)
	}
}

func TestTLSVersionString(t *testing.T) {
	if got, want := tlsVersionString(tls.VersionTLS13), "1.3"; got != want {
		t.Fatalf("tlsVersionString(TLS13) = %q, want %q", got, want)
	}
	if got, want := tlsVersionString(tls.VersionTLS12), "1.2"; got != want {
		t.Fatalf("tlsVersionString(TLS12) = %q, want %q", got, want)
	}
}

func TestResolveAuthKeyWithSourcePrecedence(t *testing.T) {
	cfg := &Config{
		AuthKeyFlag: "hskey-from-flag",
		AuthKeyEnv:  "hskey-from-env",
	}
	key, src, err := resolveAuthKeyWithSource(cfg)
	if err != nil {
		t.Fatalf("resolveAuthKeyWithSource: %v", err)
	}
	if key != "hskey-from-flag" {
		t.Fatalf("key = %q, want flag value", key)
	}
	if src.label != "--authkey" || src.category != "flag" {
		t.Fatalf("src = %+v, want --authkey/flag", src)
	}
}

func TestResolveAuthKeyWithSourceTSAuthKeyLabel(t *testing.T) {
	// When TAILGATE_AUTHKEY is unset, the fallback TS_AUTHKEY should be named
	// as the source.
	os.Unsetenv("TAILGATE_AUTHKEY")
	t.Setenv("TS_AUTHKEY", "hskey-from-ts")
	cfg := &Config{AuthKeyEnv: "hskey-from-ts"}
	_, src, err := resolveAuthKeyWithSource(cfg)
	if err != nil {
		t.Fatalf("resolveAuthKeyWithSource: %v", err)
	}
	if src.label != "TS_AUTHKEY" || src.category != "env" {
		t.Fatalf("src = %+v, want TS_AUTHKEY/env", src)
	}
}
