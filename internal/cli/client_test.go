package cli

import (
	"bytes"
	"context"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// sent is one request as the fake server received it.
type sent struct {
	method, path string
	header       http.Header
	body         string
}

// server is a fake of the API that answers with recordings, in order, one
// a request, repeating the last, and keeps what it was sent.
type server struct {
	url  string
	mu   sync.Mutex
	sent []sent
}

func serveRecordings(t *testing.T, names ...string) *server {
	t.Helper()
	s := &server{}
	answers := make([]apitest.Recording, len(names))
	for i, n := range names {
		answers[i] = apitest.Load(t, n)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.sent = append(s.sent, sent{r.Method, r.URL.Path, r.Header.Clone(), string(body)})
		a := answers[min(len(s.sent), len(answers))-1]
		s.mu.Unlock()
		a.Write(w)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// world is what a run of the tests is given in place of the real one: an
// environment, a directory, stdin, and a clock that does not wait.
type world struct {
	env   map[string]string
	dir   string
	stdin string
	slept []time.Duration
	// cache is the directory answers are kept in, "" for none.
	cache string
	// config is the directory the credentials file is in, "" for none.
	config string
	// now is the clock, the zero time for the morning of 2026-12-06.
	now time.Time
}

func (w *world) run(table []Command, argv ...string) result {
	var out, errb bytes.Buffer
	code := run(context.Background(), argv, Env{
		Stdin:  strings.NewReader(w.stdin),
		Stdout: &out,
		Stderr: &errb,
		Getenv: func(k string) string { return w.env[k] },
		Dir:    w.dir,
		// "" keeps nothing, so no test reads or writes the real cache.
		CacheDir: func() (string, error) { return w.cache, nil },
		// "" is no credentials file, so no test reads the real one.
		ConfigDir: func() (string, error) { return w.config, nil },
		Now: func() time.Time {
			if !w.now.IsZero() {
				return w.now
			}
			return time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
		},
		Sleep: func(_ context.Context, d time.Duration) error {
			w.slept = append(w.slept, d)
			return nil
		},
	}, table)
	return result{code, out.String(), errb.String()}
}

// at is a world whose PLATEN_URL is the fake server.
func at(s *server) *world {
	return &world{env: map[string]string{api.EnvBaseURL: s.url}}
}

// askTable holds a command that asks the server for a verdict on a fixed
// body and reports it or its failure, to test what every command that
// talks to the server shares.
var askTable = []Command{{
	Name:    "ask",
	Summary: "a command for the tests",
	Help:    "Asks.",
	Bind: func(fs *flag.FlagSet) Run {
		net := bindNet(fs)
		return func(ctx context.Context, inv *Invocation) report.Report {
			c, bad := net.client(inv)
			if bad != nil {
				return *bad
			}
			v, err := c.Validate(ctx, []byte(`{"html":"<p>x</p>"}`))
			if err != nil {
				return failure(err, c.BaseURL)
			}
			return report.Report{Text: "asked\n", Limits: limits(v.Limits), Warnings: warnings(v.Warnings)}
		}
	},
}, helpCommand}

func TestTheClientAsksTheServerTheEnvironmentNames(t *testing.T) {
	s := serveRecordings(t, "validate_clean")
	r := at(s).run(askTable, "ask")
	if r.code != exitOK || r.stdout != "asked\n" || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	if len(s.sent) != 1 || s.sent[0].path != "/v1/validate" {
		t.Fatalf("sent %+v", s.sent)
	}
	ua := s.sent[0].header.Get("User-Agent")
	if !strings.HasPrefix(ua, "platen-cli/") || !strings.Contains(ua, "/") || !strings.HasSuffix(ua, ")") {
		t.Errorf("User-Agent %q", ua)
	}
	if got := s.sent[0].header.Get("Authorization"); got != "" {
		t.Errorf("a key was sent, and there are none yet: %q", got)
	}
}

func TestAnAddressThatIsNotOneIsAUsageError(t *testing.T) {
	w := &world{env: map[string]string{api.EnvBaseURL: "pdf.example"}}
	r := w.run(askTable, "ask")
	if r.code != exitUsage || r.stdout != "" {
		t.Fatalf("%+v", r)
	}
	want := "platen ask: PLATEN_URL is \"pdf.example\"; it must start with http:// or https://\n" +
		"unset PLATEN_URL to use https://pdf.littleguy.dev\n"
	if r.stderr != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", r.stderr, want)
	}
}

// Each refusal, as a person reads it: the server's words, the place, the
// wait, the hint, the docs page and the request, and the exit.
func TestARefusalIsSaidInTheServersWords(t *testing.T) {
	cases := []struct {
		recording string
		exit      exitcode.Code
		stderr    string
	}{
		{"invalid_request", exitcode.Refused,
			"platen ask: A field is wrong: tempalte_id is not a field; the fields are html, css, data, locale, time_zone, files, strict, document, format, pdfa, pdfua, forms, text, einvoice, page, scale and draft (invalid_request)\n" +
				"see https://pdf.littleguy.dev/docs/errors#invalid_request\n" +
				"request recorded0request\n"},
		{"invalid_json", exitcode.MalformedInput,
			"platen ask: The body is not valid JSON: the body, at line 1, column 20 (invalid_json)\n" +
				"see https://pdf.littleguy.dev/docs/errors#invalid_json\n" +
				"request recorded0request\n"},
		{"template_invalid", exitcode.MalformedInput,
			"platen ask: The template is not valid Liquid: html, line 2, column 10: if is never closed: endif is missing (template_invalid)\n" +
				"at 2:10\n" +
				"see https://pdf.littleguy.dev/docs/errors#template_invalid\n" +
				"request recorded0request\n"},
		{"strict_failed", exitcode.StrictRefusal,
			"warning field_missing 1:16: the data has no invoice.numbr; nothing was printed for it\n" +
				"platen ask: The document has warnings, and strict is set: strict is set and the document has 1 warning, so it was not made (strict_failed)\n" +
				"nothing was made and nothing counted; fix each warning, or draw it without --strict\n" +
				"see https://pdf.littleguy.dev/docs/errors#strict_failed\n" +
				"request recorded0request\n"},
		{"quota_exhausted.byhand", exitcode.Limit,
			"platen ask: Out of documents for now: without an account, an address makes 20 documents a day; try again in 7 h 59 min (quota_exhausted)\n" +
				"`platen validate` spends none of the day: it still says what a render would be\n" +
				"see https://pdf.littleguy.dev/docs/errors#quota_exhausted\n" +
				"request recorded0request\n"},
		{"render_failed.byhand", exitcode.Unavailable,
			"platen ask: The document could not be drawn: the renderer stopped part way through this document (render_failed)\n" +
				"see https://pdf.littleguy.dev/docs/errors#render_failed\n" +
				"request recorded0request\n"},
		{"unauthorized", exitcode.Auth,
			"platen ask: The key was refused: the Authorization header holds no key platen knows; a document needs no key, so send the request without it (unauthorized)\n" +
				"no key was sent; give one in PLATEN_KEY\n" +
				"see https://pdf.littleguy.dev/docs/errors#unauthorized\n" +
				"request recorded0request\n"},
		// The framework's own, which has no code: named by its status.
		{"not_found", exitcode.Refused,
			"platen ask: Not Found (http_404)\n" +
				"request recorded0request\n"},
	}
	for _, c := range cases {
		s := serveRecordings(t, c.recording)
		r := at(s).run(askTable, "ask")
		if r.code != c.exit.Int() || r.stdout != "" {
			t.Errorf("%s: exit %d, stdout %q; want exit %d", c.recording, r.code, r.stdout, c.exit.Int())
		}
		// Every test server is at another address than the public one,
		// and the last line says so.
		want := c.stderr
		if !strings.HasPrefix(r.stderr, want) {
			t.Errorf("%s: stderr:\n%s\nwant:\n%s", c.recording, r.stderr, want)
		}
	}
}

func TestARefusalUnderJSONIsTheObject(t *testing.T) {
	s := serveRecordings(t, "strict_failed")
	r := at(s).run(askTable, "ask", "--json")
	want := `{"platen":1,"command":"ask","exit":5,"outputs":[],` +
		`"warnings":[{"code":"field_missing","message":"the data has no invoice.numbr; nothing was printed for it","subject":"invoice.numbr","file":"","line":1,"column":16}],` +
		`"warnings_dropped":0,"render_ms":null,"renderer":null,` +
		`"limits":{"day":{"left":12,"resets_in":28702},"minute":{"left":4,"resets_in":6}},` +
		`"error":{"code":"strict_failed","title":"The document has warnings, and strict is set","detail":"strict is set and the document has 1 warning, so it was not made",` +
		`"hint":"nothing was made and nothing counted; fix each warning, or draw it without --strict","status":422,"retry_after":0,` +
		`"docs":"https://pdf.littleguy.dev/docs/errors#strict_failed","request_id":"recorded0request","file":"","line":null,"column":null}}` + "\n"
	if r.stdout != want || r.stderr != "" || r.code != exitcode.StrictRefusal.Int() {
		t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", r.code, r.stderr, r.stdout, want)
	}
}

// What is not the server's answer is never shown as a JSON parse error:
// it is said to be what it is, with the status and the page's title.
func TestWhatIsNotTheServersAnswerIsSaidSo(t *testing.T) {
	for _, c := range []struct {
		recording, title string
		status           string
	}{
		{"html_502.byhand", `"pdf.littleguy.dev | 502: Bad gateway"`, "502 Bad Gateway"},
		// A proxy's 403 is not a key the server turned down: exit 9, not 8.
		{"html_403.byhand", `"Just a moment..."`, "403 Forbidden"},
	} {
		s := serveRecordings(t, c.recording)
		r := at(s).run(askTable, "ask")
		want := "platen ask: The answer was not the server's: the server answered " + c.status +
			", and not with an answer of platen's: " + c.title + " (bad_answer)\n" +
			"PLATEN_URL is set, and points platen at " + s.url + "\n"
		if r.code != exitcode.Unavailable.Int() || r.stderr != want || r.stdout != "" {
			t.Errorf("%s: exit %d, stderr:\n%s\nwant:\n%s", c.recording, r.code, r.stderr, want)
		}
	}
}

func TestNoServerThereIsUnavailable(t *testing.T) {
	// A server that was, and has gone: its port answers nothing.
	gone := httptest.NewServer(http.NotFoundHandler())
	url := gone.URL
	gone.Close()
	w := &world{env: map[string]string{api.EnvBaseURL: url}}
	r := w.run(askTable, "ask", "--json")
	o := parseObject(t, "ask --json", r)
	if o.Exit != exitcode.Unavailable.Int() || o.Error == nil || o.Error.Code != report.CodeNetwork || o.Error.Status != 0 {
		t.Fatalf("%s", r.stdout)
	}
	if !strings.Contains(o.Error.Detail, "could not be reached") || !strings.Contains(o.Error.Hint, url) {
		t.Errorf("error: %+v", *o.Error)
	}
}

// A short wait is sat through, by the clock the run was given, with one
// line on stderr so it does not look like a hang; under --json there is
// no line.
func TestAShortWaitIsSaidAndSatThrough(t *testing.T) {
	s := serveRecordings(t, "rate_limited", "validate_clean")
	w := at(s)
	r := w.run(askTable, "ask")
	if r.code != exitOK || r.stdout != "asked\n" || len(s.sent) != 2 {
		t.Fatalf("%+v after %d requests", r, len(s.sent))
	}
	if want := "platen ask: the server asked for a wait of 2s; asking again after it (1 of 2)\n"; r.stderr != want {
		t.Errorf("stderr %q, want %q", r.stderr, want)
	}
	if len(w.slept) != 1 || w.slept[0] != 2*time.Second {
		t.Errorf("slept %v by the run's clock, want 2s", w.slept)
	}

	s = serveRecordings(t, "rate_limited", "validate_clean")
	r = at(s).run(askTable, "ask", "--json")
	if r.code != exitOK || r.stderr != "" || len(s.sent) != 2 {
		t.Errorf("--json: %+v after %d requests", r, len(s.sent))
	}
}

func TestNoRetryAsksOnce(t *testing.T) {
	s := serveRecordings(t, "rate_limited", "validate_clean")
	w := at(s)
	r := w.run(askTable, "ask", "--no-retry")
	if r.code != exitcode.Limit.Int() || len(s.sent) != 1 || len(w.slept) != 0 {
		t.Fatalf("exit %d after %d requests and %d waits", r.code, len(s.sent), len(w.slept))
	}
	want := "platen ask: Too many requests too fast: this plan takes 10 requests a minute; try again in 2 s (rate_limited)\n" +
		"see https://pdf.littleguy.dev/docs/errors#rate_limited\n" +
		"request recorded0request\n"
	if !strings.HasPrefix(r.stderr, want) {
		t.Errorf("stderr:\n%s\nwant:\n%s", r.stderr, want)
	}
	// And the limits the refusal came with are in the object.
	s = serveRecordings(t, "rate_limited")
	r = at(s).run(askTable, "ask", "--no-retry", "--json")
	if !strings.Contains(r.stdout, `"limits":{"day":{"left":12,"resets_in":28702},"minute":{"left":0,"resets_in":2}}`) ||
		!strings.Contains(r.stdout, `"retry_after":2`) {
		t.Errorf("object: %s", r.stdout)
	}
}

func TestTimeoutIsSecondsOrATimeWithItsUnit(t *testing.T) {
	for v, want := range map[string]time.Duration{
		"45": 45 * time.Second, "2.5": 2500 * time.Millisecond, "45s": 45 * time.Second, "2m": 2 * time.Minute, "150ms": 150 * time.Millisecond,
	} {
		var s seconds
		if err := s.Set(v); err != nil || time.Duration(s) != want {
			t.Errorf("--timeout %s: %s, %v; want %s", v, time.Duration(s), err, want)
		}
	}
	for _, v := range []string{"", "soon", "0", "-5", "0s", "-1m"} {
		var s seconds
		if err := s.Set(v); err == nil {
			t.Errorf("--timeout %q was taken as %s", v, time.Duration(s))
		}
	}
	r := (&world{}).run(askTable, "ask", "--timeout", "soon")
	if r.code != exitUsage || !strings.Contains(r.stderr, "option `--timeout` does not take \"soon\": want seconds (45) or a time with its unit (45s, 2m)") {
		t.Errorf("%+v", r)
	}
	// And it is the client's: a server slower than it is given up on.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(slow.Close)
	w := &world{env: map[string]string{api.EnvBaseURL: slow.URL}}
	r = w.run(askTable, "ask", "--timeout", "50ms")
	if r.code != exitcode.Unavailable.Int() || !strings.Contains(r.stderr, "within 50ms") || !strings.Contains(r.stderr, "(network)") {
		t.Errorf("%+v", r)
	}
}

func TestLimitsAreKeyedByTheirNames(t *testing.T) {
	if got := limits(nil); got != nil {
		t.Errorf("no header: %v, want nil, which the object writes as null", got)
	}
	got := limits([]api.RateLimit{{Policy: "minute", Left: 4, Reset: 6 * time.Second}, {Policy: "month", Left: 9000, Reset: 40 * time.Hour}})
	if len(got) != 2 || got["minute"] != (report.Limit{Left: 4, ResetsIn: 6}) || got["month"] != (report.Limit{Left: 9000, ResetsIn: 144000}) {
		t.Errorf("%v", got)
	}
}

// serveBody is a server that gives one answer to everything, and its
// address.
func serveBody(t *testing.T, rec apitest.Recording) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { rec.Write(w) }))
	t.Cleanup(srv.Close)
	return srv.URL
}
