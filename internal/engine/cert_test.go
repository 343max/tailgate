package engine

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeTestCert(t *testing.T, notAfter time.Time) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestReadCertCache(t *testing.T) {
	dir := t.TempDir()
	certs := filepath.Join(dir, "certs")
	if err := os.MkdirAll(certs, 0o755); err != nil {
		t.Fatal(err)
	}

	// A cached certificate still in the future is valid.
	valid := makeTestCert(t, time.Now().Add(24*time.Hour))
	if err := os.WriteFile(filepath.Join(certs, "fresh.ts.43v.de.crt"), valid, 0o644); err != nil {
		t.Fatal(err)
	}
	st := readCertCache(dir, "fresh.ts.43v.de")
	if !st.Present {
		t.Fatal("fresh cert: expected Present")
	}
	if !st.valid(time.Now()) {
		t.Fatal("fresh cert: expected valid")
	}

	// A cached certificate in the past is present but not valid.
	expired := makeTestCert(t, time.Now().Add(-time.Hour))
	if err := os.WriteFile(filepath.Join(certs, "old.ts.43v.de.crt"), expired, 0o644); err != nil {
		t.Fatal(err)
	}
	st = readCertCache(dir, "old.ts.43v.de")
	if !st.Present {
		t.Fatal("expired cert: expected Present")
	}
	if st.valid(time.Now()) {
		t.Fatal("expired cert: expected not valid")
	}

	// A missing file is neither present nor valid.
	st = readCertCache(dir, "missing.ts.43v.de")
	if st.Present {
		t.Fatal("missing cert: expected absent")
	}
	if st.valid(time.Now()) {
		t.Fatal("missing cert: must not be valid")
	}

	// A present but unparseable file is Present yet never valid.
	if err := os.WriteFile(filepath.Join(certs, "garbage.ts.43v.de.crt"), []byte("not a cert"), 0o644); err != nil {
		t.Fatal(err)
	}
	st = readCertCache(dir, "garbage.ts.43v.de")
	if !st.Present {
		t.Fatal("garbage cert: expected Present")
	}
	if st.valid(time.Now()) {
		t.Fatal("garbage cert: must not be valid")
	}
}

func TestRetryCertPair(t *testing.T) {
	var logged []string
	logf := func(format string, a ...any) { logged = append(logged, fmt.Sprintf(format, a...)) }
	delays := []time.Duration{time.Millisecond, time.Millisecond}

	t.Run("succeeds on the second attempt", func(t *testing.T) {
		logged = nil
		calls := 0
		pem, err := retryCertPair(t.Context(), delays, func(context.Context) ([]byte, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("500 Internal Server Error: acme: order 42 status: invalid")
			}
			return []byte("cert"), nil
		}, logf)
		if err != nil {
			t.Fatalf("retryCertPair: %v", err)
		}
		if calls != 2 {
			t.Fatalf("calls = %d, want 2", calls)
		}
		if string(pem) != "cert" {
			t.Fatalf("pem = %q", pem)
		}
		if len(logged) != 1 || !strings.Contains(logged[0], "first attempt failed") {
			t.Fatalf("log = %v, want one 'first attempt failed' line", logged)
		}
	})

	t.Run("gives up after every delay", func(t *testing.T) {
		logged = nil
		calls := 0
		_, err := retryCertPair(t.Context(), delays, func(context.Context) ([]byte, error) {
			calls++
			return nil, errors.New("boom")
		}, logf)
		if err == nil || !strings.Contains(err.Error(), "certificate: boom") {
			t.Fatalf("error = %v, want 'certificate: boom'", err)
		}
		if want := 1 + len(delays); calls != want {
			t.Fatalf("calls = %d, want %d", calls, want)
		}
		if len(logged) != len(delays) {
			t.Fatalf("logged %d retries, want %d", len(logged), len(delays))
		}
	})

	t.Run("aborts when the context is cancelled during the wait", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := retryCertPair(ctx, []time.Duration{time.Hour}, func(context.Context) ([]byte, error) {
			return nil, errors.New("boom")
		}, logf)
		if err == nil || !strings.Contains(err.Error(), "context canceled") {
			t.Fatalf("error = %v, want a context cancellation", err)
		}
	})
}
