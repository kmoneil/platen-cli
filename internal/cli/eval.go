package cli

import (
	"context"
	"flag"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

// evalCommand prints what a template expression comes to (t125, t146).
// The cold runs that wanted it drew PNGs of a page of filter calls to
// read money's arguments, number, a date and plural in a locale, a
// document or a draft each round; the server's validate gives a page's
// text as it is drawn (platen t222), for none of the day.
var evalCommand = Command{
	Name:    "eval",
	Summary: "print what a template expression comes to, nothing drawn",
	Args:    "EXPR",
	Help: "Prints the text EXPR, a piece of template, comes to, as the server\n" +
		"writes it, with its warnings on stderr. It is a validation: nothing is\n" +
		"made, and none of the day's documents is spent. Use it to learn what\n" +
		"a filter does with its arguments in a locale before a page is drawn.\n" +
		"\n" +
		"    platen eval '{{ 1234.5 | money: \"EUR\" }}' --locale de-CH\n" +
		"    platen eval '{{ order.date | add_days: 30 | date: format: \"long\" }}' --data order.json --locale en-GB\n" +
		"    platen eval '{% for l in lines %}{{ l.qty | times: l.price }}\n{% endfor %}' --data invoice/data.json\n" +
		"\n" +
		"EXPR is run as a template over --data (a JSON file, a sheet, or\n" +
		"NAME=FILE; {} without it), changed by --set and --unset, in --locale\n" +
		"and --time-zone; --file sends a partial for {% render %}. Spaces and\n" +
		"line breaks are kept as the template writes them, and characters are\n" +
		"exact: a no-break space is one (de-CH's money, fr-FR's narrow one).\n" +
		"\n" +
		"stdout is the text; with --json it is `text`. A warning is a line on\n" +
		"stderr at its line and column in EXPR (`warning field_missing the\n" +
		"expression:1:4: ...`). The exit is 0, 4 with warnings, and 3 when EXPR\n" +
		"is not a template (template_invalid, at its place). Right-to-left text\n" +
		"comes back in the order it is drawn, so an Arabic phrase reads\n" +
		"backwards word by word, though the PDF is right.",
	Bind: bindEval,
}

func bindEval(fs *flag.FlagSet) Run {
	in := &inputOptions{}
	bindTemplateInput(fs, in)
	net := bindNet(fs)
	return func(ctx context.Context, inv *Invocation) report.Report {
		var expr string
		switch len(inv.Args) {
		case 1:
			expr = inv.Args[0]
		case 0:
			return inv.usagef("needs EXPR, the template to evaluate: `platen eval '{{ 1234.5 | money: \"EUR\" }}'`")
		default:
			return inv.usagef("takes one EXPR, and was given %d: put it in single quotes, as `platen eval '{{ a | plus: 1 }}'`", len(inv.Args))
		}
		c, rep := net.client(inv)
		if rep != nil {
			return *rep
		}
		body, err := request.BuildExpression(request.Source{Dir: inv.Dir, Stdin: inv.Stdin}, expr, in.options())
		if err != nil {
			return *inputFailure(inv, err)
		}
		out, v := verdict(ctx, inv, c, request.ExpressionPlace, body)
		if out.Error != nil {
			out.Error.Detail = inExpression(out.Error.Detail, body.Places.Lead)
		}
		return evaluated(out, v)
	}
}

// htmlLine is a place in a template error's detail as the server writes
// it: `html, line 2, column 7: ...`, then `; line 3, column 1: ...` for
// each after the first.
var htmlLine = regexp.MustCompile(`(html, |; )line (\d+), column`)

// inExpression is a detail with its places counted in the expression,
// which is lead lines short of the HTML sent, and named as it is.
func inExpression(detail string, lead int) string {
	return htmlLine.ReplaceAllStringFunc(detail, func(m string) string {
		g := htmlLine.FindStringSubmatch(m)
		n, _ := strconv.Atoi(g[2])
		prefix := g[1]
		if prefix == "html, " {
			prefix = request.ExpressionPlace + ", "
		}
		return fmt.Sprintf("%sline %d, column", prefix, max(n-lead, 1))
	})
}

// evaluated is a verdict on an expression made eval's report: the text
// the template came to where validate's line would be, and of what a
// render would make, nothing: not its pages, sheet or fonts. A verdict
// that is not valid is reported as validate reports it, with no verdict
// line on stdout: its error is at its place in the expression.
func evaluated(rep report.Report, v *api.Verdict) report.Report {
	rep.Valid, rep.Pages, rep.Sheet, rep.PageMap = nil, nil, nil, nil
	rep.StandIns, rep.Fallbacks, rep.Bytes, rep.SHA256 = nil, nil, nil, nil
	rep.Notes, rep.Text, rep.PDF = nil, "", nil
	if v == nil || !v.Valid {
		return rep
	}
	text := ""
	if v.Report != nil {
		text = strings.Join(v.Report.Text, "")
		if n := v.Report.TextDropped; n > 0 {
			rep.Notes = append(rep.Notes, fmt.Sprintf("the text stops at 1 MB: of the pages past it, %d, none is given", n))
		}
	}
	rep.Evaluated = &text
	rep.Text = text
	if text != "" && !strings.HasSuffix(text, "\n") {
		rep.Text += "\n"
	}
	return rep
}
