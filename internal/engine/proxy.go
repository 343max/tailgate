package engine

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// parseUpstream normalizes an upstream string into a URL:
//
//	8080              -> http://127.0.0.1:8080
//	127.0.0.1:8080    -> http://127.0.0.1:8080
//	http://app:3000   -> http://app:3000
//	https://x:8443    -> https://x:8443
//
// Anything else is an error.
func parseUpstream(raw string) (*url.URL, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("upstream is empty")
	}

	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("invalid upstream %q: %v", raw, err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return nil, fmt.Errorf("unsupported scheme %q in upstream %q (use http:// or https://)", u.Scheme, raw)
		}
		if u.Host == "" {
			return nil, fmt.Errorf("upstream %q has no host", raw)
		}
		return u, nil
	}

	if portString(s) {
		// A bare port means localhost, not IPv4 loopback: dev servers such as
		// Vite commonly bind localhost to ::1 only. Go's dialer tries both
		// loopback families for a hostname.
		return url.Parse("http://localhost:" + s)
	}

	if host, port, err := net.SplitHostPort(s); err == nil && host != "" && portString(port) {
		return url.Parse("http://" + s)
	}

	return nil, fmt.Errorf("invalid upstream %q: expected a port (8080), host:port (127.0.0.1:8080), or http(s):// URL", raw)
}

// newReverseProxy builds an httputil.ReverseProxy that preserves the inbound
// Host header, sets X-Forwarded-Proto and X-Forwarded-For, and flushes every
// write so SSE and WebSockets work.
func newReverseProxy(target *url.URL, insecure bool) *httputil.ReverseProxy {
	rp := httputil.NewSingleHostReverseProxy(target)
	rewrite := rp.Director
	rp.Director = func(req *http.Request) {
		rewrite(req)
		// We are the edge: replace any spoofed forwarding headers.
		req.Header.Del("X-Forwarded-For")
		req.Header.Set("X-Forwarded-Proto", "https")
	}
	rp.FlushInterval = -1
	if target.Scheme == "https" {
		rp.Transport = &http.Transport{
			Proxy:             http.ProxyFromEnvironment,
			ForceAttemptHTTP2: true,
			MaxIdleConns:      100,
			IdleConnTimeout:   90 * time.Second,
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSClientConfig: &tls.Config{InsecureSkipVerify: insecure},
		}
	}
	return rp
}

// redirectHandler serves a 301 from http to the equivalent https URL on fqdn,
// preserving the request path and query.
func redirectHandler(fqdn string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := "https://" + fqdn + r.URL.RequestURI()
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	})
}

// portString reports whether s is a valid TCP port number (1-65535).
func portString(s string) bool {
	n, err := strconv.Atoi(s)
	if err != nil {
		return false
	}
	return n >= 1 && n <= 65535
}
