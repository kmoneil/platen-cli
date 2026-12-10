package cli

import (
	"bytes"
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

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/exitcode"
)

// asking is a fake of the server for --find-files: its document asks for
// logo.png, style.css and ../up.png, and style.css asks for font.woff2.
// A validate answers a resource_not_found for each the request does not
// carry, as the server's draw would; a render answers a document.
type asking struct {
	mu    sync.Mutex
	paths []string
	// files is the names each request carried, in the order asked.
	files [][]string
}

func serveAsking(t *testing.T) (string, *asking) {
	t.Helper()
	a := &asking{}
	verdict, made := apitest.Load(t, "validate_clean"), apitest.Load(t, "render_clean")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Files []struct{ Name string } `json:"files"`
		}
		_ = json.Unmarshal(raw, &body)
		var names []string
		for _, f := range body.Files {
			names = append(names, f.Name)
		}
		slices.Sort(names)
		a.mu.Lock()
		a.paths, a.files = append(a.paths, r.URL.Path), append(a.files, names)
		a.mu.Unlock()
		if r.URL.Path == "/v1/render" {
			made.Write(w)
			return
		}
		asks := []string{"logo.png", "style.css", "../up.png"}
		if slices.Contains(names, "style.css") {
			asks = append(asks, "font.woff2")
		}
		var missing []string
		for _, name := range asks {
			if !slices.Contains(names, name) {
				missing = append(missing, fmt.Sprintf(`{"code":"resource_not_found","message":"%s is not one of the request's files, so nothing was drawn for it","subject":%q,"line":null,"column":null}`, name, name))
			}
		}
		rec := verdict
		rec.Body = bytes.Replace(verdict.Body, []byte(`"warnings":[]`), []byte(`"warnings":[`+strings.Join(missing, ",")+`]`), 1)
		rec.Write(w)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, a
}

// The done line of t22: a document with an image and a style sheet that
// asks for a font draws all three through the server in three requests
// (a validate finds the image and the sheet; a second, the font; the
// render), each file named on stderr before it goes. A file the document
// does not ask for stays, and so does one above its directory.
func TestFindFilesSendsWhatTheDocumentAsksFor(t *testing.T) {
	tree := map[string]string{
		"docs/letter.html": `<link rel="stylesheet" href="style.css"><img src="logo.png"><img src="../up.png">`,
		"docs/style.css":   `@font-face { font-family: X; src: url(font.woff2) }`,
		"docs/logo.png":    "L", "docs/font.woff2": "F", "docs/notes.txt": "not asked for", "up.png": "U",
	}
	url, a := serveAsking(t)
	w := &world{env: map[string]string{api.EnvBaseURL: url}, dir: files(t, tree)}
	r := w.run(table, "render", "docs/letter.html", "--find-files")
	want := "platen render: sending docs/logo.png, which the document asks for\n" +
		"platen render: sending docs/style.css, which the document asks for\n" +
		"platen render: sending docs/font.woff2, which the document asks for\n" + left
	if r.code != exitOK || r.stderr != want {
		t.Errorf("exit %d, stdout %q, stderr:\n%s\nwant:\n%s", r.code, r.stdout, r.stderr, want)
	}
	if strings.Join(a.paths, " ") != "/v1/validate /v1/validate /v1/render" {
		t.Errorf("asked %v", a.paths)
	}
	if got := a.files[len(a.files)-1]; !slices.Equal(got, []string{"font.woff2", "logo.png", "style.css"}) {
		t.Errorf("the render carried %v", got)
	}

	// validate takes it too, and its verdict is of the request with them.
	url, a = serveAsking(t)
	w = &world{env: map[string]string{api.EnvBaseURL: url}, dir: files(t, tree)}
	r = w.run(table, "validate", "docs/letter.html", "--find-files")
	if r.code != exitcode.Warnings.Int() || !strings.HasPrefix(r.stdout, "valid, 1 page") || !strings.Contains(r.stderr, "warning resource_not_found ../up.png: ") ||
		strings.Count(r.stderr, "platen validate: sending ") != 3 || len(a.paths) != 3 {
		t.Errorf("validate: exit %d, %d requests, stdout %q, stderr:\n%s", r.code, len(a.paths), r.stdout, r.stderr)
	}
}

// A file the document asks for that is a link out of its directory is
// refused, and nothing of it is read or sent; nor is the document.
func TestFindFilesRefusesALinkOutOfTheDirectory(t *testing.T) {
	dir := files(t, map[string]string{
		"docs/letter.html": `<img src="logo.png">`, "docs/style.css": "p {}", "docs/font.woff2": "F", "secret.png": "S",
	})
	if err := os.Symlink(filepath.Join(dir, "secret.png"), filepath.Join(dir, "docs", "logo.png")); err != nil {
		t.Skipf("no links here: %v", err)
	}
	url, a := serveAsking(t)
	w := &world{env: map[string]string{api.EnvBaseURL: url}, dir: dir}
	r := w.run(table, "render", "docs/letter.html", "--find-files")
	if r.code != exitcode.File.Int() || !strings.Contains(r.stderr, "docs/logo.png is a link to somewhere outside docs") ||
		strings.Contains(r.stderr, "sending docs/logo.png") || strings.Join(a.paths, " ") != "/v1/validate" {
		t.Errorf("exit %d, asked %v, stderr:\n%s", r.code, a.paths, r.stderr)
	}
}

// --find-files is for one document, which it says on stderr: what it
// cannot do is said before anything is sent.
func TestFindFilesIsForOneDocument(t *testing.T) {
	dir := files(t, map[string]string{
		"a.html": "<p>a</p>", "b.html": "<p>b</p>", "t/template.html": "<p>t</p>", "req.json": `{"html":"<p>r</p>"}`,
	})
	url, a := serveAsking(t)
	for _, c := range []struct {
		argv []string
		says string
	}{
		{[]string{"render", "a.html", "b.html", "--find-files"}, "--find-files is for one document: give one INPUT"},
		{[]string{"validate", "a.html", "--find-files", "--json"}, "--find-files names each file it sends on stderr, which --json keeps empty"},
		{[]string{"render", "t", "--find-files"}, "a template directory sends every file in it already"},
		{[]string{"validate", "req.json", "--find-files"}, "a request is sent as it is"},
	} {
		w := &world{env: map[string]string{api.EnvBaseURL: url}, dir: dir}
		r := w.run(table, c.argv...)
		if r.code != exitUsage || !strings.Contains(r.stderr+r.stdout, c.says) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", c.argv, r.code, r.stdout, r.stderr)
		}
	}
	if len(a.paths) != 0 {
		t.Errorf("asked %v", a.paths)
	}
}
