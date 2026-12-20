package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/examples"
	"github.com/kmoneil/platen-cli/internal/exitcode"
)

// offline is a world with no server to ask, working in dir.
func offline(dir string) *world {
	return &world{env: map[string]string{api.EnvBaseURL: "http://127.0.0.1:9"}, dir: dir}
}

// pack of unpack of a request is the request, after the one normalisation
// pack makes: for every example built in, byte for byte.
func TestPackOfUnpackIsTheRequest(t *testing.T) {
	for _, e := range examples.Builtin() {
		dir := t.TempDir()
		raw, _ := examples.Request(e.Slug)
		if err := os.WriteFile(filepath.Join(dir, "request.json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		w := offline(dir)
		if r := w.run(table, "unpack", "request.json", "-d", "t"); r.code != exitOK || r.stdout != "t\n" || r.stderr != "" {
			t.Errorf("%s: unpack: %+v", e.Slug, r)
			continue
		}
		want := w.run(table, "pack", "request.json")
		got := w.run(table, "pack", "t")
		if got.code != exitOK || got.stdout != want.stdout || got.stdout == "" {
			t.Errorf("%s: pack of the directory is not the request:\n%s\nwant:\n%s", e.Slug, got.stdout, want.stdout)
		}
		// And a second trip changes nothing.
		if err := os.WriteFile(filepath.Join(dir, "again.json"), []byte(got.stdout), 0o644); err != nil {
			t.Fatal(err)
		}
		w.run(table, "unpack", "again.json", "-d", "t2")
		if again := w.run(table, "pack", "t2"); again.stdout != got.stdout {
			t.Errorf("%s: a second trip changed it", e.Slug)
		}
	}
}

func TestPackPrintsWhatRenderWouldSend(t *testing.T) {
	dir := files(t, invoiceTree)
	w := offline(dir)
	r := w.run(table, "pack", "invoice", "--compact")
	if r.code != exitOK || r.stdout != invoiceRequest+"\n" || r.stderr != "" {
		t.Errorf("--compact: %+v", r)
	}
	r = w.run(table, "pack", "invoice/")
	want := "{\n" +
		"  \"html\": \"<h1>Invoice {{ invoice.number }}</h1>\\n\",\n" +
		"  \"data\": {\n    \"invoice\": {\n      \"number\": 42\n    }\n  },\n" +
		"  \"files\": [\n    {\n      \"name\": \"logo.png\",\n      \"data\": \"TA==\"\n    }\n  ],\n" +
		"  \"document\": {\n    \"created_at\": \"2026-12-03T09:00:00Z\"\n  }\n}\n"
	if r.stdout != want {
		t.Errorf("got:\n%s\nwant:\n%s", r.stdout, want)
	}
	// Any input shape, any of the input's options; < > and & as written.
	loose := files(t, map[string]string{"a.html": "<p>Tom & Jerry</p>", "d.json": `{"n": 1.50}`})
	r = offline(loose).run(table, "pack", "a.html", "--data", "d.json", "--locale", "de-CH", "--strict", "--compact")
	if r.stdout != `{"html":"<p>Tom & Jerry</p>","data":{"n":1.50},"locale":"de-CH","strict":true}`+"\n" {
		t.Errorf("a document with options: %s", r.stdout)
	}
	r = w.run(table, "pack", "invoice", "--json")
	if !strings.HasSuffix(r.stdout, `"error":null,"request":`+invoiceRequest+"}\n") {
		t.Errorf("--json: %s", r.stdout)
	}
	// What is wrong with the input is said as render says it.
	bad := files(t, map[string]string{"t/template.html": "<p>", "t/data.json": "[1]"})
	r = offline(bad).run(table, "pack", "t")
	if r.code != exitcode.MalformedInput.Int() || r.stdout != "" || !strings.Contains(r.stderr, "platen pack: The data is not a JSON object: t/data.json holds a list") {
		t.Errorf("bad data: %+v", r)
	}
	if r := w.run(table, "pack"); r.code != exitUsage || !strings.Contains(r.stderr, "needs the template to pack") {
		t.Errorf("no input: %+v", r)
	}
}

func TestUnpackWritesEachPartAsAFile(t *testing.T) {
	const req = `{
  "scale": 0.5, "format": "png", "page": 2, "tempalte_id": "t_1",
  "html": "<h1>{{ a }}</h1>\n<p>caf\u00e9 & co</p>\n",
  "css": "h1 { color: red }\n",
  "data": {"a": 1.50, "id": 9007199254740993123, "s": "\u00e9"},
  "locale": "de-CH", "time_zone": "Europe/Zurich", "strict": true,
  "document": {"created_at": "2026-12-03T09:00:00Z"},
  "pdfa": "2b", "pdfua": "1", "forms": true, "password": "open sesame",
  "files": [
    {"name": "logo.png", "data": "TA==", "content_type": "image/png"},
    {"name": "fonts/brand.woff2", "data": "d09GMg=="}
  ]
}`
	dir := files(t, map[string]string{"quote.json": req})
	w := offline(dir)
	r := w.run(table, "unpack", "quote.json")
	wantErr := "platen unpack: left out format, password, page, scale, tempalte_id, the content_type of logo.png: a template directory has no place for them\n"
	if r.code != exitOK || r.stdout != "quote\n" || r.stderr != wantErr {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	for name, want := range map[string]string{
		"template.html":     "<h1>{{ a }}</h1>\n<p>café & co</p>\n",
		"style.css":         "h1 { color: red }\n",
		"data.json":         "{\n  \"a\": 1.50,\n  \"id\": 9007199254740993123,\n  \"s\": \"\\u00e9\"\n}\n",
		"platen.json":       "{\n  \"locale\": \"de-CH\",\n  \"time_zone\": \"Europe/Zurich\",\n  \"document\": {\n    \"created_at\": \"2026-12-03T09:00:00Z\"\n  },\n  \"strict\": true,\n  \"pdfa\": \"2b\",\n  \"pdfua\": \"1\",\n  \"forms\": true\n}\n",
		"logo.png":          "L",
		"fonts/brand.woff2": "wOF2",
	} {
		got, err := os.ReadFile(filepath.Join(dir, "quote", filepath.FromSlash(name)))
		if err != nil || string(got) != want {
			t.Errorf("%s: %q, %v\nwant %q", name, got, err, want)
		}
	}
	if got := listing(t, filepath.Join(dir, "quote")); got != "data.json fonts/brand.woff2 logo.png platen.json style.css template.html" {
		t.Errorf("written: %s", got)
	}
	// The password is the call's, and is in no file written (t152).
	for _, name := range strings.Fields(listing(t, filepath.Join(dir, "quote"))) {
		if got, _ := os.ReadFile(filepath.Join(dir, "quote", filepath.FromSlash(name))); strings.Contains(string(got), "sesame") {
			t.Errorf("%s holds the password: %s", name, got)
		}
	}
	// What pack makes of it is the request without what was left out.
	r = w.run(table, "pack", "quote", "--compact")
	want := `{"html":"<h1>{{ a }}</h1>\n<p>café & co</p>\n","css":"h1 { color: red }\n","data":{"a":1.50,"id":9007199254740993123,"s":"\u00e9"},` +
		`"locale":"de-CH","time_zone":"Europe/Zurich","files":[{"name":"fonts/brand.woff2","data":"d09GMg=="},{"name":"logo.png","data":"TA=="}],` +
		`"strict":true,"document":{"created_at":"2026-12-03T09:00:00Z"},"pdfa":"2b","pdfua":"1","forms":true}` + "\n"
	if r.stdout != want {
		t.Errorf("packed again:\n%s\nwant:\n%s", r.stdout, want)
	}

	// From stdin, into -d; --json lists each file written.
	w.stdin = `{"html":"<p>"}`
	r = w.run(table, "unpack", "-", "-d", "deep/er/t/", "--json")
	if r.code != exitOK || !strings.Contains(r.stdout, `"outputs":[{"path":"deep/er/t/template.html","format":"","bytes":3,`) {
		t.Errorf("stdin: %+v", r)
	}
	if got := listing(t, filepath.Join(dir, "deep")); got != "er/t/template.html" {
		t.Errorf("only what the request has is written: %s", got)
	}
}

// A file the directory's walk would pass over is listed in platen.json,
// so it still travels.
func TestUnpackListsFilesThatWouldBePassedOver(t *testing.T) {
	const req = `{"html":"<p>","files":[{"name":"terms.pdf","data":"JVBERg=="},{"name":"logo.png","data":"TA=="},{"name":"samples/x.json","data":"e30="},{"name":".well-known/a","data":"YQ=="}]}`
	dir := files(t, map[string]string{"r.json": req})
	w := offline(dir)
	if r := w.run(table, "unpack", "r.json", "-d", "t"); r.code != exitOK {
		t.Fatalf("%+v", r)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "t", "platen.json"))
	if want := "{\n  \"files\": [\n    \".well-known/a\",\n    \"logo.png\",\n    \"samples/x.json\",\n    \"terms.pdf\"\n  ]\n}\n"; string(got) != want {
		t.Errorf("platen.json:\n%s", got)
	}
	r := w.run(table, "pack", "t", "--compact")
	want := `{"html":"<p>","files":[{"name":".well-known/a","data":"YQ=="},{"name":"logo.png","data":"TA=="},{"name":"samples/x.json","data":"e30="},{"name":"terms.pdf","data":"JVBERg=="}]}` + "\n"
	if r.stdout != want {
		t.Errorf("packed again:\n%s\nwant:\n%s", r.stdout, want)
	}
}

// A request from a stranger writes nothing outside the directory, and
// nothing at all when any name would.
func TestUnpackOfAHostileRequestWritesNothing(t *testing.T) {
	for _, name := range []string{"../evil.txt", "a/../../evil.txt", "/tmp/evil.txt", `C:\evil.txt`, "C:/evil.txt", `a\b.txt`, "", "a//b", "./a", "a/"} {
		quoted := strings.ReplaceAll(name, `\`, `\\`)
		req := `{"html":"<p>","css":"p{}","files":[{"name":"ok.png","data":"TA=="},{"name":"` + quoted + `","data":"TA=="}]}`
		dir := files(t, map[string]string{"in/r.json": req})
		r := offline(filepath.Join(dir, "in")).run(table, "unpack", "r.json", "-d", "t")
		if r.code != exitcode.File.Int() || r.stdout != "" || !strings.Contains(r.stderr, "(file_outside)\nat r.json\nnothing was written\n") ||
			!strings.HasPrefix(r.stderr, "platen unpack: A file's name leaves the directory: r.json: `files` has ") {
			t.Errorf("%q: %+v", name, r)
		}
		if got := listing(t, dir); got != "in/r.json" {
			t.Errorf("%q: written: %s", name, got)
		}
	}
	// Others that cannot be a directory, each with nothing written.
	for req, want := range map[string]string{
		`{"css":"p{}"}`:                                               "it has no `html`, and a template directory is a document and what goes with it",
		`{"html":7}`:                                                  "`html` is a number, and must be a string",
		`{"html":"<p>","data":[1]}`:                                   "`data` is a list, and must be an object",
		`{"html":"<p>","strict":1}`:                                   "`strict` is a number, and must be true or false",
		`{"html":"<p>","locale":[]}`:                                  "`locale` is a list, and must be a string",
		`{"html":"<p>","files":{}}`:                                   "`files` must be a list of files, each a `name` and its `data` in base64",
		`{"html":"<p>","files":[{"name":"a.png"}]}`:                   "file 1 of `files` must have a `name` and its `data` in base64",
		`{"html":"<p>","files":[{"name":"a.png","data":"***"}]}`:      "the `data` of a.png is not base64",
		`{"html":"<p>","files":[{"name":"style.css","data":"TA=="}]}`: "it has a file named style.css, which in a template directory is a part of the request and not a file of it",
		`{"html":"<p>","files":[{"name":"a","data":"TA=="},{"name":"a","data":"TA=="}]}`:                            "it has two files named a",
		`{"html":"<p>","files":[{"name":"a/b","data":"TA=="},{"name":"a.b","data":""},{"name":"a","data":"TA=="}]}`: "a is a file, and a/b is under it",
		// Found writing the fuzz targets (t21): each of these wrote a file
		// or two and then failed, or wrote one file over another.
		`{"html":"<p>","files":[{"name":"template.html/x","data":""}]}`:                    "it has a file named template.html/x, under template.html, which in a template directory is a part of the request and not a directory",
		`{"html":"<p>","files":[{"name":"Style.CSS","data":""}]}`:                          "it has a file named Style.CSS, which a disk that ignores case, as macOS's and Windows's do, takes for style.css, a part of the request",
		`{"html":"<p>","files":[{"name":"a.png","data":""},{"name":"A.png","data":""}]}`:   "it has files named A.png and a.png, which a disk that ignores case, as macOS's and Windows's do, holds as one",
		`{"html":"<p>","files":[{"name":"IMG","data":""},{"name":"img/a.png","data":""}]}`: "IMG is a file, and img/a.png is under it",
		// One Unicode normalisation apart, which APFS holds as one, and
		// which look the same unless escaped (t34).
		`{"html":"<p>","files":[{"name":"caf\u00e9.png","data":"QQ=="},{"name":"cafe\u0301.png","data":"Qg=="}]}`: `it has files named "cafe\u0301.png" and "caf\u00e9.png", which a disk that ignores case and Unicode normalisation (é as one character or as e and an accent), as macOS's does, holds as one`,
		`{"html":"<p>","files":[{"name":"Caf\u00c9/a.png","data":""},{"name":"cafe\u0301","data":""}]}`:           "cafe\u0301 is a file, and Caf\u00c9/a.png is under it",
		// The server refuses files[0].Name; Go's decoding took it for name.
		`{"html":"<p>","files":[{"Name":"a.png","data":""}]}`:   "file 1 of `files` has `Name`, and a file's keys are name, data and content_type",
		`{"html":"<p>","files":[{"name":7,"data":""}]}`:         "file 1 of `files` has a `name` that is not a string",
		`{"html":"<p>","files":[{"name":"a.png","data":null}]}`: "file 1 of `files` has a `data` that is not a string",
		// What the server refuses of a name, refused before anything is
		// written: a name too long for a disk wrote template.html first.
		`{"html":"<p>","files":[{"name":"` + strings.Repeat("0", 256) + `","data":""}]}`: "`files` has \"" + strings.Repeat("0", 256) + "\", and a file's name is 256 bytes, and the server takes 255 at most",
		`{"html":"<p>","files":[{"name":"a?b.png","data":""}]}`:                          "`files` has \"a?b.png\", and a file's name has ? or #, which a document's link reads as where its query or its fragment starts",
		`{"html":"<p>","files":[{"name":"ab:c/a.png","data":""}]}`:                       "`files` has \"ab:c/a.png\", and a file's name has a colon before its first slash, which a document's link reads as a scheme, as https is",
	} {
		dir := files(t, map[string]string{"r.json": req})
		r := offline(dir).run(table, "unpack", "r.json", "-d", "t")
		if r.code != exitcode.MalformedInput.Int() || r.stderr != "platen unpack: The request cannot be unpacked: r.json: "+want+" (malformed_input)\nat r.json\nnothing was written\n" {
			t.Errorf("%s: exit %d, stderr:\n%s", req, r.code, r.stderr)
		}
		if got := listing(t, dir); got != "r.json" {
			t.Errorf("%s: written: %s", req, got)
		}
	}
	dir := files(t, map[string]string{"r.json": "{\n  \"html\": \"<p>\",\n}"})
	r := offline(dir).run(table, "unpack", "r.json", "-d", "t")
	if r.code != exitcode.MalformedInput.Int() || !strings.Contains(r.stderr, "r.json, line 3, column 1:") || !strings.HasSuffix(r.stderr, "at r.json:3:1\nnothing was written\n") {
		t.Errorf("bad JSON: %+v", r)
	}
}

func TestUnpackRefusesADirectoryThatIsNotEmpty(t *testing.T) {
	const req = `{"html":"<p>new</p>","files":[{"name":"img/logo.png","data":"TA=="}]}`
	dir := files(t, map[string]string{"r.json": req, "t/template.html": "<p>old</p>", "t/notes.txt": "mine"})
	w := offline(dir)
	r := w.run(table, "unpack", "r.json", "-d", "t")
	want := "platen unpack: The directory is not empty: t holds 2 files already, and nothing was written (unwritable_output)\n" +
		"name a new directory with -d, or add --force to write into this one, replacing files of the same names\n"
	if r.code != exitcode.File.Int() || r.stdout != "" || r.stderr != want {
		t.Errorf("exit %d, stderr:\n%s", r.code, r.stderr)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "t", "template.html")); string(got) != "<p>old</p>" {
		t.Errorf("the file that was there is now %q", got)
	}
	// --force writes, says what it replaced, and leaves the rest.
	r = w.run(table, "unpack", "r.json", "-d", "t", "--force")
	if r.code != exitOK || r.stdout != "t\n" || r.stderr != "platen unpack: replaced t/template.html\n" {
		t.Errorf("--force: %+v", r)
	}
	if got := listing(t, filepath.Join(dir, "t")); got != "img/logo.png notes.txt template.html" {
		t.Errorf("after --force: %s", got)
	}
	// An empty directory needs no --force; a file where the directory
	// should be is said.
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := w.run(table, "unpack", "r.json", "-d", "empty"); r.code != exitOK {
		t.Errorf("an empty directory: %+v", r)
	}
	r = w.run(table, "unpack", "r.json", "-d", "r.json")
	if r.code != exitcode.File.Int() || !strings.Contains(r.stderr, "r.json: it is a file, and a directory is wanted (unwritable_output)") {
		t.Errorf("a file for -d: %+v", r)
	}
}

// With --force a link in the directory is not written through.
func TestUnpackDoesNotWriteThroughALink(t *testing.T) {
	const req = `{"html":"<p>","files":[{"name":"img/logo.png","data":"TA=="}]}`
	dir := files(t, map[string]string{"r.json": req, "t/keep.txt": "x", "elsewhere/keep.txt": "x"})
	if err := os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, "t", "img")); err != nil {
		t.Skipf("no links here: %v", err)
	}
	r := offline(dir).run(table, "unpack", "r.json", "-d", "t", "--force")
	if r.code != exitcode.File.Int() || !strings.Contains(r.stderr, "t/img is a link, and t/img/logo.png would be written through it; nothing was written (file_outside)") {
		t.Errorf("%+v", r)
	}
	if got := listing(t, dir); got != "elsewhere/keep.txt r.json t/img t/keep.txt" {
		t.Errorf("written: %s", got)
	}
}

func TestUnpackUsage(t *testing.T) {
	dir := files(t, map[string]string{"noext": `{"html":"<p>"}`})
	w := offline(dir)
	w.stdin = `{"html":"<p>"}`
	for _, c := range []struct {
		argv []string
		want string
	}{
		{nil, "takes one REQUEST, a JSON file or - for stdin, and was given 0"},
		{[]string{"-"}, "a request read from stdin has no name to call the directory: give `-d DIR`"},
		{[]string{"noext"}, "noext has no extension to take off for the directory's name: give `-d DIR`"},
	} {
		r := w.run(table, append([]string{"unpack"}, c.argv...)...)
		if r.code != exitUsage || !strings.HasPrefix(r.stderr, "platen unpack: "+c.want+"\n") {
			t.Errorf("unpack %v: %+v", c.argv, r)
		}
	}
	r := w.run(table, "unpack", "nope.json", "-d", "t")
	if r.code != exitcode.File.Int() || !strings.Contains(r.stderr, "nope.json: no such file or directory (unreadable_input)") {
		t.Errorf("a request that is not there: %+v", r)
	}
	if got := listing(t, dir); got != "noext" {
		t.Errorf("a mistake wrote something: %s", got)
	}
}

// The loop the guide teaches: an example as files, then validate.
func TestExamplesIntoADirectoryThenValidate(t *testing.T) {
	dir := t.TempDir()
	w := offline(dir)
	r := w.run(table, "examples", "page-numbers", "-d", "pn/", "--no-retry")
	if r.code != exitOK || r.stdout != "pn\n" || !strings.Contains(r.stderr, "so these are the ones built into platen") {
		t.Fatalf("%+v", r)
	}
	// The example's date is pinned, which its new owner is told at the time.
	if want := "note: pn/platen.json sets the document's date (`document.created_at`) to 2026-12-03, so the example makes the same bytes every time; for a document of your own, take that out and it is dated when it is made\n"; !strings.Contains(r.stderr, want) {
		t.Errorf("no note of the pinned date:\n%s", r.stderr)
	}
	if n := pinnedDateNote([]byte(`{"html":"<p>"}`), "d"); n != "" {
		t.Errorf("a note with no date set: %s", n)
	}
	if got := listing(t, dir); got != "pn/platen.json pn/template.html" {
		t.Errorf("written: %s", got)
	}
	s := serveRecordings(t, "validate_clean")
	pageNumbers, _ := examples.Request("page-numbers")
	if r := in(s, dir).run(table, "validate", "pn"); r.code != exitOK || r.stdout != "valid, 1 page, letter (default)\n" {
		t.Errorf("validate: %+v", r)
	}
	// What validate sent is the example, as pack normalises it.
	if err := os.WriteFile(filepath.Join(dir, "e.json"), pageNumbers, 0o644); err != nil {
		t.Fatal(err)
	}
	if want := w.run(table, "pack", "e.json", "--compact"); s.sent[0].body+"\n" != want.stdout {
		t.Errorf("sent:\n%s\nwant:\n%s", s.sent[0].body, want.stdout)
	}

	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"-d", "x"}, "-d writes one example as files: name it, as in `platen examples invoice -d invoice/`"},
		{[]string{"invoice", "--force"}, "--force goes with -d"},
	} {
		r := w.run(table, append([]string{"examples"}, c.argv...)...)
		if r.code != exitUsage || !strings.Contains(r.stderr, c.want) {
			t.Errorf("examples %v: %+v", c.argv, r)
		}
	}
	// A directory that is not empty is refused here as unpack refuses it.
	r = w.run(table, "examples", "page-numbers", "-d", "pn", "--no-retry")
	if r.code != exitcode.File.Int() || !strings.Contains(r.stderr, "platen examples: The directory is not empty: pn holds 2 files already") {
		t.Errorf("a second time: %+v", r)
	}
}

// unpack asks the disk for each name before it writes anything (t41). A
// name of 250 bytes, which the server and the disk take, is written: its
// temporary file's name was once built on it and past 255 bytes, after
// template.html was written. A name the server takes and macOS's disk
// refuses, with a code point Unicode has not assigned, writes nothing; a
// disk that takes it (Linux's, Windows's) has it written.
func TestUnpackAsksTheDiskBeforeWriting(t *testing.T) {
	long := strings.Repeat("a", 250)
	dir := files(t, map[string]string{"r.json": `{"html":"<p>","files":[{"name":"ok.png","data":"QQ=="},{"name":"` + long + `","data":"QQ=="}]}`})
	r := offline(dir).run(table, "unpack", "r.json", "-d", "t")
	if got := listing(t, dir); r.code != exitOK || got != "r.json t/"+long+" t/ok.png t/template.html" {
		t.Errorf("a 250-byte name: exit %d, stderr %q, written: %s", r.code, r.stderr, got)
	}

	dir = files(t, map[string]string{"r.json": `{"html":"<p>","files":[{"name":"ok.png","data":"QQ=="},{"name":"z/a\u0378b","data":"QQ=="}]}`})
	r = offline(dir).run(table, "unpack", "r.json", "-d", "t")
	if r.code == exitOK && runtime.GOOS != "darwin" {
		return
	}
	want := `platen unpack: The disk refuses a file's name: "t/z/a\u0378b": illegal byte sequence, and nothing was written (unwritable_output)` + "\n" +
		"macOS's disk takes no name with a character Unicode has not assigned, as U+0378, or a noncharacter, as U+FFFE: rename the file in the request\n"
	if r.code != exitcode.File.Int() || r.stdout != "" || r.stderr != want {
		t.Errorf("exit %d, stdout %q, stderr:\n%s\nwant:\n%s", r.code, r.stdout, r.stderr, want)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("written: %v", entries)
	}
}

// A file platen.json's `shared` names from a sibling directory travels as
// one in the directory does: render, test and pack send the one request,
// and test --update keeps `shared` as it was.
func TestSharedFilesTravelWithEveryCommand(t *testing.T) {
	dir := files(t, map[string]string{
		"shared/style.css": "h1 { color: navy }",
		"shared/logo.png":  "L",
		"en/template.html": "<h1>Invoice</h1>",
		"en/platen.json": `{"document": {"created_at": "2026-12-03T09:00:00Z"},
  "shared": {"style.css": "../shared/style.css", "logo.png": "../shared/logo.png"}}`,
	})
	want := `{"html":"<h1>Invoice</h1>","css":"h1 { color: navy }","files":[{"name":"logo.png","data":"TA=="}],` +
		`"document":{"created_at":"2026-12-03T09:00:00Z"}}`
	if r := offline(dir).run(table, "pack", "en", "--compact"); r.code != exitOK || r.stdout != want+"\n" || r.stderr != "" {
		t.Errorf("pack: %+v\nwant %s", r, want)
	}

	s := serveRecordings(t, "render_clean")
	if r := in(s, dir).run(table, "render", "en", "-o", "en.pdf"); r.code != exitOK || len(s.sent) != 1 || s.sent[0].body != want {
		t.Errorf("render: %+v, sent %+v", r, s.sent)
	}

	d := serveDrawer(t, &drawer{renderer: "r1", pages: 1})
	w := &world{env: map[string]string{api.EnvBaseURL: d.url}, dir: dir}
	if r := w.run(table, "test", "--update", "en"); r.code != exitOK || len(d.bodies) != 1 || d.bodies[0] != want {
		t.Errorf("test --update: %+v, sent %q", r, d.bodies)
	}
	config, _ := os.ReadFile(filepath.Join(dir, "en", "platen.json"))
	if !strings.Contains(string(config), `"shared": {`) || !strings.Contains(string(config), `"logo.png": "../shared/logo.png"`) {
		t.Errorf("platen.json after --update:\n%s", config)
	}
}

// --set, --unset and --repeat change the data for the call, in the order
// they were typed, whichever each is; one that cannot be made is a mistake
// in the call, with nothing printed.
func TestPackChangesTheDataAsTheOptionsSay(t *testing.T) {
	dir := files(t, map[string]string{
		"t/template.html": "<p>{{ a }}</p>", "t/data.json": `{"a": 1, "rows": [{"n": 1}, {"n": 2}], "gone": true}`,
	})
	w := offline(dir)
	r := w.run(table, "pack", "t", "--compact", "--repeat", "rows=3", "--set", "rows.2.n=9", "--unset", "gone", "--set", "name=Ada")
	want := `{"html":"<p>{{ a }}</p>","data":{"a":1,"rows":[{"n":1},{"n":2},{"n":9}],"name":"Ada"}}` + "\n"
	if r.code != exitOK || r.stdout != want || r.stderr != "" {
		t.Errorf("%+v\nwant %s", r, want)
	}
	// The other order comes to the same here, by another way: rows.2 is
	// the place after the last, so --set adds the row, and --repeat then
	// finds three.
	r = w.run(table, "pack", "t", "--set", "rows.2.n=9", "--repeat", "rows=3", "--compact")
	if r.code != exitOK || !strings.Contains(r.stdout, `"rows":[{"n":1},{"n":2},{"n":9}]`) {
		t.Errorf("set then repeat: %+v", r)
	}
	r = w.run(table, "pack", "t", "--unset", "gon")
	if r.code != int(exitcode.Usage) || r.stdout != "" ||
		r.stderr != "platen pack: --unset gon: the data has no gon; did you mean `gone`?\nrun `platen help pack` for how it is called\n" {
		t.Errorf("a field that is not there: %+v", r)
	}
	for _, command := range []string{"render", "validate", "pack", "merge"} {
		help := w.run(table, "help", command).stdout
		for _, option := range []string{"  --set PATH=VALUE ", "  --unset PATH ", "  --repeat PATH=N "} {
			if !strings.Contains(help, option) {
				t.Errorf("help %s has no %q", command, option)
			}
		}
	}
}

// A Markdown file is an input like the others: pack prints the request it
// makes, in the theme asked for, and render names the PDF after it.
func TestAMarkdownFileIsAnInput(t *testing.T) {
	dir := files(t, map[string]string{"notes.md": "---\ntitle: Notes\n---\n# Heading\n", "a.html": "<p>"})
	w := offline(dir)
	r := w.run(table, "pack", "notes.md", "--theme", "letter", "--compact")
	if r.code != exitOK || r.stderr != "" || !strings.Contains(r.stdout, `<main>{{ body | markdown }}</main>`) ||
		!strings.Contains(r.stdout, `/* letter: `) || !strings.Contains(r.stdout, `"data":{"body":"# Heading\n","lang":"en","title":"Notes"}`) {
		t.Errorf("%+v", r)
	}
	r = w.run(table, "pack", "a.html", "--theme", "letter")
	if r.code != int(exitcode.Usage) || !strings.HasPrefix(r.stderr, "platen pack: --theme is the style sheet of a Markdown file, and a.html is not one") {
		t.Errorf("--theme on HTML: %+v", r)
	}
	for command, says := range map[string]string{
		"render": "  a .md file     Markdown", "validate": "  a .md file     Markdown", "pack": "  a .md file     Markdown", "merge": "a Markdown file or a document as HTML",
	} {
		if help := w.run(table, "help", command).stdout; !strings.Contains(help, "  --theme NAME ") || !strings.Contains(help, says) {
			t.Errorf("help %s does not say what a Markdown file is", command)
		}
	}
}

// --data takes a sheet as the data's rows, one file as the data whole and
// any number of files by name.
func TestDataIsASheetOrFilesByName(t *testing.T) {
	dir := files(t, map[string]string{"a.html": "<p>{{ rows }}</p>", "q4.csv": "month,v\nOct,1\n", "co.json": `{"name": "Acme"}`})
	w := offline(dir)
	r := w.run(table, "pack", "a.html", "--data", "q4.csv", "--compact")
	if r.code != exitOK || r.stdout != `{"html":"<p>{{ rows }}</p>","data":{"rows":[{"month":"Oct","v":1}]}}`+"\n" {
		t.Errorf("a sheet: %+v", r)
	}
	r = w.run(table, "pack", "a.html", "--data", "co.json", "--data", "sales=q4.csv", "--data=co=co.json", "--compact")
	if r.code != exitOK || r.stdout != `{"html":"<p>{{ rows }}</p>","data":{"name":"Acme","sales":[{"month":"Oct","v":1}],"co":{"name":"Acme"}}}`+"\n" {
		t.Errorf("by name: %+v", r)
	}
	r = w.run(table, "pack", "a.html", "--data", "co.json", "--data", "q4.csv")
	if r.code != int(exitcode.Usage) || !strings.Contains(r.stderr, "one file is the data whole, and co.json is it already: give another as NAME=FILE, under a name in the data") {
		t.Errorf("two files whole: %+v", r)
	}
}

// --einvoice puts the XML in the request whole, with its profile: pack
// shows what render sends. merge has no --einvoice, since an e-invoice is
// one invoice's PDF and the server refuses one in a merge.
func TestAnEInvoiceGoesInTheRequestAndNotInAMerge(t *testing.T) {
	dir := files(t, map[string]string{"a.html": "<title>Invoice</title>", "i.xml": "<rsm:CrossIndustryInvoice/>\n"})
	r := offline(dir).run(table, "pack", "a.html", "--compact", "--einvoice", "i.xml", "--profile", "EN 16931", "--pdfa", "3b")
	want := `{"html":"<title>Invoice</title>","pdfa":"3b","einvoice":{"xml":"<rsm:CrossIndustryInvoice/>\n","profile":"EN 16931"}}` + "\n"
	if r.code != exitOK || r.stdout != want || r.stderr != "" {
		t.Errorf("%+v\nwant %s", r, want)
	}
	// --profile alone: the server writes the XML from the data (t157).
	r = offline(dir).run(table, "pack", "a.html", "--compact", "--profile", "EN 16931")
	if want := `{"html":"<title>Invoice</title>","einvoice":{"profile":"EN 16931"}}` + "\n"; r.code != exitOK || r.stdout != want || r.stderr != "" {
		t.Errorf("--profile alone: %+v\nwant %s", r, want)
	}
	r = offline(dir).run(table, "pack", "a.html", "--einvoice", "gone.xml", "--profile", "EN 16931")
	if r.code != exitcode.File.Int() || !strings.Contains(r.stderr, "gone.xml") {
		t.Errorf("a missing XML: %+v", r)
	}
	r = offline(dir).run(table, "merge", "a.html", "a.html", "-o", "b.pdf", "--einvoice", "i.xml")
	if r.code != exitUsage || !strings.Contains(r.stderr, "unknown option `--einvoice`") {
		t.Errorf("merge --einvoice: %+v", r)
	}
}
