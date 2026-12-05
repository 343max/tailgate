// Package keyformat does the cheap local validation of a pasted auth key. It
// deliberately cannot prove that the control plane accepts the key; only a
// node registration can do that.
package keyformat

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

const (
	ProviderTailscale = "tailscale"
	ProviderHeadscale = "headscale"

	TailscaleControlURL = "https://controlplane.tailscale.com"

	minLen = 40
	maxLen = 512
)

// Key is the parsed shape of an auth key.
type Key struct {
	Raw        string
	Provider   string
	ControlURL string
}

// Parse validates the key shape and determines the provider and control URL.
// controlURL is only used for headscale/unknown keys.
func Parse(raw, controlURL string) (Key, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Key{}, errors.New("auth key is empty")
	}
	if len(raw) < minLen {
		return Key{}, fmt.Errorf("auth key looks too short (%d characters; expected at least %d)", len(raw), minLen)
	}
	if len(raw) > maxLen {
		return Key{}, fmt.Errorf("auth key looks too long (%d characters; expected at most %d)", len(raw), maxLen)
	}
	for _, r := range raw {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return Key{}, errors.New("auth key contains whitespace")
		}
	}

	switch {
	case strings.HasPrefix(raw, "tskey-auth-"):
		return Key{Raw: raw, Provider: ProviderTailscale, ControlURL: TailscaleControlURL}, nil
	case strings.HasPrefix(raw, "tskey-client-"):
		return Key{}, errors.New("this is a Tailscale OAuth client secret, which creates tagged devices; create a personal auth key instead")
	case strings.HasPrefix(raw, "tskey-api-"):
		return Key{}, errors.New("this is a Tailscale API token, not an auth key")
	case strings.HasPrefix(raw, "hskey-client-"):
		return Key{}, errors.New("this is a headscale OAuth client secret, which creates tagged devices; create a personal auth key instead")
	case strings.HasPrefix(raw, "hskey-"):
		u, err := validateControlURL(controlURL)
		if err != nil {
			return Key{}, err
		}
		return Key{Raw: raw, Provider: ProviderHeadscale, ControlURL: u}, nil
	default:
		u, err := validateControlURL(controlURL)
		if err != nil {
			return Key{}, fmt.Errorf("unknown key prefix; a headscale control URL is required: %w", err)
		}
		return Key{Raw: raw, Provider: ProviderHeadscale, ControlURL: u}, nil
	}
}

func validateControlURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", errors.New("missing headscale control server URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("control server URL: %w", err)
	}
	if u.Host == "" {
		return "", fmt.Errorf("control server URL %q is missing a host", raw)
	}
	switch u.Scheme {
	case "https":
		return raw, nil
	case "http":
		host := u.Hostname()
		if host == "localhost" || host == "::1" || net.ParseIP(host).IsLoopback() {
			return raw, nil
		}
		return "", fmt.Errorf("control server URL %q must use https (http is allowed only for localhost)", raw)
	default:
		return "", fmt.Errorf("control server URL %q must use http or https", raw)
	}
}
