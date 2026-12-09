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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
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

	mu      sync.Mutex
	now     time.Time
	tokens  int
	next    time.Time // when one more token comes, while below burst
	day     int
	refused int
	paths   []string
	slept   []time.Duration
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
			header()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(verdict.Body)
			return
		}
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
	var out, errb bytes.Buffer
	code := run(context.Background(), argv, Env{
		Stdin:     strings.NewReader(""),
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
		"try again in 28702 s\n" +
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
}
