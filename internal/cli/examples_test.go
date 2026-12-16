package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/examples"
)

// site is a server with examples: its list, "" for none (a 404), and a
// body for each request's path, a 404 for a path it has no body for.
type site struct {
	list         string
	requests     map[string]string
	cacheControl string
	url          string

	mu    sync.Mutex
	asked []string
}

func serveSite(t *testing.T, s *site) *site {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.asked = append(s.asked, r.URL.Path)
		s.mu.Unlock()
		body, ok := s.requests[r.URL.Path]
		if r.URL.Path == "/v1/examples" {
			body, ok = s.list, s.list != ""
		}
		if !ok {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"type":"about:blank","title":"Not Found","status":404}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if s.cacheControl != "" {
			w.Header().Set("Cache-Control", s.cacheControl)
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// paths is what the site was asked, in order, one space between.
func (s *site) paths() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.asked, " ")
}

// menu is a starter the server has and the binary does not.
var menu = examples.Example{Slug: "menu", Group: "starter", Name: "Menu", About: "A café's menu on one page. Prices in two columns.",
	Pages: 1, Request: "/templates/menu.json", PDF: "/templates/menu.pdf"}

// listWith is the built-in list as the server writes it, with more.
func listWith(t *testing.T, more ...examples.Example) string {
	t.Helper()
	var list struct {
		Examples []examples.Example `json:"examples"`
	}
	if err := json.Unmarshal(examples.BuiltinList(), &list); err != nil {
		t.Fatal(err)
	}
	list.Examples = append(list.Examples, more...)
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// keptFiles is every file under the cache, by its path from it.
func keptFiles(cache string) []string {
	var kept []string
	_ = filepath.WalkDir(cache, func(path string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			rel, _ := filepath.Rel(cache, path)
			kept = append(kept, filepath.ToSlash(rel))
		}
		return nil
	})
	return kept
}

// The list is the server's, so a starter it adds is listed, and printed,
// with no new platen.
func TestExamplesListsTheServersList(t *testing.T) {
	s := serveSite(t, &site{list: listWith(t, menu), requests: map[string]string{"/templates/menu.json": `{"html":"<p>menu</p>"}`},
		cacheControl: "public, max-age=3600"})
	w := &world{env: map[string]string{api.EnvBaseURL: s.url}, cache: t.TempDir()}
	r := w.run(table, "examples")
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	if r.code != exitOK || r.stderr != "" || len(lines) != 25 {
		t.Fatalf("exit %d, stderr %q, %d lines", r.code, r.stderr, len(lines))
	}
	for i, want := range map[int]string{
		0:  "invoice starter 2 pages Twenty-two lines over two pages, with the totals worked out by the template and a QR code to pay.",
		17: "page-numbers print 3 pages A margin box holds the page's number and the document's count.",
		24: "menu starter 1 page A café's menu on one page.",
	} {
		if got := strings.Join(strings.Fields(lines[i]), " "); got != want {
			t.Errorf("line %d: %q\nwant %q", i+1, got, want)
		}
	}
	r = w.run(table, "examples", "--json")
	if !strings.Contains(r.stdout, `"examples":[{"slug":"invoice","group":"starter","name":"Invoice","about":"Twenty-two lines`) ||
		!strings.Contains(r.stdout, `{"slug":"menu","group":"starter","name":"Menu","about":"A café's menu on one page. Prices in two columns.","pages":1}]`) ||
		strings.Contains(r.stdout, `"request"`) || strings.Contains(r.stdout, `"pdf":`) {
		t.Errorf("the object: %s", r.stdout)
	}
	if r := w.run(table, "examples", "menu"); r.code != exitOK || r.stdout != `{"html":"<p>menu</p>"}`+"\n" || r.stderr != "" {
		t.Errorf("menu: %+v", r)
	}
	// The list was asked once, and kept for the rest.
	if got := s.paths(); got != "/v1/examples /templates/menu.json" {
		t.Errorf("asked %s", got)
	}
}

func TestExamplesPrintsTheServersRequestAndKeepsIt(t *testing.T) {
	const fromServer = "{\n  \"html\": \"<p>the server's, newer</p>\"\n}"
	s := serveSite(t, &site{list: listWith(t), cacheControl: "public, max-age=3600", requests: map[string]string{
		"/templates/invoice.json":          fromServer,
		"/docs/examples/page-numbers.json": `{"html":"<p>page numbers</p>"}`,
	}})
	w := &world{env: map[string]string{api.EnvBaseURL: s.url}, cache: t.TempDir()}
	if r := w.run(table, "examples", "invoice"); r.code != exitOK || r.stdout != fromServer+"\n" || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	// Each is asked at the path the list gives it.
	w.run(table, "examples", "page-numbers")
	if got := s.paths(); got != "/v1/examples /templates/invoice.json /docs/examples/page-numbers.json" {
		t.Errorf("asked %s", got)
	}
	// Within the hour the copies answer, and the server is not asked.
	w.now = time.Date(2026, 12, 6, 9, 59, 59, 0, time.UTC)
	if r := w.run(table, "examples", "invoice"); r.stdout != fromServer+"\n" || len(s.asked) != 3 {
		t.Errorf("the copies were not used: %s, %q", s.paths(), r.stdout)
	}
	// Past it, both are asked again.
	w.now = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	if w.run(table, "examples", "invoice"); len(s.asked) != 5 {
		t.Errorf("a copy past its time was used: %s", s.paths())
	}
	// A copy is one server's: another's is not taken for it.
	other := serveSite(t, &site{list: listWith(t), cacheControl: "max-age=3600",
		requests: map[string]string{"/templates/invoice.json": `{"html":"<p>another server's</p>"}`}})
	w.env[api.EnvBaseURL] = other.url
	if r := w.run(table, "examples", "invoice"); r.stdout != `{"html":"<p>another server's</p>"}`+"\n" || len(other.asked) != 2 {
		t.Errorf("another server: %q", r.stdout)
	}
	// They are kept where the design says, and nothing temporary is left:
	// each server's list, and under it the requests it gave.
	kept := keptFiles(w.cache)
	listFile := regexp.MustCompile(`^platen/examples/http_127\.0\.0\.1_\d+\.json$`)
	requestFile := regexp.MustCompile(`^platen/examples/http_127\.0\.0\.1_\d+/(invoice|page-numbers)\.json$`)
	lists, requests := 0, 0
	for _, k := range kept {
		switch {
		case listFile.MatchString(k):
			lists++
		case requestFile.MatchString(k):
			requests++
		default:
			t.Errorf("kept %s", k)
		}
	}
	if lists != 2 || requests != 3 {
		t.Errorf("kept: %v", kept)
	}
	// --json carries the request, and which example it is.
	r := w.run(table, "examples", "invoice", "--json")
	if !strings.Contains(r.stdout, `"examples":[{"slug":"invoice","group":"starter","name":"Invoice","about":"Twenty-two`) ||
		!strings.Contains(r.stdout, `"pages":2}],"request":{"html":"<p>another server's</p>"}}`) {
		t.Errorf("the object: %s", r.stdout)
	}
}

func TestExamplesKeepsNothingTheServerDidNotSayToKeep(t *testing.T) {
	for _, cc := range []string{"", "no-store", "max-age=0"} {
		s := serveSite(t, &site{list: listWith(t), cacheControl: cc, requests: map[string]string{"/templates/invoice.json": `{"html":"<p>"}`}})
		w := &world{env: map[string]string{api.EnvBaseURL: s.url}, cache: t.TempDir()}
		w.run(table, "examples", "invoice")
		w.run(table, "examples", "invoice")
		if len(s.asked) != 4 {
			t.Errorf("Cache-Control %q: asked %s, want the list and the request twice", cc, s.paths())
		}
	}
	// A copy that cannot be read is no copy, and is written over.
	s := serveSite(t, &site{list: listWith(t), cacheControl: "max-age=3600", requests: map[string]string{"/templates/invoice.json": `{"html":"<p>"}`}})
	w := &world{env: map[string]string{api.EnvBaseURL: s.url}, cache: t.TempDir()}
	w.run(table, "examples", "invoice")
	env := Env{CacheDir: func() (string, error) { return w.cache, nil }}
	for _, a := range []answer{answerExamples, {"examples", "invoice"}} {
		if err := os.WriteFile(env.copyOf(s.url, a), []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if r := w.run(table, "examples", "invoice"); r.stdout != `{"html":"<p>"}`+"\n" || len(s.asked) != 4 {
		t.Errorf("broken copies: %+v after %s", r, s.paths())
	}
	if w.run(table, "examples", "invoice"); len(s.asked) != 4 {
		t.Errorf("the copies were not written again: %s", s.paths())
	}
}

// With no network, or a server that cannot give what is asked, the copy
// built in stands in, one line on stderr says so, and it is not kept as
// the server's.
func TestExamplesFallsBackToTheBuiltInCopy(t *testing.T) {
	builtIn, _ := examples.Request("invoice")
	const listNote = "), so these are the ones built into platen, which may be older\n"
	const oneNote = "), so this is the one built into platen, which may be older\n"

	w := &world{env: map[string]string{api.EnvBaseURL: "http://127.0.0.1:9"}, cache: t.TempDir()}
	r := w.run(table, "examples", "invoice", "--no-retry")
	if r.code != exitOK || r.stdout != string(builtIn) || !strings.HasPrefix(r.stderr, "platen examples: the server's examples could not be had (network: ") ||
		!strings.HasSuffix(r.stderr, listNote) || strings.Count(r.stderr, "\n") != 1 {
		t.Errorf("no network: exit %d, stderr %q", r.code, r.stderr)
	}
	r = w.run(table, "examples")
	if r.code != exitOK || strings.Count(r.stdout, "\n") != 24 || !strings.HasSuffix(r.stderr, listNote) {
		t.Errorf("no network, the list: exit %d, %d lines, stderr %q", r.code, strings.Count(r.stdout, "\n"), r.stderr)
	}

	elsewhere := strings.Replace(listWith(t), `"/templates/invoice.json"`, `"https://elsewhere.example/invoice.json"`, 1)
	for name, c := range map[string]struct{ list, request, says string }{
		"no list":          {"", `{"html":"<p>"}`, "the server's examples could not be had (http_404"},
		"an empty list":    {`{"examples":[]}`, `{"html":"<p>"}`, "the server's examples could not be had (bad_answer: its list has no examples" + listNote},
		"a path elsewhere": {elsewhere, `{"html":"<p>"}`, "(bad_answer: its list's invoice has the request \"https://elsewhere.example/invoice.json\", which is not a path on the server" + listNote},
		"no request":       {listWith(t), "", "the server's invoice could not be had (http_404"},
		"not a request":    {listWith(t), `{"error":"moved"}`, "the server's invoice could not be had (bad_answer: its answer for /templates/invoice.json is not a request: it has no html" + oneNote},
	} {
		requests := map[string]string{}
		if c.request != "" {
			requests["/templates/invoice.json"] = c.request
		}
		s := serveSite(t, &site{list: c.list, requests: requests, cacheControl: "max-age=3600"})
		w := &world{env: map[string]string{api.EnvBaseURL: s.url}, cache: t.TempDir()}
		r := w.run(table, "examples", "invoice", "--no-retry")
		if r.code != exitOK || r.stdout != string(builtIn) || !strings.Contains(r.stderr, c.says) || strings.Count(r.stderr, "\n") != 1 {
			t.Errorf("%s: exit %d, stderr %q", name, r.code, r.stderr)
		}
		// Only what the server gave is kept: never the built-in copy.
		if slices.ContainsFunc(keptFiles(w.cache), func(k string) bool { return strings.HasSuffix(k, "/invoice.json") }) {
			t.Errorf("%s: the built-in copy was kept as the server's: %v", name, keptFiles(w.cache))
		}
	}

	// An example only the server has, which it cannot give, is a failure.
	s := serveSite(t, &site{list: listWith(t, menu), cacheControl: "max-age=3600"})
	w = &world{env: map[string]string{api.EnvBaseURL: s.url}}
	if r := w.run(table, "examples", "menu", "--no-retry"); r.code == exitOK || r.stdout != "" || !strings.HasPrefix(r.stderr, "platen examples: ") {
		t.Errorf("menu with no request: %+v", r)
	}
}

func TestExamplesNearMiss(t *testing.T) {
	s := serveSite(t, &site{list: listWith(t, menu)})
	w := &world{env: map[string]string{api.EnvBaseURL: s.url}}
	for name, want := range map[string]string{
		"invoce":            "platen examples: no example is called `invoce`; did you mean `invoice`?\nrun `platen examples` for the list\n",
		"menus":             "platen examples: no example is called `menus`; did you mean `menu`?\nrun `platen examples` for the list\n",
		"docs/page-numbers": "platen examples: no example is called `docs/page-numbers`",
		"zzzzzz":            "platen examples: no example is called `zzzzzz`\nrun `platen examples` for the list\n",
	} {
		r := w.run(table, "examples", name)
		if r.code != exitUsage || r.stdout != "" || !strings.HasPrefix(r.stderr, want) {
			t.Errorf("%s: exit %d, stderr %q", name, r.code, r.stderr)
		}
	}
	// With the built-in list, a name it lacks may be the server's: the
	// hint says whose list it was.
	w = &world{env: map[string]string{api.EnvBaseURL: "http://127.0.0.1:9"}}
	r := w.run(table, "examples", "menu")
	if r.code != exitUsage || !strings.HasPrefix(r.stderr, "platen examples: no example is called `menu`") ||
		!strings.Contains(r.stderr, "\nthe server's list could not be had (network: ") ||
		!strings.Contains(r.stderr, "), so this was the one built into platen, which may be older\n") {
		t.Errorf("menu with no network: %+v", r)
	}
	r = w.run(table, "examples", "invoice", "receipt")
	if r.code != exitUsage || !strings.Contains(r.stderr, "prints one example a call, and was given 2: invoice receipt") {
		t.Errorf("two names: %+v", r)
	}
}

func TestCopyOfNamesNoFileOutsideTheCache(t *testing.T) {
	e := Env{CacheDir: func() (string, error) { return "/cache", nil }}
	for _, c := range []struct{ base, dir, name, want string }{
		{"https://pdf.littleguy.dev", "capabilities", "", "/cache/platen/capabilities/https_pdf.littleguy.dev.json"},
		{"http://localhost:8080", "capabilities", "", "/cache/platen/capabilities/http_localhost_8080.json"},
		{"https://pdf.littleguy.dev", "examples", "", "/cache/platen/examples/https_pdf.littleguy.dev.json"},
		{"https://pdf.littleguy.dev", "examples", "invoice", "/cache/platen/examples/https_pdf.littleguy.dev/invoice.json"},
		{"https://pdf.littleguy.dev", "examples", "a/b", "/cache/platen/examples/https_pdf.littleguy.dev/a/b.json"},
		{"https://pdf.littleguy.dev", "examples", "a/../x", ""},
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
