package request

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/exitcode"
)

// bodyOf is a body of the fields given as JSON.
func bodyOf(t *testing.T, fields string) *Body {
	t.Helper()
	b := &Body{}
	if err := json.Unmarshal([]byte(fields), &b.fields); err != nil {
		t.Fatal(err)
	}
	return b
}

// What every document of a merge has, the same to the byte, is sent once
// beside them (platen t202); what only some have, or each has its own of,
// stays with each, so that a document with no data does not become a
// template. Fields a merge does not take beside its documents stay too.
func TestAMergeSendsWhatItsDocumentsShareOnce(t *testing.T) {
	for name, c := range map[string]struct {
		bodies []string
		want   string
	}{
		"one template over rows": {
			[]string{`{"html":"<h1>{{ n }}</h1>","css":"h1{}","data":{"n":1},"pdfa":"2b","forms":true}`, `{"html":"<h1>{{ n }}</h1>","css":"h1{}","data":{"n":2},"pdfa":"2b","forms":true}`},
			`{"html":"<h1>{{ n }}</h1>","css":"h1{}","pdfa":"2b","forms":true,"documents":[{"data":{"n":1}},{"data":{"n":2}}]}`,
		},
		"a field only some have stays with them": {
			[]string{`{"html":"<p>a</p>"}`, `{"html":"<p>a</p>","data":{}}`},
			`{"html":"<p>a</p>","documents":[{},{"data":{}}]}`,
		},
		"documents that share nothing are sent as they were": {
			[]string{`{"html":"<p>a</p>","locale":"de"}`, `{"html":"<p>b</p>","locale":"fr"}`},
			`{"documents":[{"html":"<p>a</p>","locale":"de"},{"html":"<p>b</p>","locale":"fr"}]}`,
		},
		"a field not taken beside documents stays with each": {
			[]string{`{"html":"<p>a</p>","format":"pdf"}`, `{"html":"<p>a</p>","format":"pdf"}`},
			`{"html":"<p>a</p>","documents":[{"format":"pdf"},{"format":"pdf"}]}`,
		},
		"a password opens the whole file, so one every document gives is sent once": {
			[]string{`{"html":"<p>a</p>","password":"open sesame"}`, `{"html":"<p>b</p>","password":"open sesame"}`},
			`{"password":"open sesame","documents":[{"html":"<p>a</p>"},{"html":"<p>b</p>"}]}`,
		},
		"one document is all beside": {
			[]string{`{"html":"<p>a</p>","data":{"n":1}}`},
			`{"html":"<p>a</p>","data":{"n":1},"documents":[{}]}`,
		},
	} {
		var bodies []*Body
		for _, f := range c.bodies {
			bodies = append(bodies, bodyOf(t, f))
		}
		if got := string(MergeJSON(bodies)); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}

// --rows is a JSON array of objects or a sheet, a document's data each;
// anything else is refused with where and what, nothing sent.
func TestRowsAreAListOfObjects(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct{ file, text, want string }{
		"a JSON array":             {"r.json", "\xef\xbb\xbf[{\"a\": 1}, {\"a\": \"x\"}]\n", `[{"a": 1}|{"a": "x"}]`},
		"a sheet, typed as --data": {"r.csv", "a,b\n1,x\n2,\n", `[{"a":1,"b":"x"}|{"a":2,"b":""}]`},
	} {
		write(c.file, c.text)
		rows, shown, err := Rows(Source{Dir: dir}, c.file)
		var got []string
		for _, r := range rows {
			got = append(got, string(r))
		}
		if err != nil || shown != c.file || "["+strings.Join(got, "|")+"]" != c.want {
			t.Errorf("%s: %v, %q, %s", name, err, shown, got)
		}
	}
	for name, c := range map[string]struct{ file, text, detail string }{
		"an object":           {"o.json", `{"a": 1}`, "o.json holds an object, and --rows takes a list of objects"},
		"a row not an object": {"n.json", `[{"a": 1}, 2]`, "n.json: row 2 is a number, and each row is one document's data"},
		"no rows":             {"e.json", `[]`, "e.json has no rows"},
		"a header alone":      {"h.csv", "a,b\n", "h.csv has no rows"},
		"JSON cut short":      {"c.json", "[{\"a\": 1},\n", "c.json, line 2"},
	} {
		write(c.file, c.text)
		_, _, err := Rows(Source{Dir: dir}, c.file)
		e, ok := err.(*Error)
		if !ok || e.Exit != exitcode.MalformedInput || !strings.Contains(e.Detail, c.detail) || e.Hint != nothingSent {
			t.Errorf("%s: %#v", name, err)
		}
	}
}

// A row's data is the row, with --data NAME=FILE and the edits laid over
// it as over any data.
func TestARowsDataHasTheNamedFilesAndTheEditsOverIt(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "e.json"), []byte(`{"title":"Expo"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := RowData(Source{Dir: dir}, json.RawMessage(`{"name":"Ada"}`), Options{
		DataNamed: []string{"event=e.json"},
		Edits:     []Edit{{Op: EditSet, Spec: "seat=A"}},
	})
	if err != nil || !sameJSONText(string(got), `{"name":"Ada","event":{"title":"Expo"},"seat":"A"}`) {
		t.Errorf("%v: %s", err, got)
	}
}

// sameJSONText is whether two JSON texts are the same value.
func sameJSONText(a, b string) bool {
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return string(xa) == string(ya)
}
