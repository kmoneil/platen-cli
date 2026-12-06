package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"strings"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/examples"
	"github.com/kmoneil/platen-cli/internal/near"
	"github.com/kmoneil/platen-cli/internal/report"
)

var examplesCommand = Command{
	Name:    "examples",
	Summary: "list the requests to start from, or print one",
	Args:    "[NAME]",
	Help: "With no name, lists the examples, a line each: its name, its group, how\n" +
		"many pages it draws, and what it shows. With one, prints that example's\n" +
		"request on stdout, ready to change and to send:\n" +
		"\n" +
		"    platen examples invoice > invoice.json\n" +
		"    platen examples invoice | platen render - -o invoice.pdf\n" +
		"\n" +
		"There are two groups. A starter is a whole document of a kind, a template\n" +
		"and its data: invoice, receipt, statement. A docs example is a small\n" +
		"document that shows one thing print CSS does, which browsers never had:\n" +
		"page-numbers, running-header, footnotes. A docs example is named\n" +
		"docs/NAME; the bare name finds it when no starter has that name, so\n" +
		"`invoice` is the starter and `docs/invoice` the small one.\n" +
		"\n" +
		"Each validates with nothing to warn about. The request is the server's,\n" +
		"kept in the user's cache directory for as long as it says (an hour), and\n" +
		"asking for one counts toward no limit. When the server cannot be asked,\n" +
		"the copy built into platen stands in, and stderr says so: it needs no\n" +
		"network, and may be older.\n" +
		"\n" +
		"-d DIR writes the example as files to edit, a template directory, as\n" +
		"`platen unpack` does; `platen validate DIR` then checks it.",
	Bind: func(fs *flag.FlagSet) Run {
		dir := fs.String("d", "", "write the example into `dir` as a template directory, as `platen unpack` does")
		force := fs.Bool("force", false, "with -d, write into a directory that is not empty")
		net := bindNet(fs)
		return func(ctx context.Context, inv *Invocation) report.Report {
			if len(inv.Args) == 0 && (*dir != "" || *force) {
				return inv.usagef("-d writes one example as files: name it, as in `platen examples invoice -d invoice/`")
			}
			if *force && *dir == "" {
				return inv.usagef("--force goes with -d")
			}
			switch len(inv.Args) {
			case 0:
				return listExamples()
			case 1:
			default:
				return inv.usagef("prints one example a call, and was given %d: %s", len(inv.Args), strings.Join(inv.Args, " "))
			}
			e, ok := examples.Find(inv.Args[0])
			if !ok {
				rep := inv.usagef("no example is called `%s`%s", inv.Args[0], near.DidYouMean(near.Nearest(inv.Args[0], examples.Names())))
				rep.Error.Hint = "run `platen examples` for the list"
				return rep
			}
			c, rep := net.client(inv)
			if rep != nil {
				return *rep
			}
			raw, note := exampleRequest(ctx, inv, c, e)
			out := report.Report{Examples: []report.Example{report.Example(e)}, Request: raw, Text: string(raw)}
			if *dir != "" {
				out = unpackInto(inv, raw, e.Slug, *dir, *force)
				if out.Error == nil {
					out.Examples = []report.Example{report.Example(e)}
				}
			}
			if note != "" && out.Error == nil {
				// An error's own lines are what stderr carries.
				out.Aside = "platen examples: " + note + "\n" + out.Aside
			}
			return out
		}
	},
}

// listExamples is the list: a line each, and a row each under --json.
func listExamples() report.Report {
	var rep report.Report
	var rows [][]string
	for _, e := range examples.All() {
		rep.Examples = append(rep.Examples, report.Example(e))
		rows = append(rows, []string{e.Slug, e.Group, count(e.Pages, "page"), firstSentence(e.About)})
	}
	var b strings.Builder
	writeColumns(&b, rows)
	rep.Text = b.String()
	return rep
}

// firstSentence is a text up to its first full stop.
func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i >= 0 {
		return s[:i+1]
	}
	return s
}

// answerExample is where an example's request is kept.
func answerExample(e examples.Example) answer {
	return answer{dir: "examples", name: e.Group + "/" + e.Name()}
}

// exampleRequest is an example's request, ending in a newline: the
// server's, kept for as long as it says, or the one built into platen
// when the server cannot give it, with a note that says why.
func exampleRequest(ctx context.Context, inv *Invocation, c *api.Client, e examples.Example) (raw []byte, note string) {
	a := answerExample(e)
	if raw := inv.kept(c.BaseURL, a); raw != nil {
		return raw, ""
	}
	got, age, err := c.Get(ctx, e.Path())
	if err == nil && !isRequest(got) {
		err = &api.TransportError{Status: 200, Detail: "its answer is not a request: it has no html"}
	}
	if err != nil {
		return examples.Request(e), "the server's " + e.Slug + " could not be had (" + whyNot(err, c.BaseURL) +
			"), so this is the one built into platen, which may be older"
	}
	raw = append(bytes.TrimSpace(got), '\n')
	inv.keep(c.BaseURL, a, raw, age)
	return raw, ""
}

// isRequest is whether an answer is a JSON object with an html.
func isRequest(raw []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return false
	}
	_, ok := fields["html"]
	return ok
}

// whyNot is why the server could not be asked, in a few words.
func whyNot(err error, base string) string {
	e := failure(err, base).Error
	if e == nil {
		return err.Error()
	}
	if e.Detail != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Detail)
	}
	return e.Code
}
