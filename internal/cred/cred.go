// Package cred answers one question for the client: the key for this
// server, and where it came from.
//
// The answers, in order: PLATEN_KEY in the environment, which is how
// an agent or a CI job is given one; the credentials file, which `login`
// will write; and none, which is the plan without an account, as every
// request is today. The server has no accounts yet (the site's t13), so
// this is the seam they will plug into: adding them changes what is in
// the file, not the commands.
//
// A key is never printed. Key's every printed form, %v and %s and %q
// and %x and JSON alike, is its redacted name, so a stray Printf or a
// debug dump cannot leak one; the one way out is the Authorization
// header.
package cred

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"

	"github.com/kmoneil/platen-cli/internal/api"
)

// EnvKey names the environment variable a key is given in.
const EnvKey = "PLATEN_KEY"

// Key is a key for the API.
type Key struct{ secret string }

// NewKey is the key in text, with the space around it trimmed.
func NewKey(text string) Key { return Key{strings.TrimSpace(text)} }

// IsZero is whether there is no key.
func (k Key) IsZero() bool { return k.secret == "" }

// String is the key as it may be shown: platen_key_... and its last
// four characters, when it is long enough that four say little of it.
func (k Key) String() string {
	if len(k.secret) < 16 {
		return "platen_key_..."
	}
	return "platen_key_..." + k.secret[len(k.secret)-4:]
}

// GoString is String, for %#v.
func (k Key) GoString() string { return k.String() }

// Format is String, for every verb, so %x or %q cannot show the key.
func (k Key) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, k.String()) }

// MarshalJSON is String, quoted.
func (k Key) MarshalJSON() ([]byte, error) { return json.Marshal(k.String()) }

// Header is the value of the Authorization header that carries the key.
func (k Key) Header() string { return "Bearer " + k.secret }

// Credential is a key and where it came from.
type Credential struct {
	Key Key
	// From is where the key came from, as it may be shown: PLATEN_KEY,
	// or the credentials file's path.
	From string
}

// Provider gives the credential for a server.
type Provider interface {
	// For is the credential for the server at base, a URL with no path,
	// or nil when there is none. An error is a credential that is there
	// and cannot be used: a file others can read, or one that is not
	// JSON.
	For(base string) (*Credential, error)
}

// Env is the key in PLATEN_KEY, for whichever server is asked.
type Env func(name string) string

// For is the key in PLATEN_KEY, or nil when it is empty.
func (getenv Env) For(string) (*Credential, error) {
	key := NewKey(getenv(EnvKey))
	if key.IsZero() {
		return nil, nil
	}
	return &Credential{Key: key, From: EnvKey}, nil
}

// Chain asks each provider in turn, and the first credential is the
// answer.
type Chain []Provider

// For is the first provider's credential.
func (c Chain) For(base string) (*Credential, error) {
	for _, p := range c {
		cred, err := p.For(base)
		if cred != nil || err != nil {
			return cred, err
		}
	}
	return nil, nil
}

// Default is PLATEN_KEY, read with getenv, and then the credentials
// file in the user's config directory.
func Default(getenv func(string) string) Provider {
	return Chain{Env(getenv), File{Path: DefaultPath()}}
}

// Error is a credential that cannot be used, or cannot be sent. Every one
// is exit 8.
type Error struct {
	// Code is one of the codes below.
	Code   string
	Title  string
	Detail string
	// Hint is what to do: the command that fixes it, where there is one.
	Hint string
}

func (e *Error) Error() string { return e.Title + ": " + e.Detail }

// The codes of Error.
const (
	// CodeUnsafe: the credentials file can be read or written by
	// another account.
	CodeUnsafe = "credentials_unsafe"
	// CodeUnreadable: the credentials file is there and cannot be used.
	CodeUnreadable = "credentials_unreadable"
	// CodeInsecure: the key would go over plain http to a host that is
	// not this machine.
	CodeInsecure = "key_over_http"
)

// CheckTransport refuses to send a key over plain http to any host but
// this machine's: anyone between would read it. https is always fine, and
// so is http to loopback, where a dev server is.
func CheckTransport(u *url.URL, from string) error {
	if u.Scheme == "https" || (u.Scheme == "http" && Loopback(u.Hostname())) {
		return nil
	}
	return &Error{
		Code:   CodeInsecure,
		Title:  "The key would be sent in the clear",
		Detail: fmt.Sprintf("the key from %s would go to %s over %s, which anyone between could read", from, u.Host, u.Scheme),
		Hint:   "point " + api.EnvBaseURL + " at an https:// address, or unset " + EnvKey + " for this server",
	}
}

// Loopback is whether host names this machine: localhost, or a loopback
// address.
func Loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// HostOf is the name a server is filed under in the credentials file:
// its host, in lower case, with its port when it is not its scheme's
// own. pdf.littleguy.dev; 127.0.0.1:4000.
func HostOf(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	if u.Host == "" {
		return "", fmt.Errorf("%q names no host", base)
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	if port == "" {
		if strings.Contains(host, ":") {
			return "[" + host + "]", nil
		}
		return host, nil
	}
	return net.JoinHostPort(host, port), nil
}
