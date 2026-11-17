package main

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

// warmCert ensures a valid certificate exists for domain, returning the parsed
// leaf, whether it was served from the on-disk cache (vs freshly issued), how
// long the call took, or an error.
//
// The first issuance against a fresh node often fails once with an
// "acme: order ... status: invalid" error because the library probes
// tls-alpn-01 first, which can never work for a tailnet-only node. We retry
// once after a short pause before failing.
func warmCert(ctx context.Context, lc *local.Client, dir, domain string, logf logger.Logf) (leaf *x509.Certificate, cached bool, took time.Duration, err error) {
	cacheFile := filepath.Join(dir, "certs", domain+".crt")
	before, _ := os.ReadFile(cacheFile)

	start := time.Now()
	certPEM, _, err := lc.CertPair(ctx, domain)
	if err != nil {
		if wait, ok := local.RateLimitRetryAfter(err); ok {
			return nil, false, 0, fmt.Errorf("certificate: rate limited, retry after %s", wait)
		}
		logf("cert: first attempt failed (%v); retrying once after 3s (first issuance often probes tls-alpn-01 and fails once)", err)
		if serr := sleepCtx(ctx, 3*time.Second); serr != nil {
			return nil, false, 0, fmt.Errorf("certificate: %v", serr)
		}
		certPEM, _, err = lc.CertPair(ctx, domain)
		if err != nil {
			if wait, ok := local.RateLimitRetryAfter(err); ok {
				return nil, false, 0, fmt.Errorf("certificate: rate limited, retry after %s", wait)
			}
			return nil, false, 0, fmt.Errorf("certificate: %v", err)
		}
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
