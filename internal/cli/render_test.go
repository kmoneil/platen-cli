package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

// left is the line a render that made a document ends stderr with: what
// is left of the day in the recordings, which were all taken at 12.
const left = "12 of the day's documents are left\n"

// files writes a tree under a fresh directory, which a world then works
// in, and returns it.
func files(t *testing.T, tree map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range tree {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// in is a world that asks the fake server and works in dir.
func in(s *server, dir string) *world {
	w := at(s)
	w.dir = dir
	return w
}

// recorded is the document a recording of a render holds, and its hash.
func recorded(t *testing.T, name string) (data []byte, sum string) {
	t.Helper()
	var a struct {
		PDF, PNG []byte
	}
	if err := json.Unmarshal(apitest.Load(t, name).Body, &a); err != nil {
		t.Fatal(err)
	}
	data = append(a.PDF, a.PNG...)
	h := sha256.Sum256(data)
	return data, hex.EncodeToString(h[:])
}

// listing is every file under dir, by its path from it, to see that
// nothing was left behind.
func listing(t *testing.T, dir string) string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			names = append(names, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(names, " ")
}

// The invoice the tests draw: a template directory, with a logo.
var invoiceTree = map[string]string{
	"invoice/template.html": "<h1>Invoice {{ invoice.number }}</h1>\n",
	"invoice/data.json":     `{"invoice": {"number": 42}}`,
	"invoice/platen.json":   `{"document": {"created_at": "2026-12-03T09:00:00Z"}}`,
	"invoice/logo.png":      "L",
}

const invoiceRequest = `{"html":"<h1>Invoice {{ invoice.number }}</h1>\n","data":{"invoice":{"number":42}},` +
	`"files":[{"name":"logo.png","data":"TA=="}],"document":{"created_at":"2026-12-03T09:00:00Z"}}`

func TestRenderWritesTheDocumentAndPrintsItsPath(t *testing.T) {
	s := serveRecordings(t, "render_clean")
	dir := files(t, invoiceTree)
	r := in(s, dir).run(table, "render", "invoice/", "-o", "out/march.pdf")
	// The directory -o names is not made here: that it is missing is said.
	if r.code != exitcode.File.Int() || r.stderr != "platen render: The output could not be written: out/march.pdf: no such file or directory (unwritable_output)\n" {
		t.Fatalf("into a directory that is not there: %+v", r)
	}
	if len(s.sent) != 0 {
		t.Errorf("an output that cannot be written still asked the server, which costs a document")
	}

	r = in(s, dir).run(table, "render", "invoice/", "-o", "march.pdf")
	if r.code != exitOK || r.stdout != "march.pdf\n" || r.stderr != left {
		t.Fatalf("%+v", r)
	}
	want, _ := recorded(t, "render_clean")
	got, err := os.ReadFile(filepath.Join(dir, "march.pdf"))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("the file is not the document the server sent: %d bytes, %v", len(got), err)
	}
	if len(s.sent) != 1 || s.sent[0].path != "/v1/render" || s.sent[0].body != invoiceRequest {
		t.Errorf("sent:\n%+v\nwant one POST /v1/render of:\n%s", s.sent, invoiceRequest)
	}
	if got := listing(t, dir); got != "invoice/data.json invoice/logo.png invoice/platen.json invoice/template.html march.pdf" {
		t.Errorf("left on disk: %s", got)
	}
}

func TestRenderJSONIsTheContractsObject(t *testing.T) {
	s := serveRecordings(t, "render_clean")
	dir := files(t, invoiceTree)
	r := in(s, dir).run(table, "render", "invoice", "--json")
	_, sum := recorded(t, "render_clean")
	want := `{"platen":1,"command":"render","exit":0,` +
		`"outputs":[{"path":"invoice.pdf","format":"pdf","bytes":6602,"pages":1,"sha256":"` + sum + `","page":null,"width":null,"height":null}],` +
		`"warnings":[],"warnings_dropped":0,"render_ms":12,"renderer":"` + apitest.Load(t, "render_clean").Renderer() + `",` +
		`"limits":{"day":{"left":12,"resets_in":28702},"minute":{"left":4,"resets_in":6}},"error":null,` +
		`"sheet":{"name":"letter","landscape":false,"width_mm":215.9,"height_mm":279.4,"default":true},` +
		`"report":` + recordedReport(t, "render_clean") + `}` + "\n"
	if r.stdout != want || r.stderr != "" || r.code != exitOK {
		t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", r.code, r.stderr, r.stdout, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "invoice.pdf")); err != nil {
		t.Errorf("the document was not written: %v", err)
	}
}

// With no -o the document is named after its input, in the working
// directory, whichever shape the input has.
func TestRenderNamesTheDocumentAfterItsInput(t *testing.T) {
	tree := map[string]string{
		"invoice/template.html":   "<p>",
		"docs/invoice.html":       "<p>",
		"docs/statement.json":     `{"html":"<p>"}`,
		"docs/thumb.json":         `{"html":"<p>","format":"png","scale":0.25}`,
		"docs/v1.2/template.html": "<p>",
		"noext":                   "<p>",
	}
	cases := []struct {
		argv      []string
		recording string
		want      string
	}{
		{[]string{"invoice"}, "render_clean", "invoice.pdf"},
		{[]string{"invoice/"}, "render_clean", "invoice.pdf"},
		{[]string{"docs/invoice.html"}, "render_clean", "invoice.pdf"},
		{[]string{"docs/statement.json"}, "render_clean", "statement.pdf"},
		{[]string{"noext"}, "render_clean", "noext.pdf"},
		// A directory's name is whole, dots and all.
		{[]string{"docs/v1.2"}, "render_clean", "v1.2.pdf"},
		{[]string{"invoice", "--png"}, "render_png", "invoice.png"},
		// A request that asks for a picture itself is named as one.
		{[]string{"docs/thumb.json"}, "render_png", "thumb.png"},
		{[]string{"invoice", "-o", "docs/Out.PDF"}, "render_clean", "docs/Out.PDF"},
		{[]string{"invoice", "-o", "page.PNG"}, "render_png", "page.PNG"},
	}
	for _, c := range cases {
		dir := files(t, tree)
		r := in(serveRecordings(t, c.recording), dir).run(table, append([]string{"render"}, c.argv...)...)
		if r.code != exitOK || r.stdout != c.want+"\n" || r.stderr != left {
			t.Errorf("render %v: %+v, want %s", c.argv, r, c.want)
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(c.want))); err != nil {
			t.Errorf("render %v: %v", c.argv, err)
		}
	}
	// The working directory itself is named as it is on disk.
	dir := files(t, map[string]string{"quote/template.html": "<p>"})
	w := in(serveRecordings(t, "render_clean"), filepath.Join(dir, "quote"))
	if r := w.run(table, "render", "."); r.stdout != "quote.pdf\n" {
		t.Errorf("render .: %+v", r)
	}
}

func TestRenderEveryShapeOfInput(t *testing.T) {
	dir := files(t, map[string]string{
		"invoice.html": "<h1>{{ n }}</h1>",
		"plain.html":   "<h1>n</h1>",
		"order.json":   `{"n": 1}`,
		"logo.png":     "L",
		"req.json":     `{"html": "<h1>{{ n }}</h1>", "data": {"n": 1}}`,
	})
	cases := []struct {
		argv  []string
		stdin string
		want  string
	}{
		{[]string{"invoice.html", "--data", "order.json", "--file", "logo.png", "--locale", "de-CH", "--time-zone", "Europe/Zurich", "--created-at", "2026-12-03T09:00:00Z"}, "",
			`{"html":"<h1>{{ n }}</h1>","data":{"n": 1},"locale":"de-CH","time_zone":"Europe/Zurich","files":[{"name":"logo.png","data":"TA=="}],"document":{"created_at":"2026-12-03T09:00:00Z"}}`},
		{[]string{"req.json"}, "", `{"html":"<h1>{{ n }}</h1>","data":{"n":1}}`},
		{[]string{"-", "-o", "out.pdf"}, `{"html": "<p>from stdin</p>"}`, `{"html":"<p>from stdin</p>"}`},
		{[]string{"-", "--as", "html", "-o", "out.pdf", "--data", "order.json"}, "<h1>{{ n }}</h1>", `{"html":"<h1>{{ n }}</h1>","data":{"n": 1}}`},
		{[]string{"invoice.html", "--data", "-"}, `{"n": 2}`, `{"html":"<h1>{{ n }}</h1>","data":{"n": 2}}`},
		{[]string{"plain.html", "--file", "brand.png=logo.png", "--file", "logo.png"}, "",
			`{"html":"<h1>n</h1>","files":[{"name":"brand.png","data":"TA=="},{"name":"logo.png","data":"TA=="}]}`},
	}
	for _, c := range cases {
		s := serveRecordings(t, "render_clean")
		w := in(s, dir)
		w.stdin = c.stdin
		r := w.run(table, append([]string{"render"}, c.argv...)...)
		if r.code != exitOK || r.stderr != left || len(s.sent) != 1 {
			t.Errorf("render %v: %+v after %d requests", c.argv, r, len(s.sent))
			continue
		}
		want := strings.ReplaceAll(c.want, `{"n": `, `{"n":`)
		if s.sent[0].body != want {
			t.Errorf("render %v sent:\n%s\nwant:\n%s", c.argv, s.sent[0].body, want)
		}
	}
}

func TestRenderWritesTheBytesToStdout(t *testing.T) {
	dir := files(t, invoiceTree)
	want, _ := recorded(t, "render_clean")
	r := in(serveRecordings(t, "render_clean"), dir).run(table, "render", "invoice", "-o", "-")
	if r.code != exitOK || r.stdout != string(want) || r.stderr != left {
		t.Errorf("exit %d, %d bytes on stdout, stderr %q", r.code, len(r.stdout), r.stderr)
	}
	if got := listing(t, dir); strings.Contains(got, ".pdf") {
		t.Errorf("a file was written too: %s", got)
	}
	// A picture goes the same way, and its warnings still go to stderr.
	png, _ := recorded(t, "render_png")
	r = in(serveRecordings(t, "render_png"), dir).run(table, "render", "invoice", "--png", "-o", "-")
	if r.code != exitOK || r.stdout != string(png) {
		t.Errorf("--png -o -: exit %d, %d bytes", r.code, len(r.stdout))
	}
	r = in(serveRecordings(t, "render_warnings"), dir).run(table, "render", "invoice", "-o", "-")
	if r.code != exitcode.Warnings.Int() || !strings.HasPrefix(r.stdout, "%PDF-") || !strings.Contains(r.stderr, "warning field_missing invoice/template.html:1:16: ") {
		t.Errorf("warnings with -o -: exit %d, stderr %q", r.code, r.stderr)
	}
}

func TestRenderOnePageAsAPicture(t *testing.T) {
	dir := files(t, invoiceTree)
	s := serveRecordings(t, "render_png")
	r := in(s, dir).run(table, "render", "invoice", "--png", "--page", "2", "--scale", "0.25", "-o", "page-2.png", "--json")
	_, sum := recorded(t, "render_png")
	want := `"outputs":[{"path":"page-2.png","format":"png","bytes":738,"pages":1,"sha256":"` + sum + `","page":1,"width":204,"height":264}]`
	if r.code != exitOK || !strings.Contains(r.stdout, want) {
		t.Errorf("exit %d:\n%s\nwant it to hold:\n%s", r.code, r.stdout, want)
	}
	if !strings.HasSuffix(s.sent[0].body, `,"document":{"created_at":"2026-12-03T09:00:00Z"},"format":"png","page":2,"scale":0.25}`) {
		t.Errorf("sent: %s", s.sent[0].body)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "page-2.png"))
	if !bytes.HasPrefix(got, []byte("\x89PNG")) {
		t.Errorf("the file does not open as a PNG")
	}

	// The file's name alone asks for one, and a PDF is asked for by name
	// only when the request said otherwise.
	for _, c := range []struct {
		tree      map[string]string
		argv      []string
		recording string
		want      string // the end of the body
	}{
		{invoiceTree, []string{"invoice", "-o", "a.png"}, "render_png", `,"format":"png"}`},
		{invoiceTree, []string{"invoice", "-o", "a.pdf"}, "render_clean", `"document":{"created_at":"2026-12-03T09:00:00Z"}}`},
		{map[string]string{"r.json": `{"html":"<p>","format":"png"}`}, []string{"r.json", "-o", "a.pdf"}, "render_clean", `{"html":"<p>","format":"pdf"}`},
		{map[string]string{"r.json": `{"html":"<p>","format":"png","page":3}`}, []string{"r.json"}, "render_png", `{"html":"<p>","format":"png","page":3}`},
		{map[string]string{"r.json": `{"html":"<p>","format":"png","page":3}`}, []string{"r.json", "--page", "1"}, "render_png", `{"html":"<p>","format":"png","page":1}`},
	} {
		s := serveRecordings(t, c.recording)
		r := in(s, files(t, c.tree)).run(table, append([]string{"render"}, c.argv...)...)
		if r.code != exitOK || len(s.sent) != 1 || !strings.HasSuffix(s.sent[0].body, c.want) {
			t.Errorf("render %v: %+v, sent %v", c.argv, r, s.sent)
		}
	}
}

func TestRenderShowsEveryWarningAndStillWrites(t *testing.T) {
	dir := files(t, map[string]string{
		"docs/invoice.html": "<h1>Invoice {{ invoice.numbr }}</h1>\n<p>Thank you.</p>\n<img src=\"logo.png\">",
		"docs/order.json":   `{"invoice": {"number": 42}}`,
		"docs/logo.png":     "L",
	})
	r := in(serveRecordings(t, "render_warnings"), dir).run(table, "render", "docs/invoice.html", "--data", "docs/order.json")
	want := "warning field_missing docs/invoice.html:1:16: the data has no invoice.numbr; nothing was printed for it\n" +
		"warning resource_not_found logo.png: logo.png is not one of the request's files, so nothing was drawn for it\n" +
		"hint: invoice.numbr; did you mean `invoice.number`?\n" +
		"hint: docs/logo.png is beside docs/invoice.html and was not sent; add `--file docs/logo.png`\n" + left
	if r.code != exitcode.Warnings.Int() || r.stdout != "invoice.pdf\n" || r.stderr != want {
		t.Errorf("exit %d, stdout %q, stderr:\n%s\nwant:\n%s", r.code, r.stdout, r.stderr, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "invoice.pdf")); err != nil {
		t.Errorf("a document with warnings was not written: %v", err)
	}

	// The same as the object: each warning with its file, and the hint.
	r = in(serveRecordings(t, "render_warnings"), dir).run(table, "render", "docs/invoice.html", "--data", "docs/order.json", "--json")
	for _, part := range []string{
		`"exit":4,`,
		`"warnings":[{"code":"field_missing","message":"the data has no invoice.numbr; nothing was printed for it","subject":"invoice.numbr","file":"docs/invoice.html","line":1,"column":16},` +
			`{"code":"resource_not_found","message":"logo.png is not one of the request's files, so nothing was drawn for it","subject":"logo.png","file":"","line":null,"column":null}]`,
		`"error":null,"hints":["invoice.numbr; did you mean ` + "`invoice.number`" + `?","docs/logo.png is beside docs/invoice.html and was not sent; add ` + "`--file docs/logo.png`" + `"],"sheet":{"name":"letter","landscape":false,"width_mm":215.9,"height_mm":279.4,"default":true},"report":{`,
	} {
		if !strings.Contains(r.stdout, part) {
			t.Errorf("the object lacks %s:\n%s", part, r.stdout)
		}
	}
	if r.stderr != "" {
		t.Errorf("--json wrote to stderr: %q", r.stderr)
	}

	// For a whole request the place is in its html, and there is no file
	// beside a request on stdin to hint at.
	w := in(serveRecordings(t, "render_warnings"), dir)
	w.stdin = `{"html":"<h1>{{ invoice.numbr }}</h1>","data":{}}`
	r = w.run(table, "render", "-", "-o", "x.pdf")
	if !strings.HasPrefix(r.stderr, "warning field_missing html:1:16: ") || strings.Contains(r.stderr, "hint:") {
		t.Errorf("a request's places: %q", r.stderr)
	}
}

// A template sent with no data is drawn braces and all, with no warning
// from the server, since nothing was read as a template: platen says so.
func TestATemplateWithNoDataIsSaid(t *testing.T) {
	dir := files(t, map[string]string{
		"t/template.html": "<p>{{ seller.name }}</p>",
		"letter.html":     "{% if x %}yes{% endif %}",
		"req.json":        `{"html": "<p>{{ a }}</p>"}`,
		"data.json":       `{"seller": {"name": "A"}}`,
		"plain.html":      "<p>{ one brace } and 50%</p>",
	})
	const lead = "hint: the document has {{ }} or {% %} and no data was sent, so it is drawn as it is, braces and all: give the data with --data FILE"
	const tail = " ({} is data enough for it to be read as a template)\n"
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"render", "t"}, lead + ", or as t/data.json" + tail},
		{[]string{"validate", "t"}, lead + ", or as t/data.json" + tail},
		{[]string{"render", "letter.html"}, lead + tail},
		{[]string{"render", "req.json"}, lead + ", or as the request's `data`" + tail},
		// With data, or with no braces of Liquid's, there is nothing to say.
		{[]string{"render", "t", "--data", "data.json"}, ""},
		{[]string{"render", "plain.html"}, ""},
	} {
		recording := "render_clean"
		if c.argv[0] == "validate" {
			recording = "validate_clean"
		}
		r := in(serveRecordings(t, recording), dir).run(table, c.argv...)
		c.want += left
		// The document was drawn as asked: the exit is still 0.
		if r.code != exitOK || r.stderr != c.want {
			t.Errorf("%v: exit %d, stderr:\n%s\nwant:\n%s", c.argv, r.code, r.stderr, c.want)
		}
	}
	// Under --json it is one of the report's hints, and stderr is empty.
	r := in(serveRecordings(t, "render_clean"), dir).run(table, "render", "t", "--json")
	var rep struct{ Hints []string }
	if err := json.Unmarshal([]byte(r.stdout), &rep); err != nil || len(rep.Hints) != 1 || !strings.HasPrefix("hint: "+rep.Hints[0], lead) || r.stderr != "" {
		t.Errorf("--json: hints %q, stderr %q, err %v", rep.Hints, r.stderr, err)
	}
	// A request the server refused is not one that drew: its error is
	// what to read.
	if r := in(serveRecordings(t, "invalid_request"), dir).run(table, "render", "t"); strings.Contains(r.stderr, "no data was sent") {
		t.Errorf("a refusal: %s", r.stderr)
	}
}

func TestRenderHints(t *testing.T) {
	// A file in the directory that did not travel, because the list in
	// platen.json leaves it out.
	dir := files(t, map[string]string{
		"t/template.html": "<img src=\"logo.png\">",
		"t/logo.png":      "L",
		"t/seal.png":      "S",
		"t/platen.json":   `{"files": ["seal.png"]}`,
	})
	r := in(serveRecordings(t, "render_warnings"), dir).run(table, "render", "t")
	if want := "hint: t/logo.png is in the directory and was not sent: platen.json's `files` leaves it out, or its name is one that is passed over (a dot file, a PDF, samples/)\n" + left; !strings.HasSuffix(r.stderr, want) {
		t.Errorf("stderr:\n%s\nwant it to end:\n%s", r.stderr, want)
	}
	// Nothing on disk by that name: no hint, and no guess.
	dir = files(t, map[string]string{"a.html": "<img src=\"logo.png\">"})
	if r := in(serveRecordings(t, "render_warnings"), dir).run(table, "render", "a.html"); strings.Contains(r.stderr, "hint:") {
		t.Errorf("a hint with nothing to point at: %s", r.stderr)
	}
	// A subject that is no name of a file beside the document is not
	// looked for on disk at all.
	for _, subject := range []string{"../secret.png", "/etc/passwd", `C:\x.png`, "a//b", "", "#", "#top", "?x", "?"} {
		if h := besideHint(&Invocation{}, "a.html", nil, subject); h != "" {
			t.Errorf("subject %q: %q", subject, h)
		}
	}
	// An address that names no file (`<img src="#">`, which is what a
	// refused value prints) is the subject as it is written, and no
	// request's file can have such a name (platen t153): a file that has
	// one on disk is not it.
	dir = files(t, map[string]string{"a.html": "<img src=\"#\">", "#": "not an image"})
	if h := besideHint(&Invocation{Env: Env{Dir: dir}}, "a.html", &request.Body{Shape: request.Document}, "#"); h != "" {
		t.Errorf("a hint for #: %q", h)
	}

	// A name as long as a file's may be, 255 bytes, which the server
	// gives whole as the subject: the hint names it whole.
	long := strings.Repeat("n", 251) + ".png"
	dir = files(t, map[string]string{"a.html": "<img>", long: "L"})
	if h, want := besideHint(&Invocation{Env: Env{Dir: dir}}, "a.html", &request.Body{Shape: request.Document}, long), long+" is beside a.html and was not sent; add `--file "+long+"`"; h != want {
		t.Errorf("a 255-byte name:\n%s\nwant:\n%s", h, want)
	}

	// The directory's own style sheet, named other than by a stylesheet
	// link, which would have sent it as a file (t106): it went as the
	// css, so no list left it out and nothing is to be added.
	dir = files(t, map[string]string{"t/template.html": "<style>@import \"style.css\";</style>", "t/style.css": "p{}", "t/data.json": "{}"})
	own := &Invocation{Env: Env{Dir: dir}}
	if h, want := besideHint(own, "t", &request.Body{Shape: request.Directory}, "style.css"), "t/style.css is the directory's style sheet, sent as the request's css and applied without a link; only `<link rel=\"stylesheet\" href=\"style.css\">` loads it as a file"; h != want {
		t.Errorf("the directory's style sheet:\n%s\nwant:\n%s", h, want)
	}
	if h, want := besideHint(own, "t", &request.Body{Shape: request.Directory}, "data.json"), "t/data.json is the directory's data, sent as a part of the request and never as a file the document loads"; h != want {
		t.Errorf("the directory's data:\n%s\nwant:\n%s", h, want)
	}
	// The same name beside a single HTML file is a file like any other.
	dir = files(t, map[string]string{"a.html": "<link rel=stylesheet href=style.css>", "style.css": "p{}"})
	if h, want := besideHint(&Invocation{Env: Env{Dir: dir}}, "a.html", &request.Body{Shape: request.Document}, "style.css"), "style.css is beside a.html and was not sent; add `--file style.css`"; h != want {
		t.Errorf("a style sheet beside a document:\n%s\nwant:\n%s", h, want)
	}

	// A file one step outside a template directory: beside it, or in the
	// working directory. Nothing further away is looked for.
	outside := files(t, map[string]string{
		"logo.png": "L", "work/inv/template.html": "<p>", "work/seal.png": "S", "work/deep/far.png": "F", "img/mark.png": "M",
	})
	here := &Invocation{Env: Env{Dir: outside}}
	shape := &request.Body{Shape: request.Directory}
	for subject, want := range map[string]string{
		"seal.png":     "work/seal.png is outside work/inv/, so it was not sent: copy it into work/inv/, or add `--file seal.png=work/seal.png`",
		"logo.png":     "logo.png is outside work/inv/, so it was not sent: copy it into work/inv/, or add `--file logo.png=logo.png`",
		"img/mark.png": "img/mark.png is outside work/inv/, so it was not sent: copy it into work/inv/, or add `--file img/mark.png=img/mark.png`",
		"far.png":      "",
		"deep":         "",
	} {
		if h := besideHint(here, "work/inv/", shape, subject); h != want {
			t.Errorf("outside the directory, %s:\n%s\nwant:\n%s", subject, h, want)
		}
	}
	// A single file looks beside itself alone.
	if h := besideHint(here, "work/inv/template.html", &request.Body{Shape: request.Document}, "logo.png"); h != "" {
		t.Errorf("a document looked further than beside itself: %s", h)
	}

	// A URL the server would not fetch.
	refusedURL := apitest.Load(t, "validate_warnings")
	refusedURL.Body = []byte(`{"pdf":"JVBERi0=","pages":1,"warnings":[{"code":"resource_refused","message":"nothing outside the request is fetched","subject":"https://example.com/logo.png","line":null,"column":null}],"warnings_dropped":2}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { refusedURL.Write(w) }))
	t.Cleanup(srv.Close)
	w := &world{env: map[string]string{api.EnvBaseURL: srv.URL}, dir: dir}
	r = w.run(table, "render", "a.html")
	want := "warning resource_refused https://example.com/logo.png: nothing outside the request is fetched\n" +
		"warning: 2 more, which the server did not list\n" +
		"hint: nothing outside the request is fetched: download https://example.com/logo.png and send it with --file\n" + left
	if r.code != exitcode.Warnings.Int() || r.stderr != want {
		t.Errorf("exit %d, stderr:\n%s\nwant:\n%s", r.code, r.stderr, want)
	}
}

// --strict is the server's: the request says strict, nothing is made or
// counted, and the warnings come back in the refusal.
func TestRenderStrict(t *testing.T) {
	tree := map[string]string{"t/template.html": "<h1>{{ invoice.numbr }}</h1>", "t/data.json": "{}", "t.pdf": "the document that was there"}
	dir := files(t, tree)
	s := serveRecordings(t, "strict_failed")
	r := in(s, dir).run(table, "render", "t", "--strict")
	want := "warning field_missing t/template.html:1:16: the data has no invoice.numbr; nothing was printed for it\n" +
		"platen render: The document has warnings, and strict is set: strict is set and the document has 1 warning, so it was not made (strict_failed)\n" +
		"nothing was made and nothing counted; fix each warning, or draw it without --strict\n" +
		"see https://pdf.littleguy.dev/docs/errors#strict_failed\n" +
		"request recorded0request\n"
	if r.code != exitcode.StrictRefusal.Int() || r.stdout != "" || !strings.HasPrefix(r.stderr, want) {
		t.Errorf("exit %d, stdout %q, stderr:\n%s\nwant:\n%s", r.code, r.stdout, r.stderr, want)
	}
	if s.sent[0].body != `{"html":"<h1>{{ invoice.numbr }}</h1>","data":{},"strict":true}` {
		t.Errorf("sent %s", s.sent[0].body)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "t.pdf")); string(got) != "the document that was there" {
		t.Errorf("a refusal changed the file that was there: %q", got)
	}
	if got := listing(t, dir); got != "t/data.json t/template.html t.pdf" {
		t.Errorf("left on disk: %s", got)
	}
	// --strict=false takes off what the directory's platen.json set.
	tree["t/platen.json"] = `{"strict": true}`
	s = serveRecordings(t, "render_clean")
	in(s, files(t, tree)).run(table, "render", "t", "--strict=false")
	if !strings.HasSuffix(s.sent[0].body, `"strict":false}`) {
		t.Errorf("sent %s", s.sent[0].body)
	}
}

// Each refusal exits as the table says, in the server's words, with the
// file its place is in; nothing is written, and what was there stays.
func TestRenderRefusals(t *testing.T) {
	cases := []struct {
		recording string
		exit      exitcode.Code
		want      []string
	}{
		{"invalid_request", exitcode.Refused, []string{"platen render: A field is wrong: tempalte_id is not a field;", "(invalid_request)\n"}},
		{"template_invalid", exitcode.MalformedInput, []string{
			"platen render: The template is not valid Liquid: if is never closed: endif is missing (template_invalid)\n" +
				"at t/template.html:2:10\n"}},
		{"invalid_json", exitcode.MalformedInput, []string{"(invalid_json)\n"}},
		{"rate_limited", exitcode.Limit, []string{"try again in 2 s (rate_limited)\nsee "}},
		{"quota_exhausted.byhand", exitcode.Limit, []string{"try again in 7 h 59 min (quota_exhausted)\n`platen validate` spends none of the day"}},
		{"body_too_large", exitcode.Refused, []string{
			"platen render: The request is too large: the body passes the 4194304 bytes this plan takes (body_too_large)\n" +
				"the body is 2.0 MB as sent; its largest parts are big.bin 2.0 MB, html 28 bytes, data 2 bytes; a file is sent in base64, a third larger than it is on disk\n"}},
		{"render_failed.byhand", exitcode.Unavailable, []string{"(render_failed)\n"}},
		{"unauthorized", exitcode.Auth, []string{"(unauthorized)\nno key was sent; give one in PLATEN_KEY\n"}},
		{"html_502.byhand", exitcode.Unavailable, []string{"The answer was not the server's: the server answered 502 Bad Gateway", "(bad_answer)\n"}},
	}
	for _, c := range cases {
		dir := files(t, map[string]string{
			"t/template.html": "<h1>Invoice</h1>\n<p>x</p>",
			"t/data.json":     "{}",
			"t/big.bin":       strings.Repeat("x", 1500000),
			"t.pdf":           "the document that was there",
		})
		s := serveRecordings(t, c.recording)
		r := in(s, dir).run(table, "render", "t", "--no-retry")
		if r.code != c.exit.Int() || r.stdout != "" {
			t.Errorf("%s: exit %d, stdout %q; want exit %d", c.recording, r.code, r.stdout, c.exit.Int())
		}
		for _, part := range c.want {
			if !strings.Contains(r.stderr, part) {
				t.Errorf("%s: stderr lacks %q:\n%s", c.recording, part, r.stderr)
			}
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "t.pdf")); string(got) != "the document that was there" {
			t.Errorf("%s: the file that was there is now %q", c.recording, got)
		}
		if got := listing(t, dir); got != "t/big.bin t/data.json t/template.html t.pdf" {
			t.Errorf("%s: left on disk: %s", c.recording, got)
		}
	}
}

// An answer whose bytes are not the ones its hash is of is no document:
// nothing is written, and what was there stays.
func TestRenderWritesNothingWhenTheHashDoesNotMatch(t *testing.T) {
	bad := apitest.Load(t, "render_clean")
	bad.Body = bytes.Replace(bad.Body, []byte(`"sha256":"27d3`), []byte(`"sha256":"0000`), 1)
	wrongKind := apitest.Load(t, "render_png")
	for name, rec := range map[string]apitest.Recording{"a hash that is another's": bad, "a picture where a PDF was asked for": wrongKind} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { rec.Write(w) }))
		t.Cleanup(srv.Close)
		dir := files(t, map[string]string{"a.html": "<p>", "a.pdf": "the document that was there"})
		w := &world{env: map[string]string{api.EnvBaseURL: srv.URL}, dir: dir}
		r := w.run(table, "render", "a.html")
		if r.code != exitcode.Unavailable.Int() || r.stdout != "" || !strings.Contains(r.stderr, "(bad_answer)") || !strings.Contains(r.stderr, "nothing was written") {
			t.Errorf("%s: %+v", name, r)
		}
		if got := listing(t, dir); got != "a.html a.pdf" {
			t.Errorf("%s: left on disk: %s", name, got)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "a.pdf")); string(got) != "the document that was there" {
			t.Errorf("%s: the file that was there is now %q", name, got)
		}
	}
}

// What is wrong with the input is found before the server is asked, and
// said with its file, line and column.
func TestRenderAsksNothingWhenTheInputIsWrong(t *testing.T) {
	cases := []struct {
		tree   map[string]string
		argv   []string
		exit   exitcode.Code
		stderr string
	}{
		{map[string]string{"t/template.html": "<p>", "t/data.json": "{\n  \"a\": 1,\n}"}, []string{"t"}, exitcode.MalformedInput,
			"platen render: The data is not valid JSON: t/data.json, line 3, column 1: invalid character '}' looking for beginning of object key string (invalid_json)\n" +
				"at t/data.json:3:1\n" +
				"nothing was sent to the server\n"},
		{map[string]string{"a.html": "<p>", "d.json": "[1]"}, []string{"a.html", "--data", "d.json"}, exitcode.MalformedInput,
			"platen render: The data is not a JSON object: d.json holds a list, and must hold an object: { ... } (malformed_input)\n" +
				"at d.json\n" +
				"nothing was sent to the server\n"},
		{map[string]string{"a.html": "caf\xe9"}, []string{"a.html"}, exitcode.MalformedInput,
			"platen render: The document is not UTF-8: a.html, line 1, column 4: the byte 0xe9 is not UTF-8 (not_utf8)\n" +
				"at a.html:1:4\n" +
				"save it as UTF-8; nothing was sent to the server\n"},
		{map[string]string{}, []string{"nope.html"}, exitcode.File,
			"platen render: The input could not be read: nope.html: no such file or directory (unreadable_input)\n" +
				"nothing was sent to the server\n"},
		{map[string]string{"t/readme.md": "x"}, []string{"t"}, exitcode.File,
			"platen render: The directory has no template.html: t has no template.html, which is the document of a template directory (unreadable_input)\n" +
				"a template directory holds template.html, and beside it may hold style.css, data.json, platen.json and the files the document loads\n"},
		{map[string]string{"a.html": "<p>"}, []string{"a.html", "--file", "../x.png=a.html"}, exitcode.Usage,
			"platen render: --file ../x.png=a.html: a file's name cannot leave the directory with `..`\n" +
				"run `platen help render` for how it is called\n"},
	}
	for _, c := range cases {
		s := serveRecordings(t, "render_clean")
		dir := files(t, c.tree)
		before := listing(t, dir)
		r := in(s, dir).run(table, append([]string{"render"}, c.argv...)...)
		if r.code != c.exit.Int() || r.stdout != "" || r.stderr != c.stderr {
			t.Errorf("render %v: exit %d, stdout %q, stderr:\n%s\nwant exit %d:\n%s", c.argv, r.code, r.stdout, r.stderr, c.exit.Int(), c.stderr)
		}
		if len(s.sent) != 0 {
			t.Errorf("render %v: the server was asked", c.argv)
		}
		if after := listing(t, dir); after != before {
			t.Errorf("render %v: the directory changed: %s", c.argv, after)
		}
	}
}

func TestRenderUsage(t *testing.T) {
	dir := files(t, map[string]string{"a.html": "<p>", "b.html": "<p>", "t/template.html": "<p>"})
	cases := []struct {
		argv  []string
		stdin string
		want  string
	}{
		{nil, "", "needs the template to draw: a template directory, a document, a request, or - for a request on stdin"},
		{[]string{"a.html", "b.html", "-o", "c.pdf"}, "", "-o names the file of one input, and 2 were given: write several into a directory with -d DIR"},
		{[]string{"a.html", "-d", "out", "-o", "c.pdf"}, "", "-o and -d both say where the document goes: give one"},
		{[]string{"a.html", "--changed", "-o", "c.pdf"}, "", "--changed compares the document named after its input with the input's files: leave out -o, and give -d DIR for another directory"},
		{[]string{"a.html", "b.html", "--jobs", "9"}, "", "--jobs is how many documents to ask for at once, from 1 to 4"},
		{[]string{"a.html", "-", "-d", "out"}, "", "stdin (-) is an input alone: render it by itself, with -o"},
		{[]string{"a.html", "t/../a.html"}, "", "a.html and t/../a.html would both be written as a: render them in two runs with -d, or rename one"},
		{[]string{"a.html", "b.html", "--data", "-"}, "", "stdin can be read once, and 2 inputs would each read it: give the file by its name"},
		{[]string{"a.html", "--png", "-o", "a.pdf"}, "", "--png asks for a picture, and `-o a.pdf` names a PDF: leave out --png, or name the file .png"},
		{[]string{"a.html", "-o", "a.txt"}, "", "`-o a.txt`: the file's extension is the format, and platen writes .pdf and .png"},
		{[]string{"a.html", "-o", "out"}, "", "`-o out`: the file's extension is the format, and platen writes .pdf and .png"},
		{[]string{"a.html", "--page", "2"}, "", "--page and --scale are for one page as a picture: add --png, or name the file .png"},
		{[]string{"a.html", "--scale", "0.5", "-o", "a.pdf"}, "", "--page and --scale are for one page as a picture: add --png, or name the file .png"},
		{[]string{"a.html", "--scale", "0.5", "-o", "-"}, "", "--page and --scale are for one page as a picture: add --png, or name the file .png"},
		{[]string{"-"}, `{"html":"<p>"}`, "what is read from stdin has no name to write the document under: give `-o FILE`, or `-o -` for its bytes on stdout"},
		{[]string{"a.html", "-o", "-", "--json"}, "", "--json and `-o -` both want stdout: write the document to a file, or leave out --json"},
		{[]string{"a.html", "--page", "two", "--png"}, "", "option `--page` does not take \"two\": want a whole number"},
		{[]string{"a.html", "--scale", "NaN", "--png"}, "", "option `--scale` does not take \"NaN\": want a number, such as 2 or 0.5"},
		{[]string{"a.html", "--strict=maybe"}, "", "option `--strict` does not take \"maybe\": want true or false"},
		{[]string{"a.html", "--as", "pdf"}, "", `--as takes html, markdown or request, and was given "pdf"`},
		{[]string{"a.html", "--locle", "fr"}, "", "unknown option `--locle`; did you mean `--locale`?"},
		{[]string{"a.html", "--einvoice", "i.xml"}, "", "--einvoice needs --profile, the Factur-X profile its XML's guideline names; `platen capabilities einvoice` lists them"},
		{[]string{"a.html", "b.html", "-d", "out", "--einvoice", "i.xml", "--profile", "EN 16931"}, "", "--einvoice is one invoice's XML, and this would put it in several documents: give one INPUT, without --data DIR; or leave --einvoice out, and the server writes each document's XML from its data's `invoice`"},
	}
	for _, c := range cases {
		s := serveRecordings(t, "render_clean")
		w := in(s, dir)
		w.stdin = c.stdin
		r := w.run(table, append([]string{"render"}, c.argv...)...)
		want := "platen render: " + c.want + "\nrun `platen help render` for how it is called\n"
		if slices.Contains(c.argv, "--json") {
			// With --json the mistake is the object's error, on stdout.
			if r.code != exitUsage || r.stderr != "" || !strings.Contains(r.stdout, `"code":"usage"`) || !strings.Contains(r.stdout, "both want stdout") {
				t.Errorf("render %v: exit %d, %q, %q", c.argv, r.code, r.stdout, r.stderr)
			}
		} else if r.code != exitUsage || r.stdout != "" || r.stderr != want {
			t.Errorf("render %v:\n got exit %d, %q\nwant %q", c.argv, r.code, r.stderr, want)
		}
		if len(s.sent) != 0 {
			t.Errorf("render %v: the server was asked", c.argv)
		}
	}
	if got := listing(t, dir); got != "a.html b.html t/template.html" {
		t.Errorf("a mistake left something on disk: %s", got)
	}
	// A document is not written over the file it was made from.
	odd := files(t, map[string]string{"a.pdf": "<p>really html</p>"})
	r := in(serveRecordings(t, "render_clean"), odd).run(table, "render", "a.pdf", "--as", "html")
	if r.code != exitUsage || !strings.Contains(r.stderr, "the document would be written over its own input, a.pdf: name another file with -o") {
		t.Errorf("over its own input: %+v", r)
	}
}

func TestBytesText(t *testing.T) {
	for n, want := range map[int]string{0: "0 bytes", 999: "999 bytes", 1000: "1 KB", 12499: "12 KB", 12500: "13 KB", 999499: "999 KB", 1000000: "1.0 MB", 1400000: "1.4 MB"} {
		if got := bytesText(n); got != want {
			t.Errorf("bytesText(%d) = %q, want %q", n, got, want)
		}
	}
}

// A field or a filter one edit from right is named, from the data that was
// sent and the server's list when it has been kept; nothing near, no guess.
func TestNearestFieldAndFilter(t *testing.T) {
	body := func(data string) *request.Body {
		dir := files(t, map[string]string{"a.html": "<p>", "d.json": data})
		b, err := request.Build(request.Source{Dir: dir}, "a.html", request.Options{Data: "d.json"})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := body(`{"customer": {"name": "A", "address": {"city": "X"}}, "lines": [{"name": "n", "qty": 1}], "total": 3}`)
	for subject, want := range map[string]string{
		"customer.nmae":        "customer.nmae; did you mean `customer.name`?",
		"custmer.name":         "custmer.name; did you mean `customer.name`?",
		"customer.address.cty": "customer.address.cty; did you mean `customer.address.city`?",
		"lines[0].qy":          "lines[0].qy; did you mean `lines[0].qty`?",
		"line[0].qty":          "line[0].qty; did you mean `lines[0].qty`?",
		"lines.first.nme":      "lines.first.nme; did you mean `lines.first.name`?",
		"totl":                 "totl; did you mean `total`?",
		// A loop's variable is no name of the data: the keys of every
		// object in it are what there is to go by.
		"line.nmae": "line.nmae: nothing in the data is called nmae; did you mean `name`?",
		// So is a path that goes wrong before its last name.
		"lines[7].qy": "lines[7].qy: nothing in the data is called qy; did you mean `qty`?",
		// Nothing near, a name that is right somewhere else, a path that is
		// not names and numbers: no guess.
		"customer.phone":   "",
		"line.zzzzzz":      "",
		"line.qty":         "",
		`customer["nmae"]`: "",
		"total.amount":     "",
		"":                 "",
	} {
		if got := fieldHint(b, subject); got != want {
			t.Errorf("fieldHint(%q) = %q, want %q", subject, got, want)
		}
	}
	// No data sent: nothing to look in.
	dir := files(t, map[string]string{"a.html": "<p>"})
	plain, err := request.Build(request.Source{Dir: dir}, "a.html", request.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := fieldHint(plain, "customer.nmae"); got != "" {
		t.Errorf("with no data: %q", got)
	}

	// A filter called with what it does not take: the command that says
	// what it takes. One the server does not have: where the list is; the
	// server names what is near it, so no name is guessed here.
	const where = "`platen capabilities template` lists the filters the server has"
	for detail, want := range map[string]string{
		"html, line 2, column 9: there is no filter called mony: money is near it":                                           where,
		"html, line 2, column 9: there is no filter called zzzz":                                                             where,
		"html, line 2, column 11: date has no argument called fmt: the ones it takes by name are format, time and time_zone": "`platen capabilities template date` says what date takes",
		"html, line 1, column 8: round takes 0 to 1 arguments, and has 2":                                                    "`platen capabilities template round` says what round takes",
		"html, line 1, column 8: truncate takes at most 2 arguments, and has 3":                                              "`platen capabilities template truncate` says what truncate takes",
		"html, line 1, column 8: replace takes 1 or 2 arguments, and has 3":                                                  "`platen capabilities template replace` says what replace takes",
		"html, line 1, column 8: span takes 1 to 3 arguments, and has 0":                                                     "`platen capabilities template span` says what span takes",
		"html, line 1, column 8: upcase takes no arguments, and has 1":                                                       "`platen capabilities template upcase` says what upcase takes",
		"html, line 1, column 8: date takes 1 argument, or format: or time: in its place, and has 2":                         "`platen capabilities template date` says what date takes",
		"html, line 2, column 61: money takes 1 argument, and has 0":                                                         "`platen capabilities template money` says what money takes",
		"html, line 1, column 3: round takes at most 1 argument, and has 2; line 2, column 1: date has no argument called fmt; line 3, column 1: round takes at most 1 argument, and has 3; line 4, column 4: there is no filter called x": "`platen capabilities template round date` says what each takes; " + where,
	} {
		if got := filterHint(&report.Error{Code: "template_invalid", Detail: detail}); got != want {
			t.Errorf("filterHint(%q) = %q, want %q", detail, got, want)
		}
	}
	for _, e := range []*report.Error{nil, {Code: "template_invalid", Detail: "html, line 1, column 1: if is never closed"}, {Code: "invalid_request", Detail: "there is no filter called x"}} {
		if got := filterHint(e); got != "" {
			t.Errorf("no filter named: %q", got)
		}
	}
}

// The hint is made from the server's words as it writes them today, which
// make live compares.
func TestTheRecordedFilterRefusalHasItsHint(t *testing.T) {
	var v struct{ Error report.Error }
	if err := json.Unmarshal(apitest.Load(t, "validate_filter_refused").Body, &v); err != nil {
		t.Fatal(err)
	}
	want := "`platen capabilities template round upcase replace plus date` says what each takes; `platen capabilities template` lists the filters the server has"
	if got := filterHint(&v.Error); got != want {
		t.Errorf("of %q:\n got %s\nwant %s", v.Error.Detail, got, want)
	}
}

// A render's report has the sheet, the stand-ins and the fallbacks; the
// notes of a font drawn by another are validate's, and are not said again
// with the document.
func TestRenderSaysTheStandIns(t *testing.T) {
	rec := apitest.Load(t, "render_clean")
	rec.Body = bytes.Replace(rec.Body, []byte(`"stand_ins":[],"fallbacks":[]`), []byte(`"stand_ins":[{"named":"Georgia","family":"Gelasio"}],"fallbacks":[{"family":"Inter","characters":"⁻"}]`), 1)
	w := &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}, dir: files(t, invoiceTree)}
	r := w.run(table, "render", "invoice")
	if want := left; r.code != exitOK || r.stdout != "invoice.pdf\n" || r.stderr != want {
		t.Errorf("%+v", r)
	}
	r = w.run(table, "render", "invoice", "--json")
	if want := `"sheet":{"name":"letter","landscape":false,"width_mm":215.9,"height_mm":279.4,"default":true},"stand_ins":[{"named":"Georgia","family":"Gelasio"}],"fallbacks":[{"family":"Inter","characters":"⁻"}],"report":{`; !strings.Contains(r.stdout, want) {
		t.Errorf("the object lacks %s:\n%s", want, r.stdout)
	}
}
