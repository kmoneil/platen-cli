package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

var validateCommand = Command{
	Name:    "validate",
	Summary: "say what a render would be, warnings and all, with nothing made",
	Args:    "INPUT...",
	Help: "Sends INPUT to the server, which says whether a render would make a\n" +
		"document, of how many pages, and with which warnings. Nothing is made\n" +
		"and none of the day's documents is spent: only the minute's rate. It is\n" +
		"the loop to run while writing a template.\n" +
		"\n" +
		inputHelp + "\n" +
		"\n" +
		"--draft FILE.png also writes one page as a picture, with DRAFT across it:\n" +
		"a look at the layout that spends none of the day, where a render would.\n" +
		"--page N chooses the page (the first without it) and --scale S its size\n" +
		"(1, the most, without it; 0.5 is quicker). No file is written when the\n" +
		"document is not valid or has no such page.\n" +
		"\n" +
		"    platen validate invoice --draft look.png --page 2\n" +
		"\n" +
		"--page all draws every page, up to 20, side by side on one sheet: the\n" +
		"headers, footers and page numbers of a whole document in one look. Its\n" +
		"scale is --scale or the most at which the sheet fits the plan's pixels.\n" +
		"\n" +
		"    platen validate report --draft sheet.png --page all\n" +
		"\n" +
		"--clip X,Y,W,H draws part of the page larger: W by H millimetres, X\n" +
		"across and Y down from the paper's top left corner (its edge, not its\n" +
		"margin), at --scale or the most up to 4 (384 dpi) at which it has no\n" +
		"more pixels than the whole page at 1. It is for 7 pt type, a hairline\n" +
		"or a rule a pixel off, which a draft of the page blurs. Find the part on\n" +
		"a draft of the page at scale 1 first, where 3.78 pixels are a\n" +
		"millimetre. DRAFT is written across the clip too.\n" +
		"\n" +
		"    platen validate invoice --draft close.png --page 2 --clip 20,40,80,60\n" +
		"\n" +
		"It takes what `platen render` takes, --png, --page and --scale too, so a\n" +
		"page that is not there or a picture too large is known before a document\n" +
		"is spent.\n" +
		"\n" +
		"stdout is one line (and a second for a draft written): `valid, 2 pages,\n" +
		"A4`, `valid, 2 pages, A4, 3 warnings`, or `not valid (CODE)`, with why\n" +
		"on stderr. After the pages is the sheet the first page is on; `letter\n" +
		"(default)` is the one a document that sets no size with\n" +
		"`@page { size: ... }` gets. Each warning is a line on stderr, as a\n" +
		"compiler writes one: `warning CODE FILE:LINE:COLUMN: MESSAGE`. The exit\n" +
		"is the one render would give: 0, 4 with warnings, and otherwise that of\n" +
		"what is wrong, said on stderr with its file, line and column.\n" +
		"\n" +
		"Of more than one page, stderr has a line a page, `page 2 (7% full):\n" +
		"goes on with table.entries; begins table.entries tr`: what it goes on\n" +
		"with from the page before, what begins on it, and how full it is. Past\n" +
		"the plan's pages (too_many_pages) every page is listed, so the part\n" +
		"that ran over is found in one call. --json has them as page_map.\n" +
		"\n" +
		"Several INPUTs, or --data DIR (one document for each .json file in DIR,\n" +
		"as render takes it), are checked each, a line of stdout each after its\n" +
		"name: `customers/acme.json: valid, 1 page, letter (default)`. --rows\n" +
		"FILE checks the one INPUT once for each row of a JSON array of objects\n" +
		"or of a sheet, each row the document's data, as `platen merge --rows`\n" +
		"draws it: `people.csv row 3: valid, 1 page, A4`. One that could not be\n" +
		"sent (a data file that is not JSON) reads `not checked (CODE)`, and\n" +
		"those after where the run stopped `not asked`. It is the free look at\n" +
		"a set before render or merge spends the day on it. The run keeps\n" +
		"to the server's pace, the exit is the worst, --fail-fast stops at the\n" +
		"first that is not valid, and --jobs asks for up to 4 at once. With\n" +
		"--json, `inputs` has a row for each. --draft is for one document.",
	Bind: bindValidate,
}

func bindValidate(fs *flag.FlagSet) Run {
	in := bindInput(fs)
	bindEInvoice(fs, in)
	find := bindFind(fs)
	page := bindPage(fs, true)
	draft := fs.String("draft", "", "write a page as a picture marked DRAFT to this .png `file`: a look at the layout that spends none of the day. --page and --scale choose the page and its size, and --page all is every page on one sheet")
	var clip clipOption
	fs.Var(&clip, "clip", "with --draft, part of the page drawn larger, up to scale 4: `x,y,w,h` in millimetres from the paper's top left corner")
	rows := fs.String("rows", "", "check the one INPUT once for each row of `file`, as `platen merge --rows` draws it: a JSON array of objects, or a sheet (.csv, .tsv) whose header names the keys; - for stdin")
	var s several
	fs.IntVar(&s.jobs, "jobs", 1, "with several inputs, how many to ask for at once, up to 4 (`n`)")
	fs.BoolVar(&s.failFast, "fail-fast", false, "with several inputs, stop at the first that is not valid")
	net := bindNet(fs)
	return func(ctx context.Context, inv *Invocation) report.Report {
		s.data, s.rows = in.dataDir(inv), *rows
		several := len(inv.Args) > 1 || (len(inv.Args) == 1 && (s.data != "" || s.rows != ""))
		if why := in.einvoiceRefused(several); why != "" {
			return inv.usagef("%s", why)
		}
		if why := findRefused(inv, *find, several); why != "" {
			return inv.usagef("%s", why)
		}
		if rep := in.readPassword(inv, *rows); rep != nil {
			return *rep
		}
		if why := clip.refused(*draft, page); why != "" {
			return inv.usagef("%s", why)
		}
		if several {
			return validateSeveral(ctx, inv, in, page, net, *draft, s)
		}
		return validateOne(ctx, inv, oneCheck{in: in, net: net, page: page, find: *find, draft: *draft, clip: clip.v})
	}
}

// oneCheck is what validate of one document was asked for with.
type oneCheck struct {
	in    *inputOptions
	net   *netOptions
	page  *pageOptions
	find  bool
	draft string
	// clip is --clip's, nil without it.
	clip *api.Clip
}

// validateOne is validate of one document: its verdict, and its draft
// when one was asked for.
func validateOne(ctx context.Context, inv *Invocation, o oneCheck) report.Report {
	input, bad := oneInput(inv, "the template to check")
	if bad != nil {
		return *bad
	}
	c, rep := o.net.client(inv)
	if rep != nil {
		return *rep
	}
	body, rep := o.in.body(inv, input)
	if rep != nil {
		return *rep
	}
	if body, rep = o.in.found(ctx, inv, c, input, body, o.find); rep != nil {
		return *rep
	}
	format, bad := checkedFormat(inv, o.page, body, o.draft)
	if bad != nil {
		return *bad
	}
	o.page.apply(body, format)
	if o.draft == "" {
		return validate(ctx, inv, c, input, body)
	}
	if why := draftPath(inv, input, o.draft); why != "" {
		return inv.usagef("%s", why)
	}
	if o.clip != nil {
		raw, _ := json.Marshal(o.clip)
		body.Set("clip", raw)
	}
	return validateDraft(ctx, inv, c, input, body, o.draft, o.page)
}

// clipOption is --clip, part of a page for a draft to draw larger, nil
// until it is given: x,y,w,h in millimetres from the page's top left
// corner, as the server's `clip` (platen t264).
type clipOption struct{ v *api.Clip }

func (o *clipOption) String() string {
	if o == nil || o.v == nil {
		return ""
	}
	return strings.Join([]string{mm(o.v.X), mm(o.v.Y), mm(o.v.Width), mm(o.v.Height)}, ",")
}

// Set reads x,y,w,h: four numbers, the corner from 0 and the sides more
// than 0. How far is too far is the server's to say (each at most 10000,
// past any page), and a clip off the page is no refusal but no draft.
func (o *clipOption) Set(s string) error {
	const shape = "want x,y,w,h: four numbers of millimetres from the page's top left corner, as 20,40,80,60"
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return errors.New(shape)
	}
	var n [4]float64
	for i, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return errors.New(shape)
		}
		n[i] = f
	}
	switch {
	case n[0] < 0 || n[1] < 0:
		return errors.New("x and y are from 0, the page's top left corner")
	case n[2] <= 0 || n[3] <= 0:
		return errors.New("w and h are more than 0")
	}
	o.v = &api.Clip{X: n[0], Y: n[1], Width: n[2], Height: n[3]}
	return nil
}

// refused is what is wrong with --clip beside the other options, "" for
// nothing: it is a draft's, and of one page.
func (o *clipOption) refused(draft string, page *pageOptions) string {
	switch {
	case o.v == nil:
		return ""
	case draft == "":
		return "--clip is part of a page for a draft to draw larger: add --draft FILE.png"
	case page.page.all:
		return "--clip is part of one page, and --page all draws every page on one sheet: give --page N, or no --page for the first"
	}
	return ""
}

// askedClip is the clip a request asks a draft of, nil for none: the
// one --clip or a tool's clip put in it, or the request's own.
func askedClip(body *request.Body) *api.Clip {
	raw, ok := body.Field("clip")
	if !ok {
		return nil
	}
	var c api.Clip
	if json.Unmarshal(raw, &c) != nil {
		return nil
	}
	return &c
}

// validateDraft asks for the verdict and a draft of the page asked for,
// or of every page on one sheet, and writes the draft to path when the
// server drew one: it draws none for a document that is not valid, that
// has no such page, or whose sheet fits the plan's pixels at no scale.
// A document past the plan's pages is not valid and has its draft all
// the same, of the pages up to the first past them (platen t177), so
// that what did not fit is seen: a handbook fitted to 5 pages in a cold
// run was fitted blind, by a validation for each type size.
func validateDraft(ctx context.Context, inv *Invocation, c *api.Client, input string, body *request.Body, path string, page *pageOptions) report.Report {
	// A request that asks for the sheet itself is sent as it is.
	own, _ := body.Field("draft")
	all := page.page.all || (string(own) == `"all"` && page.page.v == nil)
	if all {
		body.Set("draft", []byte(`"all"`))
	} else {
		body.Set("draft", []byte("true"))
	}
	// The file is opened before the server is asked, as render's is.
	file, err := create(inv.path(path))
	if err != nil {
		return unwritable(path, err)
	}
	defer file.discard()
	out, v := verdict(ctx, inv, c, input, body)
	if v == nil || !v.Valid && !pastPages(v) {
		return out
	}
	d := v.Draft
	if d == nil || len(d.PNG) == 0 {
		out.Notes = append(out.Notes, noDraft(v, page, all, askedClip(body)))
		return out
	}
	if err := file.commit(d.PNG); err != nil {
		return unwritable(path, err)
	}
	sum := sha256.Sum256(d.PNG)
	out.Outputs = []report.Output{{
		Path: path, Format: "png", Bytes: int64(len(d.PNG)), Pages: v.Pages, SHA256: hex.EncodeToString(sum[:]),
		Page: &d.Page, Width: &d.Width, Height: &d.Height, Draft: true, Shown: d.Pages, Columns: d.Columns,
	}}
	switch {
	case d.Clip != nil:
		c := report.Clip(*d.Clip)
		out.Outputs[0].Clip = &c
		out.Text += fmt.Sprintf("%s, at scale %s: %s\n", clipDrafted(d, v.Pages), scaleText(d.Scale), path)
	case d.Pages > 1:
		out.Text += fmt.Sprintf("draft of pages %d to %d of %d, %d to a row: %s\n", d.Page, d.Page+d.Pages-1, v.Pages, d.Columns, path)
	default:
		out.Text += fmt.Sprintf("draft of page %d of %d: %s\n", d.Page, v.Pages, path)
	}
	if note := lowerScale(d, page.scale.v, all, "`platen render --png"+pageFlag(page)+" --scale %s`"); note != "" {
		out.Notes = append(out.Notes, note)
	}
	return out
}

// draftMost is the most scale a draft is drawn at, whatever is asked: the
// server's draft_max_scale, which its capabilities do not give.
const draftMost = 1

// lowerScale is the note for a draft drawn at a lower scale than asked,
// "" for none: past a draft's most, which a render of the page as a PNG
// is not held to (render is how the caller says one, with a %s for the
// scale), or lowered until it fits the plan's pixels.
// In the 2026-12-10 cold runs, agents who asked for a draft at 2 or 4 to
// read small print got one at 1 and were not told (t104).
func lowerScale(d *api.Draft, asked *float64, all bool, render string) string {
	if asked == nil || d.Scale <= 0 || d.Scale >= *asked {
		return ""
	}
	if d.Clip != nil {
		// A scale over a clip's most (4) is the server's most for any
		// picture, and refused before anything is drawn.
		return fmt.Sprintf("the draft is at scale %s, not %s: the most at which the clip has no more pixels than the whole page at 1, nor than the plan's; a smaller clip is drawn larger",
			scaleText(d.Scale), strconv.FormatFloat(*asked, 'g', -1, 64))
	}
	what := "the draft"
	if all {
		what = "the sheet"
	}
	got, want := strconv.FormatFloat(d.Scale, 'g', -1, 64), strconv.FormatFloat(*asked, 'g', -1, 64)
	switch {
	case d.Scale < draftMost:
		return fmt.Sprintf("%s is at scale %s, not %s: the most at which it fits the plan's pixels", what, got, want)
	case all:
		return fmt.Sprintf("%s is at scale %s, not %s: a draft's most", what, got, want)
	}
	return fmt.Sprintf("%s is at scale %s, not %s: a draft's most; %s draws more, as one of the day's documents",
		what, got, want, fmt.Sprintf(render, want))
}

// clipDrafted says what part of which page a draft of a clip shows, as
// the server's own /mcp says it.
func clipDrafted(d *api.Draft, pages int) string {
	c := d.Clip
	return fmt.Sprintf("draft of %s by %s mm of page %d of %d, from %s mm across and %s mm down",
		mm(c.Width), mm(c.Height), d.Page, pages, mm(c.X), mm(c.Y))
}

// scaleText is a scale the server chose to the hundredth: one it works
// out for a clip has every digit of a float (3.473397760119045).
func scaleText(s float64) string {
	return strconv.FormatFloat(math.Round(s*100)/100, 'f', -1, 64)
}

// pageFlag is the --page of a draft of one page, as render takes it.
func pageFlag(page *pageOptions) string {
	if page.page.v == nil {
		return ""
	}
	return " --page " + strconv.Itoa(*page.page.v)
}

// pastPages is whether a verdict is a document past the plan's pages,
// which has a draft though it is not valid.
func pastPages(v *api.Verdict) bool {
	return !v.Valid && v.Refused != nil && v.Refused.Code == "too_many_pages"
}

// noDraft is the note for a document the server drew no draft of: a
// valid one, or one past the plan's pages, whose draft goes no further
// than the first page past them. Which page that is the verdict does not
// say: when pages count in sheets it is not always the plan's and one.
// clip is the clip asked for, nil for none: one that misses the page is
// drawn as nothing, and the document is valid all the same.
func noDraft(v *api.Verdict, page *pageOptions, all bool, clip *api.Clip) string {
	if all {
		pages := "the document's " + count(v.Pages, "page")
		if pastPages(v) {
			pages = "the pages up to the first past the plan's"
		}
		return fmt.Sprintf("no draft was written: a sheet of %s fits the plan's pixels at no scale; `--page N` draws one page", pages)
	}
	asked := 1
	if page.page.v != nil {
		asked = *page.page.v
	}
	if pastPages(v) && asked <= v.Pages {
		return fmt.Sprintf("no draft was written: page %d was asked for, and a document past the plan's pages is drafted no further than the first page past them", asked)
	}
	if clip != nil && asked <= v.Pages {
		return fmt.Sprintf("no draft was written: the clip, from %s mm across and %s mm down, misses page %d%s",
			mm(clip.X), mm(clip.Y), asked, pageSize(v, asked))
	}
	return fmt.Sprintf("no draft was written: the document has %s, and page %d was asked for", count(v.Pages, "page"), asked)
}

// pageSize is ", which is W by H mm" of page n, from the verdict's
// report, or its sheet for the first page; "" when neither says.
func pageSize(v *api.Verdict, n int) string {
	if v.Report != nil {
		for _, run := range v.Report.Pages {
			if run.First <= n && n <= run.Last {
				return fmt.Sprintf(", which is %s by %s mm", mm(run.WidthMM), mm(run.HeightMM))
			}
		}
	}
	if v.Sheet != nil && n == 1 {
		return fmt.Sprintf(", which is %s by %s mm", mm(v.Sheet.WidthMM), mm(v.Sheet.HeightMM))
	}
	return ""
}

// draftPath is what is wrong with where a draft is to be written, "" for
// nothing: it is a picture, in a file, and not the input's own.
func draftPath(inv *Invocation, input, out string) string {
	switch {
	case out == "-":
		return "a draft is written to a file, for looking at: `--draft FILE.png`"
	case strings.ToLower(filepath.Ext(out)) != ".png":
		return fmt.Sprintf("`--draft %s`: a draft is a PNG picture, so name the file .png", out)
	case input != "-" && overInput(inv, input, out):
		return fmt.Sprintf("the draft would be written over its own input, %s: name another file", out)
	}
	return ""
}

// checkedFormat is what one document is checked as, pdf or png, and the
// usage error of page options that a check without a draft or a PNG has
// no use for.
func checkedFormat(inv *Invocation, page *pageOptions, body *request.Body, draft string) (string, *report.Report) {
	format := "pdf"
	if page.png || asksForPNG(body) {
		format = "png"
	}
	if page.page.all && draft == "" {
		rep := inv.usagef("%s", allIsADrafts)
		return "", &rep
	}
	if format != "png" && draft == "" && (page.page.v != nil || page.scale.v != nil) {
		rep := inv.usagef("--page and --scale are for one page as a picture: add --draft FILE for a look at it, or --png to check what `render --png` would make")
		return "", &rep
	}
	return format, nil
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
		return refused(inv, input, body, failure(err, c.BaseURL)), nil
	}
	rep := report.Report{
		Exit:            exitcode.OK,
		Warnings:        warnings(v.Warnings),
		WarningsDropped: v.WarningsDropped,
		RenderMs:        &v.RenderMs,
		Renderer:        &v.Renderer,
		Limits:          limits(v.Limits),
		KeyFrom:         inv.keyFrom,
		Valid:           &v.Valid,
		Pages:           &v.Pages,
		Sheet:           sheet(v.Sheet),
		StandIns:        standIns(v.StandIns),
		Fallbacks:       fallbacks(v.Fallbacks),
		PageMap:         pageMap(v.PageMap),
		PDF:             pdfReport(v.Report),
	}
	if v.Valid {
		rep.Bytes, rep.SHA256 = v.Size, v.SHA256
	}
	if v.Valid {
		for _, n := range []string{standInNote(rep.StandIns), fallbackNote(rep.Fallbacks)} {
			if n != "" {
				rep.Notes = append(rep.Notes, n)
			}
		}
	}
	// The sheet stands beside the page count: a document that sets no
	// size is on the server's own, which "valid, 4 pages" does not say.
	pages := count(v.Pages, "page")
	if rep.Sheet != nil {
		pages += ", " + rep.Sheet.String()
	}
	n := len(rep.Warnings) + rep.WarningsDropped
	switch {
	case !v.Valid:
		rep.Exit, rep.Error = verdictError(v)
		if h := inv.filterHint(rep.Error); h != "" && rep.Error.Hint == "" {
			rep.Error.Hint = h
		}
		if rep.Error.Code == "too_many_pages" && rep.Error.Hint == "" {
			rep.Error.Hint = tooManyPagesHint
		}
		inv.reword(rep.Error)
		// The verdict names the code alone: the error on stderr says the
		// title with its detail, and the two together said the title twice
		// (t85). A run of several reads INPUT: not valid (CODE) a line.
		rep.Text = fmt.Sprintf("not valid (%s)\n", rep.Error.Code)
	case n > 0:
		rep.Exit = exitcode.Warnings
		rep.Text = fmt.Sprintf("valid, %s, %s\n", pages, count(n, "warning"))
	default:
		rep.Text = fmt.Sprintf("valid, %s\n", pages)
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
// exit a render of the same input would give. Its status is the answer's,
// 200, and its request the answer's X-Request-Id: with 0 and no request,
// as an error made here has, an agent read a too_many_pages verdict as
// the CLI refusing on its own, before the server was asked (t103).
func verdictError(v *api.Verdict) (exitcode.Code, *report.Error) {
	r := v.Refused
	if r == nil {
		// Not valid, and no reason given: the answer is not one the
		// server's contract has.
		return exitcode.Unavailable, &report.Error{
			Code: report.CodeBadAnswer, Title: "The answer was not the server's",
			Detail: "the server said the document is not valid, and not why",
			Status: http.StatusOK, RequestID: v.RequestID,
		}
	}
	e := &report.Error{
		Code: r.Code, Title: r.Title, Detail: r.Detail, Hint: hints[r.Code],
		Status: http.StatusOK, RequestID: v.RequestID,
	}
	e.File, e.Line, e.Column, e.IncludedAt = inPartial(r.Line, r.Column, r.File, r.FileLine, r.FileColumn)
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
