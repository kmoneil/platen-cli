package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/cred"
	"github.com/kmoneil/platen-cli/internal/exitcode"
)

const testKey = "pl_test_Q1w2E3r4T5y6U7i8O9p0"

// leaks is whether out holds the key, or any eight characters of it.
func leaks(out string) bool {
	for i := 0; i+8 <= len(testKey); i++ {
		if strings.Contains(out, testKey[i:i+8]) {
			return true
		}
	}
	return false
}

// keyed is a world at the fake server with a config directory of its
// own, and the credentials file in it.
func keyed(t *testing.T, s *server) (*world, cred.File) {
	t.Helper()
	w := at(s)
	w.dir = files(t, invoiceTree)
	w.config = t.TempDir()
	return w, cred.File{Path: filepath.Join(w.config, "platen", "credentials.json")}
}

func auth(s sent) string { return s.header.Get("Authorization") }

func TestAKeyFromTheEnvironmentGoesWithEveryRequest(t *testing.T) {
	s := serveRecordings(t, "validate_clean", "render_clean", "capabilities")
	w, _ := keyed(t, s)
	w.env[cred.EnvKey] = testKey
	for _, argv := range [][]string{
		{"validate", "invoice"},
		{"render", "invoice"},
		{"capabilities", "--fresh"},
	} {
		if r := w.run(table, argv...); r.code != exitOK || leaks(r.stdout+r.stderr) {
			t.Errorf("%q: %+v", argv, r)
		}
	}
	if len(s.sent) != 3 {
		t.Fatalf("%d requests", len(s.sent))
	}
	for _, sent := range s.sent {
		if auth(sent) != "Bearer "+testKey {
			t.Errorf("%s went with Authorization %q", sent.path, auth(sent))
		}
	}
}

// uncountedLine is the line of what is left of a key no count holds, with
// the recorded capabilities' paid plan.
const uncountedLine = "the key from PLATEN_KEY: no documents counted; each held to 500 pages, counted in sheets, and a body of 32 MB, as the paid plan\n"

// serveUncounted is a fake of the server as a holder's key meets it: the
// recording called name with no RateLimit fields, for every request but
// GET /v1/capabilities, which has the recorded capabilities. It keeps
// what it was sent.
func serveUncounted(t *testing.T, name string) *server {
	t.Helper()
	rec := apitest.Load(t, name)
	rec.Header.Del("RateLimit")
	rec.Header.Del("RateLimit-Policy")
	caps := apitest.Load(t, "capabilities")
	s := &server{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.sent = append(s.sent, sent{r.Method, r.URL.Path, r.Header.Clone(), string(body)})
		s.mu.Unlock()
		if r.URL.Path == "/v1/capabilities" {
			caps.Write(w)
			return
		}
		rec.Write(w)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// paths is each path the fake server was sent, in order.
func (s *server) paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, x := range s.sent {
		out = append(out, x.method+" "+x.path)
	}
	return out
}

// A holder's answer has no RateLimit fields: the document is written all
// the same, and the line the guide promises after a render says why there
// is no count, where the key came from, never the key, and what each
// document is held to all the same, from the server's capabilities (t103).
// Without a key, an answer that names no limit gets no line: there is
// nothing to say why.
func TestAnAnswerWithNoLimitsIsStillADocument(t *testing.T) {
	s := serveUncounted(t, "render_clean")
	w := &world{env: map[string]string{api.EnvBaseURL: s.url, cred.EnvKey: testKey}, dir: files(t, invoiceTree)}
	if r := w.run(table, "render", "invoice"); r.code != exitOK || r.stdout != "invoice.pdf\n" || r.stderr != uncountedLine || leaks(r.stderr) {
		t.Errorf("%+v", r)
	}
	if got := strings.Join(s.paths(), ", "); got != "POST /v1/render, GET /v1/capabilities" {
		t.Errorf("asked: %s", got)
	}
	// --json has no line, and asks nothing for one.
	before := len(s.paths())
	if r := w.run(table, "render", "invoice", "--json"); !strings.Contains(r.stdout, `"limits":null`) || r.stderr != "" {
		t.Errorf("limits: %s, stderr %q", r.stdout, r.stderr)
	}
	if got := s.paths()[before:]; len(got) != 1 {
		t.Errorf("--json asked: %q", got)
	}
	bare := &world{env: map[string]string{api.EnvBaseURL: s.url}, dir: files(t, invoiceTree), config: t.TempDir()}
	if r := bare.run(table, "render", "invoice"); r.code != exitOK || r.stderr != "" {
		t.Errorf("no key: %+v", r)
	}
}

// The limits come from capabilities kept while the server says they may
// be, so a run after the first asks only for its document; and when they
// cannot be had, the line says what it can in words and nothing fails.
func TestTheKeyLineReadsTheLimitsOnceAndDoesWithout(t *testing.T) {
	s := serveUncounted(t, "validate_clean")
	w := &world{env: map[string]string{api.EnvBaseURL: s.url, cred.EnvKey: testKey}, dir: files(t, invoiceTree), cache: t.TempDir()}
	for range 2 {
		if r := w.run(table, "validate", "invoice"); r.code != exitOK || r.stderr != uncountedLine {
			t.Errorf("%+v", r)
		}
	}
	if got := strings.Join(s.paths(), ", "); got != "POST /v1/validate, GET /v1/capabilities, POST /v1/validate" {
		t.Errorf("asked: %s", got)
	}

	// A server whose capabilities are not to be had: every path answers
	// with the verdict, which has no plans.
	keyless := apitest.Load(t, "validate_clean")
	keyless.Header.Del("RateLimit")
	keyless.Header.Del("RateLimit-Policy")
	w = &world{env: map[string]string{api.EnvBaseURL: serveBody(t, keyless), cred.EnvKey: testKey}, dir: files(t, invoiceTree)}
	want := "the key from PLATEN_KEY: no documents counted; each held to the pages and body size of the paid plan\n"
	if r := w.run(table, "validate", "invoice"); r.code != exitOK || r.stderr != want {
		t.Errorf("no capabilities: %+v", r)
	}
}

// A validate says the same line a render does, though it spends nothing,
// so that a key in use, and what is left, are known before a render: the
// cold runs of 2026-12-10 learned both only after their first (t84). A
// key that is counted is named in it; a verdict that is not valid, which
// has its error to say, does not say it.
func TestAValidateSaysWhoseKeyAndWhatIsLeft(t *testing.T) {
	w := &world{env: map[string]string{api.EnvBaseURL: serveUncounted(t, "validate_clean").url, cred.EnvKey: testKey}, dir: files(t, invoiceTree)}
	if r := w.run(table, "validate", "invoice"); r.code != exitOK || r.stderr != uncountedLine || leaks(r.stderr) {
		t.Errorf("a key with no count: %+v", r)
	}

	w = &world{env: map[string]string{api.EnvBaseURL: serveBody(t, apitest.Load(t, "validate_clean")), cred.EnvKey: testKey}, dir: files(t, invoiceTree)}
	if r := w.run(table, "validate", "invoice"); r.code != exitOK || r.stderr != "12 of the day's documents are left, for the key from PLATEN_KEY\n" {
		t.Errorf("a key that is counted: %+v", r)
	}

	w = &world{env: map[string]string{api.EnvBaseURL: serveBody(t, apitest.Load(t, "validate_invalid"))}, dir: files(t, invoiceTree), config: t.TempDir()}
	if r := w.run(table, "validate", "invoice"); r.code == exitOK || strings.Contains(r.stderr, "left") {
		t.Errorf("not valid: %+v", r)
	}
}

func TestAKeyFromTheFileGoesToItsServerAlone(t *testing.T) {
	s := serveRecordings(t, "validate_clean")
	w, file := keyed(t, s)
	if err := file.Save("http://127.0.0.1:1", cred.NewKey("a-key-for-another-server")); err != nil {
		t.Fatal(err)
	}
	w.run(table, "validate", "invoice")
	if err := file.Save(s.url, cred.NewKey(testKey)); err != nil {
		t.Fatal(err)
	}
	w.run(table, "validate", "invoice")
	// The environment's key comes first.
	w.env[cred.EnvKey] = "the-environments-key-0000"
	w.run(table, "validate", "invoice")

	want := []string{"", "Bearer " + testKey, "Bearer the-environments-key-0000"}
	if len(s.sent) != len(want) {
		t.Fatalf("%d requests", len(s.sent))
	}
	for i, sent := range s.sent {
		if auth(sent) != want[i] {
			t.Errorf("request %d went with %q, want %q", i, auth(sent), want[i])
		}
	}
}

func TestAKeyNeverGoesOverPlainHTTPToAnotherMachine(t *testing.T) {
	// 192.0.2.0/24 is for documentation: nothing answers there, and the
	// refusal comes before anything is sent, so nothing is waited for.
	w := &world{env: map[string]string{api.EnvBaseURL: "http://192.0.2.1:4000", cred.EnvKey: testKey}, dir: files(t, invoiceTree)}
	r := w.run(table, "validate", "invoice", "--timeout", "2")
	if r.code != exitcode.Auth.Int() || !strings.Contains(r.stderr, "(key_over_http)") ||
		!strings.Contains(r.stderr, "the key from PLATEN_KEY would go to 192.0.2.1:4000 over http") || leaks(r.stderr) {
		t.Errorf("%+v", r)
	}
	// To this machine it goes: the fake server is on loopback, over http.
	s := serveRecordings(t, "validate_clean")
	w.env[api.EnvBaseURL] = s.url
	if r := w.run(table, "validate", "invoice"); r.code != exitOK || auth(s.sent[0]) != "Bearer "+testKey {
		t.Errorf("loopback: %+v, %+v", r, s.sent)
	}
}

// A refused key is exit 8, said once: asking again would be refused
// again, so the request is not sent a second time.
func TestARefusedKeyIsExit8AndSaysWhichKey(t *testing.T) {
	s := serveRecordings(t, "unauthorized")
	w, file := keyed(t, s)
	w.env[cred.EnvKey] = testKey
	r := w.run(table, "validate", "invoice")
	if r.code != exitcode.Auth.Int() || !strings.Contains(r.stderr, "(unauthorized)\nthe key from PLATEN_KEY was refused: correct it, or unset it to ask without one\n") || leaks(r.stderr) {
		t.Errorf("environment: %+v", r)
	}
	if len(s.sent) != 1 || len(w.slept) != 0 {
		t.Errorf("a refused key was asked with %d times, after %v", len(s.sent), w.slept)
	}
	if err := file.Save(s.url, cred.NewKey(testKey)); err != nil {
		t.Fatal(err)
	}
	delete(w.env, cred.EnvKey)
	r = w.run(table, "validate", "invoice")
	if r.code != exitcode.Auth.Int() || !strings.Contains(r.stderr, "\nthe key from "+file.Path+" was refused: correct it, or take it out of that file\n") || leaks(r.stderr) {
		t.Errorf("file: %+v", r)
	}
	r = w.run(table, "render", "invoice", "--json")
	if r.code != exitcode.Auth.Int() || leaks(r.stdout) || !strings.Contains(r.stdout, `"exit":8,`) || !strings.Contains(r.stdout, `"hint":"the key from `) {
		t.Errorf("--json: %+v", r)
	}
	if got := listing(t, w.dir); strings.Contains(got, ".pdf") {
		t.Errorf("a refused render wrote a file: %s", got)
	}
}

func TestACredentialsFileOthersCanReadIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes; Windows checks the ACL, in internal/cred")
	}
	s := serveRecordings(t, "validate_clean")
	w, file := keyed(t, s)
	if err := file.Save(s.url, cred.NewKey(testKey)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file.Path, 0o644); err != nil {
		t.Fatal(err)
	}
	r := w.run(table, "validate", "invoice")
	if r.code != exitcode.Auth.Int() || !strings.Contains(r.stderr, "(credentials_unsafe)\nrun: chmod 600 "+file.Path+"\n") || leaks(r.stderr) {
		t.Errorf("%+v", r)
	}
	if n := len(s.sent); n != 0 {
		t.Errorf("%d requests sent with a file others can read", n)
	}
}

// No command prints the key: each one run with a key set, as text and
// as JSON, against a server that answers and one that refuses the key.
func TestNoCommandPrintsTheKey(t *testing.T) {
	runs := map[string][]string{
		"render":       {"render", "invoice"},
		"validate":     {"validate", "invoice"},
		"eval":         {"eval", "{{ 1 | plus: 1 }}"},
		"inspect":      {"inspect", "invoice"},
		"merge":        {"merge", "invoice", "request.json", "-o", "merged.pdf"},
		"chart":        {"chart", "rows.json", "-o", "chart.pdf"},
		"examples":     {"examples", "invoice"},
		"pack":         {"pack", "invoice"},
		"unpack":       {"unpack", "request.json", "-d", "unpacked"},
		"capabilities": {"capabilities", "--fresh"},
		"test":         {"test", "invoice"},
		"mcp":          {"mcp"},
		"skill":        {"skill", "--all"},
		"version":      {"version"},
		"help":         {"help", "render"},
	}
	for _, c := range table {
		if runs[c.Name] == nil {
			t.Errorf("command %s is not run here", c.Name)
		}
	}
	refuses := serveRecordings(t, "unauthorized")
	for _, base := range []string{serveTheGuide(t), refuses.url} {
		tree := map[string]string{"request.json": `{"html": "<p>x</p>"}`, "rows.json": `[{"m": "Jan", "v": 1}]`}
		for k, v := range invoiceTree {
			tree[k] = v
		}
		w := &world{env: map[string]string{api.EnvBaseURL: base, cred.EnvKey: testKey}, dir: files(t, tree)}
		for name, argv := range runs {
			for _, asJSON := range []bool{false, true} {
				args := argv
				if asJSON {
					args = append(append([]string{}, argv...), "--json")
				}
				if r := w.run(table, args...); leaks(r.stdout + r.stderr) {
					t.Errorf("%s %q printed the key", name, args)
				}
			}
		}
	}
	if len(refuses.sent) == 0 || auth(refuses.sent[0]) != "Bearer "+testKey {
		t.Errorf("the key was not sent: %+v", refuses.sent)
	}
}
