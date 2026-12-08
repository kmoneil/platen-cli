package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

var validateCommand = Command{
	Name:    "validate",
	Summary: "say what a render would be, warnings and all, with nothing made",
	Args:    "INPUT",
	Help: "Sends INPUT to the server, which says whether a render would make a\n" +
		"document, of how many pages, and with which warnings. Nothing is made\n" +
		"and none of the day's documents is spent: only the minute's rate. It is\n" +
		"the loop to run while writing a template.\n" +
		"\n" +
		inputHelp + "\n" +
		"\n" +
		"It takes what `platen render` takes, --png, --page and --scale too, so a\n" +
		"page that is not there or a picture too large is known before a document\n" +
		"is spent.\n" +
		"\n" +
		"stdout is one line: `valid, 2 pages`, `valid, 2 pages, 3 warnings`, or\n" +
		"`not valid: TITLE (CODE)`. Each warning is a line on stderr, as a\n" +
		"compiler writes one: `warning CODE FILE:LINE:COLUMN: MESSAGE`. The exit\n" +
		"is the one render would give: 0, 4 with warnings, and otherwise that of\n" +
		"what is wrong, said on stderr with its file, line and column.",
	Bind: bindValidate,
}

func bindValidate(fs *flag.FlagSet) Run {
	in := bindInput(fs)
	page := bindPage(fs)
	net := bindNet(fs)
	return func(ctx context.Context, inv *Invocation) report.Report {
		input, bad := oneInput(inv, "the template to check")
		if bad != nil {
			return *bad
		}
		c, rep := net.client(inv)
		if rep != nil {
			return *rep
		}
		body, rep := in.body(inv, input)
		if rep != nil {
			return *rep
		}
		format := "pdf"
		if page.png || asksForPNG(body) {
			format = "png"
		}
		if format != "png" && (page.page.v != nil || page.scale.v != nil) {
			return inv.usagef("--page and --scale are for one page as a picture: add --png")
		}
		page.apply(body, format)
		return validate(ctx, inv, c, input, body)
	}
}

// validate asks the server what a render of body would be.
func validate(ctx context.Context, inv *Invocation, c *api.Client, input string, body *request.Body) report.Report {
	rep, _ := verdict(ctx, inv, c, input, body)
	return rep
}

// verdict is validate's report, and the verdict it was made from, nil
// when the server gave none.
func verdict(ctx context.Context, inv *Invocation, c *api.Client, input string, body *request.Body) (report.Report, *api.Verdict) {
	v, err := c.Validate(ctx, body.JSON())
	if err != nil {
		return refused(inv, c.BaseURL, input, body, failure(err, c.BaseURL)), nil
	}
	rep := report.Report{
		Exit:            exitcode.OK,
		Warnings:        warnings(v.Warnings),
		WarningsDropped: v.WarningsDropped,
		RenderMs:        &v.RenderMs,
		Renderer:        &v.Renderer,
		Limits:          limits(v.Limits),
		Valid:           &v.Valid,
		Pages:           &v.Pages,
	}
	n := len(rep.Warnings) + rep.WarningsDropped
	switch {
	case !v.Valid:
		rep.Exit, rep.Error = verdictError(v.Refused)
		if h := filterHint(inv, c.BaseURL, rep.Error); h != "" && rep.Error.Hint == "" {
			rep.Error.Hint = h
		}
		rep.Text = fmt.Sprintf("not valid: %s (%s)\n", rep.Error.Title, rep.Error.Code)
	case n > 0:
		rep.Exit = exitcode.Warnings
		rep.Text = fmt.Sprintf("valid, %s, %s\n", count(v.Pages, "page"), count(n, "warning"))
	default:
		rep.Text = fmt.Sprintf("valid, %s\n", count(v.Pages, "page"))
	}
	rep = placed(rep, body.Places)
	if v.Valid {
		rep.Hints = drawnHints(inv, input, body, rep.Warnings)
	} else {
		rep.Hints = hintsFor(inv, input, body, rep.Warnings)
	}
	return rep, v
}

// verdictError is a verdict's reason as a refusal is reported, and the
// exit a render of the same input would give.
func verdictError(r *api.Refused) (exitcode.Code, *report.Error) {
	if r == nil {
		// Not valid, and no reason given: the answer is not one the
		// server's contract has.
		return exitcode.Unavailable, &report.Error{
			Code: report.CodeBadAnswer, Title: "The answer was not the server's",
			Detail: "the server said the document is not valid, and not why",
		}
	}
	e := &report.Error{Code: r.Code, Title: r.Title, Detail: r.Detail, Line: r.Line, Column: r.Column, Hint: hints[r.Code]}
	if e.Code != "" && !strings.ContainsAny(e.Code, "/#? ") {
		e.Docs = api.DefaultBaseURL + "/docs/errors#" + e.Code
	}
	return exitcode.ForProblem(r.Code, 422), e
}

// count is "1 page" or "2 pages".
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
