package engine

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/types/logger"
)

// certRetryDelays are the pauses between certificate attempts. The first
// issuance for a node can fail once: headscale publishes the _acme-challenge
// TXT record and waits until every authoritative nameserver serves it, but the
// CA validates through its *recursive* resolvers, which may still have the
// record's absence cached — the order then comes back "status: invalid" with no
// useful detail. A second order a few seconds later finds the record. (This is
// not the tls-alpn-01 probe: tailscale's ACME code only uses tls-alpn-01 for
// Funnel, and goes straight to dns-01 for a tailnet-only node.)
var certRetryDelays = []time.Duration{3 * time.Second, 12 * time.Second}

// warmCert ensures a valid certificate exists for domain, returning the parsed
// leaf, whether it was served from the on-disk cache (vs freshly issued), how
// long the call took, or an error.
func warmCert(ctx context.Context, lc *local.Client, dir, domain string, logf logger.Logf) (leaf *x509.Certificate, cached bool, took time.Duration, err error) {
	cacheFile := filepath.Join(dir, "certs", domain+".crt")
	before, _ := os.ReadFile(cacheFile)

	start := time.Now()
	certPEM, err := retryCertPair(ctx, certRetryDelays, func(ctx context.Context) ([]byte, error) {
		pair, _, err := lc.CertPair(ctx, domain)
		return pair, err
	}, logf)
	if err != nil {
		return nil, false, 0, err
	}
	took = time.Since(start)

	after, _ := os.ReadFile(cacheFile)
	leaf, err = parseCert(certPEM)
	if err != nil {
		return nil, false, 0, fmt.Errorf("certificate: %v", err)
	}
	// Identical bytes before and after means CertPair returned the cached pair
	// rather than talking to Let's Encrypt.
	cached = len(before) > 0 && bytes.Equal(before, after)
	return leaf, cached, took, nil
}

// certCacheStatus is the result of reading tsnet's on-disk cert cache.
type certCacheStatus struct {
	Present bool      // the .crt file exists (even if it failed to parse)
	Expires time.Time // NotAfter of the cached certificate (zero if unparseable)
}

// valid reports whether the cached certificate is present and unexpired at now.
func (s certCacheStatus) valid(now time.Time) bool {
	return s.Present && !s.Expires.IsZero() && now.Before(s.Expires)
}

// readCertCache reads the cached certificate tsnet stores at
// <dir>/certs/<domain>.crt and reports whether it is present and its expiry.
func readCertCache(dir, domain string) certCacheStatus {
	data, err := os.ReadFile(filepath.Join(dir, "certs", domain+".crt"))
	if err != nil {
		return certCacheStatus{}
	}
	leaf, err := parseCert(data)
	if err != nil {
		return certCacheStatus{Present: true}
	}
	return certCacheStatus{Present: true, Expires: leaf.NotAfter}
}

func parseCert(certPEM []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil, errors.New("not PEM")
	}
	return x509.ParseCertificate(block.Bytes)
}

// retryCertPair fetches a certificate, retrying over the given delays. It
// fails fast on an ACME rate limit, because that one does not heal by waiting a
// few seconds.
func retryCertPair(ctx context.Context, delays []time.Duration, fetch func(context.Context) ([]byte, error), logf logger.Logf) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt <= len(delays); attempt++ {
		if attempt > 0 {
			delay := delays[attempt-1]
			if attempt == 1 {
				logf("cert: first attempt failed (%v); retrying in %s — the first order for a node often fails once, usually because the CA's resolvers still cache the missing _acme-challenge record", lastErr, delay)
			} else {
				logf("cert: attempt %d failed (%v); retrying in %s", attempt, lastErr, delay)
			}
			if serr := sleepCtx(ctx, delay); serr != nil {
				return nil, fmt.Errorf("certificate: %v", serr)
			}
		}
		certPEM, err := fetch(ctx)
		if err == nil {
			return certPEM, nil
		}
		if wait, ok := local.RateLimitRetryAfter(err); ok {
			return nil, fmt.Errorf("certificate: rate limited, retry after %s", wait)
		}
		lastErr = err
	}
	return nil, fmt.Errorf("certificate: %v", lastErr)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
