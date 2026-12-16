package request

import (
	"encoding/json"
	"strings"
)

// Expression is the shape of a body made from a template expression
// alone (`platen eval`), not from an INPUT.
const Expression = "expression"

// ExpressionPlace is what a place in the expression is printed as: it was
// typed on the command line, and is in no file.
const ExpressionPlace = "the expression"

// evalLead is what goes before an expression: <pre>, so its output keeps
// the spaces and line breaks the template wrote, as layout would collapse
// them, and a line break, which HTML drops after <pre>, so that a column
// the server counts on the expression's first line is the expression's.
const evalLead = "<pre>\n"

// BuildExpression makes the body that asks the server for what a
// template expression comes to (platen t225): the expression as the
// document, in a <pre>, with the data opt names, or {}, since a request
// with no data is not run as a template, and "text": true, so that the
// verdict carries each page's text as it is drawn. Of opt, the data,
// --file, --set and its kin, the locale, the time zone and the time the
// document is made are read; the rest are for a document.
func BuildExpression(src Source, expr string, opt Options) (*Body, error) {
	if strings.TrimSpace(expr) == "" {
		return nil, usage("give the expression to evaluate, as `platen eval '{{ 1234.5 | money: \"EUR\" }}'`")
	}
	b := &builder{src: src, body: &Body{Shape: Expression, fields: map[string]json.RawMessage{}}}
	b.body.SetString("html", evalLead+expr+"</pre>")
	b.body.fields["data"] = json.RawMessage("{}")
	b.body.Places = Places{HTML: ExpressionPlace, CSS: "css", Data: "data", Lead: strings.Count(evalLead, "\n")}
	b.setBase("-")
	if err := b.flags(Options{
		Data: opt.Data, DataNamed: opt.DataNamed, Files: opt.Files, Edits: opt.Edits,
		Locale: opt.Locale, TimeZone: opt.TimeZone, CreatedAt: opt.CreatedAt,
	}); err != nil {
		return nil, err
	}
	b.body.fields["text"] = json.RawMessage("true")
	b.putFiles()
	return b.body, nil
}
