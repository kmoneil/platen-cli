package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

var flawedTree = map[string]string{
	"docs/invoice.html": "<h1>Invoice {{ invoice.numbr }}</h1>\n<p>Thank you.</p>\n<img src=\"logo.png\">",
	"docs/order.json":   `{"invoice": {"number": 42}}`,
	"docs/logo.png":     "L",
}

// threePages and sevenPages are the page lines of validate_draft_all's
// three pages and validate_too_many_pages' seven: a page of each <p>, the
// last fuller since nothing breaks after it.
const (
	threePages = "page 1 (3% full): begins p\npage 2 (3% full): begins p\npage 3 (5% full): begins p\n"
	sevenPages = "page 1 (3% full): begins p\npage 2 (3% full): begins p\npage 3 (3% full): begins p\n" +
		"page 4 (3% full): begins p\npage 5 (3% full): begins p\npage 6 (3% full): begins p\npage 7 (5% full): begins p\n"
)

func TestValidateSaysWhatARenderWouldBe(t *testing.T) {
	s := serveRecordings(t, "validate_clean")
	dir := files(t, invoiceTree)
	r := in(s, dir).run(table, "validate", "invoice/")
	if r.code != exitOK || r.stdout != "valid, 1 page, letter (default)\n" || r.stderr != left {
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
		`"renderer":"` + apitest.Load(t, "validate_clean").Renderer() + `",` +
		`"limits":{"day":{"left":12,"resets_in":28702},"minute":{"left":4,"resets_in":6}},"error":null,"valid":true,"pages":1,"bytes":6602,"sha256":"27d32c772d53816805fbcbb13448918c1fcbe10b449a2764cc137e5b923d26ed",` +
		`"sheet":{"name":"letter","landscape":false,"width_mm":215.9,"height_mm":279.4,"default":true},` +
		`"page_map":[{"page":1,"starts":"h1","continues":null,"filled_percent":7,"blank":false}],` +
		`"report":` + recordedReport(t, "validate_clean") + `}` + "\n"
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
		"hint: docs/logo.png is beside docs/invoice.html and was not sent; add `--file docs/logo.png`\n" + left
	if r.code != exitcode.Warnings.Int() || r.stdout != "valid, 1 page, letter (default), 2 warnings\n" || r.stderr != want {
		t.Errorf("exit %d, stdout %q, stderr:\n%s\nwant:\n%s", r.code, r.stdout, r.stderr, want)
	}
	r = in(serveRecordings(t, "validate_warnings"), dir).run(table, "validate", "docs/invoice.html", "--data", "docs/order.json", "--json")
	for _, part := range []string{
		`"exit":4,`,
		`{"code":"field_missing","message":"the data has no invoice.numbr; nothing was printed for it","subject":"invoice.numbr","file":"docs/invoice.html","line":1,"column":16}`,
		`"error":null,"hints":[`,
		`"valid":true,"pages":1,"bytes":12921,"sha256":"e055d32daea479113f0bf269dae46396279bf9d887a7458d2d1b4deba6b7386c","sheet":{"name":"letter","landscape":false,"width_mm":215.9,"height_mm":279.4,"default":true},"page_map":[`,
	} {
		if !strings.Contains(r.stdout, part) {
			t.Errorf("the object lacks %s:\n%s", part, r.stdout)
		}
	}
}

// A value from the data that is more than a CSS value is refused at its
// place (recorded live on 2026-12-10), and the hint says when raw is
// what was meant; the font_not_found of the printed liquid-refused comes
// with it.
func TestValidateSaysWhenCSSFromTheDataWantsRaw(t *testing.T) {
	dir := files(t, map[string]string{
		"style/template.html": "<style>p { color: {{ c }} }</style>\n<p style=\"font-family: {{ font }}\">x</p>",
		"style/data.json":     `{"c": "red } body { display: none", "font": "\"Inter\", sans-serif"}`,
	})
	r := in(serveRecordings(t, "validate_css_refused"), dir).run(table, "validate", "style")
	for _, want := range []string{
		"warning css_refused style/template.html:1:22: red } body { display: none is printed in CSS outside a string",
		"warning css_refused style/template.html:2:27: \"Inter\", sans-serif is printed in CSS outside a string",
		"warning font_not_found liquid-refused: ",
		"\nhint: " + cssRefusedHint + "\n",
	} {
		if r.code != exitcode.Warnings.Int() || !strings.Contains(r.stderr, want) {
			t.Errorf("exit %d, stderr lacks %q:\n%s", r.code, want, r.stderr)
		}
	}
	if n := strings.Count(r.stderr, "hint: "); n != 1 {
		t.Errorf("%d hints, want the one said once:\n%s", n, r.stderr)
	}
}

// Not valid exits as a render of the same input would, and the reason
// prints as a refusal does, with the request it came in: an agent read a
// verdict with none, and a status of 0, as the CLI refusing on its own
// before the server was asked (t103).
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
			"not valid (template_invalid)\n",
			"platen validate: The template is not valid Liquid: if is never closed: endif is missing (template_invalid)\n" +
				"at docs/invoice.html:2:10\n" +
				"see https://pdf.littleguy.dev/docs/errors#template_invalid\n" +
				"request recorded0request\n", `}`},
		{"validate_strict", []string{"--strict"}, exitcode.StrictRefusal,
			"not valid (strict_failed)\n",
			"warning field_missing docs/invoice.html:1:16: the data has no invoice.numbr; nothing was printed for it\n" +
				"hint: invoice.numbr; did you mean `invoice.number`?\n" +
				"platen validate: The document has warnings, and strict is set: strict is set and the document has 1 warning, so it was not made (strict_failed)\n" +
				"nothing was made and nothing counted; fix each warning, or draw it without --strict\n" +
				"see https://pdf.littleguy.dev/docs/errors#strict_failed\n" +
				"request recorded0request\n", `,"strict":true}`},
		{"validate_no_page", []string{"--png", "--page", "9", "--scale", "0.5"}, exitcode.Refused,
			"not valid (page_not_found)\n",
			"platen validate: The document has no such page: the document has 1 page, so there is no page 9 (page_not_found)\n" +
				"--page counts from 1; `platen validate` says how many pages the document has\n" +
				"see https://pdf.littleguy.dev/docs/errors#page_not_found\n" +
				"request recorded0request\n", `,"format":"png","page":9,"scale":0.5}`},
		{"validate_too_many_pages", nil, exitcode.Refused,
			"not valid (too_many_pages)\n",
			sevenPages + "platen validate: The document has too many pages: the document has 7 pages, more than the 5 this plan draws (too_many_pages)\n" +
				"shorten the document, or make it in parts, each a file of its own (a merge is held to the plan's pages as one document is); `platen validate` says how many pages each has, and its `--draft FILE.png --page N` draws a page up to the first past the plan's, to see what did not fit; it spends none of the day\n" +
				"see https://pdf.littleguy.dev/docs/errors#too_many_pages\n" +
				"request recorded0request\n", `}`},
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
		`"status":200,"retry_after":0,"docs":"https://pdf.littleguy.dev/docs/errors#template_invalid","request_id":"recorded0request",`,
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
		{"rate_limited", exitcode.Limit, "try again in 2 s (rate_limited)\nsee "},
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
			"platen validate: --page and --scale are for one page as a picture: add --draft FILE for a look at it, or --png to check what `render --png` would make\n" +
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
	if r := w.run(table, "validate", "-"); r.code != exitOK || r.stdout != "valid, 1 page, letter (default)\n" {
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
	want := `note: t/` + nfd + ` goes as "caf\u00e9.png", not "cafe\u0301.png": a file's name is sent in NFC, as a document names it` + "\n" + left
	if r.code != exitOK || r.stdout != "valid, 1 page, letter (default)\n" || r.stderr != want {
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
	if r := in(serveRecordings(t, "validate_clean"), dir).run(table, "validate", "t"); r.code != exitOK || r.stderr != left {
		t.Errorf("composed: exit %d, stderr %q", r.code, r.stderr)
	}
}

// The sheet stands beside the pages, and a font drawn by another is a
// note: neither is a warning, and a document with both is still exit 0.
func TestValidateSaysTheSheetAndTheStandIns(t *testing.T) {
	sheet := `"sheet":{"name":"letter","landscape":false,"width_mm":215.9,"height_mm":279.4,"default":true},"stand_ins":[]`
	sheetOf := sheet + `,"fallbacks":[]`
	for _, c := range []struct{ answer, stdout, stderr, json string }{
		{
			`"sheet":{"name":"A4","landscape":true,"width_mm":297.01,"height_mm":209.89,"default":false},"stand_ins":[{"named":"Georgia","family":"Gelasio"}]`,
			"valid, 1 page, A4 landscape\n",
			"note: drawn in the server's fonts: Georgia in Gelasio\n",
			`"sha256":"27d32c772d53816805fbcbb13448918c1fcbe10b449a2764cc137e5b923d26ed","sheet":{"name":"A4","landscape":true,"width_mm":297.01,"height_mm":209.89,"default":false},"stand_ins":[{"named":"Georgia","family":"Gelasio"}],"page_map":[`,
		},
		{
			`"sheet":{"name":null,"landscape":false,"width_mm":80.09,"height_mm":178.14,"default":false},"stand_ins":[{"named":"Georgia","family":"Gelasio"},{"named":"Calibri","family":"Carlito"},{"named":"Arial","family":"Liberation Sans"},{"named":"Helvetica","family":"Liberation Sans"}]`,
			"valid, 1 page, 80 x 178 mm\n",
			"note: drawn in the server's fonts: Georgia in Gelasio; Calibri in Carlito; Arial and Helvetica in Liberation Sans\n",
			`"sheet":{"name":null,"landscape":false,"width_mm":80.09,"height_mm":178.14,"default":false},"stand_ins":[{"named":"Georgia",`,
		},
		// Characters no font the CSS names has are a note of their own
		// beside the stand-ins (platen t192), each family's quoted.
		{
			sheet + `,"fallbacks":[{"family":"Inter","characters":"⁻₂"},{"family":"Noto Sans Arabic UI","characters":"م"}]`,
			"valid, 1 page, letter (default)\n",
			"note: drawn in the server's fonts, as no font the CSS names has them: \"⁻₂\" in Inter; \"م\" in Noto Sans Arabic UI\n",
			`"default":true},"fallbacks":[{"family":"Inter","characters":"⁻₂"},{"family":"Noto Sans Arabic UI","characters":"م"}],"page_map":[`,
		},
		{
			`"sheet":null,"stand_ins":[{"named":"Georgia","family":"Gelasio"}],"fallbacks":[{"family":"Inter","characters":"⁻"}]`,
			"valid, 1 page\n",
			"note: drawn in the server's fonts: Georgia in Gelasio\nnote: drawn in the server's fonts, as no font the CSS names has them: \"⁻\" in Inter\n",
			`"stand_ins":[{"named":"Georgia","family":"Gelasio"}],"fallbacks":[{"family":"Inter","characters":"⁻"}],"page_map":[`,
		},
		// A server that says neither, as one before 2026-12-08 did.
		{`"none":0`, "valid, 1 page\n", "", `"valid":true,"pages":1,"bytes":6602,"sha256":"27d32c772d53816805fbcbb13448918c1fcbe10b449a2764cc137e5b923d26ed","page_map":[`},
	} {
		rec := apitest.Load(t, "validate_clean")
		if !bytes.Contains(rec.Body, []byte(sheetOf)) {
			t.Fatalf("the recording has no sheet as this test knows it:\n%s", rec.Body)
		}
		rec.Body = bytes.Replace(rec.Body, []byte(sheetOf), []byte(c.answer), 1)
		w := &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}, dir: files(t, invoiceTree)}
		r := w.run(table, "validate", "invoice")
		if r.code != exitOK || r.stdout != c.stdout || r.stderr != c.stderr+left {
			t.Errorf("%s:\n%+v", c.answer, r)
		}
		if r = w.run(table, "validate", "invoice", "--json"); !strings.Contains(r.stdout, c.json) || r.stderr != "" {
			t.Errorf("the object lacks %s:\n%s", c.json, r.stdout)
		}
	}
}

// --draft writes the page the server drew with DRAFT over it, says where
// on a second line, and lists it among the outputs. The request asks for
// it with `draft`, and for the page and scale without becoming a PNG's.
func TestValidateWritesADraft(t *testing.T) {
	s := serveRecordings(t, "validate_draft")
	dir := files(t, invoiceTree)
	r := in(s, dir).run(table, "validate", "invoice", "--draft", "look.png", "--page", "1", "--scale", "0.25")
	if r.code != exitOK || r.stdout != "valid, 1 page, letter (default)\ndraft of page 1 of 1: look.png\n" || r.stderr != left {
		t.Fatalf("%+v", r)
	}
	if want := strings.TrimSuffix(invoiceRequest, "}") + `,"draft":true,"page":1,"scale":0.25}`; len(s.sent) != 1 || s.sent[0].path != "/v1/validate" || !sameJSON(t, s.sent[0].body, want) {
		t.Errorf("sent %+v, want %s", s.sent, want)
	}
	png, err := os.ReadFile(filepath.Join(dir, "look.png"))
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG\r\n")) {
		t.Fatalf("the draft: %v, %.8q", err, png)
	}
	r = in(s, dir).run(table, "validate", "invoice", "--draft", "look.png", "--json")
	sum := sha256.Sum256(png)
	want := `"outputs":[{"path":"look.png","format":"png","bytes":` + strconv.Itoa(len(png)) + `,"pages":1,"sha256":"` + hex.EncodeToString(sum[:]) + `","page":1,"width":204,"height":264,"draft":true,"shown":1,"columns":1}]`
	if r.code != exitOK || !strings.Contains(r.stdout, want) || r.stderr != "" {
		t.Errorf("the object lacks %s:\n%.400s", want, r.stdout)
	}
}

// A document past the plan's pages is not valid, and has its draft all
// the same, of the pages up to the first past them (platen t177): it is
// written, said under the verdict and listed among the outputs, and the
// exit is the refusal's. A page further on has none, and a note says why.
func TestValidateDraftsADocumentPastThePlansPages(t *testing.T) {
	s := serveRecordings(t, "validate_too_many_pages_draft")
	dir := files(t, invoiceTree)
	r := in(s, dir).run(table, "validate", "invoice", "--draft", "look.png", "--page", "6", "--scale", "0.25")
	if r.code != exitcode.Refused.Int() || r.stdout != "not valid (too_many_pages)\ndraft of page 6 of 7: look.png\n" ||
		!strings.HasPrefix(r.stderr, sevenPages+"platen validate: The document has too many pages: the document has 7 pages, more than the 5 this plan draws (too_many_pages)\n") {
		t.Fatalf("%+v", r)
	}
	if want := strings.TrimSuffix(invoiceRequest, "}") + `,"draft":true,"page":6,"scale":0.25}`; len(s.sent) != 1 || !sameJSON(t, s.sent[0].body, want) {
		t.Errorf("sent %+v, want %s", s.sent, want)
	}
	png, err := os.ReadFile(filepath.Join(dir, "look.png"))
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG\r\n")) {
		t.Fatalf("the draft: %v, %.8q", err, png)
	}
	r = in(s, dir).run(table, "validate", "invoice", "--draft", "look.png", "--page", "6", "--json")
	if !strings.Contains(r.stdout, `"page":6,"width":204,"height":264,"draft":true,"shown":1,"columns":1}]`) ||
		!strings.Contains(r.stdout, `"valid":false,"pages":7`) || !strings.Contains(r.stdout, `"code":"too_many_pages"`) {
		t.Errorf("--json:\n%s", r.stdout)
	}

	for page, note := range map[string]string{
		"7": "note: no draft was written: page 7 was asked for, and a document past the plan's pages is drafted no further than the first page past them\n",
		"9": "note: no draft was written: the document has 7 pages, and page 9 was asked for\n",
	} {
		r := in(serveRecordings(t, "validate_too_many_pages"), dir).run(table, "validate", "invoice", "--draft", "none.png", "--page", page)
		if r.code != exitcode.Refused.Int() || r.stdout != "not valid (too_many_pages)\n" || !strings.Contains(r.stderr, note) {
			t.Errorf("page %s: %+v", page, r)
		}
		if _, err := os.Stat(filepath.Join(dir, "none.png")); !os.IsNotExist(err) {
			t.Errorf("page %s: a file was written: %v", page, err)
		}
	}
}

// A draft of one page is drawn at 1 at most, whatever is asked, and one
// that would pass the plan's pixels lower still: either is said, the first
// with the render that draws more, so that a draft asked for at 2 to read
// small print is not taken for one at 2 (t104). One at what was asked, or
// under it, is not said.
func TestValidateSaysADraftWasDrawnLower(t *testing.T) {
	at := func(scale string) *world {
		rec := apitest.Load(t, "validate_draft")
		if !bytes.Contains(rec.Body, []byte(`"scale":0.25,"width"`)) {
			t.Fatalf("the recording's draft is not at 0.25")
		}
		rec.Body = bytes.Replace(rec.Body, []byte(`"scale":0.25,"width"`), []byte(`"scale":`+scale+`,"width"`), 1)
		return &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}, dir: files(t, invoiceTree)}
	}
	for _, c := range []struct {
		drawn, argv, note string
	}{
		{"1", "--scale 2", "note: the draft is at scale 1, not 2: a draft's most; `platen render --png --scale 2` draws more, as one of the day's documents\n"},
		{"1", "--page 1 --scale 4", "note: the draft is at scale 1, not 4: a draft's most; `platen render --png --page 1 --scale 4` draws more, as one of the day's documents\n"},
		{"0.6", "--scale 0.8", "note: the draft is at scale 0.6, not 0.8: the most at which it fits the plan's pixels\n"},
		{"0.6", "--scale 2", "note: the draft is at scale 0.6, not 2: the most at which it fits the plan's pixels\n"},
		{"1", "--scale 1", ""},
		{"0.25", "--scale 0.25", ""},
		{"1", "", ""},
	} {
		r := at(c.drawn).run(table, append([]string{"validate", "invoice", "--draft", "look.png"}, strings.Fields(c.argv)...)...)
		if r.code != exitOK || r.stdout != "valid, 1 page, letter (default)\ndraft of page 1 of 1: look.png\n" || r.stderr != c.note+left {
			t.Errorf("drawn at %s, %q: %+v", c.drawn, c.argv, r)
		}
	}
}

// --clip asks for part of the page drawn larger (platen t264): `clip` in
// millimetres beside `draft`. The second line says which part of which
// page and at what scale, and the output has the part drawn. The
// recording is 40 by 10 mm of 7 pt type and a hairline, at the server's
// scale, 4.
func TestValidateWritesADraftOfAClip(t *testing.T) {
	s := serveRecordings(t, "validate_draft_clip")
	dir := files(t, invoiceTree)
	r := in(s, dir).run(table, "validate", "invoice", "--draft", "close.png", "--clip", "10,10,40,10")
	if r.code != exitOK || r.stdout != "valid, 1 page, letter (default)\ndraft of 40 by 10 mm of page 1 of 1, from 10 mm across and 10 mm down, at scale 4: close.png\n" || r.stderr != left {
		t.Fatalf("%+v", r)
	}
	if want := strings.TrimSuffix(invoiceRequest, "}") + `,"draft":true,"clip":{"x":10,"y":10,"width":40,"height":10}}`; len(s.sent) != 1 || s.sent[0].path != "/v1/validate" || !sameJSON(t, s.sent[0].body, want) {
		t.Errorf("sent %+v, want %s", s.sent, want)
	}
	png, err := os.ReadFile(filepath.Join(dir, "close.png"))
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG\r\n")) {
		t.Fatalf("the draft: %v, %.8q", err, png)
	}
	r = in(s, dir).run(table, "validate", "invoice", "--draft", "close.png", "--page", "1", "--clip", "10, 10, 40, 10", "--json")
	want := `"page":1,"width":605,"height":152,"draft":true,"shown":1,"columns":1,"clip":{"x":10,"y":10,"width":40,"height":10}}]`
	if r.code != exitOK || !strings.Contains(r.stdout, want) || r.stderr != "" {
		t.Errorf("the object lacks %s:\n%.400s", want, r.stdout)
	}
	if want := strings.TrimSuffix(invoiceRequest, "}") + `,"draft":true,"page":1,"clip":{"x":10,"y":10,"width":40,"height":10}}`; len(s.sent) != 2 || !sameJSON(t, s.sent[1].body, want) {
		t.Errorf("sent %+v, want %s", s.sent, want)
	}

	// The part drawn is the answer's: a clip past the page's edge is cut
	// to it, and the scale the server chose is said to the hundredth.
	rec := apitest.Load(t, "validate_draft_clip")
	rec.Body = bytes.Replace(rec.Body, []byte(`"scale":4,"width":605,"height":152,"clip":{"x":10,"y":10,"width":40,"height":10}`),
		[]byte(`"scale":3.473397760119045,"width":605,"height":152,"clip":{"x":180.5,"y":10,"width":35.4,"height":10}`), 1)
	w := &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}, dir: files(t, invoiceTree)}
	r = w.run(table, "validate", "invoice", "--draft", "close.png", "--clip", "180.5,10,80,10")
	if r.code != exitOK || r.stdout != "valid, 1 page, letter (default)\ndraft of 35.4 by 10 mm of page 1 of 1, from 180.5 mm across and 10 mm down, at scale 3.47: close.png\n" {
		t.Errorf("cut to the page: %+v", r)
	}
}

// A clip that misses the page draws no draft, and the document is valid
// all the same: nothing is written, and a note says where the clip was
// and how large the page is, since the corner is the paper's.
func TestValidateSaysAClipMissedThePage(t *testing.T) {
	s := serveRecordings(t, "validate_draft_clip_off")
	dir := files(t, invoiceTree)
	r := in(s, dir).run(table, "validate", "invoice", "--draft", "close.png", "--clip", "300,10,20,20")
	if r.code != exitOK || r.stdout != "valid, 1 page, letter (default)\n" ||
		r.stderr != "note: no draft was written: the clip, from 300 mm across and 10 mm down, misses page 1, which is 215.9 by 279.4 mm\n"+left {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(filepath.Join(dir, "close.png")); !os.IsNotExist(err) {
		t.Errorf("a file was written: %v", err)
	}
	// A page the document does not have is said as before.
	r = in(serveRecordings(t, "validate_draft_clip_off"), dir).run(table, "validate", "invoice", "--draft", "close.png", "--page", "3", "--clip", "300,10,20,20")
	if !strings.Contains(r.stderr, "note: no draft was written: the document has 1 page, and page 3 was asked for\n") {
		t.Errorf("page 3: %+v", r)
	}
}

// A clip drawn at a lower scale than asked says so, and that a smaller
// clip is drawn larger: the server lowers it until the clip has no more
// pixels than the whole page at 1.
func TestValidateSaysAClipWasDrawnLower(t *testing.T) {
	rec := apitest.Load(t, "validate_draft_clip")
	rec.Body = bytes.Replace(rec.Body, []byte(`"scale":4,"width"`), []byte(`"scale":2.5,"width"`), 1)
	for argv, note := range map[string]string{
		"--scale 4":   "note: the draft is at scale 2.5, not 4: the most at which the clip has no more pixels than the whole page at 1, nor than the plan's; a smaller clip is drawn larger\n",
		"--scale 2.5": "",
		"":            "",
	} {
		w := &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}, dir: files(t, invoiceTree)}
		r := w.run(table, append([]string{"validate", "invoice", "--draft", "close.png", "--clip", "10,10,40,10"}, strings.Fields(argv)...)...)
		if r.code != exitOK || !strings.HasSuffix(r.stdout, "at scale 2.5: close.png\n") || r.stderr != note+left {
			t.Errorf("%q: %+v", argv, r)
		}
	}
}

// --clip is a draft's, of one page and one document, and four numbers:
// each mistake is refused before the server is asked.
func TestValidateRefusesAClipItCannotSend(t *testing.T) {
	for _, c := range []struct {
		argv []string
		said string
	}{
		{[]string{"invoice", "--clip", "10,10,40,10"}, "--clip is part of a page for a draft to draw larger: add --draft FILE.png"},
		{[]string{"invoice", "--png", "--clip", "10,10,40,10"}, "--clip is part of a page for a draft to draw larger: add --draft FILE.png"},
		{[]string{"invoice", "--draft", "a.png", "--page", "all", "--clip", "10,10,40,10"}, "--clip is part of one page, and --page all draws every page on one sheet: give --page N, or no --page for the first"},
		{[]string{"invoice", "invoice", "--draft", "a.png", "--clip", "10,10,40,10"}, "--draft writes one picture, of one document"},
		{[]string{"invoice", "invoice", "--clip", "10,10,40,10"}, "--clip is part of a page for a draft to draw larger"},
		{[]string{"invoice", "--draft", "a.png", "--clip", "10,10,40"}, "option `--clip` does not take \"10,10,40\": want x,y,w,h: four numbers of millimetres from the page's top left corner, as 20,40,80,60"},
		{[]string{"invoice", "--draft", "a.png", "--clip", "10mm,10,40,10"}, "want x,y,w,h: four numbers"},
		{[]string{"invoice", "--draft", "a.png", "--clip", "10,NaN,40,10"}, "want x,y,w,h: four numbers"},
		{[]string{"invoice", "--draft", "a.png", "--clip", "-1,10,40,10"}, "option `--clip` does not take \"-1,10,40,10\": x and y are from 0, the page's top left corner"},
		{[]string{"invoice", "--draft", "a.png", "--clip", "10,10,0,10"}, "option `--clip` does not take \"10,10,0,10\": w and h are more than 0"},
	} {
		s := serveRecordings(t, "validate_draft_clip")
		r := in(s, files(t, invoiceTree)).run(table, append([]string{"validate"}, c.argv...)...)
		if r.code != exitUsage || !strings.Contains(r.stderr, c.said) {
			t.Errorf("%v: %+v\nwant: %s", c.argv, r, c.said)
		}
		if len(s.sent) != 0 {
			t.Errorf("%v: the server was asked", c.argv)
		}
	}
}

// --page all with --draft asks for every page on one sheet: `draft` is
// "all" and no page is sent, since the server refuses one beside it. The
// second line says which pages and how many to a row, and the output how
// many it shows.
func TestValidateWritesADraftOfEveryPage(t *testing.T) {
	s := serveRecordings(t, "validate_draft_all")
	dir := files(t, invoiceTree)
	r := in(s, dir).run(table, "validate", "invoice", "--draft", "sheet.png", "--page", "all", "--scale", "0.25")
	if r.code != exitOK || r.stdout != "valid, 3 pages, letter (default)\ndraft of pages 1 to 3 of 3, 2 to a row: sheet.png\n" || r.stderr != threePages+left {
		t.Fatalf("%+v", r)
	}
	if want := strings.TrimSuffix(invoiceRequest, "}") + `,"draft":"all","scale":0.25}`; len(s.sent) != 1 || s.sent[0].path != "/v1/validate" || !sameJSON(t, s.sent[0].body, want) {
		t.Errorf("sent %+v, want %s", s.sent, want)
	}
	png, err := os.ReadFile(filepath.Join(dir, "sheet.png"))
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG\r\n")) {
		t.Fatalf("the sheet: %v, %.8q", err, png)
	}
	r = in(s, dir).run(table, "validate", "invoice", "--draft", "sheet.png", "--page=all", "--json")
	if want := `"pages":3,"sha256":"` + pngHash(png) + `","page":1,"width":414,"height":534,"draft":true,"shown":3,"columns":2}]`; r.code != exitOK || !strings.Contains(r.stdout, want) || r.stderr != "" {
		t.Errorf("the object lacks %s:\n%.400s", want, r.stdout)
	}
	// Each page as the server laid it out (platen t211), as it came.
	if want := `"page_map":[{"page":1,"starts":"p","continues":null,"filled_percent":3,"blank":false},` +
		`{"page":2,"starts":"p","continues":null,"filled_percent":3,"blank":false},` +
		`{"page":3,"starts":"p","continues":null,"filled_percent":5,"blank":false}]`; !strings.Contains(r.stdout, want) {
		t.Errorf("the object lacks %s", want)
	}

	// A request that asks for the sheet itself is sent as it is, and
	// --page N beside it asks for the one page.
	dir = files(t, map[string]string{"request.json": `{"html":"<p>x</p>","draft":"all"}`})
	for argv, want := range map[string]string{
		"":         `{"html":"<p>x</p>","draft":"all"}`,
		"--page 2": `{"html":"<p>x</p>","draft":true,"page":2}`,
	} {
		s = serveRecordings(t, "validate_draft_all")
		r = in(s, dir).run(table, append([]string{"validate", "request.json", "--draft", "sheet.png"}, strings.Fields(argv)...)...)
		if r.code != exitOK || len(s.sent) != 1 || !sameJSON(t, s.sent[0].body, want) {
			t.Errorf("%q: %+v, sent %+v, want %s", argv, r, s.sent, want)
		}
	}
}

// A sheet is drawn at the scale asked for only when the whole of it fits
// the plan's pixels: a lower one is said, and so is a sheet that fits at
// none. --page all is a draft's alone, and is refused before the server
// is asked.
func TestValidateSaysWhatASheetCouldNotBe(t *testing.T) {
	rec := apitest.Load(t, "validate_draft_all")
	if !bytes.Contains(rec.Body, []byte(`"scale":0.25,"width"`)) {
		t.Fatalf("the recording's draft is not at 0.25")
	}
	rec.Body = bytes.Replace(rec.Body, []byte(`"scale":0.25,"width"`), []byte(`"scale":0.21,"width"`), 1)
	w := &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}, dir: files(t, invoiceTree)}
	r := w.run(table, "validate", "invoice", "--draft", "sheet.png", "--page", "all", "--scale", "0.5")
	if r.code != exitOK || r.stderr != "note: the sheet is at scale 0.21, not 0.5: the most at which it fits the plan's pixels\n"+threePages+left {
		t.Errorf("a lower scale: %+v", r)
	}
	if r = w.run(table, "validate", "invoice", "--draft", "sheet.png", "--page", "all"); r.code != exitOK || r.stderr != threePages+left {
		t.Errorf("no scale asked for: %+v", r)
	}

	w = &world{env: map[string]string{api.EnvBaseURL: serveBody(t, apitest.Load(t, "validate_clean"))}, dir: files(t, invoiceTree)}
	r = w.run(table, "validate", "invoice", "--draft", "sheet.png", "--page", "all")
	if r.code != exitOK || r.stdout != "valid, 1 page, letter (default)\n" || r.stderr != "note: no draft was written: a sheet of the document's 1 page fits the plan's pixels at no scale; `--page N` draws one page\n"+left {
		t.Errorf("no sheet: %+v", r)
	}
	if got := listing(t, w.dir); strings.Contains(got, "sheet") {
		t.Errorf("a file was written with no draft: %s", got)
	}

	// A sheet asked for past a draft's most is at the most.
	rec = apitest.Load(t, "validate_draft_all")
	rec.Body = bytes.Replace(rec.Body, []byte(`"scale":0.25,"width"`), []byte(`"scale":1,"width"`), 1)
	w = &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}, dir: files(t, invoiceTree)}
	if r = w.run(table, "validate", "invoice", "--draft", "sheet.png", "--page", "all", "--scale", "2"); r.code != exitOK || r.stderr != "note: the sheet is at scale 1, not 2: a draft's most\n"+threePages+left {
		t.Errorf("past a draft's most: %+v", r)
	}

	s := serveRecordings(t, "validate_draft_all")
	w = in(s, w.dir)
	const want = "`--page all` is a draft's, every page on one sheet: `platen validate INPUT --draft FILE.png --page all`"
	for _, argv := range [][]string{
		{"validate", "invoice", "--page", "all"},
		{"validate", "invoice", "--png", "--page", "all"},
		{"render", "invoice", "--png", "--page", "all"},
		{"render", "invoice", "-o", "a.png", "--page", "all"},
	} {
		if r := w.run(table, argv...); r.code != exitUsage || !strings.Contains(r.stderr, want) {
			t.Errorf("%v: %+v", argv, r)
		}
	}
	if r := w.run(table, "validate", "invoice", "--draft", "a.png", "--page", "some"); r.code != exitUsage || !strings.Contains(r.stderr, "option `--page` does not take \"some\": want a whole number, or all for a draft of every page") {
		t.Errorf("--page some: %+v", r)
	}
	if len(s.sent) != 0 {
		t.Errorf("the server was asked: %+v", s.sent)
	}
}

// pngHash is the SHA-256 of data, in hex.
func pngHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// No draft, no file: a page the document does not have is said in a
// note, a document that is not valid in its error, and a name that is
// no picture's before the server is asked.
func TestValidateWritesNoDraftWhenThereIsNone(t *testing.T) {
	rec := apitest.Load(t, "validate_clean")
	w := &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}, dir: files(t, invoiceTree)}
	r := w.run(table, "validate", "invoice", "--draft", "look.png", "--page", "9")
	if r.code != exitOK || r.stdout != "valid, 1 page, letter (default)\n" || r.stderr != "note: no draft was written: the document has 1 page, and page 9 was asked for\n"+left {
		t.Errorf("no such page: %+v", r)
	}
	s := serveRecordings(t, "validate_invalid")
	w = in(s, w.dir)
	if r = w.run(table, "validate", "invoice", "--draft", "look.png"); r.code != exitcode.MalformedInput.Int() || r.stdout != "not valid (template_invalid)\n" {
		t.Errorf("not valid: %+v", r)
	}
	if got := listing(t, w.dir); strings.Contains(got, "look") {
		t.Errorf("a file was written with no draft: %s", got)
	}
	asked := len(s.sent)
	for argv, want := range map[string]string{
		"--draft look.pdf": "`--draft look.pdf`: a draft is a PNG picture, so name the file .png",
		"--draft -":        "a draft is written to a file, for looking at: `--draft FILE.png`",
		"--page 2":         "--page and --scale are for one page as a picture: add --draft FILE for a look at it, or --png",
	} {
		r := w.run(table, append([]string{"validate", "invoice"}, strings.Fields(argv)...)...)
		if r.code != exitUsage || !strings.Contains(r.stderr, want) {
			t.Errorf("%s: %+v", argv, r)
		}
	}
	if len(s.sent) != asked {
		t.Errorf("the server was asked for a draft that cannot be written")
	}
}

// sameJSON is whether two JSON texts say the same thing, whatever the
// order of their fields.
func sameJSON(t *testing.T, got, want string) bool {
	t.Helper()
	var a, b any
	if err := json.Unmarshal([]byte(got), &a); err != nil {
		t.Fatalf("%v: %s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatalf("%v: %s", err, want)
	}
	return reflect.DeepEqual(a, b)
}

// --css-last is sent at the end of the document, and a line the server
// counts from where it starts is the sheet's, from its own first line.
func TestTheLastSheetIsSentLastAndPlacedInItsFile(t *testing.T) {
	dir := files(t, map[string]string{"a.html": "<p>x</p>", "print.css": "p { color: red }"})
	s := serveRecordings(t, "validate_clean")
	r := in(s, dir).run(table, "validate", "a.html", "--css-last", "print.css")
	if want := `{"html":"<p>x</p>\n<style>\np { color: red }\n</style>\n"}`; r.code != exitOK || len(s.sent) != 1 || s.sent[0].body != want {
		t.Errorf("%+v, sent %+v, want %s", r, s.sent, want)
	}

	at := func(n int) *int { return &n }
	rep := placed(report.Report{
		Warnings: []report.Warning{{Code: "field_missing", Line: at(2)}, {Code: "field_missing", Line: at(5)}, {Code: "font_not_found"}},
		Error:    &report.Error{Code: "template_invalid", Line: at(4)},
	}, request.Places{HTML: "a.html", LastCSS: "print.css", LastCSSLine: 4})
	got := []string{}
	for _, w := range rep.Warnings {
		if w.Line == nil {
			got = append(got, w.File+":-")
			continue
		}
		got = append(got, w.File+":"+strconv.Itoa(*w.Line))
	}
	got = append(got, rep.Error.File+":"+strconv.Itoa(*rep.Error.Line))
	if strings.Join(got, " ") != "a.html:2 print.css:2 :- print.css:1" {
		t.Errorf("placed %v", got)
	}
}

// Of several, each row of --json carries its own page map; the text has
// none, since a line a page of each input would bury the verdicts.
func TestValidateOfSeveralKeepsEachPageMapInItsRow(t *testing.T) {
	dir := files(t, map[string]string{"a.html": "<p>a</p>", "b.html": "<p>b</p>"})
	r := in(serveRecordings(t, "validate_draft_all"), dir).run(table, "validate", "a.html", "b.html")
	if r.code != exitOK || strings.Contains(r.stderr, "page 1 (") {
		t.Errorf("text: exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	r = in(serveRecordings(t, "validate_draft_all"), dir).run(table, "validate", "a.html", "b.html", "--json")
	var rep struct {
		Inputs []struct {
			Input   string
			PageMap []struct {
				Page          int
				FilledPercent int `json:"filled_percent"`
			} `json:"page_map"`
		} `json:"inputs"`
		PageMap json.RawMessage `json:"page_map"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &rep); err != nil || len(rep.Inputs) != 2 || rep.PageMap != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	for _, row := range rep.Inputs {
		if len(row.PageMap) != 3 || row.PageMap[2].Page != 3 || row.PageMap[2].FilledPercent != 5 {
			t.Errorf("%s: page map %+v", row.Input, row.PageMap)
		}
	}
}

// A warning in a partial is in the partial's file on disk, at its place
// there, with where the template includes it beside it (platen t188):
// the server names the partial by its name among the request's files,
// and gave its place counted in html before. So does a template that
// stops in a partial, from validate's verdict and from render's refusal.
func TestAPlaceInAPartialIsInItsOwnFile(t *testing.T) {
	tree := map[string]string{
		"t/template.html":        "<h1>Hi</h1>\n<p>x</p>\n{% render 'country' %}",
		"t/data.json":            `{"a": 1}`,
		"t/parts/country.liquid": "<p>one</p>\n<p>{{ nothere }}</p>",
		"req.json":               `{"html": "<h1>Hi</h1>\n<p>x</p>\n{% render 'country' %}", "data": {}, "files": [{"name": "parts/country.liquid", "data": "eA=="}]}`,
	}
	answer := func(recording, from, to string) *world {
		rec := apitest.Load(t, recording)
		if !bytes.Contains(rec.Body, []byte(from)) {
			t.Fatalf("%s has no %s:\n%s", recording, from, rec.Body)
		}
		rec.Body = bytes.Replace(rec.Body, []byte(from), []byte(to), 1)
		return &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}, dir: files(t, tree)}
	}
	warned := answer("validate_clean", `"warnings":[]`, `"warnings":[{"code":"field_missing","message":"the data has no nothere; nothing was printed for it",`+
		`"subject":"nothere","line":3,"column":11,"file":"parts/country.liquid","file_line":2,"file_column":7}]`)
	r := warned.run(table, "validate", "t")
	if want := "warning field_missing t/parts/country.liquid:2:7 (included at t/template.html:3:11): the data has no nothere; nothing was printed for it\n"; r.code != exitcode.Warnings.Int() || !strings.HasPrefix(r.stderr, want) {
		t.Errorf("exit %d, stderr:\n%s\nwant it to start:\n%s", r.code, r.stderr, want)
	}
	r = warned.run(table, "validate", "t", "--json")
	if want := `"file":"t/parts/country.liquid","line":2,"column":7,"included_at":{"file":"t/template.html","line":3,"column":11}}`; !strings.Contains(r.stdout, want) {
		t.Errorf("the object lacks %s:\n%s", want, r.stdout)
	}

	const failed = `"code":"template_failed","title":"The template stopped before it finished",` +
		`"detail":"parts/country.liquid, line 2, column 10, included at html, line 3, column 11: in the template country: if is never closed: endif is missing",` +
		`"line":3,"column":11,"file":"parts/country.liquid","file_line":2,"file_column":10`
	const said = "The template stopped before it finished: in the template country: if is never closed: endif is missing (template_failed)\n" +
		"at t/parts/country.liquid:2:10 (included at t/template.html:3:11)\n"
	r = answer("validate_invalid", `"code":"template_invalid","title":"The template is not valid Liquid","detail":"html, line 2, column 10: if is never closed: endif is missing","line":2,"column":10`, failed).
		run(table, "validate", "t")
	if r.code != exitcode.Refused.Int() || r.stdout != "not valid (template_failed)\n" || !strings.HasPrefix(r.stderr, "platen validate: "+said) {
		t.Errorf("validate: exit %d, stdout %q, stderr:\n%s", r.code, r.stdout, r.stderr)
	}
	w := answer("template_invalid", `"code":"template_invalid","line":2,"column":10`, `"code":"template_failed","line":3,"column":11,"file":"parts/country.liquid","file_line":2,"file_column":10`)
	r = w.run(table, "render", "t")
	if r.code != exitcode.Refused.Int() || !strings.Contains(r.stderr, "\nat t/parts/country.liquid:2:10 (included at t/template.html:3:11)\n") {
		t.Errorf("render: exit %d, stderr:\n%s", r.code, r.stderr)
	}

	// A whole request's partial has no file on disk, and keeps its name.
	r = warned.run(table, "validate", "req.json")
	if want := "warning field_missing parts/country.liquid:2:7 (included at html:3:11): "; !strings.HasPrefix(r.stderr, want) {
		t.Errorf("a whole request: stderr:\n%s\nwant it to start %s", r.stderr, want)
	}
}
