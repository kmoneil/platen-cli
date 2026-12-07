package cli

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/request"
)

// fuzzServer answers each request with what the input says: the first
// with one body, every later one with another.
type fuzzServer struct {
	mu          sync.Mutex
	status      int
	header      http.Header
	first, rest []byte
	asked       int
}

func (s *fuzzServer) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.header {
		w.Header()[k] = v
	}
	w.WriteHeader(s.status)
	body := s.rest
	if s.asked == 0 {
		body = s.first
	}
	s.asked++
	_, _ = w.Write(body)
}

// fuzzCommands are the commands that ask the server, each as it is typed
// in a directory that holds the template directory t.
var fuzzCommands = [][]string{
	{"validate", "t"}, {"render", "t", "-o", "out.pdf"}, {"render", "t", "-o", "out.png"}, {"test", "t"},
	{"capabilities"}, {"capabilities", "css", "--open"}, {"capabilities", "fonts", "limits"},
	{"examples"}, {"examples", "invoice"}, {"examples", "invoice", "-d", "ex"},
}

// terminalSafe is whether text may go to a terminal as it is: UTF-8, and
// no character a terminal acts on but the line end and the tab.
func terminalSafe(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0)) {
			return false
		}
	}
	return true
}

// Whatever the server answers, to any command that asks it: an exit
// status of platen's, and text a terminal shows as it is; with --json,
// one JSON object on one line, whose exit is the exit.
func FuzzAnswers(f *testing.F) {
	s := &fuzzServer{}
	srv := httptest.NewUnstartedServer(s)
	// Each command is a new client, so a connection kept open is one more
	// left open each input, until a long run has no files left to open.
	srv.Config.SetKeepAlivesEnabled(false)
	srv.Start()
	f.Cleanup(srv.Close)
	verdict := `{"valid":true,"error":null,"warnings":[{"code":"field_missing","message":"no \u001b[31mx","subject":"a\nb","line":1,"column":2}],"warnings_dropped":1,"pages":1,"size":4,"sha256":"` + strings.Repeat("ab", 32) + `","render_ms":3,"renderer":"r\u009b2"}`
	problem := `{"type":"https://pdf.littleguy.dev/docs/errors#template_invalid","code":"template_invalid","title":"The template is not valid","detail":"line\nbreak","status":422,"request_id":"r1","line":1,"column":1}`
	for _, c := range []struct {
		status      uint16
		contentType string
		first, rest string
	}{
		{200, "application/json", verdict, verdict},
		{200, "application/json", `{"pdf":"JVBERg==","pages":1,"size":4,"renderer":"r1","warnings":[]}`, ""},
		{200, "application/json", `{"png":"iVBORw0KGgo=","pages":1,"page":1,"width":1,"height":1}`, ""},
		{422, "application/problem+json", problem, ""},
		{429, "application/problem+json", `{"code":"rate_limited","title":"Too many requests"}`, ""},
		{200, "application/json", `{"fonts":{"families":["Inter","\u001b]0;x\u0007"]},"limits":{"anonymous":{"documents_per_day":20}},"css":{"properties":[{"name":"a","open":["b"]}]}}`, ""},
		{200, "application/json", string(examplesList(f)), `{"html":"<p>\u009b31m</p>","data":{"a":"\u001b"}}`},
		{502, "text/html", "<title>Bad \x1b[2J gateway</title>", ""},
		{200, "text/plain", "\xff\xfe", ""},
	} {
		for _, which := range []uint8{0, 1, 2, 3, 4, 5, 6, 7, 8, 9} {
			f.Add(which, false, c.status, c.contentType, "", `"minute";a=9;w=2`, []byte(c.first), []byte(c.rest))
		}
		f.Add(uint8(3), true, c.status, c.contentType, "1", "", []byte(c.first), []byte(c.rest))
		f.Add(uint8(8), true, c.status, c.contentType, "", "", []byte(c.first), []byte(c.rest))
	}
	codes := map[int]bool{}
	for _, c := range exitcode.All() {
		codes[c.Int()] = true
	}
	f.Fuzz(func(t *testing.T, which uint8, asJSON bool, status uint16, contentType, retryAfter, rateLimit string, first, rest []byte) {
		s.mu.Lock()
		// A status of 200 to 599 as it is, so a seed means what it says;
		// any other into that range.
		s.status = int(status)
		if s.status < 200 || s.status > 599 {
			s.status = 200 + s.status%400
		}
		s.header = http.Header{"Content-Type": {contentType}, "Retry-After": {retryAfter}, "Ratelimit": {rateLimit}, "Cache-Control": {"max-age=60"}}
		s.first, s.rest, s.asked = first, rest, 0
		s.mu.Unlock()

		dir := t.TempDir()
		for name, data := range map[string]string{
			"t/template.html": "<p>{{ a }}</p>",
			"t/platen.json":   `{"document": {"created_at": "2026-12-03T09:00:00Z"}, "test": {"sha256": "` + strings.Repeat("cd", 32) + `", "pages": 1, "renderer": "r0"}}`,
		} {
			full := filepath.Join(dir, filepath.FromSlash(name))
			_ = os.MkdirAll(filepath.Dir(full), 0o755)
			if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		argv := append([]string(nil), fuzzCommands[int(which)%len(fuzzCommands)]...)
		if asJSON {
			argv = append(argv, "--json")
		}
		r := (&world{env: map[string]string{api.EnvBaseURL: srv.URL}, dir: dir}).run(table, argv...)
		if !codes[r.code] {
			t.Errorf("%v exits %d", argv, r.code)
		}
		if !terminalSafe(r.stderr) {
			t.Errorf("%v: stderr is not safe on a terminal: %q", argv, r.stderr)
		}
		if !terminalSafe(r.stdout) {
			t.Errorf("%v: stdout is not safe on a terminal: %q", argv, r.stdout)
		}
		if !asJSON {
			return
		}
		var o struct{ Exit *int }
		if strings.Count(r.stdout, "\n") != 1 || !strings.HasSuffix(r.stdout, "\n") || json.Unmarshal([]byte(r.stdout), &o) != nil || o.Exit == nil || *o.Exit != r.code {
			t.Errorf("%v exits %d, and its JSON is %q", argv, r.code, r.stdout)
		}
	})
}

// examplesList is the built-in list of examples, as the server answers it.
func examplesList(f *testing.F) []byte {
	var b bytes.Buffer
	b.WriteString(`{"examples":[{"slug":"invoice","group":"starter","name":"Invoice","about":"a\u001b[1m","pages":1,"request":"/templates/invoice.json","pdf":"/templates/invoice.pdf"}]}`)
	return b.Bytes()
}

// ignoresCase is whether the disk under dir takes A and a for one name.
func ignoresCase(t *testing.T, dir string) bool {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "case"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(filepath.Join(dir, "case"))
	_, err := os.Stat(filepath.Join(dir, "CASE"))
	return err == nil
}

// folded is files by their names in lower case, when the disk ignores it.
func folded(files map[string]string, ignores bool) map[string]string {
	if !ignores {
		return files
	}
	out := map[string]string{}
	for name, data := range files {
		out[strings.ToLower(name)] = data
	}
	return out
}

// The files under dir, by their path in it, each with what it holds.
func filesUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		got[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	return got
}

// `platen unpack` of any request, into a new directory or with --force
// into one that holds files: done, the directory holds each file of the
// request as Unpack has it, and what was there and not replaced; refused,
// the directory holds what it held, and no file is half there. Nothing is
// written beside the directory.
func FuzzUnpack(f *testing.F) {
	for _, s := range []string{
		`{"html": "<p>{{ a }}</p>", "css": "p{}", "data": {"a": 1}, "locale": "de-CH", "document": {"created_at": "2026-12-03T09:00:00Z"}}`,
		`{"html": "x", "files": [{"name": "img/a.png", "data": "cG5n"}, {"name": ".x", "data": ""}]}`,
		`{"html": "x", "files": [{"name": "template.html/x", "data": ""}]}`,
		`{"html": "x", "files": [{"name": "TEMPLATE.HTML", "data": "QQ=="}]}`,
		`{"html": "x", "files": [{"name": "caf\u00e9.png", "data": "QQ=="}, {"name": "cafe\u0301.png", "data": "Qg=="}]}`,
		// A name APFS refuses, and one whose temporary file's name was past
		// 255 bytes: each wrote template.html and then failed (t41).
		`{"html": "x", "files": [{"name": "a.png", "data": ""}, {"name": "z/cafe\u03800000", "data": ""}]}`,
		`{"html": "x", "files": [{"name": "` + strings.Repeat("a", 250) + `", "data": ""}]}`,
		`{"html": "x", "files": [{"name": "keep.txt/a", "data": ""}]}`, `{"html": "x", "files": [{"name": "img", "data": ""}]}`,
		`{"html": "x", "files": [{"name": "../x", "data": ""}]}`, `{"html": "x", "files": [{"Name": "a.png", "Data": "QQ=="}]}`, `{"html": 1}`, `not json`,
	} {
		f.Add([]byte(s), false)
		f.Add([]byte(s), true)
	}
	f.Fuzz(func(t *testing.T, raw []byte, into bool) {
		root := t.TempDir()
		caseless := ignoresCase(t, root)
		out := filepath.Join(root, "out")
		argv := []string{"unpack", "-", "-d", "out"}
		if into {
			for name, data := range map[string]string{"keep.txt": "kept", "img/old.png": "old"} {
				full := filepath.Join(out, filepath.FromSlash(name))
				_ = os.MkdirAll(filepath.Dir(full), 0o755)
				if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			argv = append(argv, "--force")
		}
		before := folded(filesUnder(t, out), caseless)
		r := (&world{dir: root, stdin: string(raw)}).run(table, argv...)
		if entries, _ := os.ReadDir(root); len(entries) > 1 || (len(entries) == 1 && entries[0].Name() != "out") {
			t.Errorf("written beside the directory: %v", entries)
		}
		after := folded(filesUnder(t, out), caseless)
		if r.code != exitOK {
			if len(after) != len(before) {
				t.Errorf("refused (%d: %s), and the directory holds %d files, where it held %d", r.code, r.stderr, len(after), len(before))
			}
			for name, data := range before {
				if after[name] != data {
					t.Errorf("refused, and %s changed", name)
				}
			}
			return
		}
		plan, err := request.Unpack(raw, "stdin")
		if err != nil {
			t.Fatalf("unpacked, and Unpack refuses it: %v", err)
		}
		want := before
		for _, p := range plan.Parts {
			name := p.Name
			if caseless {
				name = strings.ToLower(name)
			}
			want[name] = string(p.Data)
		}
		for name, data := range want {
			if got, ok := after[name]; !ok || got != data {
				t.Errorf("%s holds %q, want %q", name, got, data)
			}
		}
		if len(after) != len(want) {
			t.Errorf("%d files, want %d", len(after), len(want))
		}
	})
}
