package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/examples"
)

// exampleServer answers the paths the examples are kept at with body, and
// counts what was asked.
func exampleServer(t *testing.T, status int, cacheControl, body string) (url string, asked *[]string) {
	t.Helper()
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if cacheControl != "" {
			w.Header().Set("Cache-Control", cacheControl)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &paths
}

func TestExamplesListsThem(t *testing.T) {
	w := &world{env: map[string]string{api.EnvBaseURL: "http://127.0.0.1:9"}}
	r := w.run(table, "examples")
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	if r.code != exitOK || r.stderr != "" || len(lines) != 17 {
		t.Fatalf("exit %d, stderr %q, %d lines", r.code, r.stderr, len(lines))
	}
	if got := strings.Fields(lines[0]); strings.Join(got, " ") != "invoice starter 2 pages" {
		t.Errorf("the first line: %q", lines[0])
	}
	if want := "  docs/page-numbers    docs     3 pages  A margin box holds the page's number and the document's count."; lines[10] != want {
		t.Errorf("got %q\nwant %q", lines[10], want)
	}
	r = w.run(table, "examples", "--json")
	if !strings.Contains(r.stdout, `"examples":[{"slug":"invoice","group":"starter","about":"","pages":2},`) ||
		!strings.Contains(r.stdout, `{"slug":"docs/footnotes","group":"docs","about":"`) || strings.Contains(r.stdout, `"request"`) {
		t.Errorf("the object: %s", r.stdout)
	}
}

func TestExamplesPrintsTheServersRequestAndKeepsIt(t *testing.T) {
	const fromServer = "{\n  \"html\": \"<p>the server's, newer</p>\"\n}"
	url, asked := exampleServer(t, 200, "public, max-age=3600", fromServer)
	w := &world{env: map[string]string{api.EnvBaseURL: url}, cache: t.TempDir()}
	r := w.run(table, "examples", "invoice")
	if r.code != exitOK || r.stdout != fromServer+"\n" || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	// A docs example is at another path, by its bare name or its full one.
	w.run(table, "examples", "page-numbers")
	w.run(table, "examples", "docs/invoice")
	if got := strings.Join(*asked, " "); got != "/templates/invoice.json /docs/examples/page-numbers.json /docs/examples/invoice.json" {
		t.Errorf("asked %s", got)
	}

	// Within the hour the copy answers, and the server is not asked.
	w.now = time.Date(2026, 12, 6, 9, 59, 59, 0, time.UTC)
	if r := w.run(table, "examples", "invoice"); r.stdout != fromServer+"\n" || len(*asked) != 3 {
		t.Errorf("the copy was not used: %d asked, %q", len(*asked), r.stdout)
	}
	// Past it, it is asked again.
	w.now = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	if w.run(table, "examples", "invoice"); len(*asked) != 4 {
		t.Errorf("a copy past its time was used")
	}
	// A copy is one server's: another's is not taken for it.
	other, askedOther := exampleServer(t, 200, "max-age=3600", `{"html":"<p>another server's</p>"}`)
	w.env[api.EnvBaseURL] = other
	if r := w.run(table, "examples", "invoice"); r.stdout != `{"html":"<p>another server's</p>"}`+"\n" || len(*askedOther) != 1 {
		t.Errorf("another server: %q", r.stdout)
	}
	// It is kept where the design says, and nothing temporary is left.
	var kept []string
	_ = filepath.WalkDir(w.cache, func(path string, d os.DirEntry, _ error) error {
		if !d.IsDir() {
			rel, _ := filepath.Rel(w.cache, path)
			kept = append(kept, filepath.ToSlash(rel))
		}
		return nil
	})
	if len(kept) != 4 || !strings.HasPrefix(kept[0], "platen/examples/http_127.0.0.1_") || !strings.HasSuffix(kept[0], "/docs/invoice.json") {
		t.Errorf("kept: %v", kept)
	}

	// --json carries the request, and which example it is.
	r = w.run(table, "examples", "invoice", "--json")
	if !strings.Contains(r.stdout, `"examples":[{"slug":"invoice","group":"starter","about":"","pages":2}],"request":{"html":"<p>another server's</p>"}}`) {
		t.Errorf("the object: %s", r.stdout)
	}
}

func TestExamplesKeepsNothingTheServerDidNotSayToKeep(t *testing.T) {
	for _, cc := range []string{"", "no-store", "max-age=0"} {
		url, asked := exampleServer(t, 200, cc, `{"html":"<p>"}`)
		w := &world{env: map[string]string{api.EnvBaseURL: url}, cache: t.TempDir()}
		w.run(table, "examples", "invoice")
		w.run(table, "examples", "invoice")
		if len(*asked) != 2 {
			t.Errorf("Cache-Control %q: asked %d times, want 2", cc, len(*asked))
		}
	}
	// A copy that cannot be read is no copy, and is written over.
	url, asked := exampleServer(t, 200, "max-age=3600", `{"html":"<p>"}`)
	w := &world{env: map[string]string{api.EnvBaseURL: url}, cache: t.TempDir()}
	w.run(table, "examples", "invoice")
	path := (Env{CacheDir: func() (string, error) { return w.cache, nil }}).copyOf(url, answer{"examples", "starter/invoice"})
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := w.run(table, "examples", "invoice"); r.stdout != `{"html":"<p>"}`+"\n" || len(*asked) != 2 {
		t.Errorf("a broken copy: %+v after %d", r, len(*asked))
	}
	if w.run(table, "examples", "invoice"); len(*asked) != 2 {
		t.Errorf("the copy was not written again")
	}
}

// With no network, or a server without it, the copy built in stands in
// and one line on stderr says so.
func TestExamplesFallsBackToTheBuiltInCopy(t *testing.T) {
	invoice, _ := examples.Find("invoice")
	want := string(examples.Request(invoice))

	w := &world{env: map[string]string{api.EnvBaseURL: "http://127.0.0.1:9"}, cache: t.TempDir()}
	r := w.run(table, "examples", "invoice", "--no-retry")
	if r.code != exitOK || r.stdout != want || !strings.HasPrefix(r.stderr, "platen examples: the server's invoice could not be had (network: ") ||
		!strings.HasSuffix(r.stderr, "), so this is the one built into platen, which may be older\n") || strings.Count(r.stderr, "\n") != 1 {
		t.Errorf("no network: exit %d, stderr %q", r.code, r.stderr)
	}

	for name, srv := range map[string][3]string{
		"not found":     {"404", `{"type":"about:blank","title":"Not Found","status":404}`, "(http_404"},
		"not a request": {"200", `{"error":"moved"}`, "(bad_answer: its answer is not a request: it has no html)"},
	} {
		status := 200
		if srv[0] == "404" {
			status = 404
		}
		url, _ := exampleServer(t, status, "max-age=3600", srv[1])
		w := &world{env: map[string]string{api.EnvBaseURL: url}, cache: t.TempDir()}
		r := w.run(table, "examples", "invoice", "--no-retry")
		if r.code != exitOK || r.stdout != want || !strings.Contains(r.stderr, srv[2]) {
			t.Errorf("%s: exit %d, stderr %q", name, r.code, r.stderr)
		}
		// What stood in is not kept as the server's.
		if entries, _ := os.ReadDir(filepath.Join(w.cache, "platen")); len(entries) != 0 {
			t.Errorf("%s: the built-in copy was kept as the server's", name)
		}
	}
}

func TestExamplesNearMiss(t *testing.T) {
	w := &world{env: map[string]string{api.EnvBaseURL: "http://127.0.0.1:9"}}
	for name, want := range map[string]string{
		"invoce":       "platen examples: no example is called `invoce`; did you mean `invoice`?\nrun `platen examples` for the list\n",
		"page-number":  "platen examples: no example is called `page-number`; did you mean `page-numbers`?\nrun `platen examples` for the list\n",
		"docs/receipt": "platen examples: no example is called `docs/receipt`",
		"zzzzzz":       "platen examples: no example is called `zzzzzz`\nrun `platen examples` for the list\n",
	} {
		r := w.run(table, "examples", name)
		if r.code != exitUsage || r.stdout != "" || !strings.HasPrefix(r.stderr, want) {
			t.Errorf("%s: exit %d, stderr %q", name, r.code, r.stderr)
		}
	}
	r := w.run(table, "examples", "invoice", "receipt")
	if r.code != exitUsage || !strings.Contains(r.stderr, "prints one example a call, and was given 2: invoice receipt") {
		t.Errorf("two names: %+v", r)
	}
}

func TestCopyOfNamesNoFileOutsideTheCache(t *testing.T) {
	e := Env{CacheDir: func() (string, error) { return "/cache", nil }}
	for _, c := range []struct{ base, dir, name, want string }{
		{"https://pdf.littleguy.dev", "capabilities", "", "/cache/platen/capabilities/https_pdf.littleguy.dev.json"},
		{"http://localhost:8080", "capabilities", "", "/cache/platen/capabilities/http_localhost_8080.json"},
		{"https://pdf.littleguy.dev", "examples", "starter/invoice", "/cache/platen/examples/https_pdf.littleguy.dev/starter/invoice.json"},
		{"https://pdf.littleguy.dev", "examples", "starter/../x", ""},
		{"https://pdf.littleguy.dev", "examples", "/etc", ""},
		{"https://pdf.littleguy.dev", "examples", "a b", ""},
		{"not a url", "examples", "x", ""},
	} {
		if got := filepath.ToSlash(e.copyOf(c.base, answer{c.dir, c.name})); got != c.want {
			t.Errorf("copyOf(%q, %q, %q) = %q, want %q", c.base, c.dir, c.name, got, c.want)
		}
	}
	none := Env{CacheDir: func() (string, error) { return "", nil }}
	if got := none.copyOf("https://pdf.littleguy.dev", answer{"capabilities", ""}); got != "" {
		t.Errorf("with no cache directory: %q", got)
	}
}
