package cli

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// answer names one of the server's answers that is kept: its directory
// under the cache, and the file's name after the server's ("" for none).
// A name may have parts: "starter/invoice".
type answer struct{ dir, name string }

// copyOf is the file an answer from a server is kept in, under the user's
// cache directory, named for the server's scheme, host and port, so that
// a dev server's answer is never taken for the public one's:
// platen/capabilities/https_pdf.littleguy.dev.json, or
// platen/examples/https_pdf.littleguy.dev/starter/invoice.json. "" when
// there is no cache directory, or the name is not one a file may safely
// have.
func (e Env) copyOf(base string, a answer) string {
	cacheDir := os.UserCacheDir
	if e.CacheDir != nil {
		cacheDir = e.CacheDir
	}
	dir, err := cacheDir()
	if err != nil || dir == "" {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return ""
	}
	server := strings.NewReplacer(":", "_", "/", "_", `\`, "_").Replace(u.Scheme + "_" + u.Host)
	if a.name == "" {
		return filepath.Join(dir, "platen", a.dir, server+".json")
	}
	parts := strings.Split(a.name, "/")
	for _, p := range parts {
		if !safeName(p) {
			return ""
		}
	}
	return filepath.Join(dir, "platen", a.dir, server, filepath.Join(parts...)+".json")
}

// safeName is whether a name may name a file: lower-case letters, digits
// and dashes, not first, and not long.
func safeName(s string) bool {
	if s == "" || len(s) > 100 || s[0] == '-' {
		return false
	}
	for _, c := range []byte(s) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// keptCopy is how an answer is kept.
type keptCopy struct {
	// Server is the address it came from.
	Server string `json:"server"`
	// Until is when the server said it stops being current.
	Until time.Time `json:"until"`
	// Answer is its body, byte for byte: as a string, since JSON kept as
	// JSON is written back compacted, and an example is printed laid out
	// as the server wrote it.
	Answer string `json:"answer"`
}

// kept is the server's answer as it was kept, or nil when there is none
// still current. A copy past its time, for another server, or unreadable
// is no copy.
func (e Env) kept(base string, a answer) []byte {
	path := e.copyOf(base, a)
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var k keptCopy
	if json.Unmarshal(data, &k) != nil || k.Server != base || !e.now().Before(k.Until) || k.Answer == "" {
		return nil
	}
	return []byte(k.Answer)
}

// keep keeps an answer for as long as the server said it may be. Keeping
// is a convenience, so a failure to keep one is not reported: the next
// run asks the server again.
func (e Env) keep(base string, a answer, body []byte, age time.Duration) {
	path := e.copyOf(base, a)
	if path == "" || age <= 0 {
		return
	}
	data, err := json.Marshal(keptCopy{Server: base, Until: e.now().Add(age).UTC(), Answer: string(body)})
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	file, err := create(path)
	if err != nil {
		return
	}
	defer file.discard()
	_ = file.commit(append(data, '\n'))
}
