package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/exitcode"
)

func TestCapabilitiesListsTheSections(t *testing.T) {
	s := serveRecordings(t, "capabilities")
	r := at(s).run(table, "capabilities")
	if r.code != exitOK || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimRight(r.stdout, "\n"), "\n") {
		names = append(names, strings.Fields(line)[0])
		if len(line) > 80 {
			t.Errorf("a line past 80 columns: %q", line)
		}
	}
	if got := strings.Join(names, " "); got != "renderer formats request template fonts page css never warnings errors plans" {
		t.Errorf("sections: %s", got)
	}
	for _, want := range []string{
		"  formats   2: pdf, png\n",
		"  fonts     revision, families\n",
		"  errors    18, each with code, status, title\n",
		"  plans     anonymous, free, paid\n",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the list lacks %q:\n%s", want, r.stdout)
		}
	}
	if len(s.sent) != 1 || s.sent[0].method != "GET" || s.sent[0].path != "/v1/capabilities" {
		t.Errorf("sent %+v", s.sent)
	}
}

func TestCapabilitiesPrintsASection(t *testing.T) {
	s := serveRecordings(t, "capabilities")
	for section, wants := range map[string][]string{
		"formats": {"  pdf, png\n"},
		"fonts": {
			"  revision  3\n\n  families\n    name ",
			"    Inter                 4.1      OFL-1.1  400, 500, 600, 700  400, 700  system-ui, -apple-system, BlinkMacSystemFont",
		},
		"page":     {"  default  letter\n", "    name    width_mm  height_mm\n", "    letter  215.9     279.4\n"},
		"template": {"  language        liquid\n", "\n  tags (20)\n    assign, break, capture,", "  time_zones      source tzdata 2026f, names 597, example Europe/Berlin\n"},
		"never":    {"  - JavaScript: a script in the document is not run."},
		"errors":   {"  code              status  title\n", "  strict_failed     422     The document has warnings, and strict is set\n"},
		// The plans are columns and their limits rows.
		"plans": {"                  anonymous  free ", "  per_day         20         none ", "  price_usd       0          0 "},
		"css":   {"  sections\n    pass  name ", "\n  kinds\n    kind        verified ", "    keyword     inherit, initial, revert, revert-layer, unset"},
	} {
		r := at(s).run(table, "capabilities", section)
		if r.code != exitOK || r.stderr != "" {
			t.Errorf("%s: %+v", section, r)
		}
		for _, want := range wants {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("%s lacks %q:\n%s", section, want, r.stdout)
			}
		}
	}
	// A wrapped list keeps to the width.
	r := at(s).run(table, "capabilities", "template")
	for _, line := range strings.Split(r.stdout, "\n") {
		if strings.HasPrefix(line, "    ") && len(line) > width {
			t.Errorf("a wrapped line of %d columns: %q", len(line), line)
		}
	}
	// Several sections, each under its name.
	r = at(s).run(table, "capabilities", "formats", "request")
	if !strings.HasPrefix(r.stdout, "formats\n  pdf, png\n\nrequest\n  html, css, data,") {
		t.Errorf("two sections:\n%s", r.stdout)
	}
	// css --open is each kind's own list, in full.
	r = at(s).run(table, "capabilities", "css", "--open")
	if r.code != exitOK || !strings.HasPrefix(r.stdout, "  keyword: none\n  at-rule (") || !strings.Contains(r.stdout, "@custom-selector,") || strings.Contains(r.stdout, "sections") {
		t.Errorf("css --open:\n%s", r.stdout)
	}
}

func TestCapabilitiesJSONIsTheAnswerAsItCame(t *testing.T) {
	answer := apitest.Load(t, "capabilities").Body
	for _, argv := range [][]string{{"capabilities", "--json"}, {"capabilities", "fonts", "--json"}} {
		r := at(serveRecordings(t, "capabilities")).run(table, argv...)
		var obj struct {
			Capabilities json.RawMessage `json:"capabilities"`
		}
		if err := json.Unmarshal([]byte(r.stdout), &obj); err != nil {
			t.Fatalf("%v: %v", argv, err)
		}
		var want bytes.Buffer
		if err := json.Compact(&want, answer); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(obj.Capabilities, want.Bytes()) {
			t.Errorf("%v: capabilities is not the server's answer:\n%.200s", argv, obj.Capabilities)
		}
	}
}

func TestCapabilitiesNoSuchSection(t *testing.T) {
	s := serveRecordings(t, "capabilities")
	r := at(s).run(table, "capabilities", "font")
	want := "platen capabilities: the server's capabilities have no section `font`; did you mean `fonts`?\n" +
		"the sections are renderer, formats, request, template, fonts, page, css, never, warnings, errors, plans\n"
	if r.code != exitUsage || r.stdout != "" || r.stderr != want {
		t.Errorf("exit %d, stderr:\n%s", r.code, r.stderr)
	}
	for _, argv := range [][]string{{"--open"}, {"fonts", "--open"}, {"css", "fonts", "--open"}} {
		r := at(s).run(table, append([]string{"capabilities"}, argv...)...)
		if r.code != exitUsage || !strings.Contains(r.stderr, "--open goes with the section css") {
			t.Errorf("%v: %+v", argv, r)
		}
	}
}

func TestCapabilitiesAreKeptForAsLongAsTheServerSays(t *testing.T) {
	s := serveRecordings(t, "capabilities")
	w := at(s)
	w.cache = t.TempDir()
	first := w.run(table, "capabilities", "fonts")
	w.now = time.Date(2026, 12, 6, 9, 59, 59, 0, time.UTC)
	if again := w.run(table, "capabilities", "fonts"); again.stdout != first.stdout || len(s.sent) != 1 {
		t.Errorf("the copy was not used: %d asked", len(s.sent))
	}
	if w.run(table, "capabilities", "--fresh"); len(s.sent) != 2 {
		t.Errorf("--fresh did not ask")
	}
	w.now = time.Date(2026, 12, 6, 11, 0, 0, 0, time.UTC)
	if w.run(table, "capabilities"); len(s.sent) != 3 {
		t.Errorf("a copy past its hour was used")
	}
	// With no cache directory it works, and asks each time.
	w2 := at(s)
	w2.run(table, "capabilities")
	w2.run(table, "capabilities")
	if len(s.sent) != 5 {
		t.Errorf("with no cache: %d asked, want 5", len(s.sent))
	}
}

// The text is laid out from the answer's shapes, so a section the server
// adds prints with no new platen.
func TestCapabilitiesPrintsWhatItHasNeverSeen(t *testing.T) {
	rec := apitest.Load(t, "capabilities")
	rec.Body = []byte(`{"renderer":"r1","merge":{"max_documents":20,"inputs":["pdf","png"],"modes":[{"name":"append","pages":true},{"name":"overlay","pages":false}],"quota":{"anonymous":{"per_day":1},"paid":{"per_day":50,"burst":2}}},"empty":[],"flag":true,"nothing":null}`)
	w := &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}}
	r := w.run(table, "capabilities")
	want := "  renderer  r1\n  merge     max_documents, inputs, modes, quota\n  empty     0: \n  flag      true\n  nothing   none\n"
	if r.code != exitOK || r.stdout != want {
		t.Errorf("the list:\n%s\nwant:\n%s", r.stdout, want)
	}
	r = w.run(table, "capabilities", "merge")
	want = "  max_documents  20\n" +
		"\n  inputs (2)\n    pdf, png\n" +
		"\n  modes\n    name     pages\n    append   true\n    overlay  false\n" +
		"\n  quota\n             anonymous  paid\n    per_day  1          50\n    burst               2\n"
	if r.stdout != want {
		t.Errorf("merge:\n%s\nwant:\n%s", r.stdout, want)
	}
	// An answer that is no object is not the server's.
	rec.Body = []byte(`{"renderer":`)
	w = &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}}
	if r := w.run(table, "capabilities", "--no-retry"); r.code != exitcode.Unavailable.Int() || !strings.Contains(r.stderr, "(bad_answer)") {
		t.Errorf("a broken answer: %+v", r)
	}
}
