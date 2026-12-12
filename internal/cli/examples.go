package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"path/filepath"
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
		"There are four groups. A starter is a whole document of a kind, a\n" +
		"template and its data: invoice, receipt, statement. A template example\n" +
		"is a small document that shows the template language at work:\n" +
		"invoice-de, codes. A pdf example shows what a PDF holds besides its\n" +
		"pages: form, whose fields a reader fills in. A print example is a\n" +
		"small document that shows one thing CSS for print does, which\n" +
		"browsers never had: page-numbers, running-header, footnotes. Each name\n" +
		"is one example's, whatever its group.\n" +
		"\n" +
		"The list and each request are the server's, kept in the user's cache\n" +
		"directory for as long as it says (an hour), and asking for them counts\n" +
		"toward no limit, so an example the server adds is here with no new\n" +
		"platen. Each validates with nothing to warn about. When the server\n" +
		"cannot be asked, the copy built into platen stands in, and stderr says\n" +
		"so: it needs no network, and may be older.\n" +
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
			if len(inv.Args) > 1 {
				return inv.usagef("prints one example a call, and was given %d: %s", len(inv.Args), strings.Join(inv.Args, " "))
			}
			c, rep := net.client(inv)
			if rep != nil {
				return *rep
			}
			src := &exampleSource{inv: inv, c: c}
			index := src.index(ctx)
			if len(inv.Args) == 0 {
				return src.aside(listExamples(index))
			}
			e, ok := index.Find(inv.Args[0])
			if !ok {
				rep := inv.usagef("no example is called `%s`%s", inv.Args[0], near.DidYouMean(near.Nearest(inv.Args[0], index.Slugs())))
				rep.Error.Hint = "run `platen examples` for the list"
				if src.builtIn != "" {
					// The server may have it: say whose list this was.
					rep.Error.Hint = "the server's list could not be had (" + src.why +
						"), so this was the one built into platen, which may be older"
				}
				return rep
			}
			raw, err := src.request(ctx, e)
			if err != nil {
				return failure(err, c.BaseURL)
			}
			out := report.Report{Examples: []report.Example{reportExample(e)}, Request: raw, Text: string(raw)}
			if *dir != "" {
				out = unpackInto(inv, raw, e.Slug, *dir, *force)
				if out.Error == nil {
					out.Examples = []report.Example{reportExample(e)}
					if n := pinnedDateNote(raw, *dir); n != "" {
						out.Notes = append(out.Notes, n)
					}
				}
			}
			return src.aside(out)
		}
	},
}

// listExamples is the list: a line each, and a row each under --json.
func listExamples(index examples.Index) report.Report {
	var rep report.Report
	var rows [][]string
	for _, e := range index {
		rep.Examples = append(rep.Examples, reportExample(e))
		rows = append(rows, []string{e.Slug, e.Group, count(e.Pages, "page"), firstSentence(e.About)})
	}
	var b strings.Builder
	writeColumns(&b, rows)
	rep.Text = b.String()
	return rep
}

// reportExample is an example as the report lists it: what it is, and
// not where the server keeps it.
func reportExample(e examples.Example) report.Example {
	return report.Example{Slug: e.Slug, Group: e.Group, Name: e.Name, About: e.About, Pages: e.Pages}
}

// firstSentence is a text up to its first full stop.
func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i >= 0 {
		return s[:i+1]
	}
	return s
}

// exampleSource is where the examples are read: the server's list and
// requests, kept for as long as it says they may be, as capabilities
// are, or the ones built into platen when it cannot be asked (no
// network, or an answer that is not a list). One serves one run.
type exampleSource struct {
	inv *Invocation
	c   *api.Client
	// builtIn is what of the built-in examples stood in for the server's
	// ("examples" for the list, or a slug), and why; "" while none has.
	builtIn, why string
}

// answerExamples is where GET /v1/examples is kept.
var answerExamples = answer{dir: "examples"}

// index is the server's list, or the one built in when it cannot be had.
func (s *exampleSource) index(ctx context.Context) examples.Index {
	if x, err := examples.Parse(s.inv.kept(s.c.BaseURL, answerExamples)); err == nil {
		return x
	}
	raw, age, err := s.c.Get(ctx, "/v1/examples")
	if err == nil {
		x, perr := examples.Parse(raw)
		if perr == nil {
			s.inv.keep(s.c.BaseURL, answerExamples, append(bytes.TrimSpace(raw), '\n'), age)
			return x
		}
		err = &api.TransportError{Status: 200, Detail: perr.Error()}
	}
	s.builtIn, s.why = "examples", whyNot(err, s.c.BaseURL)
	return examples.Builtin()
}

// request is an example's request, ending in a newline: the built-in one
// when the list was, and otherwise the server's, kept as the list is; or
// the built-in one of the same slug when the server cannot give it. An
// example only the server has, and cannot give, is an error.
func (s *exampleSource) request(ctx context.Context, e examples.Example) ([]byte, error) {
	if s.builtIn != "" {
		if raw, ok := examples.Request(e.Slug); ok {
			return raw, nil
		}
	}
	a := answer{dir: "examples", name: e.Slug}
	if raw := s.inv.kept(s.c.BaseURL, a); raw != nil {
		return raw, nil
	}
	got, age, err := s.c.Get(ctx, e.Request)
	if err == nil && !isRequest(got) {
		err = &api.TransportError{Status: 200, Detail: "its answer for " + e.Request + " is not a request: it has no html"}
	}
	if err != nil {
		builtIn, ok := examples.Request(e.Slug)
		if !ok {
			return nil, err
		}
		s.builtIn, s.why = e.Slug, whyNot(err, s.c.BaseURL)
		return builtIn, nil
	}
	raw := append(bytes.TrimSpace(got), '\n')
	s.inv.keep(s.c.BaseURL, a, raw, age)
	return raw, nil
}

// aside puts on a report, when the built-in examples stood in for the
// server's, a line on stderr that says so and why. An error's own lines
// are what stderr carries, so a report with one is left as it is.
func (s *exampleSource) aside(rep report.Report) report.Report {
	if s.builtIn == "" || rep.Error != nil {
		return rep
	}
	note := "the server's " + s.builtIn + " could not be had (" + s.why + "), so "
	if s.builtIn == "examples" {
		note += "these are the ones built into platen, which may be older"
	} else {
		note += "this is the one built into platen, which may be older"
	}
	rep.Aside = "platen examples: " + note + "\n" + rep.Aside
	return rep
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

// pinnedDateNote is the note for an example written as a directory whose
// request sets the document's date. The date is there so the example
// makes the same bytes every time; a document made from the example
// keeps it unseen, and is dated the day the example was written. "" when
// the request sets none.
func pinnedDateNote(raw []byte, dir string) string {
	var r struct {
		Document struct {
			CreatedAt string `json:"created_at"`
		} `json:"document"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Document.CreatedAt == "" {
		return ""
	}
	day, _, _ := strings.Cut(r.Document.CreatedAt, "T")
	return filepath.ToSlash(filepath.Join(dir, "platen.json")) + " sets the document's date (`document.created_at`) to " + day +
		", so the example makes the same bytes every time; for a document of your own, take that out and it is dated when it is made"
}
