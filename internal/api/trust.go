package api

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"runtime"
	"sync"
)

// systemBundle is the roots macOS trusts as a PEM file, shipped and updated
// with the system: the file curl reads.
const systemBundle = "/etc/ssl/cert.pem"

// tlsConfig is how the client checks the server's certificate: crypto/tls's
// default (nil) everywhere but macOS.
//
// On macOS, Go asks the system's trust service (trustd) whether a chain is
// good, and a sandbox can shut that service off: Claude Code's does, unless
// sandbox.enableWeakerNetworkIsolation is set. Every connection then fails
// with "x509: OSStatus -26276", and platen reaches nothing. So the roots
// are the system's with the system's bundle added: crypto/x509 asks the
// trust service first, as before, and only when that fails does Go check
// the chain itself against the bundle's roots, with the same name and
// dates. What that second check does not know is Apple's policy beyond the
// roots (certificate transparency, a root distrusted in the keychain).
func tlsConfig() *tls.Config {
	if runtime.GOOS != "darwin" {
		return nil
	}
	roots := darwinRoots()
	if roots == nil {
		return nil
	}
	return &tls.Config{RootCAs: roots}
}

// darwinRoots is read once a run.
var darwinRoots = sync.OnceValue(func() *x509.CertPool { return withBundle(systemBundle) })

// withBundle is the system's roots with those of the PEM file at path
// added, or nil (crypto/tls's default) when the file is not there or holds
// no certificate.
func withBundle(path string) *x509.CertPool {
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil || !pool.AppendCertsFromPEM(pem) {
		return nil
	}
	return pool
}
