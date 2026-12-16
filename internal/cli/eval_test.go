package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/exitcode"
)

// eval sends the expression in a <pre> with the data and "text": true,
// prints the text the server says it came to, exact to the no-break
// space, and puts a warning at its line and column in the expression,
// one less than the server counts in the HTML it was sent.
func TestEvalPrintsWhatAnExpressionComesTo(t *testing.T) {
	s := serveRecordings(t, "validate_text")
	dir := files(t, map[string]string{"order.json": `{"x": {"z": 1}}`})
	r := in(s, dir).run(table, "eval", "{{ 1234.5 | money: \"EUR\" }}\n{{ x.y }}", "--locale", "de-CH", "--data", "order.json")
	if r.code != exitcode.Warnings.Int() || r.stdout != "EUR\u00a01'234.50\n" {
		t.Errorf("exit %d, stdout %q", r.code, r.stdout)
	}
	if want := "warning field_missing the expression:2:4: the data has no x.y; nothing was printed for it\n"; !strings.HasPrefix(r.stderr, want) {
		t.Errorf("stderr %q\nwant it to open %q", r.stderr, want)
	}
	if strings.Contains(r.stderr, "page") || strings.Contains(r.stdout, "valid") {
		t.Errorf("said what a render would make: %+v", r)
	}
	want := `{"html":"\u003cpre\u003e\n{{ 1234.5 | money: \"EUR\" }}\n{{ x.y }}\u003c/pre\u003e","data":{"x":{"z":1}},"locale":"de-CH","text":true}`
	if len(s.sent) != 1 || s.sent[0].path != "/v1/validate" || !sameJSON(t, s.sent[0].body, want) {
		t.Errorf("sent %+v\nwant %s", s.sent, want)
	}

	// Without --data the data is {}, which a template is run over, where
	// a request with none is drawn as it is.
	s = serveRecordings(t, "validate_text")
	r = in(s, dir).run(table, "eval", "{{ 3 | plus: 4 }}", "--json")
	if len(s.sent) != 1 || !strings.Contains(s.sent[0].body, `"data":{}`) {
		t.Errorf("sent %+v", s.sent)
	}
	var got struct {
		Command string
		Exit    int
		Text    *string
		Pages   *int
		Valid   *bool
	}
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil || got.Command != "eval" || got.Text == nil || *got.Text != "EUR\u00a01'234.50\n" ||
		got.Pages != nil || got.Valid != nil || r.stderr != "" {
		t.Errorf("--json: %v\n%s\nstderr %q", err, r.stdout, r.stderr)
	}
}

// An expression that is not a template is the server's refusal at its
// place in the expression, the detail's places counted the same way, and
// no line on stdout.
func TestEvalOfATemplateThatIsNotOne(t *testing.T) {
	s := serveRecordings(t, "validate_invalid")
	r := at(s).run(table, "eval", "<h1>Invoice</h1>\n<p>{% if invoice.paid %}Paid</p>")
	if r.code != exitcode.MalformedInput.Int() || r.stdout != "" {
		t.Errorf("exit %d, stdout %q", r.code, r.stdout)
	}
	if want := "platen eval: The template is not valid Liquid: the expression, line 1, column 10: if is never closed: endif is missing (template_invalid)\nat the expression:1:10\n"; !strings.HasPrefix(r.stderr, want) {
		t.Errorf("stderr:\n%s\nwant it to open:\n%s", r.stderr, want)
	}
}

func TestEvalIsGivenOneExpression(t *testing.T) {
	for _, c := range []struct {
		argv []string
		says string
	}{
		{nil, "platen eval: needs EXPR, the template to evaluate"},
		{[]string{"{{", "a", "}}"}, "platen eval: takes one EXPR, and was given 3: put it in single quotes"},
		{[]string{"  "}, "platen eval: give the expression to evaluate"},
		{[]string{"{{ a }}", "--pdfa", "2b"}, "platen eval: unknown option `--pdfa`"},
	} {
		r := runWith(table, append([]string{"eval"}, c.argv...)...)
		if r.code != exitcode.Usage.Int() || r.stdout != "" || !strings.HasPrefix(r.stderr, c.says) {
			t.Errorf("%q: %+v", c.argv, r)
		}
	}
}

// inExpression counts every place of a detail in the expression.
func TestInExpression(t *testing.T) {
	got := inExpression("html, line 2, column 7: if is never closed; line 3, column 1: unknown filter monye; line 1, column 2: x", 1)
	if want := "the expression, line 1, column 7: if is never closed; line 2, column 1: unknown filter monye; line 1, column 2: x"; got != want {
		t.Errorf("%s\nwant %s", got, want)
	}
}
