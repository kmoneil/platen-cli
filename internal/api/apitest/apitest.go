// Package apitest holds the live API's recorded answers for the tests of
// every package that talks to the server, so that each fake server answers
// with the same bytes the real one did.
//
// A recording is a file in internal/api/testdata: the status, a few
// headers, a blank line, the body. scripts/record.sh writes them from the
// live API; the *.byhand ones could not be recorded and say why on their
// first lines, which start with #.
package apitest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Recording is one answer of the server's.
type Recording struct {
	Status int
	Header http.Header
	Body   []byte
}

// Load reads the recording called name ("render_clean", or
// "quota_exhausted.byhand"), failing the test if it is not there or not in
// the shape record.sh writes.
func Load(tb testing.TB, name string) Recording {
	tb.Helper()
	return LoadFrom(tb, Dir(tb), name)
}

// LoadFrom reads the recording called name from dir: Dir, or a fresh set
// that scripts/record.sh wrote elsewhere (make live).
func LoadFrom(tb testing.TB, dir, name string) Recording {
	tb.Helper()
	path := filepath.Join(dir, name+".http")
	data, err := os.ReadFile(path)
	if err != nil {
		tb.Fatal(err)
	}
	head, body, ok := bytes.Cut(data, []byte("\n\n"))
	if !ok {
		tb.Fatalf("%s: no blank line between the headers and the body", name)
	}
	r := Recording{Header: http.Header{}, Body: body}
	for _, line := range strings.Split(string(head), "\n") {
		switch {
		case strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "HTTP "):
			if r.Status, err = strconv.Atoi(strings.TrimPrefix(line, "HTTP ")); err != nil {
				tb.Fatalf("%s: status line %q", name, line)
			}
		default:
			k, v, ok := strings.Cut(line, ": ")
			if !ok {
				tb.Fatalf("%s: header line %q", name, line)
			}
			r.Header.Set(k, v)
		}
	}
	if r.Status == 0 {
		tb.Fatalf("%s: no status line", name)
	}
	return r
}

// Renderer is the renderer's version the recorded answer names, "" when it
// names none: what a test expects back, so that the server's renderer
// moved to another pin and recorded again changes no test.
func (r Recording) Renderer() string {
	var a struct {
		Renderer string `json:"renderer"`
	}
	_ = json.Unmarshal(r.Body, &a)
	return a.Renderer
}

// Write answers a request with the recording.
func (r Recording) Write(w http.ResponseWriter) {
	for k, v := range r.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(r.Status)
	_, _ = w.Write(r.Body)
}

// startDir is the directory the test binary started in, which is its
// package's. It is read before any test runs, as a test may move into a
// directory of its own (t.Chdir) before it loads a recording.
var startDir, startErr = os.Getwd()

// Dir is internal/api/testdata, found from the module's root, which is
// the nearest directory above the package's with a go.mod, so that every
// package's tests find the one set of recordings.
func Dir(tb testing.TB) string {
	tb.Helper()
	if startErr != nil {
		tb.Fatal(startErr)
	}
	wd := startDir
	for d := wd; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return filepath.Join(d, "internal", "api", "testdata")
		}
		if filepath.Dir(d) == d {
			tb.Fatalf("no go.mod above %s, so the recordings cannot be found", wd)
		}
	}
}
