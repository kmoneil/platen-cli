package cli

import (
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/exitcode"
)

var flawedTree = map[string]string{
	"docs/invoice.html": "<h1>Invoice {{ invoice.numbr }}</h1>\n<p>Thank you.</p>\n<img src=\"logo.png\">",
	"docs/order.json":   `{"invoice": {"number": 42}}`,
	"docs/logo.png":     "L",
}

func TestValidateSaysWhatARenderWouldBe(t *testing.T) {
	s := serveRecordings(t, "validate_clean")
	dir := files(t, invoiceTree)
	r := in(s, dir).run(table, "validate", "invoice/")
	if r.code != exitOK || r.stdout != "valid, 1 page\n" || r.stderr != "" {
		t.Errorf("%+v", r)
	}
	if len(s.sent) != 1 || s.sent[0].path != "/v1/validate" || s.sent[0].body != invoiceRequest {
		t.Errorf("sent %+v", s.sent)
	}
	if got := listing(t, dir); strings.Contains(got, ".pdf") {
		t.Errorf("validate wrote a file: %s", got)
	}

	r = in(serveRecordings(t, "validate_clean"), dir).run(table, "validate", "invoice", "--json")
	want := `{"platen":1,"command":"validate","exit":0,"outputs":[],"warnings":[],"warnings_dropped":0,"render_ms":12,` +
		`"renderer":"dff340f+f3+l7+cldr49.0.0+tz2026f+zc2159613",` +
		`"limits":{"day":{"left":12,"resets_in":28702},"minute":{"left":4,"resets_in":6}},"error":null,"valid":true,"pages":1}` + "\n"
	if r.code != exitOK || r.stdout != want || r.stderr != "" {
		t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", r.code, r.stderr, r.stdout, want)
	}
}

// The two warnings recorded live on 2026-12-06, each with its place.
func TestValidateShowsEveryWarning(t *testing.T) {
	dir := files(t, flawedTree)
	r := in(serveRecordings(t, "validate_warnings"), dir).run(table, "validate", "docs/invoice.html", "--data", "docs/order.json")
	want := "warning field_missing docs/invoice.html:1:16: the data has no invoice.numbr; nothing was printed for it\n" +
		"warning resource_not_found logo.png: logo.png is not one of the request's files, so nothing was drawn for it\n" +
		"hint: invoice.numbr; did you mean `invoice.number`?\n" +
		"hint: docs/logo.png is beside docs/invoice.html and was not sent; add `--file docs/logo.png`\n"
	if r.code != exitcode.Warnings.Int() || r.stdout != "valid, 1 page, 2 warnings\n" || r.stderr != want {
		t.Errorf("exit %d, stdout %q, stderr:\n%s\nwant:\n%s", r.code, r.stdout, r.stderr, want)
	}
	r = in(serveRecordings(t, "validate_warnings"), dir).run(table, "validate", "docs/invoice.html", "--data", "docs/order.json", "--json")
	for _, part := range []string{
		`"exit":4,`,
		`{"code":"field_missing","message":"the data has no invoice.numbr; nothing was printed for it","subject":"invoice.numbr","file":"docs/invoice.html","line":1,"column":16}`,
		`"error":null,"hints":[`,
		`"valid":true,"pages":1}`,
	} {
		if !strings.Contains(r.stdout, part) {
			t.Errorf("the object lacks %s:\n%s", part, r.stdout)
		}
	}
}

// Not valid exits as a render of the same input would, and the reason
// prints as a refusal does.
func TestValidateNotValid(t *testing.T) {
	cases := []struct {
		recording string
		argv      []string
		exit      exitcode.Code
		stdout    string
		stderr    string
		sent      string // the end of the body
	}{
		{"validate_invalid", nil, exitcode.MalformedInput,
			"not valid: The template is not valid Liquid (template_invalid)\n",
			"platen validate: The template is not valid Liquid: html, line 2, column 10: if is never closed: endif is missing (template_invalid)\n" +
				"at docs/invoice.html:2:10\n" +
				"see https://pdf.littleguy.dev/docs/errors#template_invalid\n", `}`},
		{"validate_strict", []string{"--strict"}, exitcode.StrictRefusal,
			"not valid: The document has warnings, and strict is set (strict_failed)\n",
			"warning field_missing docs/invoice.html:1:16: the data has no invoice.numbr; nothing was printed for it\n" +
				"hint: invoice.numbr; did you mean `invoice.number`?\n" +
				"platen validate: The document has warnings, and strict is set: strict is set and the document has 1 warning, so it was not made (strict_failed)\n" +
				"nothing was made and nothing counted; fix each warning, or draw it without --strict\n" +
				"see https://pdf.littleguy.dev/docs/errors#strict_failed\n", `,"strict":true}`},
		{"validate_no_page", []string{"--png", "--page", "9", "--scale", "0.5"}, exitcode.Refused,
			"not valid: The document has no such page (page_not_found)\n",
			"platen validate: The document has no such page: the document has 1 page, so there is no page 9 (page_not_found)\n" +
				"--page counts from 1; `platen validate` says how many pages the document has\n" +
				"see https://pdf.littleguy.dev/docs/errors#page_not_found\n", `,"format":"png","page":9,"scale":0.5}`},
		{"validate_too_many_pages.byhand", nil, exitcode.Refused,
			"not valid: The document has too many pages (too_many_pages)\n",
			"platen validate: The document has too many pages: the document has 31 pages, and this plan makes 25 (too_many_pages)\n" +
				"see https://pdf.littleguy.dev/docs/errors#too_many_pages\n", `}`},
	}
	for _, c := range cases {
		s := serveRecordings(t, c.recording)
		argv := append([]string{"validate", "docs/invoice.html", "--data", "docs/order.json"}, c.argv...)
		r := in(s, files(t, flawedTree)).run(table, argv...)
		if r.code != c.exit.Int() || r.stdout != c.stdout || r.stderr != c.stderr {
			t.Errorf("%s: exit %d, stdout %q, stderr:\n%s\nwant exit %d:\n%s", c.recording, r.code, r.stdout, r.stderr, c.exit.Int(), c.stderr)
		}
		if len(s.sent) != 1 || !strings.HasSuffix(s.sent[0].body, c.sent) {
			t.Errorf("%s: sent %+v", c.recording, s.sent)
		}
	}
	// As the object: valid false, the error with its file, the same exit.
	r := in(serveRecordings(t, "validate_invalid"), files(t, flawedTree)).run(table, "validate", "docs/invoice.html", "--json")
	for _, part := range []string{
		`"exit":3,`,
		`"error":{"code":"template_invalid","title":"The template is not valid Liquid",`,
		`"file":"docs/invoice.html","line":2,"column":10}`,
		`"valid":false,"pages":0}`,
	} {
		if !strings.Contains(r.stdout, part) {
			t.Errorf("the object lacks %s:\n%s", part, r.stdout)
		}
	}
}

// A body the server could not judge comes back as a problem, and is
// reported as any refusal.
func TestValidateProblems(t *testing.T) {
	cases := []struct {
		recording string
		exit      exitcode.Code
		want      string
	}{
		{"rate_limited", exitcode.Limit, "(rate_limited)\ntry again in 2 s\n"},
		{"invalid_request", exitcode.Refused, "(invalid_request)\n"},
		{"invalid_json", exitcode.MalformedInput, "(invalid_json)\n"},
		{"html_502.byhand", exitcode.Unavailable, "(bad_answer)\n"},
	}
	for _, c := range cases {
		r := in(serveRecordings(t, c.recording), files(t, flawedTree)).run(table, "validate", "docs/invoice.html", "--no-retry")
		if r.code != c.exit.Int() || r.stdout != "" || !strings.Contains(r.stderr, c.want) || !strings.HasPrefix(r.stderr, "platen validate: ") {
			t.Errorf("%s: exit %d, stdout %q, stderr:\n%s", c.recording, r.code, r.stdout, r.stderr)
		}
	}
}

func TestValidateAsksNothingWhenTheInputIsWrong(t *testing.T) {
	cases := []struct {
		tree   map[string]string
		argv   []string
		exit   exitcode.Code
		stderr string
	}{
		{map[string]string{"t/template.html": "<p>", "t/data.json": "{\n  \"a\": 1,\n}"}, []string{"t"}, exitcode.MalformedInput,
			"platen validate: The data is not valid JSON: t/data.json, line 3, column 1: invalid character '}' looking for beginning of object key string (invalid_json)\n" +
				"at t/data.json:3:1\n" +
				"nothing was sent to the server\n"},
		{map[string]string{"a.html": "<p>"}, []string{"a.html", "--page", "2"}, exitcode.Usage,
			"platen validate: --page and --scale are for one page as a picture: add --png\n" +
				"run `platen help validate` for how it is called\n"},
		{map[string]string{"a.html": "<p>"}, []string{"a.html", "-o", "a.pdf"}, exitcode.Usage,
			"platen validate: unknown option `-o`\n" +
				"run `platen help validate` for how it is called\n"},
		{map[string]string{}, nil, exitcode.Usage,
			"platen validate: needs the template to check: a template directory, a document, a request, or - for a request on stdin\n" +
				"run `platen help validate` for how it is called\n"},
	}
	for _, c := range cases {
		s := serveRecordings(t, "validate_clean")
		r := in(s, files(t, c.tree)).run(table, append([]string{"validate"}, c.argv...)...)
		if r.code != c.exit.Int() || r.stdout != "" || r.stderr != c.stderr {
			t.Errorf("validate %v: exit %d, stdout %q, stderr:\n%s\nwant exit %d:\n%s", c.argv, r.code, r.stdout, r.stderr, c.exit.Int(), c.stderr)
		}
		if len(s.sent) != 0 {
			t.Errorf("validate %v: the server was asked", c.argv)
		}
	}
	// A request on stdin needs no name: nothing is written.
	w := in(serveRecordings(t, "validate_clean"), files(t, map[string]string{}))
	w.stdin = `{"html":"<p>"}`
	if r := w.run(table, "validate", "-"); r.code != exitOK || r.stdout != "valid, 1 page\n" {
		t.Errorf("validate -: %+v", r)
	}
}

// A file named decomposed on disk (é as e and an accent, as HFS+ wrote
// it) goes by its composed name (NFC), the one a document typed in an
// editor loads, and a note says so (t35). With --json, stderr is empty.
func TestAFileNamedDecomposedGoesComposed(t *testing.T) {
	nfd, nfc := "cafe\u0301.png", "caf\u00e9.png"
	dir := files(t, map[string]string{"t/template.html": `<img src="` + nfc + `">`, "t/" + nfd: "A"})
	s := serveRecordings(t, "validate_clean")
	r := in(s, dir).run(table, "validate", "t")
	want := `note: t/` + nfd + ` goes as "caf\u00e9.png", not "cafe\u0301.png": a file's name is sent in NFC, as a document names it` + "\n"
	if r.code != exitOK || r.stdout != "valid, 1 page\n" || r.stderr != want {
		t.Errorf("exit %d, stdout %q, stderr:\n%s\nwant:\n%s", r.code, r.stdout, r.stderr, want)
	}
	if body := `{"html":"<img src=\"` + nfc + `\">","files":[{"name":"` + nfc + `","data":"QQ=="}]}`; len(s.sent) != 1 || s.sent[0].body != body {
		t.Errorf("sent %+v\nwant %s", s.sent, body)
	}
	r = in(serveRecordings(t, "validate_clean"), dir).run(table, "validate", "t", "--json")
	if r.code != exitOK || r.stderr != "" || strings.Contains(r.stdout, "note") {
		t.Errorf("--json: exit %d, stderr %q, stdout %s", r.code, r.stderr, r.stdout)
	}
	// A name already composed goes as it is, and says nothing.
	dir = files(t, map[string]string{"t/template.html": `<img src="` + nfc + `">`, "t/" + nfc: "A"})
	if r := in(serveRecordings(t, "validate_clean"), dir).run(table, "validate", "t"); r.code != exitOK || r.stderr != "" {
		t.Errorf("composed: exit %d, stderr %q", r.code, r.stderr)
	}
}
