package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

var mergeCommand = Command{
	Name:    "merge",
	Summary: "make one PDF of several documents, in order",
	Args:    "INPUT...",
	Help: "Sends the INPUTs to the server as one merge and writes one PDF of them\n" +
		"all, in the order given, to -o's file, or with -o - to stdout as bytes:\n" +
		"`platen merge cover/ report/ appendix/ -o book.pdf`. stdout is the path\n" +
		"written, one line.\n" +
		"\n" +
		"Each INPUT is what render takes: a template directory, a .json request,\n" +
		"a Markdown file or a document as HTML. The options go over every one, as\n" +
		"render's do over several. --data DIR draws the one INPUT once for each\n" +
		".json file in DIR, in the order of their names, as one file:\n" +
		"`platen merge statement/ --data customers/ -o statements.pdf`.\n" +
		"--rows FILE draws it once for each row of a JSON array of objects or\n" +
		"of a sheet (.csv, .tsv, its header the keys), each row the document's\n" +
		"data: `platen merge certificate/ --rows people.csv -o all.pdf`. What\n" +
		"every document has the same, the template, its style sheet and files,\n" +
		"is sent once.\n" +
		"\n" +
		"A merge is for documents each of their own: its own page count, \"Page\n" +
		"1 of 2\", its own warnings. Rows that are one document, a sheet of\n" +
		"labels or a run of badges, are one template that loops over them:\n" +
		"`platen render badge/ --data rows=people.csv`, one of the day's\n" +
		"documents, held only to the plan's pages.\n" +
		"\n" +
		"Each document keeps its own sheet and its own page count, so\n" +
		"counter(pages) is the document's. A warning whose place does not say\n" +
		"whose it is names its input, `warning resource_not_found logo.png in\n" +
		"report/: ...`, and so does the refusal of one document. Any refusal\n" +
		"makes no file: the merge is made whole or not at all.\n" +
		"\n" +
		"Each document is one of the day's. A merge is let in only when that many\n" +
		"are left, and is refused whole otherwise, nothing spent. The file is held\n" +
		"to one request's limits whole, its pages too, so a merge makes no\n" +
		"document longer than a render may. `platen capabilities plans` says how\n" +
		"many documents a merge takes; `platen validate` checks each, for none of\n" +
		"the day, and takes --data DIR and --rows FILE as merge does.",
	Bind: bindMerge,
}

func bindMerge(fs *flag.FlagSet) Run {
	out := fs.String("o", "", "write the PDF to `file`, .pdf, or - for stdout")
	rows := fs.String("rows", "", "draw the one INPUT once for each row of `file`, a document each: a JSON array of objects, or a sheet (.csv, .tsv) whose header names the keys; - for stdin")
	in := bindInput(fs)
	net := bindNet(fs)
	return func(ctx context.Context, inv *Invocation) report.Report {
		if len(inv.Args) == 0 {
			return inv.usagef("needs the documents to merge, in order: template directories, documents or requests")
		}
		if why := mergeOutput(inv, *out); why != "" {
			return inv.usagef("%s", why)
		}
		if rep := in.readPassword(inv, *rows); rep != nil {
			return *rep
		}
		if *rows != "" {
			return mergeRows(ctx, inv, in, net, *rows, *out)
		}
		return mergeInputs(ctx, inv, in, net, *out)
	}
}

// mergeInputs is merge of its INPUTs, or of one under --data DIR, a
// document for each data file. What is wrong with how it was asked for
// is said before anything is sent.
func mergeInputs(ctx context.Context, inv *Invocation, in *inputOptions, net *netOptions, out string) report.Report {
	s := several{jobs: 1, data: in.dataDir(inv)}
	docs, bad := documentsOf(inv, "", s)
	if bad != nil {
		return *bad
	}
	if bad := s.mistaken(inv, in, docs, "give each INPUT by its name"); bad != nil {
		return *bad
	}
	for _, p := range docs {
		if out != "-" && (overInput(inv, p.from, out) || overInput(inv, p.input, out)) {
			return inv.usagef("the PDF would be written over one of its inputs, %s: name another file with -o", out)
		}
	}
	c, rep := net.client(inv)
	if rep != nil {
		return *rep
	}
	bodies := make([]*request.Body, len(docs))
	for i, p := range docs {
		each := *in
		if p.data != "" {
			each.data = p.data
		}
		body, rep := each.body(inv, p.from)
		if rep != nil {
			return *rep
		}
		bodies[i] = body
	}
	m := mergeRun{docs: docs, bodies: bodies}
	if s.data != "" {
		m.template = inv.Args[0]
	}
	return merge(ctx, inv, c, m, out)
}

// mergeRows is merge --rows: the one INPUT drawn once for each row of a
// file, each row the document's data whole, the template read once. What
// is wrong with how it was asked for is said before anything is read.
func mergeRows(ctx context.Context, inv *Invocation, in *inputOptions, net *netOptions, from, out string) report.Report {
	input := inv.Args[0]
	if why := rowsMistaken(inv, in, from); why != "" {
		return inv.usagef("%s", why)
	}
	if out != "-" && (overInput(inv, from, out) || overInput(inv, input, out)) {
		return inv.usagef("the PDF would be written over one of its inputs, %s: name another file with -o", out)
	}
	src := request.Source{Dir: inv.Dir, Stdin: inv.Stdin}
	rows, shown, err := request.Rows(src, from)
	if err != nil {
		return *inputFailure(inv, err)
	}
	// The first row's body is built as any is, so that every option is
	// read and checked once; the others take its template, style sheet and
	// files as they are, with data of their own.
	first := *in
	first.over = map[string]json.RawMessage{"data": rows[0]}
	body, rep := first.body(inv, input)
	if rep != nil {
		return *rep
	}
	if body.Shape == request.Markdown {
		return inv.usagef("%s", markdownRows(input))
	}
	m := mergeRun{template: input, rows: shown, docs: make([]planned, len(rows)), bodies: make([]*request.Body, len(rows))}
	opt := in.options()
	for i, row := range rows {
		m.docs[i] = planned{input: rowName(shown, i), from: input}
		if i == 0 {
			body.Places.Data = shown
			m.bodies[i] = body
			continue
		}
		data, err := request.RowData(src, row, opt)
		if err != nil {
			rep := inputFailure(inv, err)
			rep.Error.Input = m.docs[i].input
			return *rep
		}
		m.bodies[i] = body.WithData(data, shown)
	}
	c, rep := net.client(inv)
	if rep != nil {
		return *rep
	}
	return merge(ctx, inv, c, m, out)
}

// rowsMistaken is what is wrong with --rows FROM, for merge and validate
// alike, "" for nothing: each row is the one INPUT's data whole, and
// stdin can be read once.
func rowsMistaken(inv *Invocation, in *inputOptions, from string) string {
	named := slices.ContainsFunc(in.dataNamed, func(spec string) bool { return strings.HasSuffix(spec, "=-") })
	switch {
	case len(inv.Args) > 1:
		return fmt.Sprintf("--rows %s draws one INPUT once for each row, and %d were given: %s", from, len(inv.Args), strings.Join(inv.Args, " "))
	case in.data != "":
		return fmt.Sprintf("--rows %s gives each document its data whole, and so would --data %s: leave out one (--data NAME=FILE puts a file under a name in each row's data)", from, in.data)
	case named:
		return "--data NAME=- would be read for each row, and stdin can be read once: give the file by its name"
	case from == "-" && (inv.Args[0] == "-" || in.css == "-" || in.cssLast == "-"):
		return "stdin can be read once, and both --rows and another part ask for it: give one of them by its name"
	}
	return ""
}

// rowName is what the document of row i of a --rows file, from 0, is
// named in its line, its warnings and its failure: `people.csv row 3`.
func rowName(shown string, i int) string {
	return fmt.Sprintf("%s row %d", shown, i+1)
}

// markdownRows is the refusal of --rows over a Markdown file, which has
// no template for a row's data to fill.
func markdownRows(input string) string {
	return fmt.Sprintf("--rows fills a template, a document a row, and %s is Markdown, drawn as it is written: give a template directory, a document or a request", input)
}

// mergeOutput is what is wrong with -o for a merge, "" for nothing. A
// merge has several inputs and no one name to write the file under, so
// -o is asked for, and it is a PDF.
func mergeOutput(inv *Invocation, out string) string {
	switch {
	case out == "":
		return "a merge has no one input to name the PDF after: give `-o FILE.pdf`, or `-o -` for its bytes on stdout"
	case out == "-" && inv.JSON:
		return "--json and `-o -` both want stdout: write the PDF to a file, or leave out --json"
	case out != "-" && !strings.EqualFold(filepath.Ext(out), ".pdf"):
		return fmt.Sprintf("`-o %s`: a merge is a PDF, so name the file .pdf", out)
	}
	return ""
}

// mergeRun is a merge's documents, in order, and the request each made.
type mergeRun struct {
	docs   []planned
	bodies []*request.Body
	// template is the one INPUT every document is drawn from, under
	// --rows or --data DIR, "" for a merge of several; rows is the file of
	// rows, as it is shown, under --rows.
	template, rows string
}

// json is the merge's body: {"documents": [...]}, each a render's, with
// what every one of them has the same sent once beside them.
func (m mergeRun) json() []byte {
	return request.MergeJSON(m.bodies)
}

// tooMany is the refusal of a merge of more documents than the server
// puts in one file, said before anything is sent, nil when it is not
// more or that is not known. Only a merge of one template, whose rows
// may be many, is checked, and only one sent with no key, held to a
// number known here: the plan without an account's, from the server's
// capabilities. A key's plan is the server's to know, and it says so.
func (m mergeRun) tooMany(ctx context.Context, inv *Invocation, c *api.Client) *report.Report {
	if m.template == "" {
		return nil
	}
	if found, err := inv.credentials().For(c.BaseURL); err != nil || found != nil {
		return nil
	}
	quiet := *c
	quiet.Retries, quiet.OnWait = 0, nil
	raw, err := capabilitiesOf(ctx, inv, &quiet, false)
	if err != nil {
		return nil
	}
	var caps struct {
		Plans map[string]struct {
			Limits struct {
				MergeDocuments int `json:"merge_documents"`
			} `json:"limits"`
		} `json:"plans"`
	}
	if json.Unmarshal(raw, &caps) != nil {
		return nil
	}
	most := caps.Plans["anonymous"].Limits.MergeDocuments
	if most <= 0 || len(m.docs) <= most {
		return nil
	}
	rep := report.Report{Exit: exitcode.ForProblem("too_many_documents", 422), Error: &report.Error{
		Code: "too_many_documents", Title: "The merge has too many documents",
		Detail: fmt.Sprintf("the merge has %d documents, more than the %d a merge without an account puts in one file: send it in parts of up to %d", len(m.docs), most, most),
		Hint:   m.loopHint("nothing was sent to the server"),
		Docs:   api.DefaultBaseURL + "/docs/errors#too_many_documents",
	}}
	return &rep
}

// loopHint is too_many_documents' hint for a merge of one template: the
// other way, a loop over the rows in one document, which is one of the
// day's and has no such limit. Rows that are each a document of their own
// are sent in parts, as the detail says. Each of lead's words is said
// first; for a merge of several, lead alone.
func (m mergeRun) loopHint(lead string) string {
	if m.template == "" {
		return lead
	}
	give := "give the template the rows as one list"
	if m.rows != "" {
		give = fmt.Sprintf("`platen render %s --data rows=%s` gives the template them as `rows`", m.template, m.rows)
	}
	return lead + "; when the rows are one document (a sheet of labels, a run of badges), loop over them in one template: " +
		give + ", and one document is one of the day's, held only to the plan's pages"
}

// merge asks the server for the one PDF and writes it to out.
func merge(ctx context.Context, inv *Invocation, c *api.Client, m mergeRun, out string) report.Report {
	if bad := m.tooMany(ctx, inv, c); bad != nil {
		return *bad
	}
	// The file is opened before the server is asked, as render's is, so
	// an output that cannot be written costs none of the day's documents.
	var file *pending
	if out != "-" {
		var err error
		if file, err = create(inv.path(out)); err != nil {
			return unwritable(out, err)
		}
		defer file.discard()
	}
	a, err := c.Merge(ctx, m.json())
	if err != nil {
		return m.refused(inv, err, failure(err, c.BaseURL))
	}
	if a.Format != "pdf" {
		return failure(&api.TransportError{Status: 200, Detail: fmt.Sprintf(
			"asked for a PDF, and the server's answer is a %s; nothing was written", strings.ToUpper(a.Format))}, c.BaseURL)
	}
	rep := report.Report{
		Exit:            exitcode.OK,
		Outputs:         []report.Output{{Path: out, Format: a.Format, Bytes: int64(len(a.Bytes)), Pages: a.Pages, SHA256: a.SHA256}},
		Warnings:        m.warnings(a.Warnings, -1),
		WarningsDropped: a.WarningsDropped,
		RenderMs:        &a.RenderMs,
		Renderer:        &a.Renderer,
		Limits:          limits(a.Limits),
		KeyFrom:         inv.keyFrom,
		Sheet:           sheet(a.Sheet),
		StandIns:        standIns(a.StandIns),
		Fallbacks:       fallbacks(a.Fallbacks),
		PDF:             pdfReport(a.Report),
	}
	if len(rep.Warnings) > 0 || rep.WarningsDropped > 0 {
		rep.Exit = exitcode.Warnings
	}
	rep.Hints = m.hints(inv, rep.Warnings, true)
	if file == nil {
		if _, err := inv.Stdout.Write(a.Bytes); err != nil {
			return unwritable("stdout", err)
		}
		return rep
	}
	if err := file.commit(a.Bytes); err != nil {
		return unwritable(out, err)
	}
	rep.Text = out + "\n"
	return rep
}

// mergeTooManyPagesHint is too_many_pages' hint for a merge, whose file
// is held to the plan's pages whole.
const mergeTooManyPagesHint = "a merged file is held to the plan's pages as one document is: merge fewer, or shorten them; `platen validate` says how many pages each has, and spends none of the day"

// refused finishes the report of a merge the server would not make: the
// document it refused, when it said which, names its input, and its place
// and its warnings are put in their files.
func (m mergeRun) refused(inv *Invocation, err error, rep report.Report) report.Report {
	var p *api.Problem
	if !errors.As(err, &p) || rep.Error == nil {
		return rep
	}
	// A strict_failed of a merge lists the refused document's warnings
	// with no `document` of their own: they are the refusal's.
	i := m.documentOf(p)
	rep.Warnings = m.warnings(p.Warnings, i)
	rep.Hints = m.hints(inv, rep.Warnings, false)
	if i >= 0 {
		e := rep.Error
		e.Input = m.docs[i].input
		e.File, e.Line = placeIn(m.bodies[i].Places, e.File, e.Line, e.IncludedAt)
		if h := inv.filterHint(e); h != "" && e.Hint == "" {
			e.Hint = h
		}
	}
	switch rep.Error.Code {
	case "too_many_pages":
		rep.Error.Hint = mergeTooManyPagesHint
	case "too_many_documents":
		if m.template != "" {
			rep.Error.Hint = m.loopHint("send the rows in parts of that many, a file each")
		}
	}
	return rep
}

// documentOf is the document a merge's refusal is of, from 0: the
// server's `document`, or for a mistake in one document's body the one
// its detail opens with ("documents[1]: ..."). -1 for none.
func (m mergeRun) documentOf(p *api.Problem) int {
	i := -1
	if p.Document != nil {
		i = *p.Document
	} else if rest, ok := strings.CutPrefix(p.Detail, "documents["); ok {
		if n, _, ok := strings.Cut(rest, "]"); ok {
			if v, err := strconv.Atoi(n); err == nil {
				i = v
			}
		}
	}
	if i < 0 || i >= len(m.docs) {
		return -1
	}
	return i
}

// warnings is the server's warnings of a merge as the report carries
// them: each in the file its line counts in, and named by its input. A
// warning that names no document is of the document whole, from 0, or
// of none for -1.
func (m mergeRun) warnings(from []api.Warning, whole int) []report.Warning {
	out := warnings(from)
	for i, w := range from {
		d := whole
		if w.Document != nil && *w.Document >= 0 && *w.Document < len(m.docs) {
			d = *w.Document
		}
		if d < 0 {
			continue
		}
		r := &out[i]
		r.Input = m.docs[d].input
		r.File, r.Line = placeIn(m.bodies[d].Places, r.File, r.Line, r.IncludedAt)
	}
	return out
}

// hints is each document's hints for its own warnings, in the order of
// the documents, each said once. drawn is whether the file was made,
// when a template sent with no data gets its hint too.
func (m mergeRun) hints(inv *Invocation, ws []report.Warning, drawn bool) []string {
	var out []string
	seen := map[string]bool{}
	for i, p := range m.docs {
		var own []report.Warning
		for _, w := range ws {
			if w.Input == p.input {
				own = append(own, w)
			}
		}
		var hs []string
		if drawn {
			hs = drawnHints(inv, p.from, m.bodies[i], own)
		} else {
			hs = hintsFor(inv, p.from, m.bodies[i], own)
		}
		for _, h := range hs {
			if !seen[h] {
				seen[h] = true
				out = append(out, h)
			}
		}
	}
	return out
}
