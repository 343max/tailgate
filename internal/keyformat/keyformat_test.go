package keyformat

import (
	"strings"
	"testing"
)

func key(prefix string) string {
	// 48 characters after the prefix keeps the total comfortably above 40.
	return prefix + strings.Repeat("a", 48)
}

func TestParseTailscale(t *testing.T) {
	k, err := Parse(key("tskey-auth-"), "https://ignored.example")
	if err != nil {
		t.Fatal(err)
	}
	if k.Provider != ProviderTailscale {
		t.Fatalf("provider = %q", k.Provider)
	}
	if k.ControlURL != TailscaleControlURL {
		t.Fatalf("control = %q", k.ControlURL)
	}
}

func TestParseHeadscale(t *testing.T) {
	k, err := Parse(key("hskey-auth-"), "https://hs.example/")
	if err != nil {
		t.Fatal(err)
	}
	if k.Provider != ProviderHeadscale || k.ControlURL != "https://hs.example" {
		t.Fatalf("got provider=%q control=%q", k.Provider, k.ControlURL)
	}
}

func TestParseRejects(t *testing.T) {
	for name, tc := range map[string]struct {
		key     string
		control string
	}{
		"empty":            {"", ""},
		"short":            {"tskey-auth-abc", ""},
		"whitespace":       {strings.Replace(key("tskey-auth-"), "a", " ", 1), ""},
		"oauth client":     {key("tskey-client-"), ""},
		"api token":        {key("tskey-api-"), ""},
		"headscale client": {key("hskey-client-"), "https://hs.example"},
		"headscale no url": {key("hskey-auth-"), ""},
		"http remote":      {key("hskey-auth-"), "http://hs.example"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(tc.key, tc.control); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestParseAllowsLocalHTTP(t *testing.T) {
	if _, err := Parse(key("hskey-auth-"), "http://localhost:8080"); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(key("hskey-auth-"), "http://127.0.0.1:8080"); err != nil {
		t.Fatal(err)
	}
}
