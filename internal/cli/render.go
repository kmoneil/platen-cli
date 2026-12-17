package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

var renderCommand = Command{
	Name:    "render",
	Summary: "make a document: a template in, a PDF out, or one page as a PNG",
	Args:    "INPUT...",
	Help: "Sends INPUT to the server and writes the document it makes.\n" +
		"\n" +
		inputHelp + "\n" +
		"\n" +
		"The document goes to -o's file, whose extension, .pdf or .png, is its\n" +
		"format, or with -o - to stdout as bytes. With no -o it is named after\n" +
		"INPUT, in the working directory: invoice/, invoice.html and invoice.json\n" +
		"each write invoice.pdf, or invoice.png with --png. A request from stdin\n" +
		"needs -o. stdout is the path written, one line.\n" +
		"\n" +
		"--png draws one page as a picture: --page says which, from 1, and --scale\n" +
		"how large. A picture is a document made, as a PDF is; for a look that\n" +
		"spends nothing, `platen validate INPUT --draft FILE.png`.\n" +
		"\n" +
		"The sheet is letter unless the document's CSS says another: for A4,\n" +
		"`@page { size: A4 }`. `platen validate` says which it is.\n" +
		"\n" +
		"Each warning the server finds is a line on stderr, as a compiler writes\n" +
		"one: `warning CODE FILE:LINE:COLUMN: MESSAGE`. The document is still\n" +
		"written: exit 4. With --strict a warning makes nothing and counts\n" +
		"nothing: exit 5. The file is written whole or not at all, so a failure\n" +
		"never leaves half a document or replaces a good one.\n" +
		"\n" +
		"A document counts toward the day's limit; `platen validate` says what a\n" +
		"render would be, warnings and all, and counts toward none of it. So\n" +
		"validate until it is clean, then render once.\n" +
		"\n" +
		"Several INPUTs make a document each, named after its input, in the\n" +
		"working directory or in -d's: `platen render invoices/*/ -d out`. The\n" +
		"options go over every one. One that fails does not stop the rest, and\n" +
		"the exit is the worst of them, so 0 and 4 still say every document was\n" +
		"written; --fail-fast stops at the first. A failure every later input\n" +
		"would meet too (the limit, the key, the server out of reach) stops the\n" +
		"run, and the rest are not asked for. The run keeps to the pace the\n" +
		"server's answers give, so none is refused for coming too fast, and\n" +
		"before the first it asks what is left of the day: with fewer documents\n" +
		"left than there are to make, none is made, so that what is left is not\n" +
		"spent on a part of a set; --partial makes the first ones, and names the\n" +
		"rest. A wait the server names besides, for the time the documents keep\n" +
		"its renderers busy, the run waits out, up to 2 minutes, and goes on.\n" +
		"--changed passes by an input whose document is newer than every file\n" +
		"it is made from, so a second run makes only what changed. With --json,\n" +
		"`inputs` has a row for each.\n" +
		"\n" +
		"--data DIR draws the one INPUT once for each .json file in DIR, as a\n" +
		"run of several: `platen render statement/ --data customers/ -d out`\n" +
		"writes out/acme.pdf with customers/acme.json as its data. A dot file\n" +
		"and a directory in DIR are passed by. Each row, warning and failure\n" +
		"names its data file. Keep DIR out of a template directory, or in its\n" +
		"samples/, since every other file in one is sent with each document.",
	Bind: bindRender,
}

func bindRender(fs *flag.FlagSet) Run {
	out := fs.String("o", "", "write the document to `file`, .pdf or .png, or - for stdout")
	var s several
	fs.StringVar(&s.dir, "d", "", "write each document into `dir`, named after its input: where several inputs go")
	fs.IntVar(&s.jobs, "jobs", 1, "with several inputs, how many documents to ask for at once, up to 4 (`n`)")
	fs.BoolVar(&s.failFast, "fail-fast", false, "with several inputs, stop at the first that fails")
	fs.BoolVar(&s.partial, "partial", false, "with several inputs and fewer documents left today than there are to make, make the first ones; without it, none")
	fs.BoolVar(&s.changed, "changed", false, "pass by an input whose document is newer than every file it is made from")
	in := bindInput(fs)
	bindEInvoice(fs, in)
	find := bindFind(fs)
	page := bindPage(fs, false)
	net := bindNet(fs)
	return func(ctx context.Context, inv *Invocation) report.Report {
		s.data = in.dataDir(inv)
		if why := in.einvoiceRefused(len(inv.Args) > 1 || s.data != ""); why != "" {
			return inv.usagef("%s", why)
		}
		several := len(inv.Args) > 1 || (len(inv.Args) == 1 && (s.dir != "" || s.changed || s.data != ""))
		if why := findRefused(inv, *find, several); why != "" {
			return inv.usagef("%s", why)
		}
		if rep := in.readPassword(inv, ""); rep != nil {
			return *rep
		}
		if several {
			return renderSeveral(ctx, inv, in, page, net, *out, s)
		}
		input, bad := oneInput(inv, "the template to draw")
		if bad != nil {
			return *bad
		}
		if *out == "-" && inv.JSON {
			return inv.usagef("--json and `-o -` both want stdout: write the document to a file, or leave out --json")
		}
		c, rep := net.client(inv)
		if rep != nil {
			return *rep
		}
		body, rep := in.body(inv, input)
		if rep != nil {
			return *rep
		}
		if body, rep = in.found(ctx, inv, c, input, body, *find); rep != nil {
			return *rep
		}
		dest, why := destinationOf(inv, input, *out, page, asksForPNG(body))
		if why != "" {
			return inv.usagef("%s", why)
		}
		page.apply(body, dest.format)
		return render(ctx, inv, c, input, body, dest)
	}
}

// oneInput is the command's one INPUT, or the usage error of none or of
// several. what is what an INPUT is to this command.
func oneInput(inv *Invocation, what string) (string, *report.Report) {
	switch len(inv.Args) {
	case 1:
		return inv.Args[0], nil
	case 0:
		rep := inv.usagef("needs %s: a template directory, a document, a request, or - for a request on stdin", what)
		return "", &rep
	default:
		rep := inv.usagef("takes one INPUT, and was given %d: %s", len(inv.Args), strings.Join(inv.Args, " "))
		return "", &rep
	}
}

// destination is where a document goes, and in which format.
type destination struct {
	// path is the file as it was given, or "-" for stdout.
	path string
	// format is "pdf" or "png".
	format string
}

// destinationOf is where the document made from input goes, given -o and
// the options that ask for a picture, or what is wrong with how they were
// given. own is whether the request itself asks for a PNG.
func destinationOf(inv *Invocation, input, out string, page *pageOptions, own bool) (destination, string) {
	format := "pdf"
	if page.png || own {
		format = "png"
	}
	if page.page.all {
		return destination{}, allIsADrafts
	}
	switch {
	case out == "" && input == "-":
		return destination{}, "what is read from stdin has no name to write the document under: give `-o FILE`, or `-o -` for its bytes on stdout"
	case out == "":
		out = stem(inv, input) + "." + format
	case out == "-":
	default:
		switch strings.ToLower(filepath.Ext(out)) {
		case ".pdf":
			if page.png {
				return destination{}, fmt.Sprintf("--png asks for a picture, and `-o %s` names a PDF: leave out --png, or name the file .png", out)
			}
			format = "pdf"
		case ".png":
			format = "png"
		default:
			return destination{}, fmt.Sprintf("`-o %s`: the file's extension is the format, and platen writes .pdf and .png", out)
		}
	}
	if format != "png" && (page.page.v != nil || page.scale.v != nil) {
		return destination{}, "--page and --scale are for one page as a picture: add --png, or name the file .png"
	}
	if out != "-" && input != "-" && overInput(inv, input, out) {
		return destination{}, fmt.Sprintf("the document would be written over its own input, %s: name another file with -o", out)
	}
	return destination{out, format}, ""
}

// stem is what a document is named after: its input's name without the
// extension, and for a directory the directory's name.
func stem(inv *Invocation, input string) string {
	base := filepath.Base(filepath.Clean(input))
	if base == "." || base == ".." || base == string(filepath.Separator) {
		// The working directory, or its parent: named as it is on disk.
		if abs, err := filepath.Abs(inv.path(input)); err == nil {
			base = filepath.Base(abs)
		}
	}
	if st, err := os.Stat(inv.path(input)); err == nil && st.IsDir() {
		return base
	}
	if s := strings.TrimSuffix(base, filepath.Ext(base)); s != "" {
		return s
	}
	return base
}

// overInput reports whether out is the input's own file, or a file of the
// input's directory that is a part of the request.
func overInput(inv *Invocation, input, out string) bool {
	oi, err := os.Stat(inv.path(out))
	if err != nil {
		return false
	}
	ii, err := os.Stat(inv.path(input))
	return err == nil && os.SameFile(ii, oi)
}

// render asks the server for the document body makes and writes it to
// dest.
func render(ctx context.Context, inv *Invocation, c *api.Client, input string, body *request.Body, dest destination) report.Report {
	// The file is opened before the server is asked, so an output that
	// cannot be written costs none of the day's documents.
	var file *pending
	if dest.path != "-" {
		var err error
		if file, err = create(inv.path(dest.path)); err != nil {
			return unwritable(dest.path, err)
		}
		defer file.discard()
	}

	a, err := c.Render(ctx, body.JSON())
	if err != nil {
		return refused(inv, input, body, failure(err, c.BaseURL))
	}
	if a.Format != dest.format {
		return failure(&api.TransportError{Status: 200, Detail: fmt.Sprintf(
			"asked for a %s, and the server's answer is a %s; nothing was written", strings.ToUpper(dest.format), strings.ToUpper(a.Format))}, c.BaseURL)
	}

	o := report.Output{Path: dest.path, Format: a.Format, Bytes: int64(len(a.Bytes)), Pages: a.Pages, SHA256: a.SHA256}
	if a.Format == "png" {
		o.Page, o.Width, o.Height = &a.Page, &a.Width, &a.Height
	}
	rep := placed(report.Report{
		Exit:            exitcode.OK,
		Outputs:         []report.Output{o},
		Warnings:        warnings(a.Warnings),
		WarningsDropped: a.WarningsDropped,
		RenderMs:        &a.RenderMs,
		Renderer:        &a.Renderer,
		Limits:          limits(a.Limits),
		KeyFrom:         inv.keyFrom,
		Sheet:           sheet(a.Sheet),
		StandIns:        standIns(a.StandIns),
		Fallbacks:       fallbacks(a.Fallbacks),
		PDF:             pdfReport(a.Report),
	}, body.Places)
	// The stand-ins and fallbacks are in the report; the notes of them
	// are validate's, which comes first, and are not said again with
	// every document.
	if len(rep.Warnings) > 0 || rep.WarningsDropped > 0 {
		// 0 and 4 always mean a document was written.
		rep.Exit = exitcode.Warnings
	}
	rep.Hints = drawnHints(inv, input, body, rep.Warnings)
	if file == nil {
		if _, err := inv.Stdout.Write(a.Bytes); err != nil {
			return unwritable("stdout", err)
		}
		return rep
	}
	if err := file.commit(a.Bytes); err != nil {
		return unwritable(dest.path, err)
	}
	rep.Text = dest.path + "\n"
	return rep
}

// tooManyPagesHint is what to do about a document past the plan's pages.
// The error above it says how many pages the document has (platen t136),
// so the hint does not say it again.
const tooManyPagesHint = "shorten the document, or make it in parts, each a file of its own (a merge is held to the plan's pages as one document is); `platen validate` says how many pages each has, and its `--draft FILE.png --page N` draws a page up to the first past the plan's, to see what did not fit; it spends none of the day"

// refused finishes the report of a request the server would not draw:
// its places are given their file, and its hint is made from what the
// server said and what was sent.
func refused(inv *Invocation, input string, body *request.Body, rep report.Report) report.Report {
	rep = placed(rep, body.Places)
	rep.Hints = hintsFor(inv, input, body, rep.Warnings)
	if rep.Error == nil {
		return rep
	}
	if h := inv.filterHint(rep.Error); h != "" && rep.Error.Hint == "" {
		rep.Error.Hint = h
	}
	switch rep.Error.Code {
	case "body_too_large":
		rep.Error.Hint = largest(body)
	case "too_many_pages":
		rep.Error.Hint = tooManyPagesHint
	}
	inv.reword(rep.Error)
	return rep
}

// toolHints is hints and tooManyPagesHint as a tool's caller is told
// them: the same, in the tools' names and arguments, since an agent that
// has only the tools has no command to run and no option to give.
var toolHints = map[string]string{
	"quota_exhausted": "validate_document spends none of the day: it still says what a render would be",
	"strict_failed":   "nothing was made and nothing counted; fix each warning, or draw it without `strict`",
	"page_not_found":  "`page` counts from 1; validate_document says how many pages the document has",
	"png_too_large":   "draw it at a lower `scale`",
	"too_many_pages":  "shorten the document, or make it in parts, each a file of its own (a merge is held to the plan's pages as one document is); validate_document says how many pages each has, and with draft draws a page up to the first past the plan's, to see what did not fit; it spends none of the day",
}

// reword gives a refusal's hint in a tool's words (toolHints) when a
// tool's call is being answered and the hint is the command line's for
// that code. A hint made for this refusal alone is left as it is.
func (inv *Invocation) reword(e *report.Error) {
	if !inv.tool || e == nil {
		return
	}
	if h, ok := toolHints[e.Code]; ok && (e.Hint == hints[e.Code] || e.Hint == tooManyPagesHint) {
		e.Hint = h
	}
}

// filterHint is filterHint for a command's run, and nothing for a tool's
// call: it names a command, and what a filter was called with wrongly the
// server's own words already say.
func (inv *Invocation) filterHint(e *report.Error) string {
	if inv.tool {
		return ""
	}
	return filterHint(e)
}

// largest names the three largest parts of a body and their sizes as
// sent, which is what to cut when the server says the body is too large.
func largest(body *request.Body) string {
	sizes := body.Sizes()
	var parts []string
	files := false
	for _, s := range sizes[:min(3, len(sizes))] {
		parts = append(parts, s.Name+" "+bytesText(s.Bytes))
	}
	for _, s := range sizes {
		if _, isField := body.Field(s.Name); !isField {
			files = true
		}
	}
	hint := fmt.Sprintf("the body is %s as sent; its largest parts are %s", bytesText(len(body.JSON())), strings.Join(parts, ", "))
	if files {
		hint += "; a file is sent in base64, a third larger than it is on disk"
	}
	return hint
}

// bytesText is a size as a person reads one: 900 bytes, 12 KB, 1.4 MB.
func bytesText(n int) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d bytes", n)
	case n < 1000*1000:
		return fmt.Sprintf("%d KB", (n+500)/1000)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	}
}
