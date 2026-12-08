package api

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestABundleRootIsTrustedBesideTheSystems(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer srv.Close()
	bundle := filepath.Join(t.TempDir(), "cert.pem")
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(bundle, block, 0o600); err != nil {
		t.Fatal(err)
	}
	roots := withBundle(bundle)
	if roots == nil {
		t.Fatal("no pool from a bundle with a certificate in it")
	}
	get := func(name string) error {
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: name}}
		defer tr.CloseIdleConnections()
		resp, err := (&http.Client{Transport: tr}).Get(srv.URL)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	// The test server's certificate is its own root, which no system
	// trusts: on macOS the trust service says no, and Go's check against
	// the bundle lets it through, as when a sandbox shuts the service off.
	if err := get(""); err != nil {
		t.Fatalf("a root in the bundle was refused: %v", err)
	}
	// And that check is no looser about the name: the certificate is
	// 127.0.0.1's and example.com's.
	var wrongName x509.HostnameError
	if err := get("elsewhere.example"); !errors.As(err, &wrongName) {
		t.Errorf("a certificate for another name: got %v, want a HostnameError", err)
	}
}

func TestNoBundleLeavesTheDefault(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.pem")
	if err := os.WriteFile(empty, []byte("no certificate here\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, "missing.pem"), empty} {
		if withBundle(path) != nil {
			t.Errorf("%s gave a pool", filepath.Base(path))
		}
	}
}

func TestTheClientAddsTheBundleOnMacOSAlone(t *testing.T) {
	tr := New(DefaultBaseURL, "test").HTTP.Transport.(*http.Transport)
	if runtime.GOOS != "darwin" {
		if tr.TLSClientConfig != nil {
			t.Errorf("a TLS config off macOS: %+v", tr.TLSClientConfig)
		}
		return
	}
	if _, err := os.Stat(systemBundle); err != nil {
		t.Skipf("no %s here: %v", systemBundle, err)
	}
	if tr.TLSClientConfig == nil || tr.TLSClientConfig.RootCAs == nil {
		t.Error("no roots added on macOS")
	}
}
