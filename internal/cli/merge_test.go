package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/exitcode"
)

// Two template directories, the second with the two warnings
// merge_warnings.http answers with: a field the data lacks, on line 1,
// and an image the request does not carry.
var mergeTree = map[string]string{
	"a/template.html": "<h1>Invoice 0042</h1>",
	"b/template.html": "<h1>Invoice {{ invoice.numbr }}</h1>\n<p>Thank you.</p>\n<img src=\"logo.png\">",
	"b/data.json":     `{"invoice": {"number": 42}}`,
}

// A merge is one POST /v1/merge of each input's request in order, and
// one PDF written; each warning is put in its file and names its input
// where its place does not.
func TestMergeWritesOnePDFOfItsInputsInOrder(t *testing.T) {
	s := serveRecordings(t, "merge_warnings")
	dir := files(t, mergeTree)
	r := in(s, dir).run(table, "merge", "a", "b", "-o", "book.pdf")
	want := "warning field_missing b/template.html:1:16: the data has no invoice.numbr; nothing was printed for it\n" +
		"warning resource_not_found logo.png in b: logo.png is not one of the request's files, so nothing was drawn for it\n" +
		"hint: invoice.numbr; did you mean `invoice.number`?\n" +
		left
	if r.code != exitcode.Warnings.Int() || r.stdout != "book.pdf\n" || r.stderr != want {
		t.Fatalf("exit %d\nstdout %q\nstderr:\n%s\nwant:\n%s", r.code, r.stdout, r.stderr, want)
	}
	pdf, _ := recorded(t, "merge_warnings")
	if got, err := os.ReadFile(filepath.Join(dir, "book.pdf")); err != nil || !bytes.Equal(got, pdf) {
		t.Errorf("the file is not the PDF the server sent: %d bytes, %v", len(got), err)
	}
	if len(s.sent) != 1 || s.sent[0].path != "/v1/merge" {
		t.Fatalf("sent %+v, want one POST /v1/merge", s.sent)
	}
	var sent struct {
		Documents []struct {
			HTML string          `json:"html"`
			Data json.RawMessage `json:"data"`
		} `json:"documents"`
	}
	if err := json.Unmarshal([]byte(s.sent[0].body), &sent); err != nil || len(sent.Documents) != 2 ||
		sent.Documents[0].HTML != mergeTree["a/template.html"] || sent.Documents[1].HTML != mergeTree["b/template.html"] ||
		sent.Documents[0].Data != nil || string(sent.Documents[1].Data) != `{"invoice":{"number":42}}` {
		t.Errorf("sent %v:\n%s", err, s.sent[0].body)
	}

	r = in(s, dir).run(table, "merge", "a", "b", "-o", "book.pdf", "--json")
	var rep struct {
		Outputs []struct {
			Path  string `json:"path"`
			Pages int    `json:"pages"`
		} `json:"outputs"`
		Warnings []struct {
			File  string `json:"file"`
			Input string `json:"input"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &rep); err != nil || r.code != exitcode.Warnings.Int() ||
		len(rep.Outputs) != 1 || rep.Outputs[0].Path != "book.pdf" || rep.Outputs[0].Pages != 2 ||
		len(rep.Warnings) != 2 || rep.Warnings[0].File != "b/template.html" || rep.Warnings[0].Input != "b" || rep.Warnings[1].Input != "b" {
		t.Errorf("--json, exit %d, %v:\n%s", r.code, err, r.stdout)
	}

	r = in(s, dir).run(table, "merge", "a", "b", "-o", "-")
	if r.code != exitcode.Warnings.Int() || r.stdout != string(pdf) {
		t.Errorf("-o -: exit %d, %d bytes on stdout", r.code, len(r.stdout))
	}
}

// Under --data DIR the one template is a document for each data file, in
// the order of their names, and a warning names the data file it is of.
func TestMergeOneTemplateOverADirectoryOfData(t *testing.T) {
	s := serveRecordings(t, "merge_warnings")
	dir := files(t, map[string]string{
		"t/template.html":  "<h1>Invoice {{ invoice.numbr }}</h1>",
		"d/globex.json":    `{"invoice": {"number": 2}}`,
		"d/acme.json":      `{"invoice": {"number": 1}}`,
		"d/.hidden.json":   `{}`,
		"d/notes.txt":      "not data",
		"d/older/old.json": `{}`,
	})
	r := in(s, dir).run(table, "merge", "t", "--data", "d", "-o", "all.pdf", "--pdfa", "2b", "--pdfua", "1")
	if r.code != exitcode.Warnings.Int() || r.stdout != "all.pdf\n" ||
		!strings.HasPrefix(r.stderr, "warning field_missing t/template.html:1:16 in "+filepath.Join("d", "globex.json")+": ") ||
		!strings.Contains(r.stderr, "warning resource_not_found logo.png in "+filepath.Join("d", "globex.json")+": ") {
		t.Fatalf("exit %d\nstdout %q\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
	// --pdfa and --pdfua are the whole file's, and go on each document,
	// as the server asks.
	want := `{"documents":[{"html":"<h1>Invoice {{ invoice.numbr }}</h1>","data":{"invoice":{"number":1}},"pdfa":"2b","pdfua":"1"},` +
		`{"html":"<h1>Invoice {{ invoice.numbr }}</h1>","data":{"invoice":{"number":2}},"pdfa":"2b","pdfua":"1"}]}`
	if len(s.sent) != 1 || s.sent[0].body != want {
		t.Errorf("sent %+v\nwant %s", s.sent, want)
	}
}

// A refusal makes no file and leaves what was there; one of a document
// names its input, by the place in its file or, with none, on a line of
// its own.
func TestMergeRefusalsNameTheirInput(t *testing.T) {
	cases := []struct {
		recording string
		exit      exitcode.Code
		want      string
	}{
		{"merge_template_invalid", exitcode.MalformedInput,
			"platen merge: The template is not valid Liquid: if is never closed: endif is missing (template_invalid)\n" +
				"at b/template.html:2:10\n" +
				"see https://pdf.littleguy.dev/docs/errors#template_invalid\n"},
		{"merge_invalid", exitcode.Refused,
			"platen merge: A field is wrong: documents[1]: a merge is one PDF, so each document in it is a PDF: format png and draft are not taken here (invalid_request)\n" +
				"in b\n" +
				"see https://pdf.littleguy.dev/docs/errors#invalid_request\n"},
		{"merge_strict_failed", exitcode.StrictRefusal,
			"warning field_missing b/template.html:1:16: the data has no invoice.numbr; nothing was printed for it\n" +
				"hint: invoice.numbr; did you mean `invoice.number`?\n" +
				"platen merge: The document has warnings, and strict is set: strict is set and the document has 1 warning, so it was not made (strict_failed)\n" +
				"in b\n" +
				"nothing was made and nothing counted; fix each warning, or draw it without --strict\n"},
		{"merge_quota_exhausted.byhand", exitcode.Limit,
			"platen merge: Out of documents for now: the merge has 3 documents, each one of the 20 an address makes a day without an account, and 2 are left; try again in 2 h 30 min (quota_exhausted)\n" +
				"`platen validate` spends none of the day: it still says what a render would be\n"},
	}
	for _, c := range cases {
		tree := map[string]string{"book.pdf": "the file that was there"}
		for k, v := range mergeTree {
			tree[k] = v
		}
		// The template error's line is the second.
		tree["b/template.html"] = "<h1>Invoice {{ invoice.numbr }}</h1>\n<p>{% if invoice.paid %}Paid</p>"
		dir := files(t, tree)
		s := serveRecordings(t, c.recording)
		r := in(s, dir).run(table, "merge", "a", "b", "a", "-o", "book.pdf", "--no-retry")
		if r.code != c.exit.Int() || r.stdout != "" || !strings.HasPrefix(r.stderr, c.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr:\n%s\nwant exit %d and:\n%s", c.recording, r.code, r.stdout, r.stderr, c.exit.Int(), c.want)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "book.pdf")); string(got) != "the file that was there" {
			t.Errorf("%s: the file that was there is now %q", c.recording, got)
		}
	}
}

// What is wrong with how a merge was asked for is said before anything is
// read or sent.
func TestMergeUsage(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{}, "needs the documents to merge, in order"},
		{[]string{"a", "b"}, "a merge has no one input to name the PDF after: give `-o FILE.pdf`, or `-o -` for its bytes on stdout"},
		{[]string{"a", "b", "-o", "book.png"}, "`-o book.png`: a merge is a PDF, so name the file .pdf"},
		{[]string{"a", "b", "-o", "-", "--json"}, "--json and `-o -` both want stdout"},
		{[]string{"a", "-", "-o", "book.pdf"}, "stdin (-) is an input alone: give each INPUT by its name"},
		{[]string{"a", "b", "--data", "-", "-o", "book.pdf"}, "stdin can be read once, and 2 inputs would each read it"},
		{[]string{"a", "b", "--png", "-o", "book.pdf"}, "unknown option `--png`"},
	}
	for _, c := range cases {
		dir := files(t, mergeTree)
		s := serveRecordings(t, "merge_warnings")
		args := append([]string{"merge"}, c.args...)
		r := in(s, dir).run(table, args...)
		said := r.stderr
		if strings.Contains(c.want, "--json") {
			said = r.stdout // with --json the usage error is the JSON report
		} else {
			c.want = "platen merge: " + c.want
		}
		if r.code != exitcode.Usage.Int() || !strings.Contains(said, c.want) || len(s.sent) != 0 {
			t.Errorf("%q: exit %d, %d sent, stderr:\n%s", c.args, r.code, len(s.sent), r.stderr)
		}
	}
}
