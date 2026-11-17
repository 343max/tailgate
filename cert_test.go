package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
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
