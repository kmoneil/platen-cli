package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
)

// drawer is a server whose verdict on a body has the SHA-256 of the body
// itself, so the same directory is the same hash and an edit is another;
// drawn by renderer, of pages pages. A body that has "numbr" in it has a
// warning, one with "{% if" is not valid Liquid, and the validation after
// limitAfter of them (0 for never) is refused for the minute.
type drawer struct {
	renderer   string
	pages      int
	noHash     bool
	limitAfter int

	mu     sync.Mutex
	asked  []string
	bodies []string
	url    string
}

func serveDrawer(t *testing.T, d *drawer) *drawer {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		d.mu.Lock()
		d.asked = append(d.asked, r.URL.Path)
		d.bodies = append(d.bodies, string(body))
		n := len(d.asked)
		d.mu.Unlock()
		switch {
		case r.URL.Path == "/v1/render":
			apitest.Load(t, "render_png").Write(w)
		case r.URL.Path != "/v1/validate":
			http.NotFound(w, r)
		case d.limitAfter > 0 && n > d.limitAfter:
			apitest.Load(t, "rate_limited").Write(w)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(d.verdict(body)))
		}
	}))
	t.Cleanup(srv.Close)
	d.url = srv.URL
	return d
}

func (d *drawer) verdict(body []byte) string {
	if bytes.Contains(body, []byte("{% if")) {
		return `{"valid":false,"error":{"code":"template_invalid","title":"The template is not valid Liquid","detail":"html, line 1, column 1: if is never closed","line":1,"column":1},` +
			`"warnings":[],"warnings_dropped":0,"pages":0,"size":null,"sha256":null,"render_ms":3,"renderer":"` + d.renderer + `"}`
	}
	warnings := "[]"
	if bytes.Contains(body, []byte("numbr")) {
		warnings = `[{"code":"field_missing","message":"the data has no invoice.numbr; nothing was printed for it","subject":"invoice.numbr","line":1,"column":5}]`
	}
	sum := sha256.Sum256(body)
	hash := `"` + hex.EncodeToString(sum[:]) + `"`
	if d.noHash {
		hash = "null"
	}
	return fmt.Sprintf(`{"valid":true,"error":null,"warnings":%s,"warnings_dropped":0,"pages":%d,"size":4000,"sha256":%s,"render_ms":3,"renderer":%q}`,
		warnings, d.pages, hash, d.renderer)
}

func (d *drawer) paths() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.asked, " ")
}

// datedConfig is a platen.json that sets the document's date.
const datedConfig = "{\n  \"locale\": \"en-GB\",\n  \"document\": {\"created_at\": \"2026-12-03T09:00:00Z\"}\n}\n"

// hashOf is the hash the drawer gives a directory, as test sends it.
func hashOf(t *testing.T, w *world, dir string) string {
	t.Helper()
	r := w.run(table, "pack", dir, "--compact")
	if r.code != exitOK {
		t.Fatalf("pack %s: %+v", dir, r)
	}
	sum := sha256.Sum256([]byte(strings.TrimSuffix(r.stdout, "\n")))
	return hex.EncodeToString(sum[:])
}

func TestTestNewThenHeldThenSame(t *testing.T) {
	d := serveDrawer(t, &drawer{renderer: "r1", pages: 1})
	dir := files(t, map[string]string{"inv/template.html": "<h1>Invoice</h1>", "inv/platen.json": datedConfig})
	w := &world{env: map[string]string{api.EnvBaseURL: d.url}, dir: dir}
	hash := hashOf(t, w, "inv")

	r := w.run(table, "test", "inv")
	if r.code != 10 || r.stdout != "inv: new: nothing is held; `platen test --update inv` holds the document as it is drawn now (1 page)\n" || r.stderr != "" {
		t.Fatalf("new: %+v", r)
	}
	r = w.run(table, "test", "--update", "inv")
	if r.code != exitOK || r.stdout != "inv: held: 1 page, sha256 "+hash[:12]+"\n" {
		t.Fatalf("--update: %+v", r)
	}
	// What is held is written into platen.json, the rest as it was.
	want := "{\n  \"locale\": \"en-GB\",\n  \"document\": {\n    \"created_at\": \"2026-12-03T09:00:00Z\"\n  },\n" +
		"  \"test\": {\n    \"sha256\": \"" + hash + "\",\n    \"pages\": 1,\n    \"renderer\": \"r1\"\n  }\n}\n"
	config := filepath.Join(dir, "inv", "platen.json")
	if got, _ := os.ReadFile(config); string(got) != want {
		t.Errorf("platen.json:\n%s\nwant:\n%s", got, want)
	}
	if r := w.run(table, "test", "inv"); r.code != exitOK || r.stdout != "inv: same\n" || r.stderr != "" {
		t.Errorf("same: %+v", r)
	}
	// Held again with nothing changed, it is left as it is.
	before, _ := os.Stat(config)
	if r := w.run(table, "test", "--update", "inv"); r.code != exitOK || r.stdout != "inv: same\n" {
		t.Errorf("--update of the same: %+v", r)
	}
	if after, _ := os.Stat(config); !after.ModTime().Equal(before.ModTime()) {
		t.Error("platen.json was written again with nothing changed")
	}
	// What is held is never sent, and only validations were asked.
	for _, body := range d.bodies {
		if strings.Contains(body, `"test"`) || strings.Contains(body, hash) {
			t.Errorf("sent what is held: %s", body)
		}
	}
	if strings.Contains(d.paths(), "/v1/render") {
		t.Errorf("a document was made: %s", d.paths())
	}
}

func TestTestSaysWhatChanged(t *testing.T) {
	d := serveDrawer(t, &drawer{renderer: "r1", pages: 1})
	dir := files(t, map[string]string{"inv/template.html": "<h1>Invoice</h1>", "inv/platen.json": datedConfig})
	w := &world{env: map[string]string{api.EnvBaseURL: d.url}, dir: dir}
	w.run(table, "test", "--update", "inv")
	held := hashOf(t, w, "inv")

	if err := os.WriteFile(filepath.Join(dir, "inv", "template.html"), []byte("<h1>Invoice, changed</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := hashOf(t, w, "inv")
	r := w.run(table, "test", "inv")
	if r.code != 10 || r.stdout != "inv: changed: sha256 "+now[:12]+", where "+held[:12]+" is held\n" || r.stderr != "" {
		t.Errorf("changed: %+v", r)
	}
	d.pages = 2
	r = w.run(table, "test", "inv")
	if r.stdout != "inv: changed: 2 pages and sha256 "+now[:12]+", where 1 page and "+held[:12]+" are held\n" {
		t.Errorf("changed pages: %q", r.stdout)
	}
	// A new renderer is said apart from a new document.
	d.renderer, d.pages = "r2", 1
	r = w.run(table, "test", "inv")
	if r.code != 10 || r.stdout != "inv: changed: the renderer changed from r1 to r2, and the document with it: sha256 "+now[:12]+", where "+held[:12]+" is held\n" {
		t.Errorf("a new renderer and a new document: %q", r.stdout)
	}
	if err := os.WriteFile(filepath.Join(dir, "inv", "template.html"), []byte("<h1>Invoice</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = w.run(table, "test", "inv")
	if r.code != exitOK || r.stdout != "inv: same, though the renderer changed from r1 to r2; --update holds the new one\n" {
		t.Errorf("a new renderer, the same bytes: %+v", r)
	}
	if r := w.run(table, "test", "--update", "inv"); r.stdout != "inv: held: 1 page, sha256 "+held[:12]+"\n" {
		t.Errorf("--update of a new renderer: %q", r.stdout)
	}
	if r := w.run(table, "test", "inv"); r.stdout != "inv: same\n" {
		t.Errorf("after: %q", r.stdout)
	}
}

// Several directories: a line each in order, and the exit of the worst.
func TestTestSeveralDirectories(t *testing.T) {
	d := serveDrawer(t, &drawer{renderer: "r1", pages: 1})
	dir := files(t, map[string]string{
		"a/template.html": "<h1>A</h1>", "a/platen.json": datedConfig,
		"b/template.html": "<h1>B {{ invoice.numbr }}</h1>", "b/data.json": "{}", "b/platen.json": datedConfig,
		"c/template.html": "<h1>C</h1>", "c/platen.json": datedConfig,
	})
	w := &world{env: map[string]string{api.EnvBaseURL: d.url}, dir: dir}
	if r := w.run(table, "test", "--update", "a", "b"); r.code != 4 || !strings.HasPrefix(r.stdout, "a: held") || !strings.Contains(r.stdout, "\nb: held") {
		t.Fatalf("--update with a warning: %+v", r)
	}
	// Both the same, and one with a warning: 4, with the warning's place.
	r := w.run(table, "test", "a", "b")
	if r.code != 4 || r.stdout != "a: same\nb: same\n" ||
		r.stderr != "warning field_missing b/template.html:1:5: the data has no invoice.numbr; nothing was printed for it\n" {
		t.Errorf("same, with a warning: %+v", r)
	}
	// And one new: 10.
	r = w.run(table, "test", "a", "b", "c")
	if r.code != 10 || !strings.HasSuffix(r.stdout, "\nc: new: nothing is held; `platen test --update c` holds the document as it is drawn now (1 page)\n") {
		t.Errorf("one new: %+v", r)
	}
	// One that fails gives its exit, and the rest are tested still.
	if err := os.WriteFile(filepath.Join(dir, "a", "template.html"), []byte("<p>{% if x %}"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = w.run(table, "test", "a", "c")
	if r.code != 3 || r.stdout != "a: failed: The template is not valid Liquid (template_invalid)\nc: new: nothing is held; `platen test --update c` holds the document as it is drawn now (1 page)\n" ||
		!strings.Contains(r.stderr, "at a/template.html:1:1") {
		t.Errorf("one fails: %+v", r)
	}
	// --json has a line each as an entry of tests.
	r = w.run(table, "test", "b", "c", "--json")
	var o struct {
		Exit  int
		Tests []struct {
			Input, Result string
			Drawn, Held   *struct {
				SHA256   string
				Pages    int
				Renderer string
			}
			Picture string
			Error   *struct{ Code string }
		}
	}
	if err := json.Unmarshal([]byte(r.stdout), &o); err != nil {
		t.Fatal(err)
	}
	if o.Exit != 10 || len(o.Tests) != 2 || o.Tests[0].Result != "same" || o.Tests[0].Held == nil || o.Tests[0].Drawn.SHA256 != o.Tests[0].Held.SHA256 ||
		o.Tests[1].Result != "new" || o.Tests[1].Held != nil || o.Tests[1].Drawn.Renderer != "r1" || o.Tests[1].Error != nil || r.stderr != "" {
		t.Errorf("--json: %s", r.stdout)
	}
}

// A limit reached stops the run: the rest could not be asked.
func TestTestStopsAtALimit(t *testing.T) {
	d := serveDrawer(t, &drawer{renderer: "r1", pages: 1, limitAfter: 1})
	dir := files(t, map[string]string{
		"a/template.html": "<h1>A</h1>", "a/platen.json": datedConfig,
		"b/template.html": "<h1>B</h1>", "b/platen.json": datedConfig,
		"c/template.html": "<h1>C</h1>", "c/platen.json": datedConfig,
	})
	w := &world{env: map[string]string{api.EnvBaseURL: d.url}, dir: dir}
	r := w.run(table, "test", "a", "b", "c", "--no-retry")
	if r.code != 7 || !strings.HasPrefix(r.stdout, "a: new") || !strings.Contains(r.stdout, "\nb: failed: ") || strings.Contains(r.stdout, "c:") {
		t.Errorf("%+v", r)
	}
	if got := d.paths(); got != "/v1/validate /v1/validate" {
		t.Errorf("asked %s", got)
	}
}

func TestTestRefusesWhatCannotBeHeld(t *testing.T) {
	d := serveDrawer(t, &drawer{renderer: "r1", pages: 1})
	dir := files(t, map[string]string{
		"undated/template.html": "<h1>A</h1>",
		"broken/template.html":  "<h1>A</h1>",
		"broken/platen.json":    `{"document": {"created_at": "2026-12-03T09:00:00Z"}, "test": {"sha256": "nope"}}`,
		"notakey/template.html": "<h1>A</h1>",
		"notakey/platen.json":   `{"document": {"created_at": "2026-12-03T09:00:00Z"}, "test": "x"}`,
		"letter.html":           "<p>",
	})
	w := &world{env: map[string]string{api.EnvBaseURL: d.url}, dir: dir}
	r := w.run(table, "test", "undated")
	if r.code != 3 || r.stdout != "undated: failed: The template cannot be held (malformed_input)\n" ||
		!strings.Contains(r.stderr, "undated sets no document.created_at") || !strings.Contains(r.stderr, `add "document": {"created_at": `) {
		t.Errorf("undated: %+v", r)
	}
	r = w.run(table, "test", "broken")
	if r.code != 3 || !strings.Contains(r.stderr, "broken/platen.json: `test` is not what platen test --update writes") ||
		!strings.Contains(r.stderr, "`platen test --update broken` writes it again") {
		t.Errorf("broken: %+v", r)
	}
	if r := w.run(table, "test", "notakey"); r.code != 3 || !strings.Contains(r.stderr, "`test` is an object") {
		t.Errorf("test not an object: %+v", r)
	}
	if d.paths() != "" {
		t.Errorf("asked the server: %s", d.paths())
	}
	for name, c := range map[string]struct {
		argv []string
		says string
	}{
		"none":       {[]string{"test"}, "name the template directories to test"},
		"a file":     {[]string{"test", "letter.html"}, "`letter.html` is a file, and platen test takes template directories"},
		"both":       {[]string{"test", "--update", "--png", "p", "undated"}, "give one of them"},
		"not an opt": {[]string{"test", "--updat", "undated"}, "did you mean `--update`?"},
	} {
		if r := w.run(table, c.argv...); r.code != exitUsage || !strings.Contains(r.stderr, c.says) {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if r := w.run(table, "test", "missing"); r.code != 2 || !strings.HasPrefix(r.stdout, "missing: failed: ") {
		t.Errorf("missing: %+v", r)
	}
}

// --png draws page 1 of what changed, and only of that.
func TestTestPicturesWhatChanged(t *testing.T) {
	d := serveDrawer(t, &drawer{renderer: "r1", pages: 1})
	dir := files(t, map[string]string{
		"a/template.html": "<h1>A</h1>", "a/platen.json": datedConfig,
		"b/template.html": "<h1>B</h1>", "b/platen.json": datedConfig,
	})
	w := &world{env: map[string]string{api.EnvBaseURL: d.url}, dir: dir}
	w.run(table, "test", "--update", "a", "b")
	if err := os.WriteFile(filepath.Join(dir, "b", "template.html"), []byte("<h1>B, changed</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := w.run(table, "test", "a", "b", "--png", "changes")
	if r.code != 10 || !strings.HasSuffix(r.stdout, "\nb: page 1 is in changes/b.png\n") {
		t.Fatalf("%+v", r)
	}
	if st, err := os.Stat(filepath.Join(dir, "changes", "b.png")); err != nil || st.Size() == 0 {
		t.Errorf("changes/b.png: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "changes", "a.png")); err == nil {
		t.Error("a picture of what did not change")
	}
	if got := strings.Count(d.paths(), "/v1/render"); got != 1 {
		t.Errorf("%d documents made, want the one that changed", got)
	}
	last := d.bodies[len(d.bodies)-1]
	if !strings.Contains(last, `"format":"png"`) || !strings.Contains(last, "B, changed") {
		t.Errorf("the picture was asked as: %s", last)
	}
}

func TestTestNeedsAServerThatHashes(t *testing.T) {
	d := serveDrawer(t, &drawer{renderer: "r1", pages: 1, noHash: true})
	dir := files(t, map[string]string{"a/template.html": "<h1>A</h1>", "a/platen.json": datedConfig})
	r := (&world{env: map[string]string{api.EnvBaseURL: d.url}, dir: dir}).run(table, "test", "a")
	if r.code != 9 || !strings.Contains(r.stderr, "the server's verdict has no sha256") {
		t.Errorf("%+v", r)
	}
}
