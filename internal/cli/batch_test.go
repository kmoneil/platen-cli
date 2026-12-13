package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/cred"
	"github.com/kmoneil/platen-cli/internal/exitcode"
)

// limited is a fake of the API that counts as the server does, by a clock
// the test moves: burst requests at once, one more each every, and day
// documents in all. A request past either is refused with a 429, and
// counted, which is what a paced run must never earn.
type limited struct {
	t     *testing.T
	url   string
	burst int
	every time.Duration
	// fails is the answer for a render whose body holds the key, in place
	// of the document.
	fails map[string]string
	// busyAt, when not 0, is the render after which the address has spent
	// its time drawing: for busy from then, a render is refused with a 429
	// rate_limited of the wait that is left, as platen's t115 refuses one,
	// and busyRefused counts them.
	busyAt      int
	busy        time.Duration
	busyUntil   time.Time
	busyRefused int

	mu      sync.Mutex
	now     time.Time
	tokens  int
	next    time.Time // when one more token comes, while below burst
	day     int
	refused int
	paths   []string
	// rendered and validated are the body of each render and each
	// validation asked for, in the order asked.
	rendered, validated []string
	slept               []time.Duration
}

func serveLimited(t *testing.T, burst int, every time.Duration, day int) *limited {
	t.Helper()
	s := &limited{t: t, burst: burst, every: every, day: day, tokens: burst, now: time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)}
	clean, verdict := apitest.Load(t, "render_clean"), apitest.Load(t, "validate_clean")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.paths = append(s.paths, r.URL.Path)
		s.refill()
		header := func() {
			wait := 0
			if s.tokens < s.burst {
				wait = int((s.next.Sub(s.now) + time.Second - 1) / time.Second)
			}
			w.Header().Set("RateLimit", fmt.Sprintf(`"minute";a=%d;w=%d, "day";a=%d;w=28702`, s.tokens, wait, s.day))
		}
		refuse := func(code, title string, after int) {
			s.refused++
			header()
			w.Header().Set("Content-Type", "application/problem+json")
			w.Header().Set("Retry-After", fmt.Sprint(after))
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprintf(w, `{"type":"https://pdf.littleguy.dev/docs/errors#%s","title":%q,"status":429,"detail":"try again in %d s","code":%q,"request_id":"r"}`, code, title, after, code)
		}
		if s.tokens == 0 {
			refuse("rate_limited", "Too many requests", int((s.next.Sub(s.now)+time.Second-1)/time.Second))
			return
		}
		if s.tokens == s.burst {
			s.next = s.now.Add(s.every)
		}
		s.tokens--
		if r.URL.Path == "/v1/validate" {
			s.validated = append(s.validated, string(body))
			for key, answer := range s.fails {
				if strings.HasPrefix(answer, "validate_") && bytes.Contains(body, []byte(key)) {
					header()
					apitest.Load(t, answer).Write(w)
					return
				}
			}
			header()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(verdict.Body)
			return
		}
		if s.busyAt > 0 && len(s.rendered) == s.busyAt && s.busyUntil.IsZero() {
			s.busyUntil = s.now.Add(s.busy)
		}
		if s.now.Before(s.busyUntil) {
			s.busyRefused++
			wait := int((s.busyUntil.Sub(s.now) + time.Second - 1) / time.Second)
			header()
			w.Header().Set("Content-Type", "application/problem+json")
			w.Header().Set("Retry-After", fmt.Sprint(wait))
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprintf(w, `{"type":"https://pdf.littleguy.dev/docs/errors#rate_limited","title":"Too many requests too fast","status":429,"detail":"without an account, an address may keep the renderers busy 20 s a minute; try again in %d s","code":"rate_limited","request_id":"r"}`, wait)
			return
		}
		s.rendered = append(s.rendered, string(body))
		for key, answer := range s.fails {
			if bytes.Contains(body, []byte(key)) {
				header()
				apitest.Load(t, answer).Write(w)
				header()
				return
			}
		}
		if s.day == 0 {
			refuse("quota_exhausted", "Out of documents for now", 28702)
			return
		}
		s.day--
		header()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(clean.Body)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// refill counts the tokens that have come by the clock.
func (s *limited) refill() {
	for s.tokens < s.burst && !s.now.Before(s.next) {
		s.tokens++
		s.next = s.next.Add(s.every)
	}
}

// run is platen in dir by the server's clock: a sleep moves it.
func (s *limited) run(dir string, argv ...string) result {
	return s.runIn(dir, "", argv...)
}

// runIn is run with stdin.
func (s *limited) runIn(dir, stdin string, argv ...string) result {
	var out, errb bytes.Buffer
	code := run(context.Background(), argv, Env{
		Stdin:     strings.NewReader(stdin),
		Stdout:    &out,
		Stderr:    &errb,
		Getenv:    func(k string) string { return map[string]string{api.EnvBaseURL: s.url}[k] },
		Dir:       dir,
		CacheDir:  func() (string, error) { return "", nil },
		ConfigDir: func() (string, error) { return "", nil },
		Now: func() time.Time {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.now
		},
		Sleep: func(_ context.Context, d time.Duration) error {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.slept = append(s.slept, d)
			s.now = s.now.Add(d)
			return nil
		},
	}, table)
	return result{code, out.String(), errb.String()}
}

// documents is n documents to make, d01.html and on, and their names.
func documents(n int) (map[string]string, []string) {
	tree, names := map[string]string{}, []string{}
	for i := 1; i <= n; i++ {
		name := fmt.Sprintf("d%02d.html", i)
		tree[name] = fmt.Sprintf("<p>document %d</p>", i)
		names = append(names, name)
	}
	return tree, names
}

// rows is the inputs of a --json report.
func rows(t *testing.T, r result) (rep struct {
	Exit   int `json:"exit"`
	Inputs []struct {
		Input, Result, Output string
		Exit                  int
		Warnings              []struct{ Code, Input, File string }
		Error                 *struct{ Code, Detail, Hint string }
	} `json:"inputs"`
	Outputs  []struct{ Path, Input string } `json:"outputs"`
	Warnings []struct{ Code, Input string } `json:"warnings"`
	Error    *struct{ Code, Detail string } `json:"error"`
	Limits   map[string]struct{ Left int }  `json:"limits"`
}) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.stdout), &rep); err != nil || r.stderr != "" {
		t.Fatalf("not one JSON object and nothing else: %v\nstdout: %s\nstderr: %s", err, r.stdout, r.stderr)
	}
	return rep
}

// The done line: twenty inputs through a server that counts, by a clock
// that only the run's own waits move, with no request refused and no
// wait the server had to ask for; and the report lists each.
func TestTwentyInputsArePacedAndNoneIsRefused(t *testing.T) {
	for _, jobs := range []string{"1", "4"} {
		tree, names := documents(20)
		dir := files(t, tree)
		s := serveLimited(t, 5, 6*time.Second, 40)
		r := s.run(dir, append(append([]string{"render"}, names...), "-d", "out", "--jobs", jobs, "--json")...)
		rep := rows(t, r)
		if r.code != exitOK || rep.Exit != 0 || len(rep.Inputs) != 20 || len(rep.Outputs) != 20 {
			t.Fatalf("jobs %s: exit %d, %d rows, %d outputs:\n%s", jobs, r.code, len(rep.Inputs), len(rep.Outputs), r.stdout)
		}
		for i, row := range rep.Inputs {
			want := fmt.Sprintf("out/d%02d.pdf", i+1)
			if row.Input != names[i] || row.Result != "made" || row.Exit != 0 || filepath.ToSlash(row.Output) != want || row.Error != nil ||
				rep.Outputs[i].Input != names[i] || filepath.ToSlash(rep.Outputs[i].Path) != want {
				t.Errorf("jobs %s: row %d: %+v, output %+v", jobs, i, row, rep.Outputs[i])
			}
			if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
				t.Errorf("jobs %s: %v", jobs, err)
			}
		}
		if s.refused != 0 {
			t.Errorf("jobs %s: %d requests were refused for coming too fast", jobs, s.refused)
		}
		// One validate to learn the limits, and a render each.
		if len(s.paths) != 21 || s.paths[0] != "/v1/validate" {
			t.Errorf("jobs %s: %d requests, the first to %s", jobs, len(s.paths), s.paths[0])
		}
		// Five go at once and the other sixteen wait six seconds each:
		// no faster than the limit, and no slower than it asks.
		var waited time.Duration
		for _, d := range s.slept {
			waited += d
		}
		if waited != 16*6*time.Second {
			t.Errorf("jobs %s: waited %s in %d waits, want %s", jobs, waited, len(s.slept), 16*6*time.Second)
		}
		if rep.Limits["day"].Left != 20 {
			t.Errorf("jobs %s: the day's count at the end: %+v", jobs, rep.Limits)
		}
	}
}

// Without --json: each path a line of stdout, the pace said once, and
// what is left of the day.
func TestSeveralInputsPrintEachPathAndSayThePace(t *testing.T) {
	tree, names := documents(7)
	tree["inv/template.html"] = "<p>"
	dir := files(t, tree)
	s := serveLimited(t, 5, 6*time.Second, 40)
	r := s.run(dir, append([]string{"render", "inv/"}, names...)...)
	want := "inv.pdf\nd01.pdf\nd02.pdf\nd03.pdf\nd04.pdf\nd05.pdf\nd06.pdf\nd07.pdf\n"
	said := "platen render: keeping to the server's pace: the next document is asked for in 6 s, and so on\n" +
		"32 of the day's documents are left\n"
	if r.code != exitOK || r.stdout != want || r.stderr != said {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s\nwant:\n%s", r.code, r.stdout, r.stderr, said)
	}
	if s.refused != 0 {
		t.Errorf("%d requests were refused", s.refused)
	}
}

// One input's failure is its own: the rest are made, the exit is the
// worst, and each warning says whose it is.
func TestAFailureOfOneInputDoesNotStopTheRest(t *testing.T) {
	dir := files(t, map[string]string{
		"a.html": "<p>a</p>", "b.html": "<p>{% if x %}</p>", "c.html": "<h1>{{ invoice.numbr }}</h1><img src=\"logo.png\">", "c.json": "{}", "d.html": "<p>d</p>", "logo.png": "L",
	})
	s := serveLimited(t, 10, time.Second, 40)
	s.fails = map[string]string{"{% if x %}": "template_invalid", "invoice.numbr": "render_warnings"}
	r := s.run(dir, "render", "a.html", "b.html", "c.html", "missing.html", "d.html", "-d", "out", "--data", "c.json", "--json")
	rep := rows(t, r)
	var got []string
	for _, row := range rep.Inputs {
		got = append(got, fmt.Sprintf("%s %s %d", row.Input, row.Result, row.Exit))
	}
	want := "a.html made 0, b.html failed 3, c.html made 4, missing.html failed 2, d.html made 0"
	if strings.Join(got, ", ") != want || r.code != exitcode.MalformedInput.Int() {
		t.Errorf("exit %d, rows: %s\nwant: %s", r.code, strings.Join(got, ", "), want)
	}
	if rep.Error == nil || rep.Error.Code != "template_invalid" || rep.Inputs[1].Error == nil || rep.Inputs[1].Error.Code != "template_invalid" {
		t.Errorf("the run's error: %+v", rep.Error)
	}
	if len(rep.Warnings) != 2 || rep.Warnings[0].Input != "c.html" || len(rep.Inputs[2].Warnings) != 2 || rep.Inputs[2].Warnings[0].File != "c.html" {
		t.Errorf("warnings: %+v, the row's %+v", rep.Warnings, rep.Inputs[2].Warnings)
	}
	if got := listing(t, filepath.Join(dir, "out")); got != "a.pdf c.pdf d.pdf" {
		t.Errorf("written: %s", got)
	}

	// As text: each failure's own lines, and a warning with no place says
	// whose it is.
	s = serveLimited(t, 10, time.Second, 40)
	s.fails = map[string]string{"{% if x %}": "template_invalid", "invoice.numbr": "render_warnings"}
	r = s.run(dir, "render", "a.html", "b.html", "c.html", "missing.html", "d.html", "-d", "out2", "--data", "c.json")
	for _, part := range []string{
		"hint: c.html: logo.png is beside c.html and was not sent; add `--file logo.png`\n",
		"warning field_missing c.html:1:16: ",
		"warning resource_not_found logo.png in c.html: ",
		"platen render: The template is not valid Liquid: if is never closed: endif is missing (template_invalid)\nat b.html:2:10\n",
		"platen render: The input could not be read: missing.html: no such file or directory (unreadable_input)\n",
	} {
		if !strings.Contains(r.stderr, part) {
			t.Errorf("stderr lacks %q:\n%s", part, r.stderr)
		}
	}
	if r.stdout != filepath.Join("out2", "a.pdf")+"\n"+filepath.Join("out2", "c.pdf")+"\n"+filepath.Join("out2", "d.pdf")+"\n" {
		t.Errorf("stdout:\n%s", r.stdout)
	}
}

// --fail-fast stops at the first failure, and a failure every later input
// would meet stops the run without it: the rest are not asked for.
func TestTheRunStopsWhereTheRestWouldFailToo(t *testing.T) {
	dir := files(t, map[string]string{"a.html": "<p>a</p>", "b.html": "<p>{% if x %}</p>", "c.html": "<p>c</p>", "d.html": "<p>d</p>"})
	s := serveLimited(t, 10, time.Second, 40)
	s.fails = map[string]string{"{% if x %}": "template_invalid"}
	r := s.run(dir, "render", "a.html", "b.html", "c.html", "d.html", "--fail-fast", "--json")
	rep := rows(t, r)
	if r.code != exitcode.MalformedInput.Int() || rep.Inputs[0].Result != "made" || rep.Inputs[1].Result != "failed" ||
		rep.Inputs[2].Result != "not_asked" || rep.Inputs[3].Result != "not_asked" || rep.Inputs[3].Exit != 3 ||
		rep.Inputs[2].Error.Code != "not_asked" || rep.Inputs[2].Error.Detail != "--fail-fast stopped the run at b.html" {
		t.Errorf("exit %d: %s", r.code, r.stdout)
	}
	if len(s.paths) != 3 {
		t.Errorf("asked %v", s.paths)
	}

	// The key refused: no later input is asked for.
	for _, jobs := range []string{"1", "3"} {
		srv := serveRecordings(t, "validate_clean", "unauthorized")
		r = in(srv, dir).run(table, "render", "a.html", "c.html", "d.html", "--jobs", jobs, "--no-retry")
		// With three at once, each may be on its way before the first is
		// refused; one at a time, the two after it are never asked for.
		if r.code != exitcode.Auth.Int() || r.stdout != "" || !strings.Contains(r.stderr, "platen render: The key was refused: a.html: ") ||
			jobs == "1" && !strings.Contains(r.stderr, "platen render: 2 inputs not asked for (c.html d.html): the run stopped at a.html: The key was refused (not_asked)\n"+
				"run it again once that is fixed: --changed skips each document already made\n") {
			t.Errorf("jobs %s: exit %d\n%s", jobs, r.code, r.stderr)
		}
		if jobs == "1" && len(srv.sent) != 2 {
			t.Errorf("asked %d times", len(srv.sent))
		}
	}
}

// With fewer of the day's documents left than inputs, the run says so
// before the first and makes none; with --partial it makes the first
// ones, and the last are not asked for.
func TestFewerDocumentsLeftThanInputs(t *testing.T) {
	tree, names := documents(5)
	dir := files(t, tree)
	s := serveLimited(t, 10, time.Second, 3)
	r := s.run(dir, append([]string{"render", "--partial"}, names...)...)
	want := "3 of the day's documents are left, and the run would make 5 (too_few_left)\n" +
		"try again in 7 h 59 min\n" +
		"run it again then with --changed, which skips each document already made\n"
	if r.code != exitcode.Limit.Int() || r.stdout != "d01.pdf\nd02.pdf\nd03.pdf\n" ||
		!strings.Contains(r.stderr, "platen render: 2 inputs not asked for (d04.html d05.html): "+want) {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	if s.refused != 0 || len(s.paths) != 4 {
		t.Errorf("%d refused, asked %v", s.refused, s.paths)
	}

	s = serveLimited(t, 10, time.Second, 3)
	dir = files(t, tree)
	r = s.run(dir, append([]string{"render", "--json"}, names...)...)
	rep := rows(t, r)
	if r.code != exitcode.Limit.Int() || len(rep.Outputs) != 0 || rep.Error == nil || rep.Error.Code != "too_few_left" ||
		!strings.HasSuffix(rep.Error.Detail, "the run would make 5, so none was made") || rep.Inputs[0].Result != "not_asked" ||
		rep.Inputs[4].Error.Hint != "run it again then, or with fewer inputs; --partial makes the first 3 now" {
		t.Errorf("exit %d: %s", r.code, r.stdout)
	}
	if got := listing(t, dir); strings.Contains(got, ".pdf") || len(s.paths) != 1 {
		t.Errorf("with no --partial: on disk %s, asked %v", got, s.paths)
	}
}

// --changed passes by an input whose document is newer than every file
// it is made from: the directory's own, what platen.json shares, and
// what an option names.
func TestChangedMakesOnlyWhatChanged(t *testing.T) {
	dir := files(t, map[string]string{
		"a/template.html": "<p>{{ n }}</p><img src=\"logo.png\">", "a/data.json": `{"n":1}`, "a/platen.json": `{"shared": {"logo.png": "../art/logo.png"}}`,
		"b/template.html": "<p>b</p>", "c.html": "<p>c</p>", "art/logo.png": "L", "print.css": "p { color: red }",
	})
	old := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	touch := func(name string, at time.Time) {
		t.Helper()
		if err := os.Chtimes(filepath.Join(dir, filepath.FromSlash(name)), at, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range strings.Fields(listing(t, dir)) {
		touch(name, old)
	}
	render := func() (result, []string) {
		s := serveLimited(t, 10, time.Second, 40)
		r := s.run(dir, "render", "a", "b", "c.html", "-d", "out", "--changed", "--css", "print.css", "--json")
		var made []string
		for _, row := range rows(t, r).Inputs {
			if row.Result == "made" {
				made = append(made, row.Input)
			} else if row.Result != "unchanged" || row.Output == "" || row.Exit != 0 {
				t.Errorf("row %+v", row)
			}
		}
		if len(made) == 0 && len(s.paths) != 0 {
			t.Errorf("nothing to make, and the server was asked: %v", s.paths)
		}
		return r, made
	}
	if _, made := render(); strings.Join(made, " ") != "a b c.html" {
		t.Errorf("the first run made %v", made)
	}
	if r, made := render(); len(made) != 0 || r.code != exitOK {
		t.Errorf("with nothing changed, exit %d and made %v", r.code, made)
	}
	later := time.Now().Add(time.Hour)
	for change, want := range map[string]string{
		"a/data.json":     "a",
		"art/logo.png":    "a",
		"b/template.html": "b",
		"c.html":          "c.html",
		"print.css":       "a b c.html",
	} {
		touch(change, later)
		_, made := render()
		if strings.Join(made, " ") != want {
			t.Errorf("after %s changed, made %v, want %s", change, made, want)
		}
		touch(change, old)
		for _, doc := range []string{"out/a.pdf", "out/b.pdf", "out/c.pdf"} {
			touch(doc, later.Add(-time.Minute))
		}
	}

	// As text, what was passed by is a note.
	s := serveLimited(t, 10, time.Second, 40)
	r := s.run(dir, "render", "a", "b", "c.html", "-d", "out", "--changed", "--css", "print.css")
	if r.code != exitOK || r.stdout != "" || r.stderr != "note: 3 inputs unchanged since their documents were written, and not asked for: a b c.html\n" {
		t.Errorf("%+v", r)
	}

	// Data changed for the call is in no file: every document is made.
	s = serveLimited(t, 10, time.Second, 40)
	r = s.run(dir, "render", "a", "b", "c.html", "-d", "out", "--changed", "--css", "print.css", "--set", "n=2", "--json")
	var made []string
	for _, row := range rows(t, r).Inputs {
		if row.Result == "made" {
			made = append(made, row.Input)
		}
	}
	if strings.Join(made, " ") != "a b c.html" {
		t.Errorf("with --set, made %v", made)
	}
}

// statements is a template and a directory of data files for it, with
// what a directory of them also holds that is not a customer's data.
func statements() map[string]string {
	return map[string]string{
		"statement/template.html": "<p>{{ name }}</p>", "statement/data.json": `{"name":"Sample"}`,
		"customers/acme.json": `{"name":"Acme"}`, "customers/globex.json": `{"name":"Globex"}`,
		"customers/notes.txt": "not data", "customers/.draft.json": `{"name":"Hidden"}`,
		"customers/old/initech.json": `{"name":"Initech"}`,
	}
}

// The done line of t72: one template drawn over each data file of a
// directory, a document each named after its data file, each request
// with its own data, paced as any run of several is.
func TestOneTemplateOverEachDataFileOfADirectory(t *testing.T) {
	dir := files(t, statements())
	s := serveLimited(t, 10, time.Second, 40)
	r := s.run(dir, "render", "statement/", "--data", "customers/", "-d", "out", "--json")
	rep := rows(t, r)
	var got []string
	for _, row := range rep.Inputs {
		got = append(got, filepath.ToSlash(row.Input)+" "+row.Result+" "+filepath.ToSlash(row.Output))
	}
	want := "customers/acme.json made out/acme.pdf, customers/globex.json made out/globex.pdf"
	if r.code != exitOK || strings.Join(got, ", ") != want || len(rep.Outputs) != 2 || filepath.ToSlash(rep.Outputs[1].Input) != "customers/globex.json" {
		t.Fatalf("exit %d, rows %s\nwant %s\n%s", r.code, strings.Join(got, ", "), want, r.stdout)
	}
	if got := listing(t, filepath.Join(dir, "out")); got != "acme.pdf globex.pdf" {
		t.Errorf("written: %s", got)
	}
	// One validate to learn the limits, then a render for each data file,
	// each with its own data and never the directory's sample.
	if strings.Join(s.paths, " ") != "/v1/validate /v1/render /v1/render" || len(s.rendered) != 2 ||
		!strings.Contains(s.rendered[0], "Acme") || !strings.Contains(s.rendered[1], "Globex") ||
		strings.Contains(strings.Join(s.rendered, ""), "Sample") {
		t.Errorf("asked %v with %q", s.paths, s.rendered)
	}

	// As text: each path, and a warning placed in the template says whose
	// data it is of.
	s = serveLimited(t, 10, time.Second, 40)
	s.fails = map[string]string{"Globex": "render_warnings"}
	r = s.run(dir, "render", "statement", "--data", "customers", "-d", "out2")
	if r.code != exitcode.Warnings.Int() || r.stdout != filepath.Join("out2", "acme.pdf")+"\n"+filepath.Join("out2", "globex.pdf")+"\n" ||
		!strings.Contains(r.stderr, "warning field_missing statement/template.html:1:16 in "+filepath.Join("customers", "globex.json")+": ") ||
		!strings.Contains(r.stderr, "warning resource_not_found logo.png in "+filepath.Join("customers", "globex.json")+": ") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}

	// A data file that is no JSON object fails its own row, and the rest
	// are made.
	tree := statements()
	tree["customers/broken.json"] = "[1, 2]"
	dir = files(t, tree)
	s = serveLimited(t, 10, time.Second, 40)
	r = s.run(dir, "render", "statement", "--data", "customers", "--json")
	rep = rows(t, r)
	got = got[:0]
	for _, row := range rep.Inputs {
		got = append(got, fmt.Sprintf("%s %s %d", filepath.ToSlash(row.Input), row.Result, row.Exit))
	}
	want = "customers/acme.json made 0, customers/broken.json failed 3, customers/globex.json made 0"
	if strings.Join(got, ", ") != want || r.code != exitcode.MalformedInput.Int() || len(s.rendered) != 2 {
		t.Errorf("exit %d, rows %s\nwant %s", r.code, strings.Join(got, ", "), want)
	}
	if got := strings.Fields(listing(t, dir)); !slices.Contains(got, "acme.pdf") || !slices.Contains(got, "globex.pdf") || slices.Contains(got, "broken.pdf") {
		t.Errorf("on disk: %s", got)
	}
}

// What --data DIR cannot be asked with is said before anything is sent.
func TestADataDirectoryIsRefusedWhereItCannotGo(t *testing.T) {
	tree := statements()
	tree["other.html"] = "<p>{{ name }}</p>"
	tree["empty/notes.txt"] = "no data here"
	dir := files(t, tree)
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"render", "statement", "other.html", "--data", "customers"},
			"--data customers draws one INPUT once for each .json file in it, and 2 were given: statement other.html"},
		{[]string{"render", "statement", "--data", "customers", "-o", "a.pdf"},
			"-o names the file of one document, and --data customers makes one for each .json file in it: write them into a directory with -d DIR"},
		{[]string{"render", "-", "--data", "customers"},
			"stdin can be read once, and --data customers draws INPUT once for each .json file in it: give the template by its name"},
		{[]string{"render", "statement", "--data", "empty"},
			"--data empty has no .json file in it to draw statement with"},
		{[]string{"render", "statement", "--data", "customers", "--css", "-"},
			"stdin can be read once, and 2 documents would each read it"},
		{[]string{"validate", "statement", "other.html", "--data", "customers"},
			"--data customers draws one INPUT once for each .json file in it, and 2 were given: statement other.html"},
		{[]string{"pack", "statement", "--data", "customers"},
			"--data customers is a directory: give one data file; `platen render` and `platen validate` take a directory of them, a document each"},
	} {
		s := serveLimited(t, 10, time.Second, 40)
		r := s.run(dir, c.args...)
		if r.code != exitcode.Usage.Int() || !strings.Contains(r.stderr, c.says) || len(s.paths) != 0 {
			t.Errorf("%v: exit %d, asked %v\nstderr: %s\nwant: %s", c.args, r.code, s.paths, r.stderr, c.says)
		}
	}
}

// --changed over a data directory: a document is made again when its own
// data file changed, or the template did, and not for another's data.
func TestChangedOverADataDirectory(t *testing.T) {
	dir := files(t, statements())
	old := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	touch := func(name string, at time.Time) {
		t.Helper()
		if err := os.Chtimes(filepath.Join(dir, filepath.FromSlash(name)), at, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range strings.Fields(listing(t, dir)) {
		touch(name, old)
	}
	render := func() []string {
		s := serveLimited(t, 10, time.Second, 40)
		r := s.run(dir, "render", "statement", "--data", "customers", "-d", "out", "--changed", "--json")
		var made []string
		for _, row := range rows(t, r).Inputs {
			if row.Result == "made" {
				made = append(made, filepath.ToSlash(row.Input))
			}
		}
		return made
	}
	if made := render(); strings.Join(made, " ") != "customers/acme.json customers/globex.json" {
		t.Fatalf("the first run made %v", made)
	}
	if made := render(); len(made) != 0 {
		t.Errorf("with nothing changed, made %v", made)
	}
	later := time.Now().Add(time.Hour)
	for change, want := range map[string]string{
		"customers/acme.json":     "customers/acme.json",
		"customers/notes.txt":     "",
		"statement/template.html": "customers/acme.json customers/globex.json",
	} {
		touch(change, later)
		if made := render(); strings.Join(made, " ") != want {
			t.Errorf("after %s changed, made %v, want %q", change, made, want)
		}
		touch(change, old)
		for _, doc := range []string{"out/acme.pdf", "out/globex.pdf"} {
			touch(doc, later.Add(-time.Minute))
		}
	}
}

// The done line of t74: validate of several inputs says each one's
// verdict, a line each, paced as render's run is, and spends none of the
// day: no validation first to count it, and no render.
func TestValidateOfSeveralInputsSaysEachVerdict(t *testing.T) {
	tree, names := documents(7)
	dir := files(t, tree)
	s := serveLimited(t, 5, 6*time.Second, 40)
	r := s.run(dir, append([]string{"validate"}, names...)...)
	var want strings.Builder
	for _, name := range names {
		want.WriteString(name + ": valid, 1 page, letter (default)\n")
	}
	// The day's count is said once, after the run, though none was spent:
	// it is known before a render spends one.
	said := "platen validate: keeping to the server's pace: the next document is asked for in 6 s, and so on\n" +
		"40 of the day's documents are left\n"
	if r.code != exitOK || r.stdout != want.String() || r.stderr != said {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s\nwant:\n%s%s", r.code, r.stdout, r.stderr, want.String(), said)
	}
	if s.refused != 0 || len(s.validated) != 7 || len(s.rendered) != 0 || s.day != 40 {
		t.Errorf("%d refused, %d validated, %d rendered, %d of the day left", s.refused, len(s.validated), len(s.rendered), s.day)
	}

	// --json: a row each, with its pages and sheet, and no file.
	s = serveLimited(t, 10, time.Second, 40)
	r = s.run(dir, "validate", "d01.html", "d02.html", "--json")
	var rep struct {
		Exit   int `json:"exit"`
		Inputs []struct {
			Input, Result, Output string
			Exit                  int
			Pages                 int
			Sheet                 *struct{ Name string }
		} `json:"inputs"`
		Outputs []json.RawMessage `json:"outputs"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &rep); err != nil || r.stderr != "" {
		t.Fatalf("%v\n%s\n%s", err, r.stdout, r.stderr)
	}
	if rep.Exit != 0 || len(rep.Inputs) != 2 || len(rep.Outputs) != 0 {
		t.Fatalf("%s", r.stdout)
	}
	for _, row := range rep.Inputs {
		if row.Result != "valid" || row.Exit != 0 || row.Output != "" || row.Pages != 1 || row.Sheet == nil || row.Sheet.Name != "letter" {
			t.Errorf("row %+v", row)
		}
	}
}

// One input's verdict is its own: a template that is not valid is its
// row's failure, said on stderr as validate of one says it, and the rest
// are checked; the exit is the worst.
func TestValidateOfSeveralSaysWhichIsNotValid(t *testing.T) {
	dir := files(t, map[string]string{"a.html": "<p>a</p>", "b.html": "<p>{% if x %}</p>", "c.html": "<h1>{{ invoice.numbr }}</h1>"})
	s := serveLimited(t, 10, time.Second, 40)
	s.fails = map[string]string{"{% if x %}": "validate_invalid", "invoice.numbr": "validate_warnings"}
	r := s.run(dir, "validate", "a.html", "b.html", "c.html", "missing.html")
	wantOut := "a.html: valid, 1 page, letter (default)\n" +
		"b.html: not valid (template_invalid)\n" +
		"c.html: valid, 1 page, letter (default), 2 warnings\n" +
		"missing.html: not checked (unreadable_input)\n"
	if r.code != exitcode.MalformedInput.Int() || r.stdout != wantOut {
		t.Errorf("exit %d\nstdout:\n%s\nwant:\n%s", r.code, r.stdout, wantOut)
	}
	for _, part := range []string{
		"warning field_missing c.html:1:16: ",
		"warning resource_not_found logo.png in c.html: ",
		"platen validate: The template is not valid Liquid: ",
		"at b.html:2:10\n",
		"platen validate: The input could not be read: missing.html: no such file or directory (unreadable_input)\n",
	} {
		if !strings.Contains(r.stderr, part) {
			t.Errorf("stderr lacks %q:\n%s", part, r.stderr)
		}
	}
	if len(s.validated) != 3 {
		t.Errorf("validated %d", len(s.validated))
	}

	// --fail-fast stops at the first that is not valid.
	s = serveLimited(t, 10, time.Second, 40)
	s.fails = map[string]string{"{% if x %}": "validate_invalid"}
	r = s.run(dir, "validate", "a.html", "b.html", "c.html", "--fail-fast")
	if r.code != exitcode.MalformedInput.Int() || len(s.validated) != 2 ||
		!strings.Contains(r.stderr, "1 input not asked for (c.html): --fail-fast stopped the run at b.html") {
		t.Errorf("exit %d, validated %d\n%s", r.code, len(s.validated), r.stderr)
	}
}

// A month's statements checked before a document is spent: validate takes
// --data DIR as render does, each request with its own data.
func TestValidateOverEachDataFileOfADirectory(t *testing.T) {
	dir := files(t, statements())
	s := serveLimited(t, 10, time.Second, 40)
	s.fails = map[string]string{"Globex": "validate_warnings"}
	r := s.run(dir, "validate", "statement", "--data", "customers")
	acme, globex := filepath.Join("customers", "acme.json"), filepath.Join("customers", "globex.json")
	wantOut := acme + ": valid, 1 page, letter (default)\n" + globex + ": valid, 1 page, letter (default), 2 warnings\n"
	if r.code != exitcode.Warnings.Int() || r.stdout != wantOut ||
		!strings.Contains(r.stderr, "warning field_missing statement/template.html:1:16 in "+globex+": ") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	if len(s.validated) != 2 || !strings.Contains(s.validated[0], "Acme") || !strings.Contains(s.validated[1], "Globex") {
		t.Errorf("validated %q", s.validated)
	}
}

// The rows of a merge checked before the merge is spent (t137): validate
// takes --rows as merge does, the one template once for each row of a
// sheet or a JSON array, each row the request's data whole with
// --data NAME=FILE and --set over it, and each named by its row.
func TestValidateOverEachRow(t *testing.T) {
	tree := statements()
	tree["people.csv"] = "name,age\nAcme,3\nGlobex,\n"
	tree["people.json"] = `[{"name": "Acme", "age": 3}, {"name": "Globex", "age": null}]`
	tree["event.json"] = `{"title": "Expo"}`
	dir := files(t, tree)
	for _, file := range []string{"people.csv", "people.json"} {
		s := serveLimited(t, 10, time.Second, 40)
		s.fails = map[string]string{"Globex": "validate_warnings"}
		r := s.run(dir, "validate", "statement", "--rows", file, "--data", "event=event.json", "--set", "seat=A")
		wantOut := file + " row 1: valid, 1 page, letter (default)\n" + file + " row 2: valid, 1 page, letter (default), 2 warnings\n"
		if r.code != exitcode.Warnings.Int() || r.stdout != wantOut ||
			!strings.Contains(r.stderr, "warning field_missing statement/template.html:1:16 in "+file+" row 2: ") {
			t.Errorf("%s: exit %d\nstdout:\n%s\nstderr:\n%s", file, r.code, r.stdout, r.stderr)
		}
		want := []string{
			`{"name":"Acme","age":3,"event":{"title":"Expo"},"seat":"A"}`,
			`{"name":"Globex","age":null,"event":{"title":"Expo"},"seat":"A"}`,
		}
		if len(s.validated) != len(want) || len(s.rendered) != 0 || s.day != 40 {
			t.Fatalf("%s: %d validated, %d rendered, %d of the day left", file, len(s.validated), len(s.rendered), s.day)
		}
		for i, body := range s.validated {
			var sent struct {
				HTML string          `json:"html"`
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal([]byte(body), &sent); err != nil || sent.HTML != tree["statement/template.html"] || !sameJSON(t, string(sent.Data), want[i]) {
				t.Errorf("%s row %d sent %v: %s\nwant data %s", file, i+1, err, body, want[i])
			}
		}
	}

	// --json: a row each, named by its row; a row is read as merge reads
	// it, so the sheet's empty cell in a number column is null.
	s := serveLimited(t, 10, time.Second, 40)
	r := s.run(dir, "validate", "statement", "--rows", "people.csv", "--json")
	var got []string
	for _, row := range rows(t, r).Inputs {
		got = append(got, row.Input+" "+row.Result)
	}
	if r.code != exitOK || strings.Join(got, ", ") != "people.csv row 1 valid, people.csv row 2 valid" {
		t.Errorf("--json: exit %d, rows %v\n%s", r.code, got, r.stdout)
	}

	// The rows from stdin.
	s = serveLimited(t, 10, time.Second, 40)
	r = s.runIn(dir, `[{"name": "Initech"}]`, "validate", "statement", "--rows", "-")
	if r.code != exitOK || r.stdout != "stdin row 1: valid, 1 page, letter (default)\n" || len(s.validated) != 1 || !strings.Contains(s.validated[0], "Initech") {
		t.Errorf("--rows -: exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
}

// A run of several that holds one document reads a part given as stdin
// once and sends it: the request is built to plan the document and again
// to ask for it, and the second build had stdin spent, so the style sheet
// went empty and nothing said so (t140).
func TestARunOfOneSendsWhatStdinHeld(t *testing.T) {
	tree := statements()
	tree["one/acme.json"] = `{"name":"Acme"}`
	tree["one.csv"] = "name\nAcme\n"
	tree["page.html"] = "<p>page</p>"
	dir := files(t, tree)
	const css, data = "p { color: red }", `{"name":"Stdin"}`
	for _, c := range []struct {
		stdin, want string
		args        []string
	}{
		{css, `"css":"p { color: red }"`, []string{"render", "statement", "--data", "one", "--css", "-", "-d", "out"}},
		{css, `"css":"p { color: red }"`, []string{"validate", "statement", "--data", "one", "--css", "-"}},
		{css, `"css":"p { color: red }"`, []string{"validate", "statement", "--rows", "one.csv", "--css", "-"}},
		{css, `"css":"p { color: red }"`, []string{"render", "page.html", "--css", "-", "-d", "out"}},
		{css, `p { color: red }`, []string{"render", "page.html", "--css-last", "-", "-d", "out"}},
		{data, `"data":{"name":"Stdin"}`, []string{"render", "statement", "--data", "-", "-d", "out"}},
	} {
		s := serveLimited(t, 10, time.Second, 40)
		r := s.runIn(dir, c.stdin, c.args...)
		sent := s.rendered
		if c.args[0] == "validate" {
			sent = s.validated
		}
		if r.code != exitOK || len(sent) != 1 || !strings.Contains(sent[0], c.want) {
			t.Errorf("%v: exit %d, sent %q, want it with %s\nstderr: %s", c.args, r.code, sent, c.want, r.stderr)
		}
	}
}

// What validate --rows cannot be asked with, and rows that are not a list
// of objects, are said before anything is sent.
func TestValidateRowsRefusedWhereTheyCannotGo(t *testing.T) {
	tree := statements()
	tree["people.csv"] = "name\nAcme\nGlobex\n"
	tree["one.json"] = `{"name": "Acme"}`
	tree["notes.md"] = "# {{ name }}"
	dir := files(t, tree)
	for _, c := range []struct {
		args []string
		exit exitcode.Code
		says string
	}{
		{[]string{"statement", "other", "--rows", "people.csv"}, exitcode.Usage,
			"--rows people.csv draws one INPUT once for each row, and 2 were given: statement other"},
		{[]string{"statement", "--rows", "people.csv", "--data", "customers"}, exitcode.Usage,
			"--rows people.csv gives each document its data whole, and so would --data customers"},
		{[]string{"statement", "--rows", "people.csv", "--data", "x=-"}, exitcode.Usage,
			"--data NAME=- would be read for each row"},
		{[]string{"-", "--rows", "-"}, exitcode.Usage,
			"stdin can be read once, and both --rows and another part ask for it"},
		{[]string{"-", "--rows", "people.csv"}, exitcode.Usage,
			"stdin (-) is an input alone: check it by itself"},
		{[]string{"statement", "--rows", "people.csv", "--css", "-"}, exitcode.Usage,
			"stdin can be read once, and 2 documents would each read it"},
		{[]string{"statement", "--rows", "people.csv", "--draft", "look.png"}, exitcode.Usage,
			"--draft writes one picture, of one document"},
		{[]string{"notes.md", "--rows", "people.csv"}, exitcode.Usage,
			"--rows fills a template, a document a row, and notes.md is Markdown"},
		{[]string{"statement", "--rows", "one.json"}, exitcode.MalformedInput,
			"one.json holds an object, and --rows takes a list of objects"},
		{[]string{"statement", "--rows", "missing.csv"}, exitcode.File,
			"missing.csv"},
	} {
		s := serveLimited(t, 10, time.Second, 40)
		r := s.run(dir, append([]string{"validate"}, c.args...)...)
		if r.code != c.exit.Int() || !strings.Contains(r.stderr, c.says) || len(s.paths) != 0 {
			t.Errorf("%v: exit %d, asked %v\nstderr: %s\nwant exit %d and: %s", c.args, r.code, s.paths, r.stderr, c.exit.Int(), c.says)
		}
	}
}

// What validate of several cannot do is said before anything is sent.
func TestValidateOfSeveralRefusesWhatItCannotDo(t *testing.T) {
	tree, names := documents(2)
	dir := files(t, tree)
	for _, c := range []struct {
		args []string
		says string
	}{
		{append([]string{"validate", "--draft", "look.png"}, names...), "--draft writes one picture, of one document: give one INPUT, and --data one file"},
		{append([]string{"validate", "--page", "2"}, names...), "--page and --scale are for one page as a picture: add --png to check what `render --png` would make of each"},
		{append([]string{"validate", "--data", "-"}, names...), "stdin can be read once, and 2 inputs would each read it"},
		{[]string{"validate", "d01.html", "-"}, "stdin (-) is an input alone: check it by itself"},
		{append([]string{"validate", "--jobs", "5"}, names...), "--jobs is how many "},
	} {
		s := serveLimited(t, 10, time.Second, 40)
		r := s.run(dir, c.args...)
		if r.code != exitcode.Usage.Int() || !strings.Contains(r.stderr, c.says) || len(s.paths) != 0 {
			t.Errorf("%v: exit %d, asked %v\nstderr: %s\nwant: %s", c.args, r.code, s.paths, r.stderr, c.says)
		}
	}
}

// A render refused for the time a run's documents keep the renderers
// busy, a wait no RateLimit field foretold, is waited out: the run says
// so once, holds every document until then, and makes them all. Under
// --no-retry it stops there, as any limit stops a run.
func TestARunWaitsOutTheTimeItsDocumentsKeepTheRenderersBusy(t *testing.T) {
	tree, names := documents(4)
	dir := files(t, tree)
	s := serveLimited(t, 10, time.Second, 20)
	s.busyAt, s.busy = 2, 25*time.Second
	r := s.run(dir, append([]string{"render", "--jobs", "2"}, names...)...)
	said := "platen render: without an account, an address may keep the renderers busy 20 s a minute: the run waits 25 s, and goes on\n"
	if r.code != exitOK || r.stdout != "d01.pdf\nd02.pdf\nd03.pdf\nd04.pdf\n" || strings.Count(r.stderr, said) != 1 {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	if len(s.rendered) != 4 || s.refused != 0 || !slices.Contains(s.slept, 25*time.Second) {
		t.Errorf("%d made, %d refused for the pace, %d for the time drawing, slept %v", len(s.rendered), s.refused, s.busyRefused, s.slept)
	}

	s = serveLimited(t, 10, time.Second, 20)
	s.busyAt, s.busy = 2, 25*time.Second
	r = s.run(dir, append([]string{"render", "--no-retry", "--jobs", "1"}, names...)...)
	if r.code != exitcode.Limit.Int() || r.stdout != "d01.pdf\nd02.pdf\n" || strings.Contains(r.stderr, "the run waits") ||
		!strings.Contains(r.stderr, "(rate_limited)") || s.busyRefused != 1 {
		t.Errorf("--no-retry: exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
}

// Every input of a validate of several has its line on stdout, whatever
// became of it: a data file that is not JSON was never sent, so it is not
// checked; after a failure every input would meet (a key refused), the
// rest are not asked. Why is on stderr (t87).
func TestValidateOfSeveralGivesEachInputALine(t *testing.T) {
	tree := statements()
	tree["customers/broken.json"] = `{"name": `
	dir := files(t, tree)
	s := serveLimited(t, 10, time.Second, 40)
	r := s.run(dir, "validate", "statement", "--data", "customers")
	acme, broken, globex := filepath.Join("customers", "acme.json"), filepath.Join("customers", "broken.json"), filepath.Join("customers", "globex.json")
	want := acme + ": valid, 1 page, letter (default)\n" + broken + ": not checked (invalid_json)\n" + globex + ": valid, 1 page, letter (default)\n"
	if r.code != exitcode.MalformedInput.Int() || r.stdout != want || !strings.Contains(r.stderr, "(invalid_json)") {
		t.Errorf("exit %d\nstdout:\n%s\nwant:\n%s\nstderr:\n%s", r.code, r.stdout, want, r.stderr)
	}

	tree2, names := documents(3)
	w := in(serveRecordings(t, "unauthorized"), files(t, tree2))
	w.env[cred.EnvKey] = testKey
	r = w.run(table, append([]string{"validate"}, names...)...)
	want = "d01.html: not checked (unauthorized)\nd02.html: not asked\nd03.html: not asked\n"
	if r.code != exitcode.Auth.Int() || r.stdout != want {
		t.Errorf("a key refused: exit %d\nstdout:\n%s\nwant:\n%s\nstderr:\n%s", r.code, r.stdout, want, r.stderr)
	}
}
