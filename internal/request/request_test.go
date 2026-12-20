package request

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// tree writes files under a fresh directory and returns it. A name ends
// in / for an empty directory.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(full, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func strp(s string) *string { return &s }
func boolp(b bool) *bool    { return &b }

// build is Build from a working directory, with stdin.
func build(t *testing.T, dir, stdin, input string, opt Options) (*Body, *Error) {
	t.Helper()
	body, err := Build(Source{Dir: dir, Stdin: strings.NewReader(stdin)}, input, opt)
	if err == nil {
		return body, nil
	}
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("Build(%q): an error that is not an *Error: %T %v", input, err, err)
	}
	if body != nil {
		t.Errorf("Build(%q): a body came back with the error", input)
	}
	return nil, e
}

func mustBuild(t *testing.T, dir, stdin, input string, opt Options) *Body {
	t.Helper()
	body, e := build(t, dir, stdin, input, opt)
	if e != nil {
		t.Fatalf("Build(%q): %s (%s)", input, e, e.Code)
	}
	return body
}

// An invoice in each of the three shapes, the same but for where it is
// written.
const (
	invoiceHTML = "<h1>Invoice {{ invoice.number }}</h1>\n<img src=\"logo.png\">\n<p>Tom & Jerry</p>\n"
	invoiceCSS  = "h1 { color: #224; }\n"
	// Written with spaces, a trailing zero and a 19-digit id: all of
	// them reach the server as they are, but for the spaces.
	invoiceData = "{\n  \"invoice\": { \"number\": 42, \"total\": 1250.50, \"id\": 9007199254740993123 }\n}\n"
	logo        = "\x89PNG\r\n\x1a\nnot really"
)

// invoiceBody is the one body all three make: the fields in the server's
// order, the files by name, the data's numbers as they were written.
var invoiceBody = `{"html":"<h1>Invoice {{ invoice.number }}</h1>\n<img src=\"logo.png\">\n<p>Tom & Jerry</p>\n",` +
	`"css":"h1 { color: #224; }\n",` +
	`"data":{"invoice":{"number":42,"total":1250.50,"id":9007199254740993123}},` +
	`"locale":"de-CH","time_zone":"Europe/Zurich",` +
	`"files":[{"name":"fonts/brand.woff2","data":"` + b64("wOF2") + `"},{"name":"logo.png","data":"` + b64(logo) + `"}],` +
	`"strict":true,"document":{"created_at":"2026-12-03T09:00:00Z"}}`

func TestTheThreeShapesMakeOneBody(t *testing.T) {
	root := tree(t, map[string]string{
		// A template directory.
		"invoice/template.html":     invoiceHTML,
		"invoice/style.css":         invoiceCSS,
		"invoice/data.json":         invoiceData,
		"invoice/platen.json":       `{"locale": "de-CH", "time_zone": "Europe/Zurich", "strict": true, "document": {"created_at": "2026-12-03T09:00:00Z"}}`,
		"invoice/logo.png":          logo,
		"invoice/fonts/brand.woff2": "wOF2",
		// A document, and what the flags name.
		"loose/invoice.html":      invoiceHTML,
		"loose/screen.css":        invoiceCSS,
		"loose/march.json":        invoiceData,
		"loose/logo.png":          logo,
		"loose/fonts/brand.woff2": "wOF2",
		// A whole request, its fields in another order and laid out.
		"invoice.json": "{\n" +
			`  "document": {"created_at": "2026-12-03T09:00:00Z"},` + "\n" +
			`  "strict": true,` + "\n" +
			`  "files": [{"name": "fonts/brand.woff2", "data": "` + b64("wOF2") + `"}, {"name": "logo.png", "data": "` + b64(logo) + `"}],` + "\n" +
			`  "time_zone": "Europe/Zurich", "locale": "de-CH",` + "\n" +
			`  "data": ` + invoiceData + `,` + "\n" +
			`  "css": "h1 { color: #224; }\n",` + "\n" +
			`  "html": "<h1>Invoice {{ invoice.number }}</h1>\n<img src=\"logo.png\">\n<p>Tom & Jerry</p>\n"` + "\n}\n",
	})
	flags := Options{
		Data: "loose/march.json", CSS: "loose/screen.css",
		Files:  []string{"loose/logo.png", "loose/fonts"},
		Locale: strp("de-CH"), TimeZone: strp("Europe/Zurich"), CreatedAt: strp("2026-12-03T09:00:00Z"), Strict: boolp(true),
	}
	whole, _ := os.ReadFile(filepath.Join(root, "invoice.json"))
	cases := []struct {
		name, input, stdin string
		opt                Options
		shape              string
		places             Places
	}{
		{"a directory", "invoice", "", Options{}, Directory, Places{HTML: "invoice/template.html", CSS: "invoice/style.css", Data: "invoice/data.json"}},
		{"a directory, with a slash", "invoice/", "", Options{}, Directory, Places{HTML: "invoice/template.html", CSS: "invoice/style.css", Data: "invoice/data.json"}},
		{"a document and flags", "loose/invoice.html", "", flags, Document, Places{HTML: "loose/invoice.html", CSS: "loose/screen.css", Data: "loose/march.json"}},
		{"a request", "invoice.json", "", Options{}, Whole, Places{HTML: "html", CSS: "css", Data: "data"}},
		{"a request on stdin", "-", string(whole), Options{}, Whole, Places{HTML: "html", CSS: "css", Data: "data"}},
	}
	for _, c := range cases {
		body := mustBuild(t, root, c.stdin, c.input, c.opt)
		if got := string(body.JSON()); got != invoiceBody {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, invoiceBody)
		}
		if body.Shape != c.shape || !samePlaces(body.Places, c.places) {
			t.Errorf("%s: shape %s, places %+v; want %s, %+v", c.name, body.Shape, body.Places, c.shape, c.places)
		}
	}
}

func TestADocumentAloneIsItsHTML(t *testing.T) {
	root := tree(t, map[string]string{"hello.html": "<h1>Hello</h1>"})
	body := mustBuild(t, root, "", "hello.html", Options{})
	if got := string(body.JSON()); got != `{"html":"<h1>Hello</h1>"}` {
		t.Errorf("got %s", got)
	}
	// With no data it is no template, and nothing says it has files.
	for _, key := range []string{"css", "data", "files", "strict"} {
		if _, ok := body.Field(key); ok {
			t.Errorf("the body has %q, which nothing gave it", key)
		}
	}
}

func TestWhatINPUTIsDecidesHowItIsRead(t *testing.T) {
	root := tree(t, map[string]string{
		"a.html":                 "<p>a</p>",
		"a.htm":                  "<p>a</p>",
		"a.liquid":               "<p>a</p>",
		"noext":                  "<p>a</p>",
		"a.json":                 `{"html":"<p>a</p>"}`,
		"A.JSON":                 `{"html":"<p>a</p>"}`,
		"request.txt":            `{"html":"<p>a</p>"}`,
		"page.json.html":         "<p>a</p>",
		"dir.json/template.html": "<p>a</p>",
	})
	const doc, req = `{"html":"<p>a</p>"}`, `{"html":"<p>a</p>"}`
	cases := []struct {
		input, as, stdin string
		shape, want      string
	}{
		{"a.html", "", "", Document, doc},
		{"a.htm", "", "", Document, doc},
		{"a.liquid", "", "", Document, doc},
		{"noext", "", "", Document, doc},
		{"page.json.html", "", "", Document, doc},
		{"a.json", "", "", Whole, req},
		{"A.JSON", "", "", Whole, req},
		// A directory is one whatever it is called.
		{"dir.json", "", "", Directory, doc},
		// --as says what an odd name does not.
		{"request.txt", "request", "", Whole, req},
		{"request.txt", "", "", Document, `{"html":"{\"html\":\"<p>a</p>\"}"}`},
		{"a.json", "html", "", Document, `{"html":"{\"html\":\"<p>a</p>\"}"}`},
		// stdin is a request unless --as html says it is the document.
		{"-", "", `{"html":"<p>a</p>"}`, Whole, req},
		{"-", "request", `{"html":"<p>a</p>"}`, Whole, req},
		{"-", "html", "<p>a</p>", Document, doc},
	}
	for _, c := range cases {
		body := mustBuild(t, root, c.stdin, c.input, Options{As: c.as})
		if got := string(body.JSON()); got != c.want || body.Shape != c.shape {
			t.Errorf("%s --as %q: %s %s; want %s %s", c.input, c.as, body.Shape, got, c.shape, c.want)
		}
	}
	if body := mustBuild(t, root, "<p>a</p>", "-", Options{As: "html"}); body.Places.HTML != "stdin" {
		t.Errorf("a document on stdin is placed at %q, want stdin", body.Places.HTML)
	}
}

// What a directory passes over: dot names, PDFs, its samples, and the four
// files that are parts of the request.
func TestADirectorySendsEveryOtherFile(t *testing.T) {
	root := tree(t, map[string]string{
		"invoice/template.html":        "<p>x</p>",
		"invoice/row.liquid":           "<tr></tr>",
		"invoice/img/a b.png":          "ab",
		"invoice/img/deep/c.svg":       "<svg/>",
		"invoice/notes.txt":            "kept: the server decides what a file is for",
		"invoice/.DS_Store":            "x",
		"invoice/.git/config":          "x",
		"invoice/img/.hidden.png":      "x",
		"invoice/invoice.pdf":          "%PDF an earlier run's",
		"invoice/img/OLD.PDF":          "%PDF",
		"invoice/samples/march.json":   "{}",
		"invoice/img/samples/keep.txt": "only the top one is the samples",
		"invoice/img/template.html":    "only the top one is the document",
		"invoice/empty/":               "",
	})
	body := mustBuild(t, root, "", "invoice", Options{})
	want := `{"html":"<p>x</p>","files":[` +
		`{"name":"img/a b.png","data":"` + b64("ab") + `"},` +
		`{"name":"img/deep/c.svg","data":"` + b64("<svg/>") + `"},` +
		`{"name":"img/samples/keep.txt","data":"` + b64("only the top one is the samples") + `"},` +
		`{"name":"img/template.html","data":"` + b64("only the top one is the document") + `"},` +
		`{"name":"notes.txt","data":"` + b64("kept: the server decides what a file is for") + `"},` +
		`{"name":"row.liquid","data":"` + b64("<tr></tr>") + `"}]}`
	if got := string(body.JSON()); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}

	// With nothing else in it, there is no `files` at all.
	alone := tree(t, map[string]string{"t/template.html": "<p>x</p>", "t/out.pdf": "%PDF", "t/data.json": "{}"})
	if got := string(mustBuild(t, alone, "", "t", Options{}).JSON()); got != `{"html":"<p>x</p>","data":{}}` {
		t.Errorf("got %s", got)
	}
}

func TestPlatenJSONListsWhichFilesTravel(t *testing.T) {
	files := map[string]string{
		"t/template.html":     "<p>x</p>",
		"t/logo.png":          "L",
		"t/draft.png":         "D",
		"t/fonts/a.woff2":     "A",
		"t/fonts/b.woff2":     "B",
		"t/fonts/readme.txt":  "R",
		"t/img/x/y.png":       "Y",
		"t/terms.pdf":         "%PDF",
		"t/samples/one.json":  "{}",
		"t/.well-known/a.txt": "W",
		"t/a[1].png":          "1",
		"t/a1.png":            "2",
		"t/.b[2].png":         "3",
	}
	cases := []struct {
		list string
		want []string // the names that travel
	}{
		{`["logo.png"]`, []string{"logo.png"}},
		{`["*.png"]`, []string{"a1.png", "a[1].png", "draft.png", "logo.png"}},
		// A name is taken as it is when a file has it, and as a pattern
		// when none does (t21: unpack lists a[1].png by its name).
		{`["a[1].png"]`, []string{"a[1].png"}},
		{`[".b[2].png", "a[12].png"]`, []string{".b[2].png", "a1.png"}},
		{`["fonts/*.woff2", "logo.png"]`, []string{"fonts/a.woff2", "fonts/b.woff2", "logo.png"}},
		// A directory is taken whole, with or without its slash.
		{`["fonts"]`, []string{"fonts/a.woff2", "fonts/b.woff2", "fonts/readme.txt"}},
		{`["img/", "logo.png", "logo.png"]`, []string{"img/x/y.png", "logo.png"}},
		// A star does not cross a slash.
		{`["img/*/*.png", "fonts/?.woff2"]`, []string{"fonts/a.woff2", "fonts/b.woff2", "img/x/y.png"}},
		// Named outright, a file of a kind that is passed over travels.
		{`["terms.pdf", "samples", ".well-known/a.txt"]`, []string{".well-known/a.txt", "samples/one.json", "terms.pdf"}},
		// And none is none.
		{`[]`, nil},
	}
	for _, c := range cases {
		files["t/platen.json"] = `{"files": ` + c.list + `}`
		body := mustBuild(t, tree(t, files), "", "t", Options{})
		raw, _ := body.Field("files")
		var got []string
		for _, part := range strings.Split(string(raw), `"name":"`)[1:] {
			got = append(got, part[:strings.Index(part, `"`)])
		}
		if strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("files %s: %v travel, want %v", c.list, got, c.want)
		}
	}
}

func TestPlatenJSONTakesOnlyWhatItKnows(t *testing.T) {
	cases := []struct {
		config string
		code   string
		detail string
	}{
		{`{"time_zon": "Europe/Zurich"}`, report.CodeMalformedInput, "t/platen.json: `time_zon` is not a key of platen.json; did you mean `time_zone`?; its keys are locale, time_zone, document, strict, pdfa, pdfua, forms, files, shared and test"},
		{`{"html": "<p>"}`, report.CodeMalformedInput, "t/platen.json: `html` is not a key of platen.json; its keys are locale, time_zone, document, strict, pdfa, pdfua, forms, files, shared and test"},
		{`{"locale": 7}`, report.CodeMalformedInput, "t/platen.json: `locale` is a string"},
		{`{"time_zone": null}`, report.CodeMalformedInput, "t/platen.json: `time_zone` is a string"},
		{`{"document": "2026"}`, report.CodeMalformedInput, "t/platen.json: `document` is an object"},
		{`{"strict": "yes"}`, report.CodeMalformedInput, "t/platen.json: `strict` is true or false"},
		{`{"forms": 1}`, report.CodeMalformedInput, "t/platen.json: `forms` is true or false"},
		{`{"pdfa": 2}`, report.CodeMalformedInput, "t/platen.json: `pdfa` is a string"},
		// Not kept beside the template, which is shared and committed (t152).
		{`{"password": "open sesame"}`, report.CodeMalformedInput, "t/platen.json: `password` is not kept in platen.json, which goes wherever the template goes: give it with --password-file FILE, or --password-env NAME"},
		{`{"files": "logo.png"}`, report.CodeMalformedInput, "t/platen.json: `files` is a list of names, each a file, a directory or a pattern such as fonts/*.woff2"},
		{`{"files": null}`, report.CodeMalformedInput, "t/platen.json: `files` is a list of names, each a file, a directory or a pattern such as fonts/*.woff2"},
		{`{"files": ["nope.png"]}`, report.CodeMalformedInput, "t/platen.json: `files` lists \"nope.png\", which is no file in t"},
		{`{"files": ["*.gif"]}`, report.CodeMalformedInput, "t/platen.json: `files` lists \"*.gif\", which is no file in t"},
		// A star does not cross a slash.
		{`{"files": ["*.woff2"]}`, report.CodeMalformedInput, "t/platen.json: `files` lists \"*.woff2\", which is no file in t"},
		{`{"files": ["[a"]}`, report.CodeMalformedInput, "t/platen.json: `files` lists \"[a\", which is no file, and not a pattern: syntax error in pattern"},
		{`{"files": ["../secret.txt"]}`, report.CodeMalformedInput, "t/platen.json: `files` lists \"../secret.txt\", and a file's name cannot leave the directory with `..`"},
		{`{"files": ["fonts\\a.woff2"]}`, report.CodeMalformedInput, "t/platen.json: `files` lists \"fonts\\\\a.woff2\", and a file's name is written with forward slashes, as fonts/a.woff2"},
		{`{"files": ["C:\\Users\\k\\logo.png"]}`, report.CodeMalformedInput, "t/platen.json: `files` lists \"C:\\\\Users\\\\k\\\\logo.png\", and a file's name is written with forward slashes, as C:/Users/k/logo.png"},
		{`{"files": ["/etc/passwd"]}`, report.CodeMalformedInput, "t/platen.json: `files` lists \"/etc/passwd\", and a file's name is a path from the document, not from the disk's root"},
		{`{"locale": "de-CH",}`, report.CodeInvalidJSON, "t/platen.json, line 1, column 20: invalid character '}' looking for beginning of object key string"},
		{`["locale"]`, report.CodeMalformedInput, "t/platen.json holds a list, and must hold an object: { ... }"},
	}
	for _, c := range cases {
		root := tree(t, map[string]string{"t/template.html": "<p>x</p>", "t/logo.png": "L", "t/fonts/a.woff2": "A", "t/platen.json": c.config, "secret.txt": "s"})
		_, e := build(t, root, "", "t", Options{})
		if e == nil {
			t.Errorf("%s: no error", c.config)
			continue
		}
		if e.Exit != exitcode.MalformedInput || e.Code != c.code || e.Detail != c.detail || e.File != "t/platen.json" {
			t.Errorf("%s:\n got exit %d, %s, %q\nwant exit 3, %s, %q", c.config, e.Exit, e.Code, e.Detail, c.code, c.detail)
		}
		if !strings.Contains(e.Hint, "nothing was sent") {
			t.Errorf("%s: the hint does not say nothing was sent: %q", c.config, e.Hint)
		}
	}
}

// travelling is the names of a body's files, in the order sent.
func travelling(t *testing.T, body *Body) string {
	t.Helper()
	raw, _ := body.Field("files")
	var got []string
	for _, part := range strings.Split(string(raw), `"name":"`)[1:] {
		got = append(got, part[:strings.Index(part, `"`)])
	}
	return strings.Join(got, " ")
}

// siblings is two template directories, an invoice and its German, that
// draw with one style sheet, one logo, one set of fonts and one data.
var siblings = map[string]string{
	"shared/style.css":     "h1 { color: navy }",
	"shared/logo.png":      "L",
	"shared/fonts/a.woff2": "A",
	"shared/data.json":     `{"n": 42}`,
	"shared/invoice.html":  "<h1>{{ n }}</h1>",
	"en/template.html":     "<h1>Invoice {{ n }}</h1>",
	"en/platen.json": `{"locale": "en-GB", "shared": {"style.css": "../shared/style.css", "logo.png": "../shared/logo.png",
		"fonts/": "../shared/fonts", "data.json": "../shared/data.json"}}`,
	"de/template.html": "<h1>Rechnung {{ n }}</h1>",
	"de/stamp.png":     "S",
	"de/platen.json":   `{"locale": "de-CH", "shared": {"style.css": "../shared/style.css", "logo.png": "../shared/logo.png"}}`,
}

// Sibling template directories draw with one copy of a file: platen.json's
// `shared` sends it by the name the document loads it by, as --file
// NAME=PATH does, and one named as a part is that part.
func TestPlatenJSONSharesFilesBetweenSiblings(t *testing.T) {
	root := tree(t, siblings)
	en := mustBuild(t, root, "", "en", Options{})
	if css, _ := en.Field("css"); string(css) != `"h1 { color: navy }"` || en.Places.CSS != "shared/style.css" {
		t.Errorf("en: css %s from %q", css, en.Places.CSS)
	}
	if data, _ := en.Field("data"); string(data) != `{"n": 42}` || en.Places.Data != "shared/data.json" {
		t.Errorf("en: data %s from %q", data, en.Places.Data)
	}
	if got := travelling(t, en); got != "fonts/a.woff2 logo.png" {
		t.Errorf("en: %s travel", got)
	}
	de := mustBuild(t, root, "", "de/", Options{})
	if css, _ := de.Field("css"); string(css) != `"h1 { color: navy }"` {
		t.Errorf("de: css %s", css)
	}
	if got := travelling(t, de); got != "logo.png stamp.png" {
		t.Errorf("de: %s travel", got)
	}
	// The path is from the directory, wherever the command runs.
	if again := mustBuild(t, filepath.Join(root, "de"), "", ".", Options{}); travelling(t, again) != "logo.png stamp.png" || again.Places.CSS != "../shared/style.css" {
		t.Errorf("from inside de: %s travel, css from %q", travelling(t, again), again.Places.CSS)
	}

	// What `shared` names travels whatever `files` says, and listing it
	// there too is no mistake.
	files := maps.Clone(siblings)
	files["de/platen.json"] = `{"files": ["logo.png"], "shared": {"logo.png": "../shared/logo.png"}}`
	if got := travelling(t, mustBuild(t, tree(t, files), "", "de", Options{})); got != "logo.png" {
		t.Errorf("files and shared: %s travel", got)
	}

	// The document itself may come from elsewhere.
	files["x/platen.json"] = `{"shared": {"template.html": "../shared/invoice.html", "data.json": "../shared/data.json"}}`
	x := mustBuild(t, tree(t, files), "", "x", Options{})
	if html, _ := x.Field("html"); string(html) != `"<h1>{{ n }}</h1>"` || x.Places.HTML != "shared/invoice.html" {
		t.Errorf("x: html %s from %q", html, x.Places.HTML)
	}
}

func TestPlatenJSONSharedRefusesWhatCannotBe(t *testing.T) {
	cases := []struct {
		shared string
		title  string
		detail string
	}{
		{`["logo.png"]`, "platen.json is not as it should be", "t/platen.json: " + sharedShape},
		{`{"logo.png": 7}`, "platen.json is not as it should be", "t/platen.json: " + sharedShape},
		{`{"../logo.png": "../shared/logo.png"}`, "platen.json is not as it should be",
			"t/platen.json: `shared` names \"../logo.png\", and a file's name cannot leave the directory with `..`"},
		{`{"platen.json": "../shared/p.json"}`, "platen.json is not as it should be",
			"t/platen.json: `shared` cannot name platen.json: it is the settings, which name the rest"},
		{`{"samples/a.json": "../shared/data.json"}`, "platen.json is not as it should be",
			"t/platen.json: `shared` names \"samples/a.json\", and samples/ is kept for a stored template's samples, which never travel"},
		{`{"logo.png": ""}`, "platen.json is not as it should be", "t/platen.json: `shared` gives \"logo.png\" no path"},
		{`{"logo.png": "..\\shared\\logo.png"}`, "platen.json is not as it should be",
			"t/platen.json: `shared` gives \"logo.png\" the path \"..\\\\shared\\\\logo.png\"; write it with forward slashes, as ../shared/logo.png"},
		{`{"logo.png": "/srv/shared/logo.png"}`, "platen.json is not as it should be",
			"t/platen.json: `shared` gives \"logo.png\" the path \"/srv/shared/logo.png\", from the disk's root; give it from this directory, as ../shared/logo.png, so that it holds on another machine"},
		// One file of a name: the directory's own, or another entry's.
		{`{"own.png": "../shared/logo.png"}`, "A file is named twice",
			"t/platen.json: `shared` sends ../shared/logo.png as \"own.png\", and t/own.png goes by that name too"},
		{`{"style.css": "../shared/style.css"}`, "A file is named twice",
			"t/platen.json: `shared` sends ../shared/style.css as \"style.css\", and t/style.css goes by that name too"},
		{`{"fonts": "../shared/fonts", "fonts/a.woff2": "../shared/logo.png"}`, "A file is named twice",
			"t/platen.json: `shared` sends ../shared/logo.png as \"fonts/a.woff2\", and shared/fonts goes by that name too"},
	}
	for _, c := range cases {
		files := maps.Clone(siblings)
		files["t/template.html"], files["t/style.css"], files["t/own.png"] = "<p>x</p>", "p {}", "O"
		files["t/platen.json"] = `{"shared": ` + c.shared + `}`
		_, e := build(t, tree(t, files), "", "t", Options{})
		if e == nil {
			t.Errorf("%s: no error", c.shared)
			continue
		}
		if e.Exit != exitcode.MalformedInput || e.Code != report.CodeMalformedInput || e.Title != c.title || e.Detail != c.detail || e.File != "t/platen.json" {
			t.Errorf("%s:\n got exit %d, %s, %q, %q\nwant exit 3, %q, %q", c.shared, e.Exit, e.Code, e.Title, e.Detail, c.title, c.detail)
		}
		if !strings.Contains(e.Hint, "nothing was sent") {
			t.Errorf("%s: the hint does not say nothing was sent: %q", c.shared, e.Hint)
		}
	}

	// A path to nothing says which platen.json named it, a part or a file.
	for _, name := range []string{"style.css", "logo.png"} {
		files := maps.Clone(siblings)
		files["t/template.html"] = "<p>x</p>"
		files["t/platen.json"] = `{"shared": {"` + name + `": "../shared/nope"}}`
		_, e := build(t, tree(t, files), "", "t", Options{})
		want := "shared/nope: no such file or directory; t/platen.json's `shared` sends it as \"" + name + "\""
		if e == nil || e.Exit != exitcode.File || e.Code != report.CodeUnreadableInput || e.Detail != want || e.File != "t/platen.json" {
			t.Errorf("%s from nowhere: got %+v, want %q", name, e, want)
		}
	}
}

func TestADirectoryWithNoTemplateSaysWhatOneHolds(t *testing.T) {
	root := tree(t, map[string]string{"t/index.html": "<p>x</p>", "t/data.json": "{}"})
	_, e := build(t, root, "", "t/", Options{})
	if e == nil || e.Exit != exitcode.File || e.Code != report.CodeUnreadableInput {
		t.Fatalf("got %+v", e)
	}
	if e.Detail != "t has no template.html, which is the document of a template directory" ||
		!strings.Contains(e.Hint, "template.html, and beside it may hold style.css, data.json, platen.json") {
		t.Errorf("detail %q, hint %q", e.Detail, e.Hint)
	}
}

// A link that leads out of the directory is refused before anything is
// read, whichever file it stands for; one that stays inside is a file.
func TestALinkOutOfTheDirectoryIsRefused(t *testing.T) {
	link := func(t *testing.T, target, at string) {
		t.Helper()
		if err := os.Symlink(target, at); err != nil {
			t.Skipf("no links here: %v", err)
		}
	}
	for _, name := range []string{"logo.png", "template.html", "style.css", "data.json", "platen.json", "img/deep.png"} {
		root := tree(t, map[string]string{"t/template.html": "<p>x</p>", "t/img/": "", "secret.txt": "{}"})
		at := filepath.Join(root, "t", filepath.FromSlash(name))
		_ = os.Remove(at)
		link(t, filepath.Join(root, "secret.txt"), at)
		_, e := build(t, root, "", "t", Options{})
		if e == nil || e.Exit != exitcode.File || e.Code != report.CodeFileOutside {
			t.Errorf("%s: got %+v, want file_outside", name, e)
			continue
		}
		if want := "t/" + name + " is a link to somewhere outside t; nothing of it was read"; e.Detail != want {
			t.Errorf("%s: detail %q, want %q", name, e.Detail, want)
		}
	}

	// A directory that is a link out is refused too, and nothing under
	// it is walked.
	root := tree(t, map[string]string{"t/template.html": "<p>x</p>", "elsewhere/a.png": "A"})
	link(t, filepath.Join(root, "elsewhere"), filepath.Join(root, "t", "img"))
	if _, e := build(t, root, "", "t", Options{}); e == nil || e.Code != report.CodeFileOutside {
		t.Errorf("a linked directory: got %+v", e)
	}

	// A link that stays inside is the file it points at.
	root = tree(t, map[string]string{"t/template.html": "<p>x</p>", "t/real/logo.png": "L"})
	link(t, filepath.Join("real", "logo.png"), filepath.Join(root, "t", "logo.png"))
	link(t, "real", filepath.Join(root, "t", "also"))
	body := mustBuild(t, root, "", "t", Options{})
	want := `{"html":"<p>x</p>","files":[{"name":"also/logo.png","data":"TA=="},{"name":"logo.png","data":"TA=="},{"name":"real/logo.png","data":"TA=="}]}`
	if got := string(body.JSON()); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}

	// A link back into its own parents has an end.
	root = tree(t, map[string]string{"t/template.html": "<p>x</p>", "t/a/x.png": "X"})
	link(t, "..", filepath.Join(root, "t", "a", "up"))
	if _, e := build(t, root, "", "t", Options{}); e == nil || !strings.Contains(e.Detail, "directories deep") {
		t.Errorf("a loop: got %+v", e)
	}

	// The directory itself may be reached through a link: it was named.
	root = tree(t, map[string]string{"real/template.html": "<p>x</p>", "real/logo.png": "L"})
	link(t, "real", filepath.Join(root, "t"))
	if got := string(mustBuild(t, root, "", "t", Options{}).JSON()); got != `{"html":"<p>x</p>","files":[{"name":"logo.png","data":"TA=="}]}` {
		t.Errorf("a linked root: got %s", got)
	}
}

func TestTextThatIsNotUTF8IsPlaced(t *testing.T) {
	latin1 := "<h1>Facture</h1>\n<p>n\xb0 42 pay\xe9e</p>\n"
	utf16 := "\xff\xfe<\x00p\x00>\x00"
	cases := []struct {
		name   string
		files  map[string]string
		input  string
		opt    Options
		title  string
		detail string
		file   string
		line   int
		col    int
	}{
		{"a document", map[string]string{"a.html": latin1}, "a.html", Options{},
			"The document is not UTF-8", "a.html, line 2, column 5: the byte 0xb0 is not UTF-8", "a.html", 2, 5},
		{"a directory's document", map[string]string{"t/template.html": latin1}, "t", Options{},
			"The document is not UTF-8", "t/template.html, line 2, column 5: the byte 0xb0 is not UTF-8", "t/template.html", 2, 5},
		{"a directory's style sheet", map[string]string{"t/template.html": "<p>", "t/style.css": "p{}\n/* caf\xe9 */"}, "t", Options{},
			"The style sheet is not UTF-8", "t/style.css, line 2, column 7: the byte 0xe9 is not UTF-8", "t/style.css", 2, 7},
		{"--css", map[string]string{"a.html": "<p>", "s.css": "\xe9"}, "a.html", Options{CSS: "s.css"},
			"The style sheet is not UTF-8", "s.css, line 1, column 1: the byte 0xe9 is not UTF-8", "s.css", 1, 1},
		{"--data", map[string]string{"a.html": "<p>", "d.json": "{\"name\": \"Zo\xeb\"}"}, "a.html", Options{Data: "d.json"},
			"The data is not UTF-8", "d.json, line 1, column 13: the byte 0xeb is not UTF-8", "d.json", 1, 13},
		{"a request", map[string]string{"r.json": "{\"html\": \"caf\xe9\"}"}, "r.json", Options{},
			"The request is not UTF-8", "r.json, line 1, column 14: the byte 0xe9 is not UTF-8", "r.json", 1, 14},
		{"--einvoice", map[string]string{"a.html": "<p>", "i.xml": "<a>\n<b>caf\xe9</b></a>"}, "a.html", Options{EInvoice: "i.xml", Profile: "EN 16931"},
			"The e-invoice's XML is not UTF-8", "i.xml, line 2, column 7: the byte 0xe9 is not UTF-8", "i.xml", 2, 7},
		// A character before the bad byte counts as one, not as its bytes.
		{"after a wide character", map[string]string{"a.html": "日本\xff"}, "a.html", Options{},
			"The document is not UTF-8", "a.html, line 1, column 3: the byte 0xff is not UTF-8", "a.html", 1, 3},
		{"UTF-16", map[string]string{"a.html": utf16}, "a.html", Options{},
			"The document is not UTF-8", "a.html is UTF-16 text", "a.html", 0, 0},
	}
	for _, c := range cases {
		_, e := build(t, tree(t, c.files), "", c.input, c.opt)
		if e == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if e.Exit != exitcode.MalformedInput || e.Code != report.CodeNotUTF8 || e.Title != c.title || e.Detail != c.detail || e.File != c.file {
			t.Errorf("%s: exit %d, %s, %q, %q, file %q", c.name, e.Exit, e.Code, e.Title, e.Detail, e.File)
		}
		if c.line == 0 {
			if e.Line != nil || e.Column != nil {
				t.Errorf("%s: a place where there is none", c.name)
			}
		} else if e.Line == nil || e.Column == nil || *e.Line != c.line || *e.Column != c.col {
			t.Errorf("%s: placed wrongly, want %d:%d", c.name, c.line, c.col)
		}
		if e.Hint != "save it as UTF-8; nothing was sent to the server" {
			t.Errorf("%s: hint %q", c.name, e.Hint)
		}
	}
}

func TestDataIsOneJSONObjectAsItWasWritten(t *testing.T) {
	good := map[string]string{
		"{}":                                 "{}",
		" {\"a\":1}\n\n":                     `{"a":1}`,
		"\xef\xbb\xbf{\"a\": 1.0}":           `{"a":1.0}`,
		`{"n": 1e400, "z": -0.0}`:            `{"n":1e400,"z":-0.0}`,
		`{"s": "<b> & \u00e9 \ud83d\ude00"}`: `{"s":"<b> & \u00e9 \ud83d\ude00"}`,
		"{\"a\": {\"a\": 1, \"a\": 2}}":      `{"a":{"a":1,"a":2}}`,
	}
	for written, sent := range good {
		root := tree(t, map[string]string{"a.html": "<p>", "d.json": written})
		body := mustBuild(t, root, "", "a.html", Options{Data: "d.json"})
		if got := string(body.JSON()); got != `{"html":"<p>","data":`+sent+`}` {
			t.Errorf("data %q was sent as %s, want %s", written, got, sent)
		}
	}
	bad := []struct {
		written, code, title, detail string
		line, col                    int
	}{
		{`[1, 2]`, report.CodeMalformedInput, "The data is not a JSON object", "d.json holds a list, and must hold an object: { ... }", 0, 0},
		{`"text"`, report.CodeMalformedInput, "The data is not a JSON object", "d.json holds a string, and must hold an object: { ... }", 0, 0},
		{`null`, report.CodeMalformedInput, "The data is not a JSON object", "d.json holds null, and must hold an object: { ... }", 0, 0},
		{`42`, report.CodeMalformedInput, "The data is not a JSON object", "d.json holds a number, and must hold an object: { ... }", 0, 0},
		{`true`, report.CodeMalformedInput, "The data is not a JSON object", "d.json holds true or false, and must hold an object: { ... }", 0, 0},
		{"", report.CodeInvalidJSON, "The data is not valid JSON", "d.json is empty", 0, 0},
		{" \n", report.CodeInvalidJSON, "The data is not valid JSON", "d.json is empty", 0, 0},
		{"{\n  \"a\": 1,\n  \"b\": oops\n}", report.CodeInvalidJSON, "The data is not valid JSON", "d.json, line 3, column 8: invalid character 'o' looking for beginning of value", 3, 8},
		{`{"a": 1`, report.CodeInvalidJSON, "The data is not valid JSON", "d.json, line 1, column 8: unexpected end of JSON input", 1, 8},
		{"{\"名前\": é}", report.CodeInvalidJSON, "The data is not valid JSON", "d.json, line 1, column 8: invalid character 'Ã' looking for beginning of value", 1, 8},
	}
	for _, c := range bad {
		root := tree(t, map[string]string{"a.html": "<p>", "d.json": c.written, "t/template.html": "<p>", "t/data.json": c.written})
		_, e := build(t, root, "", "a.html", Options{Data: "d.json"})
		if e == nil {
			t.Errorf("%q: no error", c.written)
			continue
		}
		// Go 1.27 names the whole character where 1.26 names its first
		// byte; the place is the same.
		detail := strings.Replace(e.Detail, "'é'", "'Ã'", 1)
		if e.Exit != exitcode.MalformedInput || e.Code != c.code || e.Title != c.title || detail != c.detail || e.File != "d.json" {
			t.Errorf("%q: exit %d, %s, %q, %q", c.written, e.Exit, e.Code, e.Title, e.Detail)
		}
		if (c.line == 0) != (e.Line == nil) || (e.Line != nil && (*e.Line != c.line || *e.Column != c.col)) {
			t.Errorf("%q: placed wrongly, want %d:%d", c.written, c.line, c.col)
		}
		// The same file as a directory's data.json fails the same way.
		if _, e2 := build(t, root, "", "t", Options{}); e2 == nil || e2.Code != c.code || e2.File != "t/data.json" {
			t.Errorf("%q as t/data.json: %+v", c.written, e2)
		}
	}
}

func TestARequestIsSentFieldForFieldAsItWasWritten(t *testing.T) {
	cases := []struct{ written, sent string }{
		// Its fields go in the server's order, whatever theirs was.
		{`{"scale": 0.25, "page": 2, "format": "png", "html": "<p>"}`, `{"html":"<p>","format":"png","page":2,"scale":0.25}`},
		// A field the server does not have is the server's to refuse, by
		// name: it goes after the ones it has, in name order.
		{`{"tempalte_id": "t_1", "html": "<p>", "also": [1, 2]}`, `{"html":"<p>","also":[1,2],"tempalte_id":"t_1"}`},
		// What it holds is not looked into: a wrong type is the server's too.
		{`{"html": 7, "data": [1], "files": "no"}`, `{"html":7,"data":[1],"files":"no"}`},
		// An escape stays the escape it was.
		{`{"html": "\u003cp\u003e caf\u00e9 \n"}`, `{"html":"\u003cp\u003e caf\u00e9 \n"}`},
		{"\xef\xbb\xbf{}", `{}`},
	}
	for _, c := range cases {
		body := mustBuild(t, "", c.written, "-", Options{})
		if got := string(body.JSON()); got != c.sent {
			t.Errorf("%s was sent as %s, want %s", c.written, got, c.sent)
		}
	}
	for written, want := range map[string]string{
		`[{"html": "<p>"}]`: "stdin holds a list, and must hold an object: { ... }",
		`{"html": "<p>",}`:  "stdin, line 1, column 16: invalid character '}' looking for beginning of object key string",
		``:                  "stdin is empty",
	} {
		_, e := build(t, "", written, "-", Options{})
		if e == nil || e.Exit != exitcode.MalformedInput || e.Detail != want || e.File != "stdin" || !strings.HasPrefix(e.Title, "The request is not ") {
			t.Errorf("%q: got %+v, want %q", written, e, want)
		}
	}
}

func TestAFlagReplacesThatPartOfWhatWasGiven(t *testing.T) {
	root := tree(t, map[string]string{
		"t/template.html": "<p>{{ a }}</p>",
		"t/style.css":     "p{}",
		"t/data.json":     `{"a": 1}`,
		"t/platen.json":   `{"locale": "en-GB", "time_zone": "Europe/London", "strict": true, "pdfa": "2b", "pdfua": "1", "forms": true, "document": {"created_at": "2026-01-01T00:00:00Z"}}`,
		"t/logo.png":      "old",
		"march.json":      `{"a": 3}`,
		"print.css":       "p{color:red}",
		"new/logo.png":    "new",
		"r.json":          `{"html": "<p>", "css": "p{}", "data": {"a": 1}, "locale": "en-GB", "strict": true, "document": {"created_at": "2026-01-01T00:00:00Z", "title": "kept"}, "files": [{"name": "logo.png", "data": "b2xk", "content_type": "image/png"}, {"name": "seal.svg", "data": "PHN2Zy8+"}]}`,
	})
	opt := Options{
		Data: "march.json", CSS: "print.css", Files: []string{"logo.png=new/logo.png"},
		Locale: strp("fr"), TimeZone: strp("Europe/Paris"), CreatedAt: strp("2026-03-01T00:00:00Z"), Strict: boolp(false),
		PDFA: strp("2u"), PDFUA: strp("1u"), Forms: boolp(false),
	}
	body := mustBuild(t, root, "", "t", opt)
	want := `{"html":"<p>{{ a }}</p>","css":"p{color:red}","data":{"a": 3},"locale":"fr","time_zone":"Europe/Paris",` +
		`"files":[{"name":"logo.png","data":"` + b64("new") + `"}],"strict":false,"document":{"created_at":"2026-03-01T00:00:00Z"},"pdfa":"2u","pdfua":"1u","forms":false}`
	want = strings.Replace(want, `{"a": 3}`, `{"a":3}`, 1)
	if got := string(body.JSON()); got != want {
		t.Errorf("over a directory:\n got %s\nwant %s", got, want)
	}
	if !samePlaces(body.Places, Places{HTML: "t/template.html", CSS: "print.css", Data: "march.json"}) {
		t.Errorf("places %+v", body.Places)
	}

	// Over a request: its own files stay, the one of the same name is
	// replaced, and what else its document says is kept.
	body = mustBuild(t, root, "", "r.json", opt)
	want = `{"html":"<p>","css":"p{color:red}","data":{"a":3},"locale":"fr","time_zone":"Europe/Paris",` +
		`"files":[{"name":"logo.png","data":"` + b64("new") + `"},{"name":"seal.svg","data":"PHN2Zy8+"}],` +
		`"strict":false,"document":{"created_at":"2026-03-01T00:00:00Z","title":"kept"},"pdfa":"2u","pdfua":"1u","forms":false}`
	if got := string(body.JSON()); got != want {
		t.Errorf("over a request:\n got %s\nwant %s", got, want)
	}
	if !samePlaces(body.Places, Places{HTML: "html", CSS: "print.css", Data: "march.json"}) {
		t.Errorf("places %+v", body.Places)
	}

	// Untouched, a request's files keep what they said of themselves.
	body = mustBuild(t, root, "", "r.json", Options{})
	if raw, _ := body.Field("files"); !strings.Contains(string(raw), `"content_type": "image/png"`) {
		t.Errorf("files: %s", raw)
	}
	// And one flag alone changes one thing.
	body = mustBuild(t, root, "", "t", Options{Data: "march.json"})
	if got := string(body.JSON()); !strings.Contains(got, `"data":{"a":3},"locale":"en-GB"`) || !strings.Contains(got, b64("old")) || !strings.HasSuffix(got, `,"pdfa":"2b","pdfua":"1","forms":true}`) {
		t.Errorf("--data alone: %s", got)
	}
}

// The name a --file is sent under is its path from the document's
// directory, or the one NAME= says.
func TestAFileIsNamedFromTheDocumentsDirectory(t *testing.T) {
	root := tree(t, map[string]string{
		"docs/invoice.html":      "<p>",
		"docs/logo.png":          "L",
		"docs/fonts/a.woff2":     "A",
		"docs/fonts/sub/b.woff2": "B",
		"docs/fonts/.DS_Store":   "x",
		"docs/fonts/proof.pdf":   "%PDF",
		"shared/seal.svg":        "S",
		"shared/template.html":   "a file like any other here",
		"t/template.html":        "<p>",
	})
	names := func(body *Body) string {
		raw, _ := body.Field("files")
		var got []string
		for _, part := range strings.Split(string(raw), `"name":"`)[1:] {
			got = append(got, part[:strings.Index(part, `"`)])
		}
		return strings.Join(got, " ")
	}
	cases := []struct {
		input string
		files []string
		want  string
	}{
		{"docs/invoice.html", []string{"docs/logo.png"}, "logo.png"},
		{"docs/invoice.html", []string{"docs/fonts/a.woff2"}, "fonts/a.woff2"},
		{"docs/invoice.html", []string{"docs/fonts"}, "fonts/a.woff2 fonts/sub/b.woff2"},
		{"docs/invoice.html", []string{"docs/fonts/"}, "fonts/a.woff2 fonts/sub/b.woff2"},
		{"docs/invoice.html", []string{"seal.svg=shared/seal.svg"}, "seal.svg"},
		{"docs/invoice.html", []string{"img/seal.svg=shared/seal.svg", "docs/logo.png"}, "img/seal.svg logo.png"},
		// A directory under a name: each file under that name.
		{"docs/invoice.html", []string{"assets=shared"}, "assets/seal.svg assets/template.html"},
		{"docs/invoice.html", []string{"type=docs/fonts/sub"}, "type/b.woff2"},
		// Over a directory, from the directory.
		{"t", []string{"t/../docs/logo.png"}, ""},
		{"t", []string{"logo.png=docs/logo.png"}, "logo.png"},
	}
	for _, c := range cases {
		body, e := build(t, root, "", c.input, Options{Files: c.files})
		if c.want == "" {
			if e == nil || e.Exit != exitcode.Usage || !strings.Contains(e.Detail, "is outside t, so the document has no name to load it by; say the name: --file logo.png=t/../docs/logo.png") {
				t.Errorf("%s --file %v: got %+v", c.input, c.files, e)
			}
			continue
		}
		if e != nil {
			t.Errorf("%s --file %v: %s", c.input, c.files, e)
			continue
		}
		if got := names(body); got != c.want {
			t.Errorf("%s --file %v: sent as %q, want %q", c.input, c.files, got, c.want)
		}
	}
	// From stdin, the document's directory is the working one.
	body := mustBuild(t, root, "<p>", "-", Options{As: "html", Files: []string{"docs/logo.png"}})
	if got := names(body); got != "docs/logo.png" {
		t.Errorf("from stdin: %q", got)
	}

	bad := map[string]string{
		"../outside.png=docs/logo.png": "--file ../outside.png=docs/logo.png: a file's name cannot leave the directory with `..`",
		`img\logo.png=docs/logo.png`:   `--file img\logo.png=docs/logo.png: a file's name is written with forward slashes, as img/logo.png`,
		`C:\logo.png=docs/logo.png`:    `--file C:\logo.png=docs/logo.png: a file's name is written with forward slashes, as C:/logo.png`,
		"C:/logo.png=docs/logo.png":    "--file C:/logo.png=docs/logo.png: a file's name is a path from the document, not from the disk's root",
		"/logo.png=docs/logo.png":      "--file /logo.png=docs/logo.png: a file's name is a path from the document, not from the disk's root",
		"a//b.png=docs/logo.png":       "--file a//b.png=docs/logo.png: a file's name has an empty part",
		"=docs/logo.png":               `--file takes PATH or NAME=PATH, and was given "=docs/logo.png"`,
		"logo.png=":                    `--file takes PATH or NAME=PATH, and was given "logo.png="`,
		"shared/seal.svg":              "--file shared/seal.svg is outside docs, so the document has no name to load it by; say the name: --file seal.svg=shared/seal.svg",
	}
	for spec, want := range bad {
		_, e := build(t, root, "", "docs/invoice.html", Options{Files: []string{spec}})
		if e == nil || e.Exit != exitcode.Usage || e.Code != report.CodeUsage || e.Detail != want {
			t.Errorf("--file %s:\n got %+v\nwant %q", spec, e, want)
		}
	}
	_, e := build(t, root, "", "docs/invoice.html", Options{Files: []string{"docs/nope.png"}})
	if e == nil || e.Exit != exitcode.File || e.Detail != "docs/nope.png: no such file or directory" {
		t.Errorf("a --file that is not there: %+v", e)
	}
	// A request whose files are not a list cannot be added to, nor one
	// whose files the server would refuse.
	_, e = build(t, root, `{"html":"<p>","files":"logo.png"}`, "-", Options{Files: []string{"docs/logo.png"}})
	if e == nil || e.Exit != exitcode.MalformedInput || e.Code != report.CodeMalformedInput {
		t.Errorf("--file over files that are no list: %+v", e)
	}
	_, e = build(t, root, `{"html":"<p>","files":[{"Name":"a.png","Data":""}]}`, "-", Options{Files: []string{"docs/logo.png"}})
	if e == nil || e.Detail != "--file adds to the input's `files`, and file 1 of `files` has `Data`, and a file's keys are name, data and content_type" {
		t.Errorf("--file over files the server refuses: %+v", e)
	}
}

func TestWhatCannotBeReadIsSaidInOneText(t *testing.T) {
	root := tree(t, map[string]string{"a.html": "<p>", "t/template.html": "<p>", "t/style.css/x": "a directory where a file should be"})
	cases := []struct {
		input string
		opt   Options
		want  string
	}{
		{"nope.html", Options{}, "nope.html: no such file or directory"},
		{"nope/", Options{}, "nope/: no such file or directory"},
		{"a.html", Options{Data: "nope.json"}, "nope.json: no such file or directory"},
		{"a.html", Options{CSS: "t"}, "t: is a directory"},
		{"t", Options{}, "t/style.css: is a directory"},
	}
	for _, c := range cases {
		_, e := build(t, root, "", c.input, c.opt)
		if e == nil || e.Exit != exitcode.File || e.Code != report.CodeUnreadableInput || e.Detail != c.want || e.Title != "The input could not be read" {
			t.Errorf("%s %+v:\n got %+v\nwant %q", c.input, c.opt, e, c.want)
		}
	}
}

func TestMistakesInTheFlagsAreUsage(t *testing.T) {
	root := tree(t, map[string]string{"a.html": "<p>", "d.json": "{}", "t/template.html": "<p>"})
	cases := []struct {
		input, stdin string
		opt          Options
		want         string
	}{
		{"a.html", "", Options{As: "pdf"}, `--as takes html, markdown or request, and was given "pdf"`},
		{"t", "", Options{As: "html"}, "--as says what a file or stdin is, and t is a directory"},
		{"-", "{}", Options{Data: "-"}, "stdin can be read once, and both INPUT and --data ask for it"},
		{"a.html", "{}", Options{Data: "-", CSS: "-"}, "stdin can be read once, and both --data and --css ask for it"},
		// One data file: only render takes a directory of them.
		{"a.html", "", Options{Data: "t"}, "--data t is a directory: give one data file; `platen render` and `platen validate` take a directory of them, a document each"},
	}
	for _, c := range cases {
		_, e := build(t, root, c.stdin, c.input, c.opt)
		if e == nil || e.Exit != exitcode.Usage || e.Code != report.CodeUsage || e.Detail != c.want {
			t.Errorf("%s %+v:\n got %+v\nwant %q", c.input, c.opt, e, c.want)
		}
	}
	// Either may come from stdin when INPUT does not.
	body := mustBuild(t, root, `{"a": 1}`, "a.html", Options{Data: "-"})
	if got := string(body.JSON()); got != `{"html":"<p>","data":{"a":1}}` || body.Places.Data != "stdin" {
		t.Errorf("--data -: %s, placed %q", got, body.Places.Data)
	}
	body = mustBuild(t, root, `p{}`, "a.html", Options{CSS: "-"})
	if got := string(body.JSON()); got != `{"html":"<p>","css":"p{}"}` {
		t.Errorf("--css -: %s", got)
	}
}

func TestCreatedAtOverADocumentThatIsNotAnObject(t *testing.T) {
	_, e := build(t, "", `{"html":"<p>","document":"2026"}`, "-", Options{CreatedAt: strp("2026-03-01T00:00:00Z")})
	if e == nil || e.Exit != exitcode.MalformedInput || e.Code != report.CodeMalformedInput {
		t.Errorf("got %+v", e)
	}
}

func TestSetPutsARendersOwnFieldsInTheirPlace(t *testing.T) {
	body := mustBuild(t, "", `{"html":"<p>","document":{"created_at":"2026-03-01T00:00:00Z"}}`, "-", Options{})
	body.Set("scale", []byte("0.25"))
	body.Set("page", []byte("2"))
	body.SetString("format", "png")
	want := `{"html":"<p>","document":{"created_at":"2026-03-01T00:00:00Z"},"format":"png","page":2,"scale":0.25}`
	if got := string(body.JSON()); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

func TestPlaceOfABadEscapeIsWhereEachGoSaysItIs(t *testing.T) {
	const wide = "\"\\u0\U00093bd1\""
	cases := []struct {
		data string
		at   int
		msg  string
		col  int
	}{
		{`"\u0x"`, 5, `invalid character 'x' in \u hexadecimal character escape`, 5},
		{`"\u0x"`, 6, "invalid escape sequence `\\u0x\"` in string", 2},
		{`{"a": "\u12G4"}`, 12, `invalid character 'G' in \u hexadecimal character escape`, 12},
		{`{"a": "\u12G4"}`, 13, "invalid escape sequence `\\u12G4` in string", 8},
		{`"\é"`, 3, `invalid escape sequence "\\\xc3" in string`, 2},
		{wide, 5, `invalid character 'ò' in \u hexadecimal character escape`, 5},
		{wide, 7, `invalid escape sequence "\\u0\xf2\x93\xaf" in string`, 2},
		// A message neither Go writes: the place is still a character's.
		{wide, 7, "something else", 5},
	}
	for _, c := range cases {
		if line, col := placeAt([]byte(c.data), c.at, c.msg); line != 1 || col != c.col {
			t.Errorf("placeAt(%q, %d, %q): line %d, column %d, want 1, %d", c.data, c.at, c.msg, line, col, c.col)
		}
	}
}

func TestValidName(t *testing.T) {
	for _, name := range []string{"logo.png", "fonts/brand.woff2", "a b/c d.png", "日本/ロゴ.png", "a..b/c", "..a", "img/a:b.png", strings.Repeat("x", 255)} {
		if err := validName(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	// And what the server refuses of a name besides (its nameFits): more
	// than 255 bytes, a control character, ? and #, a colon before the
	// first slash (t21, t37).
	for _, name := range []string{"", "/a", "../a", "a/../b", "a/..", "a//b", "./a", "a/./b", "a/", `a\b`, `C:\a`, "C:/a", "c:", "x:y.png",
		"ab:c.png", "1:2.png", strings.Repeat("x", 256), "a\x00b", "a\nb.png", "a\x7f", "a?b.png", "logo.png#x", "img/a?.png"} {
		if err := validName(name); err == nil {
			t.Errorf("%q passed as a name", name)
		}
	}
}

// A file whose name the server refuses is said by its own name before
// anything is sent, whether the walk or --file brings it (t21, t37).
func TestAFileTheServerRefusesIsNamedBeforeSending(t *testing.T) {
	// Windows gives no file a name with ? in it; # is refused for the same
	// reason, and Windows takes it.
	bad := "img/a?b.png"
	if runtime.GOOS == "windows" {
		bad = "img/a#b.png"
	}
	root := tree(t, map[string]string{"t/template.html": "<p>", "t/" + bad: "x", "u/template.html": "<p>", "extra/c#d.png": "y"})
	_, e := build(t, root, "", "t", Options{})
	if e == nil || e.Exit != exitcode.MalformedInput || e.Detail != `t/`+bad+` goes as "`+bad+`", and a file's name has ? or #, which a document's link reads as where its query or its fragment starts` {
		t.Errorf("the walk: %+v", e)
	}
	_, e = build(t, root, "", "u", Options{Files: []string{"extra=extra"}})
	if e == nil || e.Exit != exitcode.MalformedInput || !strings.HasPrefix(e.Detail, `extra/c#d.png goes as "extra/c#d.png", and`) {
		t.Errorf("--file: %+v", e)
	}
	// Left out by platen.json's files, it does not stop the rest.
	root = tree(t, map[string]string{"t/template.html": "<p>", "t/" + bad: "x", "t/logo.png": "L", "t/platen.json": `{"files": ["logo.png"]}`})
	mustBuild(t, root, "", "t", Options{})
}

// é two ways: composed, as an editor types it (NFC), and decomposed, as
// HFS+ wrote every name and as a copy or a zip from such a disk keeps it
// (NFD).
const (
	eNFC = "\u00e9"
	eNFD = "e\u0301"
)

// A file's name goes in NFC, which is how a document typed in an editor
// loads it: the server matches a name byte for byte, and a name kept
// decomposed was never found (t35). Each name that changes is noted.
func TestAFileIsSentByItsNameInNFC(t *testing.T) {
	const why = `: a file's name is sent in NFC, as a document names it`
	nfd, nfc := "caf"+eNFD+".png", "caf"+eNFC+".png"
	html := `<img src="` + nfc + `">`
	root := tree(t, map[string]string{
		"t/template.html": html, "t/" + nfd: "A", "t/img/" + nfc: "B",
		"l/template.html": html, "l/" + nfd: "A", "l/" + nfc + ".txt": "C", "l/platen.json": `{"files": ["` + nfc + `", "*.txt"]}`,
		"d/a.html": html, "d/" + nfd: "A", "d/fonts/" + nfd: "F",
	})
	cases := []struct {
		input string
		files []string
		want  string
		notes []string
	}{
		// The walk: the decomposed name goes composed; the composed one
		// as it is, unnoted.
		{"t", nil, `{"name":"` + nfc + `","data":"QQ=="},{"name":"img/` + nfc + `","data":"Qg=="}`,
			[]string{`t/` + nfd + ` goes as "caf\u00e9.png", not "cafe\u0301.png"` + why}},
		// platen.json's files, by the name as typed, and by a pattern.
		{"l", nil, `{"name":"` + nfc + `","data":"QQ=="},{"name":"` + nfc + `.txt","data":"Qw=="}`,
			[]string{`l/` + nfd + ` goes as "caf\u00e9.png", not "cafe\u0301.png"` + why}},
		// --file PATH, a directory, and NAME=PATH with NAME decomposed.
		{"d/a.html", []string{"d/" + nfd}, `{"name":"` + nfc + `","data":"QQ=="}`,
			[]string{`d/` + nfd + ` goes as "caf\u00e9.png", not "cafe\u0301.png"` + why}},
		{"d/a.html", []string{"d/fonts"}, `{"name":"fonts/` + nfc + `","data":"Rg=="}`,
			[]string{`d/fonts/` + nfd + ` goes as "fonts/caf\u00e9.png", not "fonts/cafe\u0301.png"` + why}},
		{"d/a.html", []string{"x/" + nfd + "=d/" + nfd}, `{"name":"x/` + nfc + `","data":"QQ=="}`,
			[]string{`d/` + nfd + ` goes as "x/caf\u00e9.png", not "x/cafe\u0301.png"` + why}},
	}
	for _, c := range cases {
		body := mustBuild(t, root, "", c.input, Options{Files: c.files})
		if got, _ := body.Field("files"); string(got) != "["+c.want+"]" {
			t.Errorf("%s %v: files %s\nwant [%s]", c.input, c.files, got, c.want)
		}
		if strings.Join(body.Notes, "\n") != strings.Join(c.notes, "\n") {
			t.Errorf("%s %v: notes %q\nwant %q", c.input, c.files, body.Notes, c.notes)
		}
	}

	// A whole request is sent as it was written, its names too.
	whole := `{"html":"x","files":[{"name":"` + nfd + `","data":""}]}`
	if body := mustBuild(t, root, whole, "-", Options{}); string(body.JSON()) != whole || body.Notes != nil {
		t.Errorf("a whole request: %s, notes %q", body.JSON(), body.Notes)
	}

	// Two files whose names are one in NFC cannot both go. Only a disk
	// that keeps a name's bytes holds both (not macOS's), so composed is
	// asked here directly as well.
	b := &builder{body: &Body{}}
	_, err := b.composed([]File{{Name: nfc}, {Name: nfd}}, "img", "t")
	var e *Error
	if !errors.As(err, &e) || e.Exit != exitcode.MalformedInput || e.Title != "Two files go by one name" ||
		e.Detail != `"t/caf\u00e9.png" and "t/cafe\u0301.png" are both "img/caf\u00e9.png" in NFC, the form a file's name is sent in` {
		t.Errorf("two names one in NFC: %v", err)
	}
	both := tree(t, map[string]string{"t/template.html": "<p>", "t/" + nfc: "A", "t/" + nfd: "B"})
	if entries, _ := os.ReadDir(filepath.Join(both, "t")); len(entries) == 3 {
		if _, e := build(t, both, "", "t", Options{}); e == nil || e.Title != "Two files go by one name" {
			t.Errorf("both on disk: %+v", e)
		}
	}
}

// --css-last goes at the end of the document, as its last <style> on
// lines of its own, so it wins a tie with the document's rules; a line
// the server counts from there on is the sheet's.
func TestCSSLastGoesAtTheEndOfTheDocument(t *testing.T) {
	root := tree(t, map[string]string{
		"a.html":          "<p>x</p>",
		"print.css":       "\xef\xbb\xbfp { color: red }\n\n",
		"brace.css":       `h1::after { content: "{{ n }}" }`,
		"t/template.html": "<h1>{{ n }}</h1>\n",
		"t/data.json":     `{"n": 1}`,
		"r.json":          `{"html": "<p>r</p>\n", "css": "p{}"}`,
		"close.css":       "p {}\n</STYLE><script>x()</script>",
		"endraw.css":      `p::after { content: "{% endraw %}" }`,
		"nohtml.json":     `{"html": 7}`,
	})
	body := mustBuild(t, root, "", "a.html", Options{CSS: "brace.css", CSSLast: "print.css"})
	if html, _ := body.Field("html"); string(html) != `"<p>x</p>\n<style>\np { color: red }\n</style>\n"` {
		t.Errorf("html %s", html)
	}
	if css, _ := body.Field("css"); !strings.Contains(string(css), "h1::after") {
		t.Errorf("--css is not kept beside it: %s", css)
	}
	if body.Places.LastCSS != "print.css" || body.Places.LastCSSLine != 3 {
		t.Errorf("places %+v", body.Places)
	}
	for line, want := range map[int]string{1: "a.html:1", 2: "a.html:2", 3: "print.css:1", 4: "print.css:2"} {
		if file, at := body.Places.InHTML(line); file+":"+strconv.Itoa(at) != want {
			t.Errorf("line %d is %s:%d, want %s", line, file, at, want)
		}
	}

	// In a template a sheet's braces are kept from Liquid, as css is;
	// without data, or without braces, there is nothing to keep them from.
	body = mustBuild(t, root, "", "t", Options{CSSLast: "brace.css"})
	if html, _ := body.Field("html"); string(html) != `"<h1>{{ n }}</h1>\n<style>{% raw %}\nh1::after { content: \"{{ n }}\" }\n{% endraw %}</style>\n"` {
		t.Errorf("a template: %s", html)
	}
	body = mustBuild(t, root, "", "a.html", Options{CSSLast: "brace.css"})
	if html, _ := body.Field("html"); strings.Contains(string(html), "raw") {
		t.Errorf("no data, and raw: %s", html)
	}
	body = mustBuild(t, root, "", "t", Options{CSSLast: "print.css"})
	if html, _ := body.Field("html"); strings.Contains(string(html), "raw") || body.Places.LastCSSLine != 3 {
		t.Errorf("no braces, and raw: %s, %+v", html, body.Places)
	}

	// A whole request's html takes it too, and stdin may give it.
	body = mustBuild(t, root, "p { margin: 0 }", "r.json", Options{CSSLast: "-"})
	if html, _ := body.Field("html"); string(html) != `"<p>r</p>\n<style>\np { margin: 0 }\n</style>\n"` || body.Places.LastCSS != "stdin" {
		t.Errorf("a request: %s, %+v", html, body.Places)
	}

	for _, c := range []struct{ input, sheet, want string }{
		{"a.html", "close.css", "close.css has </style in it, which would end the <style> it goes in"},
		{"t", "endraw.css", "endraw.css has Liquid's braces and endraw, so in a template it cannot be kept from being read as one"},
		{"nohtml.json", "print.css", "--css-last goes at the end of the document, and the request's `html` is not a string"},
	} {
		_, e := build(t, root, "", c.input, Options{CSSLast: c.sheet})
		if e == nil || e.Exit != exitcode.MalformedInput || e.Code != report.CodeMalformedInput || e.Detail != c.want || !strings.Contains(e.Hint, "nothing was sent") {
			t.Errorf("%s with %s: got %+v, want %q", c.input, c.sheet, e, c.want)
		}
	}
	if _, e := build(t, root, "{}", "a.html", Options{Data: "-", CSSLast: "-"}); e == nil || e.Detail != "stdin can be read once, and both --data and --css-last ask for it" {
		t.Errorf("stdin twice: %+v", e)
	}
}

// over is Options.Over from each part's JSON.
func over(parts map[string]string) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(parts))
	for k, v := range parts {
		out[k] = json.RawMessage(v)
	}
	return out
}

// Parts held in memory (an MCP tool's arguments) make a request by
// themselves, over an empty one, as they were written.
func TestPartsInMemoryAreARequest(t *testing.T) {
	body := mustBuild(t, "", "{}", "-", Options{Over: over(map[string]string{
		"html":      `"<h1>{{ n }}</h1>"`,
		"css":       `"h1{}"`,
		"data":      `{"n": 1250.50, "id": 9007199254740993123}`,
		"locale":    `"de-CH"`,
		"time_zone": `"Europe/Zurich"`,
		"strict":    `true`,
		"document":  `{"created_at": "2026-12-03T09:00:00Z"}`,
		"files":     `[{"name": "logo.png", "data": "` + b64(logo) + `", "content_type": "image/png"}]`,
	})})
	want := `{"html":"<h1>{{ n }}</h1>","css":"h1{}","data":{"n":1250.50,"id":9007199254740993123},"locale":"de-CH","time_zone":"Europe/Zurich",` +
		`"files":[{"name":"logo.png","data":"` + b64(logo) + `","content_type":"image/png"}],"strict":true,"document":{"created_at":"2026-12-03T09:00:00Z"}}`
	if got := string(body.JSON()); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	if body.Shape != Whole || !samePlaces(body.Places, Places{HTML: "html", CSS: "css", Data: "data"}) {
		t.Errorf("shape %s, places %+v", body.Shape, body.Places)
	}
}

// Over an input, each part goes as the option of that part does: files
// join the input's own, the document's keys go over the input's, and a
// file read from the disk wins its name.
func TestPartsInMemoryGoOverAnInput(t *testing.T) {
	root := tree(t, map[string]string{
		"t/template.html": "<p>{{ a }}</p>",
		"t/style.css":     "p{}",
		"t/data.json":     `{"a": 1}`,
		"t/platen.json":   `{"locale": "en-GB", "document": {"created_at": "2026-01-01T00:00:00Z"}}`,
		"t/logo.png":      "old",
		"new/seal.svg":    "disk",
		"r.json":          `{"html": "<p>", "document": {"created_at": "2026-01-01T00:00:00Z", "title": "kept"}, "files": [{"name": "logo.png", "data": "b2xk"}]}`,
	})
	parts := over(map[string]string{
		"data":     `{"a": 3}`,
		"css":      `"p{color:red}"`,
		"document": `{"created_at": "2026-03-01T00:00:00Z"}`,
		"files":    `[{"name": "seal.svg", "data": "` + b64("memory") + `"}, {"name": "stamp.png", "data": "` + b64("stamp") + `"}]`,
	})
	body := mustBuild(t, root, "", "t", Options{Over: parts, Files: []string{"seal.svg=new/seal.svg"}})
	want := `{"html":"<p>{{ a }}</p>","css":"p{color:red}","data":{"a":3},"locale":"en-GB",` +
		`"files":[{"name":"logo.png","data":"` + b64("old") + `"},{"name":"seal.svg","data":"` + b64("disk") + `"},{"name":"stamp.png","data":"` + b64("stamp") + `"}],` +
		`"document":{"created_at":"2026-03-01T00:00:00Z"}}`
	if got := string(body.JSON()); got != want {
		t.Errorf("over a directory:\n got %s\nwant %s", got, want)
	}
	if !samePlaces(body.Places, Places{HTML: "t/template.html", CSS: "css", Data: "data"}) {
		t.Errorf("places %+v", body.Places)
	}

	body = mustBuild(t, root, "", "r.json", Options{Over: parts})
	want = `{"html":"<p>","css":"p{color:red}","data":{"a":3},` +
		`"files":[{"name":"logo.png","data":"b2xk"},{"name":"seal.svg","data":"` + b64("memory") + `"},{"name":"stamp.png","data":"` + b64("stamp") + `"}],` +
		`"document":{"created_at":"2026-03-01T00:00:00Z","title":"kept"}}`
	if got := string(body.JSON()); got != want {
		t.Errorf("over a request:\n got %s\nwant %s", got, want)
	}
}

func TestPartsInMemoryThatAreNotAsTheServerTakesThem(t *testing.T) {
	for name, c := range map[string]struct{ stdin, part, value, want string }{
		"files not a list":       {`{}`, "files", `{"name": "a"}`, "`files` must be a list of files"},
		"a file with a path":     {`{}`, "files", `[{"name": "a.png", "path": "a.png"}]`, "file 1 of `files` has `path`"},
		"a file with no data":    {`{}`, "files", `[{"name": "a.png"}]`, "file 1 of `files` must have a `name` and its `data` in base64"},
		"document not an object": {`{}`, "document", `"2026"`, "`document` is a JSON object"},
		"over a bad document":    {`{"document": 3}`, "document", `{"created_at": "2026-03-01T00:00:00Z"}`, "`document` goes over the input's own, and the input's `document` is not a JSON object"},
		"over bad files":         {`{"files": 3}`, "files", `[]`, "`files` joins the input's own, and `files` must be a list of files"},
	} {
		_, e := build(t, "", c.stdin, "-", Options{Over: over(map[string]string{"html": `"<p>"`, c.part: c.value})})
		if e == nil || e.Exit != exitcode.MalformedInput || e.Code != report.CodeMalformedInput || !strings.Contains(e.Detail, c.want) || e.Hint != nothingSent {
			t.Errorf("%s: got %+v, want a detail with %q", name, e, c.want)
		}
	}
}

// --einvoice's file is sent whole, as the XML of the request's einvoice,
// beside the profile as it was typed, after pdfa and pdfua as the server
// lists its fields; < > & stay as they are, and nothing reads the XML.
func TestAnEInvoiceIsItsXMLWholeAndItsProfile(t *testing.T) {
	xml := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<rsm:CrossIndustryInvoice a=\"1\">Fish &amp; chips</rsm:CrossIndustryInvoice>\n"
	root := tree(t, map[string]string{"a.html": "<p>", "i.xml": xml})
	body := mustBuild(t, root, "", "a.html", Options{EInvoice: "i.xml", Profile: "EN 16931", PDFA: strp("3b"), PDFUA: strp("1")})
	want := `{"html":"<p>","pdfa":"3b","pdfua":"1","einvoice":{"xml":"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n` +
		`<rsm:CrossIndustryInvoice a=\"1\">Fish &amp; chips</rsm:CrossIndustryInvoice>\n","profile":"EN 16931"}}`
	if got := string(body.JSON()); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	// Over a request that has one, the option's is sent in its place.
	root = tree(t, map[string]string{"r.json": `{"html": "<p>", "einvoice": {"xml": "<old/>", "profile": "BASIC"}}`, "i.xml": "<new/>"})
	body = mustBuild(t, root, "", "r.json", Options{EInvoice: "i.xml", Profile: "EXTENDED"})
	// A profile alone keeps the input's XML, and with none in it has the
	// server write one.
	for in, want := range map[string]string{
		`{"html": "<p>", "einvoice": {"xml": "<old/>", "profile": "BASIC"}}`: `{"html":"<p>","einvoice":{"xml":"<old/>","profile":"EN 16931"}}`,
		`{"html": "<p>", "einvoice": {"profile": "BASIC"}}`:                  `{"html":"<p>","einvoice":{"profile":"EN 16931"}}`,
		`{"html": "<p>", "einvoice": 7}`:                                     `{"html":"<p>","einvoice":{"profile":"EN 16931"}}`,
		`{"html": "<p>"}`:                                                    `{"html":"<p>","einvoice":{"profile":"EN 16931"}}`,
	} {
		alone := tree(t, map[string]string{"r.json": in})
		if got := string(mustBuild(t, alone, "", "r.json", Options{Profile: "EN 16931"}).JSON()); got != want {
			t.Errorf("--profile alone over %s:\n got %s\nwant %s", in, got, want)
		}
	}
	if got := string(body.JSON()); got != `{"html":"<p>","einvoice":{"xml":"<new/>","profile":"EXTENDED"}}` {
		t.Errorf("over a request: %s", got)
	}
}

// samePlaces is whether two bodies' parts came from the same places, not
// counting where their files did, which TestEachFileSaysWhereOnDiskItWasRead
// holds.
func samePlaces(a, b Places) bool {
	a.Files, b.Files = nil, nil
	return reflect.DeepEqual(a, b)
}

// A partial the server names in a warning by its name among the
// request's files is printed as the file it was read from (platen t188):
// a template directory's own, a --file's, platen.json's shared. A whole
// request's own files have no place on disk, and keep their names.
func TestEachFileSaysWhereOnDiskItWasRead(t *testing.T) {
	root := tree(t, map[string]string{
		"t/template.html":     "{% render 'row' %}",
		"t/row.liquid":        "<p>{{ x }}</p>",
		"t/parts/foot.liquid": "<p>foot</p>",
		"common/brand.liquid": "<b>brand</b>",
		"t/platen.json":       `{"shared": {"brand.liquid": "../common/brand.liquid"}}`,
		"extra.liquid":        "<i>extra</i>",
	})
	body := mustBuild(t, root, "", "t", Options{Files: []string{"seal.liquid=extra.liquid"}})
	want := map[string]string{
		"row.liquid":        "t/row.liquid",
		"parts/foot.liquid": "t/parts/foot.liquid",
		"brand.liquid":      "common/brand.liquid",
		"seal.liquid":       "extra.liquid",
	}
	for name, from := range want {
		if got := body.Places.File(name); got != from {
			t.Errorf("%s was read from %q, want %q (all: %v)", name, got, from, body.Places.Files)
		}
	}

	whole := `{"html": "{% render 'row' %}", "files": [{"name": "row.liquid", "data": "eA=="}]}`
	body = mustBuild(t, root, whole, "-", Options{})
	if got := body.Places.File("row.liquid"); got != "row.liquid" || body.Places.Files != nil {
		t.Errorf("a whole request's file: %q, %v", got, body.Places.Files)
	}
}
