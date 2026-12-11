package request

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// at is the byte a line and a column name in data, counted as an editor
// counts them: -1 when they name none.
func at(data []byte, line, col int) int {
	start := 0
	for l := 1; l < line; l++ {
		i := bytes.IndexByte(data[start:], '\n')
		if i < 0 {
			return -1
		}
		start += i + 1
	}
	end := len(data)
	if i := bytes.IndexByte(data[start:], '\n'); i >= 0 {
		end = start + i
	}
	pos := start
	for c := 1; c < col; c++ {
		if pos >= end {
			return -1
		}
		_, size := utf8.DecodeRune(data[pos:])
		pos += size
	}
	return pos
}

// Any bytes, read as platen.json, data.json or a whole request: an object
// whose every field is JSON with nothing around it, or an *Error whose
// place is in the text as an editor shows it (the mark that opens a file
// is not a column), at the first byte that is not UTF-8 or at the start
// of a character.
func FuzzObject(f *testing.F) {
	// 뻿, ﺿ and U+81CF3, and the escapes: what chartshot's campaigns found
	// in the same code under Go 1.27.
	for _, s := range []string{
		`{"a": }`, "{\n  \"a\": 1,\n}", `[1, 2`, "\xef\xbb\xbf{}", "{\"é\": x}", "\n\n\n{", "뻿", "ﺿ", "\U00081cf3", `{"a": é}`,
		"\"\\u0\U00093bd1", `"\u0x"`, `{"html": "<p>", "files": [{"name": "a.png", "data": ""}]}`, "  {\"a\" : [ 1 ] }  ",
		"\xef\xbb\xbf{\"a\": \"\xff\"}", "{\"a\":\n\"b\xc3\"}", "\xff\xfe{", "", " ", "null", "[]", `"x"`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		fields, err := object(data, "in.json", "The data")
		if err == nil {
			for k, v := range fields {
				if len(v) == 0 || !json.Valid(v) || bytes.ContainsAny(v[:1], " \t\r\n") {
					t.Errorf("field %q is %q", k, v)
				}
			}
			return
		}
		var e *Error
		if !errors.As(err, &e) {
			t.Fatalf("an error that is not an *Error: %T %v", err, err)
		}
		if e.Exit != exitcode.MalformedInput || e.File != "in.json" {
			t.Errorf("exit %v, file %q: %v", e.Exit, e.File, e)
		}
		if e.Line == nil {
			return
		}
		text := bytes.TrimPrefix(data, bom)
		pos := at(text, *e.Line, *e.Column)
		notText := e.Code == report.CodeNotUTF8
		switch {
		case pos < 0:
			t.Errorf("%q: line %d, column %d is not in it (%s)", data, *e.Line, *e.Column, e.Detail)
		case notText && pos != firstInvalid(text):
			t.Errorf("%q: line %d, column %d is byte %d, and the first that is not UTF-8 is %d", data, *e.Line, *e.Column, pos, firstInvalid(text))
		case !notText && pos < len(text) && !utf8.RuneStart(text[pos]):
			t.Errorf("%q: line %d, column %d is inside a character", data, *e.Line, *e.Column)
		}
	})
}

// A name a request's file may have stays under the directory it is
// written in, on the system it is written on.
func FuzzValidName(f *testing.F) {
	for _, s := range []string{"a.png", "fonts/Inter.woff2", "../x", "/etc/passwd", `a\b`, "C:x", "a//b", "./a", "a/.", "..", ".hidden", "a/../b", "é/ü.png", "a:b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		if validName(name) != nil {
			return
		}
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			t.Errorf("%q is a valid name and not a local path", name)
		}
		root := filepath.Join(string(filepath.Separator)+"root", "dir")
		if full := filepath.Join(root, filepath.FromSlash(name)); !strings.HasPrefix(full, root+string(filepath.Separator)) {
			t.Errorf("%q is a valid name and joins to %s", name, full)
		}
	})
}

// secret is what a file outside the template directory holds: no body may
// carry it.
const secret = "outside the template directory"

// aDirectory is a template directory beside a directory it must not reach:
// t/ with an image, a dot file, a PDF, samples, and links into outside/,
// where they can be made.
func aDirectory(f *testing.F) string {
	root := f.TempDir()
	for name, data := range map[string]string{
		"outside/secret.txt": secret, "outside/more/secret.png": secret,
		"t/template.html": "<p>{{ a }}</p>", "t/style.css": "p { }", "t/img/a.png": "png",
		"t/img/b.svg": "<svg/>", "t/.hidden": "dot", "t/earlier.pdf": "%PDF", "t/samples/one.json": "{}",
		"t/fonts/Inter.woff2": "font", "t/a[1].png": "bracket", "t/img/cafe\u0301.png": "decomposed",
	} {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			f.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			f.Fatal(err)
		}
	}
	// A system that cannot make a link (Windows, unprivileged) fuzzes
	// without them.
	_ = os.Symlink(filepath.Join("..", "outside"), filepath.Join(root, "t", "out"))
	_ = os.Symlink(filepath.Join("..", "outside", "secret.txt"), filepath.Join(root, "t", "secret.txt"))
	return root
}

// A template directory with any platen.json and data.json: a body whose
// files are the directory's own, each with a name a request may carry,
// and none of them what lies outside it; or an *Error. Nothing is read
// through a link that leaves it, and the body is one JSON object.
func FuzzDirectory(f *testing.F) {
	root := aDirectory(f)
	for _, c := range [][2]string{
		{"", ""}, {`{"locale": "de-CH", "document": {"created_at": "2026-12-03T09:00:00Z"}, "strict": true}`, `{"a": 1}`},
		{`{"files": ["img", "fonts/*.woff2", ".hidden", "earlier.pdf", "samples"]}`, ""},
		{`{"files": ["out", "secret.txt", "out/more", "../outside/secret.txt", "/etc/passwd"]}`, ""},
		{`{"files": ["a[1].png"]}`, ""}, {`{"files": ["img/", "img/*", "*/*", "[", "img/[a-z].png"]}`, ""},
		{`{"test": {"sha256": "ab", "pages": 1, "renderer": "r"}, "tests": 1}`, "[]"}, {`{"files": []}`, "\xef\xbb\xbf{}"},
	} {
		f.Add([]byte(c[0]), []byte(c[1]))
	}
	f.Fuzz(func(t *testing.T, config, data []byte) {
		for name, content := range map[string][]byte{"platen.json": config, "data.json": data} {
			full := filepath.Join(root, "t", name)
			if len(content) == 0 {
				_ = os.Remove(full)
			} else if err := os.WriteFile(full, content, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		body, err := Build(Source{Dir: root}, "t", Options{})
		if err != nil {
			var e *Error
			if !errors.As(err, &e) || (e.Exit != exitcode.File && e.Exit != exitcode.MalformedInput) {
				t.Fatalf("%T %v", err, err)
			}
			return
		}
		out := body.JSON()
		var fields map[string]json.RawMessage
		if json.Unmarshal(out, &fields) != nil || fields == nil {
			t.Fatalf("the body is not a JSON object: %s", out)
		}
		if body.Test != nil && (!json.Valid(body.Test) || body.Test[0] != '{') {
			t.Errorf("test is %s", body.Test)
		}
		if _, ok := fields["test"]; ok {
			t.Error("the body sends test")
		}
		var files []File
		if raw, ok := fields["files"]; ok && json.Unmarshal(raw, &files) != nil {
			t.Fatalf("files is %s", raw)
		}
		for _, file := range files {
			got, err := base64.StdEncoding.DecodeString(file.Data)
			if validName(file.Name) != nil || err != nil {
				t.Errorf("a file named %q, its data %q", file.Name, file.Data)
			}
			if string(got) == secret {
				t.Errorf("%s holds what is outside the directory (platen.json %s)", file.Name, config)
			}
			if !norm.NFC.IsNormalString(file.Name) {
				t.Errorf("%q is not in NFC", file.Name)
			}
			// By its name, or on a disk that keeps a name's bytes, by the
			// decomposed name it was written with.
			st, err := os.Lstat(filepath.Join(root, "t", filepath.FromSlash(file.Name)))
			if err != nil {
				st, err = os.Lstat(filepath.Join(root, "t", filepath.FromSlash(norm.NFD.String(file.Name))))
			}
			if err != nil || !st.Mode().IsRegular() {
				t.Errorf("%s is not a file of the directory: %v", file.Name, err)
			}
		}
	})
}

// Any bytes on stdin, as a whole request or as a document, and any
// --created-at: a body, which built again from its own JSON is the same
// bytes, or an *Error. A document is its bytes, when they are UTF-8.
func FuzzWhole(f *testing.F) {
	for _, s := range []string{
		`{"html": "<p>{{ a }}</p>", "data": {"a": 1250.50}, "locale": "de-CH", "document": {"title": "x"}}`,
		`{"files": [{"name": "a.png", "data": "cG5n", "content_type": "image/png"}], "format": "png", "zzz": 1}`,
		`{"document": [], "html": 1}`, `{"document": {"created_at": 5}}`, "<p>caf\xc3\xa9</p>", "\xff", "", "{}",
		"\xef\xbb\xbf{\"html\":\"\\u003cp\\u003e\"}", `{"a":1,"a":2}`,
	} {
		f.Add([]byte(s), false, "", false)
		f.Add([]byte(s), true, "", false)
		f.Add([]byte(s), false, "2026-12-03T09:00:00Z", true)
	}
	f.Fuzz(func(t *testing.T, data []byte, asHTML bool, created string, setCreated bool) {
		opt := Options{As: "request"}
		if asHTML {
			opt.As = "html"
		}
		if setCreated {
			opt.CreatedAt = &created
		}
		body, err := Build(Source{Stdin: bytes.NewReader(data)}, "-", opt)
		if err != nil {
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("%T %v", err, err)
			}
			if asHTML && utf8.Valid(data) {
				t.Errorf("a document of UTF-8 refused: %v", err)
			}
			return
		}
		out := body.JSON()
		var fields map[string]json.RawMessage
		if json.Unmarshal(out, &fields) != nil || fields == nil {
			t.Fatalf("the body is not a JSON object: %s", out)
		}
		if asHTML {
			var html string
			if json.Unmarshal(fields["html"], &html) != nil || html != string(data) {
				t.Errorf("the document %q is sent as %s", data, fields["html"])
			}
		}
		if setCreated && utf8.ValidString(created) {
			// A map, not a struct: Go matches a struct's fields with case
			// ignored, and a document may hold CreAteD_At beside created_at
			// (the first campaign, t36).
			var doc map[string]json.RawMessage
			var at string
			if json.Unmarshal(fields["document"], &doc) != nil || json.Unmarshal(doc["created_at"], &at) != nil || at != created {
				t.Errorf("--created-at %q, and the document is %s", created, fields["document"])
			}
		}
		again, err := Build(Source{Stdin: bytes.NewReader(out)}, "-", Options{As: "request"})
		if err != nil {
			t.Fatalf("its own JSON is refused: %v\n%s", err, out)
		}
		if got := again.JSON(); !bytes.Equal(got, out) {
			t.Errorf("built again, the body changed:\n%s\n%s", out, got)
		}
	})
}

// A request that unpacks is files that can all be written, and the
// directory they make builds the same request again, less what unpack
// says it left out. Nothing is named outside the directory.
func FuzzUnpack(f *testing.F) {
	for _, s := range []string{
		`{"html": "<p>{{ a }}</p>", "css": "p{}", "data": {"a": 1250.50, "b": [1, 2]}, "locale": "de-CH", "time_zone": "Europe/Zurich", "strict": true, "document": {"created_at": "2026-12-03T09:00:00Z"}}`,
		`{"html": "x", "files": [{"name": "img/a.png", "data": "cG5n"}, {"name": "fonts/Inter.woff2", "data": ""}]}`,
		`{"html": "x", "files": [{"name": ".well/x", "data": "eA=="}, {"name": "doc.PDF", "data": ""}, {"name": "samples/a.json", "data": "e30="}]}`,
		`{"html": "x", "files": [{"name": "a[1].png", "data": ""}, {"name": ".x", "data": ""}]}`,
		`{"html": "x", "files": [{"name": "A.png", "data": "QQ=="}, {"name": "a.png", "data": "YQ=="}]}`,
		`{"html": "x", "files": [{"name": "caf\u00e9.png", "data": "QQ=="}, {"name": "cafe\u0301.png", "data": "Qg=="}]}`,
		`{"html": "x", "files": [{"name": "img/cafe\u0301.png", "data": "QQ=="}]}`,
		`{"html": "x", "files": [{"name": "template.html/x", "data": ""}]}`,
		`{"html": "x", "files": [{"name": "../x", "data": ""}]}`, `{"html": "x", "files": [{"name": "a", "data": ""}, {"name": "a/b", "data": ""}]}`,
		`{"html": "x", "files": [{"Name": "a.png", "Data": "QQ=="}]}`,
		`{"html": "\ud800 \u0000 é", "format": "png", "page": 2, "scale": 2, "zz": 1}`, `{"html": 1}`, `{"html": "x", "data": []}`, `{}`,
		// A document that links its style sheet (t106): sent as a file, and
		// as css, which the directory sends as the file.
		`{"html": "<link rel=stylesheet href=style.css>", "files": [{"name": "style.css", "data": "cHt9"}]}`,
		`{"html": "<link rel=stylesheet href=style.css>", "css": "p{}"}`,
		`{"html": "<link rel=stylesheet href=style.css>", "css": "p{}", "files": [{"name": "style.css", "data": "cHt9"}]}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		plan, err := Unpack(raw, "req.json")
		if err != nil {
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("%T %v", err, err)
			}
			return
		}
		root := t.TempDir()
		for _, p := range plan.Parts {
			if !filepath.IsLocal(filepath.FromSlash(p.Name)) {
				t.Fatalf("a part named %q", p.Name)
			}
			full := filepath.Join(root, filepath.FromSlash(p.Name))
			err := os.MkdirAll(filepath.Dir(full), 0o755)
			if _, lerr := os.Lstat(full); err == nil && lerr == nil {
				t.Fatalf("%s is written twice, as the disk has it", p.Name)
			}
			if err == nil {
				err = os.WriteFile(full, p.Data, 0o644)
			}
			if errors.Is(err, syscall.EILSEQ) {
				// A name the server takes and this disk refuses (APFS: a
				// code point Unicode has not assigned, a noncharacter).
				// platen unpack asks the disk before it writes anything
				// (t41), which cli.FuzzUnpack holds.
				return
			}
			if err != nil {
				t.Fatalf("%s cannot be written: %v", p.Name, err)
			}
		}
		body, err := Build(Source{Dir: root}, ".", Options{})
		if err != nil {
			t.Fatalf("the directory does not build: %v\n%s", err, raw)
		}
		sameRequest(t, raw, body)
	})
}

// sameRequest checks that body is the request raw, less what a template
// directory has no place for: the same text in each string, the same
// bytes in each other field, and the same files.
func sameRequest(t *testing.T, raw []byte, body *Body) {
	t.Helper()
	var was map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(raw, bom), &was); err != nil {
		t.Fatal(err)
	}
	var html, css string
	if json.Unmarshal(was["html"], &html) == nil && json.Unmarshal(was["css"], &css) == nil && linksStyle(html) {
		// The css of a document that links style.css goes as that file
		// (t106), which unpack says (Moved).
		var list []map[string]string
		_ = json.Unmarshal(was["files"], &list)
		list = append(list, map[string]string{"name": styleFile, "data": base64.StdEncoding.EncodeToString([]byte(css))})
		delete(was, "css")
		was["files"], _ = json.Marshal(list)
	}
	for _, key := range []string{"html", "css", "data", "locale", "time_zone", "strict", "document", "files"} {
		a, inA := was[key]
		b, inB := body.Field(key)
		if key == "files" {
			// An empty list, or null, is no files, as no `files` is.
			if fa, fb := filesOf(a), filesOf(b); fa != fb {
				t.Errorf("files: %s, and built again %s", fa, fb)
			}
			continue
		}
		if inA != inB {
			t.Errorf("%s: in the request %v, in the directory's %v", key, inA, inB)
			continue
		}
		if !inA {
			continue
		}
		switch key {
		case "html", "css":
			var sa, sb string
			_ = json.Unmarshal(a, &sa)
			_ = json.Unmarshal(b, &sb)
			if sa != sb {
				t.Errorf("%s: %q, and built again %q", key, sa, sb)
			}
		default:
			var ca, cb bytes.Buffer
			_ = json.Compact(&ca, a)
			_ = json.Compact(&cb, b)
			if !bytes.Equal(ca.Bytes(), cb.Bytes()) {
				t.Errorf("%s: %s, and built again %s", key, a, b)
			}
		}
	}
	for _, key := range []string{"format", "page", "scale", "test"} {
		if _, ok := body.Field(key); ok {
			t.Errorf("%s came back", key)
		}
	}
}

// filesOf is a list of files as one line to compare: each name and its
// bytes, in name order.
func filesOf(raw json.RawMessage) string {
	var list []File
	_ = json.Unmarshal(raw, &list)
	byName := map[string]string{}
	var names []string
	for _, f := range list {
		data, _ := base64.StdEncoding.DecodeString(f.Data)
		// A directory's names go in NFC (t35), and unpack refuses two
		// names that are one in NFC (t34).
		name := norm.NFC.String(f.Name)
		byName[name] = string(data)
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		b.WriteString(strconv.Quote(n) + "=" + strconv.Quote(byName[n]) + " ")
	}
	return b.String()
}

// Any platen.json that a directory builds with: WithTest writes it again
// with `test` set and every other key's value as it was, and what it
// writes builds too.
func FuzzWithTest(f *testing.F) {
	held := []byte(`{"sha256":"ab","pages":1,"renderer":"r1"}`)
	for _, s := range []string{
		"", "{}", `{"locale":"de-CH","test":{"sha256":"old"},"strict":true}`, "\xef\xbb\xbf{ \"strict\" :false }",
		`{"test":1,"test":2}`, `{"a":1}x`, `{"document":{"title":"Caf\u00e9 <&>"},"files":["a"]}`, "[]", " ", "\xef\xbb\xbf",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, config []byte) {
		readable := false
		if fields, err := object(config, "platen.json", "platen.json"); err == nil {
			_, hasTest := fields["test"]
			readable = !hasTest || fields["test"][0] == '{'
		}
		out, err := WithTest(config, held)
		if err != nil {
			if readable {
				t.Errorf("%q is read, and WithTest refuses it: %v", config, err)
			}
			return
		}
		if !readable {
			return
		}
		after, err := object(out, "platen.json", "platen.json")
		if err != nil {
			t.Fatalf("WithTest wrote what is not read: %v\n%s", err, out)
		}
		before, _ := object(config, "platen.json", "platen.json")
		for k, v := range after {
			was := before[k]
			if k == "test" {
				was = held
			}
			var got, want bytes.Buffer
			_ = json.Compact(&got, v)
			_ = json.Compact(&want, was)
			if !bytes.Equal(got.Bytes(), want.Bytes()) {
				t.Errorf("%s is %s, and was %s", k, got.Bytes(), want.Bytes())
			}
		}
		if len(after) != len(before)+map[bool]int{true: 0, false: 1}[before["test"] != nil] {
			t.Errorf("%d keys, from %d", len(after), len(before))
		}
	})
}

// FuzzEdits makes one change of each kind to any data, by any path: none
// panics, and what an edit leaves is a JSON object still, with what a
// --set made there to be found.
func FuzzEdits(f *testing.F) {
	for _, c := range [][3]string{
		{orderData, "customer.name", "Ada"}, {orderData, "items.0.qty", "3"}, {orderData, "items[2]", `{"a":1}`},
		{orderData, "dup", "null"}, {orderData, "items", "5"}, {`{"a": [[1, 2], []]}`, "a.0.1", "x"}, {`{}`, "a.b.c", "1"},
		{`{"": {"": 1}}`, "..", ""}, {`{"a": 1, "a": {"b": 2}}`, "a.b", "007"}, {"{\"a\":\n[ ]}", "a.0", " [1] "},
		{`{"é": {"é": 1}}`, "é.é", "\xff"}, {`{"a": [1]}`, "a.00000000001", "1"}, {`{"a": [1]}`, "a", "100000"},
	} {
		f.Add([]byte(c[0]), c[1], c[2])
	}
	f.Fuzz(func(t *testing.T, data []byte, path, value string) {
		if _, err := object(data, "d.json", "The data"); err != nil {
			return
		}
		data = bytes.TrimSpace(bytes.TrimPrefix(data, bom))
		for _, given := range []Edit{{EditSet, path + "=" + value}, {EditUnset, path}, {EditRepeat, path + "=" + value}} {
			b := &builder{body: &Body{fields: map[string]json.RawMessage{"data": data}}}
			if b.edits([]Edit{given}) != nil {
				continue
			}
			out := b.body.fields["data"]
			if !json.Valid(out) || kindOf(out) != "an object" {
				t.Fatalf("--%s %q left %q of %q", given.Op, given.Spec, out, data)
			}
			// What --set made can be found again by the same path.
			again := &builder{body: &Body{fields: map[string]json.RawMessage{"data": out}}}
			if given.Op == EditSet && !strings.Contains(path, "=") && again.edits([]Edit{{EditUnset, path}}) != nil {
				t.Fatalf("--set %q, and the path is not there in %q", given.Spec, out)
			}
		}
	})
}

// FuzzFrontMatter splits any text: what comes back after the front matter
// is the end of the text, a text with none is given back whole, and a
// heading is one line of it.
func FuzzFrontMatter(f *testing.F) {
	for _, s := range []string{
		notes, "---\ntitle: A\n---\nBody", "---\r\ntitle: 'A'\r\n...\r\n", "---\n---\n", "---", "", "---\n: x\n- y\n#z: 1\n---\n# H\n",
		"text\n---\n", "---\ntitle: \"\n---\n", "```\n# code\n```\n# Real ##", "---\ntitle:\n", "\xef\xbb\xbf---\na: b\n---\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		meta, body := frontMatter(text)
		if !strings.HasSuffix(text, body) {
			t.Fatalf("%q: the body %q is not its end", text, body)
		}
		if body != text && !strings.HasPrefix(text, "---") {
			t.Fatalf("%q: front matter was taken from text that opens with none", text)
		}
		if body == text && len(meta) != 0 {
			t.Fatalf("%q: fields %v and no front matter taken", text, meta)
		}
		if h := firstHeading(body); strings.ContainsAny(h, "\n") || !strings.Contains(body, h) {
			t.Fatalf("%q: heading %q", text, h)
		}
	})
}

// FuzzSheet reads any bytes as a sheet: what comes back is a JSON list of
// objects, each with the header's keys and no others.
func FuzzSheet(f *testing.F) {
	for _, s := range []string{
		"a,b\n1,2\n", "a;b\n1,5;x\n", "\xef\xbb\xbfa\r\n\"x\"\"y\"\r\n", "a,a\n", "a,,b\n", "", "a\n\"open", "a,b\n1,2,3\n", "n\n007\n1e5\n-0\n-1.50\n",
		"a\tb\n1\t2\n", "a\n\n\n", "a;b\n1,5;1.234,5\n", "a\n\"1,200.00\"\n\"-0,5\"\n", "a;b\n1,234.5;1,5\n", ",\n", "a\n\xff\n", "\"a\nb\",c\n1,2\n", "a,b\n1\n",
	} {
		f.Add([]byte(s), false)
	}
	f.Fuzz(func(t *testing.T, data []byte, tabs bool) {
		name := "s.csv"
		if tabs {
			name = "s.tsv"
		}
		raw, err := sheetRows(data, name)
		if err != nil {
			var e *Error
			if !errors.As(err, &e) || e.Exit != exitcode.MalformedInput || e.File != name {
				t.Fatalf("%q: %v", data, err)
			}
			return
		}
		var rows []map[string]json.RawMessage
		if json.Unmarshal(raw, &rows) != nil {
			t.Fatalf("%q made %q, which is no list of objects", data, raw)
		}
		for _, row := range rows {
			if len(row) != len(rows[0]) {
				t.Fatalf("%q: rows of %d and %d fields", data, len(rows[0]), len(row))
			}
		}
	})
}
