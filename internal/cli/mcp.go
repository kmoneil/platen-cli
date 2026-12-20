package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/buildinfo"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/mcp"
	"github.com/kmoneil/platen-cli/internal/near"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

var mcpCommand = Command{
	Name:    "mcp",
	Summary: "serve the document tools to an AI agent over MCP, on stdin and stdout",
	Help: "Serves three tools over the Model Context Protocol, for a client that\n" +
		"starts platen itself, and so for an agent with no shell:\n" +
		"\n" +
		"  validate_document    what a render would be, warnings and all, nothing\n" +
		"                       made; with draft, a picture of a page to look at\n" +
		"  render_document      the PDF, or one page as a PNG, written to a file\n" +
		"  document_reference   the examples, and one as a request to start from\n" +
		"\n" +
		"A tool takes the document as the API's request does (html, css, data,\n" +
		"locale, time_zone, files, strict, document), or as path: a template\n" +
		"directory, a document or a request on this machine, which the other\n" +
		"arguments go over as a command's options do. A relative path starts at\n" +
		"the directory platen was started in. validate_document spends none of\n" +
		"the day's documents, with a draft or without; render_document spends\n" +
		"one.\n" +
		"\n" +
		"It speaks the protocol's 2026-07-28 revision and the 2025 ones with\n" +
		"initialize. stdout is the protocol's alone; stderr is the log.\n" +
		"\n" +
		"To add it to Claude Code:\n" +
		"\n" +
		"  claude mcp add platen -- platen mcp\n" +
		"\n" +
		"To a client configured in JSON:\n" +
		"\n" +
		"  {\"mcpServers\": {\"platen\": {\"command\": \"platen\", \"args\": [\"mcp\"]}}}\n" +
		"\n" +
		"A key goes in the server's environment as PLATEN_KEY:\n" +
		"`claude mcp add platen -e PLATEN_KEY=... -- platen mcp`, or\n" +
		"\"env\": {\"PLATEN_KEY\": \"...\"} beside \"args\".\n" +
		"\n" +
		"The server has the same three tools itself, at " + api.DefaultBaseURL + "/mcp,\n" +
		"over HTTP, with nothing to install: the same names, arguments and\n" +
		"answers, but no path, output or directory, since it sees no files of\n" +
		"this machine, and render_document answers with the PDF itself. Add that\n" +
		"one for an agent with no files of its own, or nothing it may install;\n" +
		"add platen mcp where the template is files on the agent's machine:\n" +
		"\n" +
		"  claude mcp add --transport http platen " + api.DefaultBaseURL + "/mcp",
	Bind: func(fs *flag.FlagSet) Run {
		net := bindNet(fs)
		return func(ctx context.Context, inv *Invocation) report.Report {
			if len(inv.Args) > 0 {
				return inv.usagef("takes no arguments, and was given: %s", strings.Join(inv.Args, " "))
			}
			if inv.JSON {
				return inv.usagef("speaks JSON-RPC on stdout, and --json would write there too: leave it out")
			}
			c, rep := net.client(inv)
			if rep != nil {
				return *rep
			}
			srv := &mcp.Server{
				Name:         "platen",
				Version:      buildinfo.Version(),
				Instructions: mcpInstructions,
				Tools:        documentTools(inv, c),
				Log:          inv.Stderr,
			}
			if err := srv.Serve(ctx, inv.Stdin, inv.Stdout); err != nil {
				return report.Report{Exit: exitcode.File, Error: &report.Error{
					Code:   report.CodeUnreadableInput,
					Title:  "The MCP stream could not be read",
					Detail: "stdin: " + err.Error(),
				}}
			}
			// Nothing to print: stdout was the protocol's.
			return report.Report{}
		}
	},
}

// mcpInstructions is what the client is told platen is for, and how to
// start.
const mcpInstructions = "platen makes a PDF from HTML and CSS, or from a Liquid template and the data that fills it, " +
	"drawn by pdf.littleguy.dev with CSS for print: page numbers, running headers, footnotes. " +
	"Start with document_reference: with no name it lists working documents of each kind, and with one it gives " +
	"that document's request, whose fields are the other tools' arguments. " +
	"validate_document says what a render would be (how many pages, on which sheet, and each warning with its line and column) " +
	"and makes nothing, so it spends none of the day's documents; with draft it also returns a picture of a page, " +
	"or of every page, to look at. render_document writes the PDF to a file, and counts toward the day's limit. " +
	"So validate until it is clean, look at a draft, then render once. " +
	"Give the document as html (with css, data and files), or as path: a template directory or a file on this machine. " +
	"Nothing is fetched from the web: an image or a font travels in files. " +
	"document_reference with topic gives the reference: template (the language, its filters and locales), print, files (and the fonts), " +
	"directory (a template directory and platen.json), errors and limits."

// The arguments a tool takes, a property a line. requestArgs is the
// document as the API's request has it, and path, which only a server on
// the caller's machine can take: the site's own MCP endpoint copies the
// rest, their names and their words, so a change here is one to make
// there too.
const (
	requestArgs = `"html": {"type": "string", "description": "The document, as HTML in UTF-8. With data, it is a Liquid template. Give this, or path."},
	"css": {"type": "string", "description": "A style sheet for the document, read before the document's own styles, which win a tie with it."},
	"data": {"type": "object", "description": "What fills the template. Giving it, even empty, is what makes the document a template."},
	"locale": {"type": "string", "description": "How the template's numbers, money and dates are written: de-CH, en-GB. Without it, en, the US way."},
	"time_zone": {"type": "string", "description": "The zone a time written with an offset is shown in, as Europe/Berlin. Without it, each time as it was written."},
	"files": {"type": "array", "description": "What the document loads by a relative URL: images, fonts, style sheets. Each is an object: name and data (its bytes in base64), or path, a file or a directory on this machine, with name when the document loads it by another name than its path from the document, and always for a file outside the directory of path. Nothing is fetched from the web.", "items": {"type": "object", "properties": {"name": {"type": "string"}, "data": {"type": "string"}, "content_type": {"type": "string"}, "path": {"type": "string"}}, "additionalProperties": false}},
	"strict": {"type": "boolean", "description": "true to make nothing, and count nothing, when the document has a warning."},
	"document": {"type": "object", "description": "What the PDF says of itself: {\"created_at\": \"2026-12-03T09:00:00Z\"} is its date. Set, the same arguments give the same bytes every time; without it, the date is now.", "properties": {"created_at": {"type": "string"}}},
	"path": {"type": "string", "description": "In place of html: a template directory (template.html, and beside it style.css, data.json, platen.json and the files the document loads), an HTML document, a Markdown file (.md, drawn in a built-in style sheet its front matter may name: theme: report, letter or brief), or a request in a .json file, on this machine. The other arguments go over it and replace that part: data draws the same template with other data."}`

	renderArgs = `"output": {"type": "string", "description": "The file to write, on this machine: .pdf, or .png for one page as a picture. A file already there is replaced."},
	"pdfa": {"type": "string", "enum": ["2b", "3b"], "description": "2b to write the PDF as PDF/A-2b, for a file to be archived: its metadata as XMP, an sRGB colour profile and an identifier from its bytes; 3b for PDF/A-3b, the same, which may carry files. Not with png."},
	"pdfua": {"type": "string", "enum": ["1"], "description": "1 to write a tagged PDF that claims PDF/UA-1, for a screen reader: headings, paragraphs, lists, tables and links as a structure in the HTML's order. The document needs a title element, and should have lang on html and alt on images. With pdfa the file is both. Not with png."},
	"forms": {"type": "boolean", "description": "true to make each form control a field a PDF reader fills in and saves: an input or a textarea a text field, a checkbox a box, the radio buttons of one name one field, a select a list; each named by its name and holding its value. Not with png."},
	"password": {"type": "string", "description": "What opens the PDF: printable ASCII, a space to ~, up to 127 bytes. The file is encrypted with AES-256 and a reader asks for it; once open, anything may be done with the file. Kept nowhere. Not with pdfa, einvoice or png."},
	"einvoice": {"type": "object", "description": "To make an e-invoice (Factur-X, ZUGFeRD): a PDF/A-3b with the invoice's XML inside as factur-x.xml. With profile EN 16931 alone, platen writes the XML from data.invoice (number, issued, due, currency, seller, buyer, payment, vat, lines with name, qty, price), works out every amount, and refuses a field it lacks by name; document_reference's topic einvoice lists the fields. Or the invoice's own XML as UN/CEFACT CII, in xml or read from path, a file on this machine, with the Factur-X profile its guideline names (EN 16931, BASIC and the rest; a wrong one is refused with the list), checked for being well-formed, not for what it says. Not with png, nor pdfa 2b.", "properties": {"xml": {"type": "string"}, "path": {"type": "string"}, "profile": {"type": "string"}}, "required": ["profile"], "additionalProperties": false},
	"page": {"type": "integer", "description": "For a .png, the page to draw, from 1: the first without it."},
	"scale": {"type": "number", "description": "For a .png, its pixels to a CSS pixel: 1, which is 96 dpi, without it; 0.25 is a thumbnail."}`

	validateArgs = `"pdfa": {"type": "string", "enum": ["2b", "3b"], "description": "2b or 3b to check the PDF as render_document writes it with pdfa, a PDF/A-2b or PDF/A-3b: its size and sha256 are that file's. Not with draft."},
	"pdfua": {"type": "string", "enum": ["1"], "description": "1 to check the PDF as render_document writes it with pdfua, tagged as PDF/UA-1: a document with no title element is refused, as it would be there. Not with draft."},
	"forms": {"type": "boolean", "description": "true to check the PDF as render_document writes it with forms, its form controls fields to fill in: its size and sha256 are that file's. Not with draft."},
	"password": {"type": "string", "description": "What opens the PDF, to check the file render_document writes with password, encrypted with AES-256: its size and sha256 are that file's, and a password render_document would refuse is refused here. Not with draft, pdfa or einvoice."},
	"einvoice": {"type": "object", "description": "To check the e-invoice render_document makes with einvoice: profile EN 16931 alone, for XML written from data.invoice, whose missing or wrong field is named; or the XML in xml or read from path, and its profile. Its size and sha256 are that file's. Not with draft.", "properties": {"xml": {"type": "string"}, "path": {"type": "string"}, "profile": {"type": "string"}}, "required": ["profile"], "additionalProperties": false},
	"draft": {"type": "string", "enum": ["page", "all"], "description": "Also return a picture to look at, with DRAFT across it: page for one page, all for every page, up to 20, side by side on one sheet. It spends none of the day's documents."},
	"page": {"type": "integer", "description": "With draft, the page to draw, from 1: the first without it."},
	"scale": {"type": "number", "description": "With draft, the picture's pixels to a CSS pixel: 1, the most, without it; 0.5 is quicker to draw and to read. With clip, up to 4."},
	"clip": {"type": "object", "description": "With draft page, part of the page drawn larger, to see small type, a hairline or a rule a pixel off: x, y, width and height in millimetres from its top left corner, as {\"x\": 20, \"y\": 40, \"width\": 80, \"height\": 60}. It is drawn at scale, or the most up to 4 at which it has no more pixels than the whole page at 1, with DRAFT across it. The corner is the paper's, not the margin's: on a draft of the page at scale 1, 3.78 pixels are a millimetre.", "properties": {"x": {"type": "number"}, "y": {"type": "number"}, "width": {"type": "number"}, "height": {"type": "number"}}, "required": ["x", "y", "width", "height"], "additionalProperties": false},
	"report": {"type": "boolean", "description": "true to say, after the verdict, what the PDF holds, as the server wrote it: each page's boxes in mm, title, author, language, date, whether a password opens it, PDF/A and PDF/UA claims, tags, outline, links, colour spaces, each font and whether it is embedded, form fields, files inside it, and each image with its size, resolution and smallest text, and what a QR code or barcode holds as a reader decodes it. Ask this, rather than take a PDF apart, to check it against rules."},
	"text": {"type": "boolean", "description": "true to add each page's text as it is drawn, running headers and page numbers with it, to compare with the source; it gives the report too."}`

	referenceArgs = `"name": {"type": "string", "description": "An example's name, such as invoice, receipt or page-numbers. Leave it out for the list."},
	"topic": {"type": "string", "description": "In place of name, a part of the reference: template (the language, and its filters and locales), print (CSS for print), files (images and fonts), directory (a template directory and platen.json), errors or limits; capabilities, or one of its sections or a field of one (template.charts), for what the server draws now; or a filter's name, as date, for that filter whole."},
	"directory": {"type": "string", "description": "With name, write the example into this directory on this machine as files to edit, a template directory, which path then takes. Without it, the example comes back as a request."},
	"force": {"type": "boolean", "description": "With directory, write into a directory that is not empty."}`
)

// schema is a tool's inputSchema: an object with the properties given,
// and no other.
func schema(required string, properties ...string) json.RawMessage {
	return json.RawMessage(`{
	"type": "object",
	"properties": {
	` + strings.Join(properties, ",\n\t") + `
	},
	"required": [` + required + `],
	"additionalProperties": false
}`)
}

var (
	renderSchema    = schema(`"output"`, requestArgs, renderArgs)
	validateSchema  = schema(``, requestArgs, validateArgs)
	referenceSchema = schema(``, referenceArgs)
)

// toolbox answers the tools' calls for one `platen mcp`, a call at a
// time: the server answers each before it reads the next, so the one
// Invocation they share is never two calls' at once.
type toolbox struct {
	inv *Invocation
	c   *api.Client
	// legendSaid is whether a part of the guide has been given under
	// guideLegend; the parts after it open with guideAgain.
	legendSaid bool
	// keySaid is whether the line of a key no count holds has been said:
	// it is said once a session, since nothing in it changes from one
	// call to the next, and every cold run of 2026-12-10 read it after
	// each (t103). A count that is left is said each time: it falls.
	keySaid bool
}

// keyLine readies the line of what is left of a report the session is
// about to answer with: the limits of a key no count holds on the first
// that says it, and no line on those after.
func (t *toolbox) keyLine(ctx context.Context, rep *report.Report) {
	if !rep.Uncounted() {
		return
	}
	if t.keySaid {
		rep.KeyFrom = ""
		return
	}
	t.keySaid = true
	rep.KeyHeld = keyHeld(ctx, t.inv, t.c)
}

// documentTools is the three tools, asking the server through c.
func documentTools(inv *Invocation, c *api.Client) []mcp.Tool {
	inv.tool = true
	t := &toolbox{inv: inv, c: c}
	return []mcp.Tool{
		{
			Name:  "validate_document",
			Title: "Check a document",
			Description: "Says what a render of a document would be, and makes nothing: valid or not, how many pages, " +
				"on which sheet, and each warning with its line and column in the HTML. With draft it also returns " +
				"a picture of a page, or of every page, marked DRAFT, to look at. With report it says what the PDF holds " +
				"(fonts, boxes, tags, fields, images, what each code holds), and with text each page's text. " +
				"To learn what a filter gives, give html \"<pre>\\n{{ 1234.5 | money: \\\"EUR\\\" }}</pre>\", data {} and text: " +
				"the page's text is the answer, exact to the no-break space, as `platen eval` prints it. It spends none of the day's " +
				"documents, with a draft or without: validate until it is clean, then render once.",
			InputSchema: validateSchema,
			Annotations: map[string]bool{"readOnlyHint": true, "openWorldHint": true},
			Call:        t.validate,
		},
		{
			Name:  "render_document",
			Title: "Make a document",
			Description: "Makes the PDF and writes it to output, a file on this machine, and answers with where it is, " +
				"its pages, sheet, size and hash, each warning the server found, and what is left of the day's documents. " +
				"An output that ends in .png is one page as a picture instead. Either counts toward the day's limit, " +
				"which validate_document does not.",
			InputSchema: renderSchema,
			Annotations: map[string]bool{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": true},
			Call:        t.render,
		},
		{
			Name:  "document_reference",
			Title: "Start from a working document",
			Description: "With no name, lists the examples: whole documents of a kind (invoice, receipt, statement), " +
				"and small ones that each show one thing the template language or CSS for print does, and the reference's topics. With a name, " +
				"gives that example's request, whose fields are the arguments of validate_document and render_document, " +
				"to change rather than write from nothing; or, with directory, writes it there as files to edit. " +
				"With topic, a part of the reference: the template language and its filters, CSS for print, images and fonts, " +
				"a template directory and platen.json's keys, the errors, the limits, or what the server draws now.",
			InputSchema: referenceSchema,
			Annotations: map[string]bool{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": true},
			Call:        t.reference,
		},
	}
}

// validate is validate_document: the verdict, and with draft the picture.
func (t *toolbox) validate(ctx context.Context, raw json.RawMessage) mcp.Result {
	const tool = "validate_document"
	a := readArgs(tool, raw, validateSchema)
	body, input, rep := t.body(tool, a)
	draft, page, scale, pdfa, password := a.draft(), a.whole("page"), a.number("scale"), a.text("pdfa"), a.text("password")
	// The server reads the clip's fields, and says what is wrong with
	// one in its own words.
	clip := a.object("clip")
	withText := a.flag("text")
	withReport := a.flag("report")
	inspect := (withText != nil && *withText) || (withReport != nil && *withReport)
	switch {
	case a.bad != "":
		return mcp.Failed(a.bad)
	case rep != nil:
		return t.failed(tool, *rep)
	case draft == "" && (page != nil || scale != nil || clip != nil):
		return mcp.Failed(tool + ": page, scale and clip are a draft's: give draft, as page or all, for a picture to look at")
	case draft == "all" && page != nil:
		return mcp.Failed(tool + ": a draft of all is every page on one sheet, and page chooses one: give one of them")
	case draft == "all" && clip != nil:
		return mcp.Failed(tool + ": a draft of all is every page on one sheet, and clip is part of one page: give draft page")
	}
	switch draft {
	case "page":
		body.Set("draft", []byte("true"))
	case "all":
		body.Set("draft", []byte(`"all"`))
	}
	if page != nil {
		body.Set("page", []byte(strconv.Itoa(*page)))
	}
	if scale != nil {
		body.Set("scale", []byte(strconv.FormatFloat(*scale, 'g', -1, 64)))
	}
	if clip != nil {
		body.Set("clip", clip)
	}
	a.setStandards(body, pdfa, a.text("pdfua"), password)
	if withText != nil && *withText {
		body.Set("text", []byte("true"))
	}
	out, v := verdict(ctx, t.inv, t.c, input, body)
	if v == nil {
		return t.failed(tool, out)
	}
	out.Notes = append(t.inv.notes, out.Notes...)
	if !v.Valid {
		// The verdict is the answer, so the call did not fail: the error's
		// own lines say why, under the words a verdict opens with. A
		// document past the plan's pages has its draft all the same
		// (platen t177): the picture first and its line after the
		// refusal's, as the server's own /mcp has them.
		var content []mcp.Content
		line := ""
		if draft != "" && pastPages(v) {
			content, line = mcpDraft(&out, v, draft, page, scale, askedClip(body))
		}
		// Each page's line comes after the refusal's, as the server's own
		// /mcp has them (platen t211): stderr's go before the error, which
		// is the last thing a command says.
		pages := ""
		for _, l := range report.PageLines(out.PageMap) {
			pages += l + "\n"
		}
		out.Command, out.Text, out.PageMap = tool, "", nil
		return mcp.Result{Content: append(content, mcp.Text(
			strings.Replace(said(out), "platen "+tool+": ", "not valid: ", 1)+pages+line))}
	}
	// The command is what the line of what is left goes by: a validate
	// says it as render_document does (t84), so that a key, and the count
	// it is held to, are known before a document is spent.
	out.Command = "validate"
	t.keyLine(ctx, &out)
	content := []mcp.Content{}
	if draft != "" {
		var line string
		content, line = mcpDraft(&out, v, draft, page, scale, askedClip(body))
		out.Text += line
	}
	// The report is last, after the warnings: it is long, and the verdict
	// and what to fix are what is read first.
	held := ""
	if inspect && v.Report != nil {
		held = "\nWhat the PDF holds:\n" + reportText(v.Report)
	}
	return mcp.Result{Content: append(content, mcp.Text(out.Text+said(out)+held))}
}

// mcpDraft is validate_document's draft: the picture and the line that
// says what it shows, none and a note of why when the server drew none,
// and a note when it was drawn at a lower scale than asked.
func mcpDraft(out *report.Report, v *api.Verdict, draft string, page *int, scale *float64, clip *api.Clip) ([]mcp.Content, string) {
	d := v.Draft
	if d == nil || len(d.PNG) == 0 {
		asked := &pageOptions{}
		asked.page.v = page
		out.Notes = append(out.Notes, strings.Replace(noDraft(v, asked, draft == "all", clip), "; `--page N` draws one page", "; a draft of page draws one page", 1))
		return nil, ""
	}
	line := fmt.Sprintf("draft of page %d of %d, in the picture: %d by %d pixels\n", d.Page, v.Pages, d.Width, d.Height)
	switch {
	case d.Clip != nil:
		line = fmt.Sprintf("%s, at %s pixels a CSS pixel, in the picture: %d by %d pixels\n", clipDrafted(d, v.Pages), scaleText(d.Scale), d.Width, d.Height)
	case d.Pages > 1:
		line = fmt.Sprintf("draft of pages %d to %d of %d, %d to a row, in the picture: %d by %d pixels\n",
			d.Page, d.Page+d.Pages-1, v.Pages, d.Columns, d.Width, d.Height)
	}
	render := "render_document with an output named .png"
	if page != nil {
		render += ", page " + strconv.Itoa(*page) + ","
	}
	if note := lowerScale(d, scale, draft == "all", render+" and scale %s"); note != "" {
		out.Notes = append(out.Notes, note)
	}
	return []mcp.Content{mcp.Image(d.PNG, "image/png")}, line
}

// render is render_document: the document, written to a file.
func (t *toolbox) render(ctx context.Context, raw json.RawMessage) mcp.Result {
	const tool = "render_document"
	a := readArgs(tool, raw, renderSchema)
	body, input, rep := t.body(tool, a)
	output, page, scale, pdfa, password := a.text("output"), a.whole("page"), a.number("scale"), a.text("pdfa"), a.text("password")
	switch {
	case a.bad != "":
		return mcp.Failed(a.bad)
	case rep != nil:
		return t.failed(tool, *rep)
	case output == nil || *output == "":
		return mcp.Failed(tool + ": output is the file to write the document to, as invoice.pdf: a document made with nowhere to go is one of the day's spent for nothing")
	case *output == "-":
		return mcp.Failed(tool + ": output is a file on this machine: the document's bytes do not come back in the answer")
	}
	dest := destination{path: *output}
	switch strings.ToLower(filepath.Ext(*output)) {
	case ".pdf":
		dest.format = "pdf"
	case ".png":
		dest.format = "png"
	default:
		return mcp.Failed(fmt.Sprintf("%s: output is %s, and the file's extension is the format: platen writes .pdf, and .png for one page as a picture", tool, *output))
	}
	switch {
	case dest.format != "png" && (page != nil || scale != nil):
		return mcp.Failed(tool + ": page and scale are for one page as a picture: name the output .png; for a look that spends none of the day, validate_document with draft")
	case input != "-" && overInput(t.inv, input, *output):
		return mcp.Failed(fmt.Sprintf("%s: the document would be written over its own input, %s: name another output", tool, *output))
	}
	(&pageOptions{page: optPage{v: page}, scale: optFloat{v: scale}}).apply(body, dest.format)
	a.setStandards(body, pdfa, a.text("pdfua"), password)
	out := render(ctx, t.inv, t.c, input, body, dest)
	if out.Error != nil {
		return t.failed(tool, out)
	}
	out.Notes = append(t.inv.notes, out.Notes...)
	// The command's name, for the line that says what is left of the day.
	out.Command = "render"
	t.keyLine(ctx, &out)
	kind, besides := pdfKind(body)
	return mcp.Result{Content: []mcp.Content{mcp.Text(t.written(out, kind, besides) + said(out))}}
}

// setStandards puts the call's pdfa, pdfua, forms and password in body,
// as they were written, when it gave them: the server says which levels,
// parts and passwords it takes, and refuses a forms that is not true or
// false.
func (a *toolArgs) setStandards(body *request.Body, pdfa, pdfua, password *string) {
	if pdfa != nil {
		body.Set("pdfa", a.fields["pdfa"])
	}
	if pdfua != nil {
		body.Set("pdfua", a.fields["pdfua"])
	}
	if raw, ok := a.fields["forms"]; ok {
		body.Set("forms", raw)
	}
	if password != nil {
		body.Set("password", a.fields["password"])
	}
}

// pdfKind is what a PDF made from body is called in an answer, as the
// site's own render_document names it: kind, before its pages, is the
// PDF/A level the request asks for ("a PDF/A-2b", "a PDF" when none),
// after an e-invoice's profile, whose file is PDF/A-3b by itself; what
// it is besides, after them, is ", tagged as PDF/UA-1", ", with fields
// to fill in" (platen t199) and ", locked with the password given"
// (platen t229), "" for none of them.
func pdfKind(body *request.Body) (kind, besides string) {
	field := func(name string) string {
		var v string
		if raw, ok := body.Field(name); ok && json.Unmarshal(raw, &v) == nil {
			return v
		}
		return ""
	}
	var invoice struct {
		Profile string `json:"profile"`
	}
	raw, isInvoice := body.Field("einvoice")
	if isInvoice {
		_ = json.Unmarshal(raw, &invoice)
	}
	kind = "a PDF"
	switch level := field("pdfa"); {
	case level != "":
		kind = "a PDF/A-" + level
	case isInvoice:
		kind = "a PDF/A-3b"
	}
	if isInvoice {
		kind = "an e-invoice, Factur-X " + invoice.Profile + " with its XML inside: " + kind
	}
	if part := field("pdfua"); part != "" {
		besides += ", tagged as PDF/UA-" + part
	}
	if raw, ok := body.Field("forms"); ok && string(raw) == "true" {
		besides += ", with fields to fill in"
	}
	if _, ok := body.Field("password"); ok {
		besides += ", locked with the password given"
	}
	return kind, besides
}

// written is the lines that say what render_document wrote: where, as a
// whole path, since the caller may not know where platen was started;
// what it is; and its hash, which is the same for the same arguments
// when the document's date is set. kind is what a PDF is called, with
// its article, and besides what it is besides, after its pages, as
// pdfKind says them: "a PDF/A-2b of 3 pages, tagged as PDF/UA-1, on A4".
func (t *toolbox) written(rep report.Report, kind, besides string) string {
	o := rep.Outputs[0]
	where := t.inv.path(o.Path)
	if abs, err := filepath.Abs(where); err == nil {
		where = abs
	}
	var b strings.Builder
	if o.Format == "png" && o.Page != nil && o.Width != nil && o.Height != nil {
		fmt.Fprintf(&b, "wrote %s: page %d of %d as a PNG, %d by %d pixels", where, *o.Page, o.Pages, *o.Width, *o.Height)
	} else {
		fmt.Fprintf(&b, "wrote %s: %s of %s", where, kind, count(o.Pages, "page"))
		if besides != "" {
			b.WriteString(besides + ",")
		}
	}
	if rep.Sheet != nil {
		b.WriteString(" on " + rep.Sheet.String())
	}
	fmt.Fprintf(&b, ", %s\nsha256 %s\n", count(int(o.Bytes), "byte"), o.SHA256)
	if n := len(rep.Warnings) + rep.WarningsDropped; n > 0 {
		fmt.Fprintf(&b, "%s, and the document was written all the same:\n", count(n, "warning"))
	}
	return b.String()
}

// reference is document_reference: the list, one example's request, or
// the example written as a template directory. When the built-in
// examples stood in for the server's, a second text says so, which
// leaves the first a request to copy whole.
func (t *toolbox) reference(ctx context.Context, raw json.RawMessage) mcp.Result {
	const tool = "document_reference"
	a := readArgs(tool, raw, referenceSchema)
	name, dir, force, topic := a.text("name"), a.text("directory"), a.flag("force"), a.text("topic")
	if bad := referenceRefusal(a.bad, name, dir, force, topic); bad != "" {
		return mcp.Failed(bad)
	}
	t.inv.notes = nil
	if topic != nil {
		text, bad := t.topic(ctx, *topic)
		if bad != "" {
			return mcp.Failed(bad)
		}
		return mcp.Result{Content: []mcp.Content{mcp.Text(text)}}
	}
	src := &exampleSource{inv: t.inv, c: t.c}
	index := src.index(ctx)
	var text string
	switch {
	case name == nil:
		var rows [][]string
		for _, e := range index {
			rows = append(rows, []string{e.Slug, e.Group, count(e.Pages, "page"), firstSentence(e.About)})
		}
		var b strings.Builder
		b.WriteString("Each example is a working request: call document_reference with its name (the first column) for it.\n\n")
		writeColumns(&b, rows)
		b.WriteString(topicsText())
		text = b.String()
	default:
		e, ok := index.Find(*name)
		if !ok {
			return mcp.Failed(fmt.Sprintf("%s: no example is called `%s`%s\ndocument_reference with no name lists them",
				tool, *name, near.DidYouMean(near.Nearest(*name, index.Slugs()))))
		}
		request, err := src.request(ctx, e)
		if err != nil {
			return t.failed(tool, failure(err, t.c.BaseURL))
		}
		about := fmt.Sprintf("%s (%s, %s): %s", e.Slug, e.Group, count(e.Pages, "page"), e.About)
		if dir == nil {
			text = about + "\nIts fields are the arguments of validate_document and render_document (with directory, it is written as files instead, easier to read). Change its words and its data, and keep what draws:\n\n" + string(request)
			break
		}
		out := unpackInto(t.inv, request, e.Slug, *dir, force != nil && *force)
		if out.Error != nil {
			return t.failed(tool, out)
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s\nWritten to %s as a template directory, files to edit; give it as path to validate_document and render_document:\n\n",
			about, strings.TrimSpace(out.Text))
		for _, o := range out.Outputs {
			b.WriteString("  " + o.Path + "\n")
		}
		if n := pinnedDateNote(request, *dir); n != "" {
			b.WriteString("\n" + n + "\n")
		}
		text = b.String() + strings.ReplaceAll(out.Aside, "platen mcp: ", "")
	}
	content := []mcp.Content{mcp.Text(text)}
	if note := src.aside(report.Report{}).Aside; note != "" {
		note = strings.TrimSpace(strings.TrimPrefix(note, "platen examples: "))
		content = append(content, mcp.Text(strings.ToUpper(note[:1])+note[1:]+".\n"))
	}
	return mcp.Result{Content: content}
}

// referenceRefusal is what is wrong with document_reference's arguments
// together, "" when nothing is: bad is what readArgs found in each alone.
func referenceRefusal(bad string, name, dir *string, force *bool, topic *string) string {
	const tool = "document_reference"
	switch {
	case bad != "":
		return bad
	case topic != nil && (name != nil || dir != nil || force != nil):
		return tool + ": topic gives a part of the reference, and name an example: give one of them"
	case name == nil && (dir != nil || force != nil):
		return tool + ": directory writes one example as files: give its name, as invoice"
	case dir == nil && force != nil:
		return tool + ": force goes with directory"
	case dir != nil && *dir == "":
		return tool + ": directory is where to write the example, as invoice"
	}
	return ""
}

// body is the request a call's arguments make, and the INPUT it was read
// from: the path, or - for a document given whole in the arguments. The
// report is why it could not be made, in which case nothing was sent;
// what is wrong with the arguments themselves is left in a.bad.
func (t *toolbox) body(tool string, a *toolArgs) (*request.Body, string, *report.Report) {
	t.inv.notes = nil
	over := map[string]json.RawMessage{}
	for _, name := range []string{"html", "css", "locale", "time_zone"} {
		if a.text(name) != nil {
			// As it was written: a string's escapes are the caller's.
			over[name] = a.fields[name]
		}
	}
	if a.flag("strict") != nil {
		over["strict"] = a.fields["strict"]
	}
	for _, name := range []string{"data", "document"} {
		if raw := a.object(name); raw != nil {
			over[name] = raw
		}
	}
	listed, local, nameless := a.files()
	if listed != nil {
		over["files"] = listed
	}
	inline, xmlPath, profile := a.einvoice()
	if inline != nil {
		over["einvoice"] = inline
	}
	path := a.text("path")
	_, html := over["html"]
	switch {
	case a.bad != "":
		return nil, "", nil
	case path == nil && !html:
		a.bad = tool + ": give the document as html, or as path, a template directory or a file on this machine; document_reference gives a working one to start from"
	case path != nil && html:
		a.bad = tool + ": path and html both say the document: give one of them. The other arguments go over a path: data draws the same template with other data"
	case path != nil && (*path == "" || *path == "-"):
		a.bad = tool + ": path is a template directory or a file on this machine"
	}
	if a.bad != "" {
		return nil, "", nil
	}
	// A document given whole is laid over an empty request, read as one
	// from stdin is; a path is read as the command reads its INPUT.
	input, stdin := "-", "{}"
	if path != nil {
		input, stdin = *path, ""
	}
	body, err := request.Build(request.Source{Dir: t.inv.Dir, Stdin: strings.NewReader(stdin)}, input,
		request.Options{Over: over, Files: local, EInvoice: xmlPath, Profile: profile})
	if err == nil {
		t.inv.notes = append(t.inv.notes, body.Notes...)
		return body, input, nil
	}
	var e *request.Error
	if !errors.As(err, &e) {
		return nil, "", &report.Report{Exit: exitcode.File, Error: &report.Error{Code: report.CodeUnreadableInput, Title: "The input could not be read", Detail: err.Error()}}
	}
	detail := e.Detail
	for _, p := range nameless {
		// The one mistake in how a file was named that is said in the
		// command's own option: here it is an entry with no name.
		if rest, ok := strings.CutPrefix(detail, "--file "+p+" is outside "); ok {
			where, _, _ := strings.Cut(rest, ", so the document has no name to load it by")
			detail = fmt.Sprintf("the file at path %s is outside %s, so the document has no name to load it by: give its entry in `files` a name, as the document writes it", p, where)
		}
	}
	return nil, "", &report.Report{Exit: e.Exit, Error: &report.Error{
		Code: e.Code, Title: e.Title, Detail: detail, Hint: e.Hint,
		File: e.File, Line: e.Line, Column: e.Column,
	}}
}

// failed is a failed report as a tool's refusal: its error in the lines
// stderr would have, the wait and what to do next among them.
func (t *toolbox) failed(tool string, rep report.Report) mcp.Result {
	rep.Command, rep.Text = tool, ""
	rep.Notes = append(t.inv.notes, rep.Notes...)
	return mcp.Failed(said(rep))
}

// said is what a command's run would write to stderr of a report: a line
// for each note, warning and hint, what is left of the day after a
// render, and an error's own lines.
func said(rep report.Report) string {
	var b strings.Builder
	report.Write(io.Discard, &b, false, rep)
	return b.String()
}

// toolArgs is a tool call's arguments, each read by its name as the kind
// of value the tool takes there. bad is the first thing wrong with them,
// "" while nothing is: a call with anything wrong sends nothing.
type toolArgs struct {
	tool   string
	fields map[string]json.RawMessage
	bad    string
}

// readArgs reads a call's arguments, which are an object with no
// property the tool's schema does not have. One that is null is one not
// given.
func readArgs(tool string, raw, schema json.RawMessage) *toolArgs {
	a := &toolArgs{tool: tool}
	if err := json.Unmarshal(raw, &a.fields); err != nil || a.fields == nil {
		a.bad = tool + ": the arguments are a JSON object, and were given " + kindOf(raw)
		return a
	}
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(schema, &s)
	known := make([]string, 0, len(s.Properties))
	for name := range s.Properties {
		known = append(known, name)
	}
	sort.Strings(known)
	given := make([]string, 0, len(a.fields))
	for name := range a.fields {
		given = append(given, name)
	}
	sort.Strings(given)
	for _, name := range given {
		if string(bytes.TrimSpace(a.fields[name])) == "null" {
			delete(a.fields, name)
			continue
		}
		if _, ok := s.Properties[name]; !ok && a.bad == "" {
			a.bad = fmt.Sprintf("%s has no argument called `%s`%s; its arguments are %s",
				tool, name, near.DidYouMean(near.Nearest(name, known)), strings.Join(known, ", "))
		}
	}
	return a
}

// wrong notes an argument that is not the kind the tool takes there.
func (a *toolArgs) wrong(name, want string) {
	if a.bad == "" {
		a.bad = fmt.Sprintf("%s: %s is %s, and was given %s", a.tool, name, want, kindOf(a.fields[name]))
	}
}

// text is an argument that is a string, nil when it was not given.
func (a *toolArgs) text(name string) *string {
	raw, ok := a.fields[name]
	if !ok {
		return nil
	}
	var s string
	if kindOf(raw) != "a string" || json.Unmarshal(raw, &s) != nil {
		a.wrong(name, "a string")
		return nil
	}
	return &s
}

// flag is an argument that is true or false, nil when it was not given.
func (a *toolArgs) flag(name string) *bool {
	raw, ok := a.fields[name]
	if !ok {
		return nil
	}
	var b bool
	if json.Unmarshal(raw, &b) != nil {
		a.wrong(name, "true or false")
		return nil
	}
	return &b
}

// whole is an argument that is a whole number, nil when it was not given.
func (a *toolArgs) whole(name string) *int {
	raw, ok := a.fields[name]
	if !ok {
		return nil
	}
	n, err := strconv.Atoi(string(bytes.TrimSpace(raw)))
	if err != nil {
		a.wrong(name, "a whole number")
		return nil
	}
	return &n
}

// number is an argument that is a number, nil when it was not given.
func (a *toolArgs) number(name string) *float64 {
	raw, ok := a.fields[name]
	if !ok {
		return nil
	}
	var f float64
	if kindOf(raw) != "a number" || json.Unmarshal(raw, &f) != nil {
		a.wrong(name, "a number")
		return nil
	}
	return &f
}

// object is an argument that is a JSON object, as it was written, nil
// when it was not given. One sent as a string of JSON is read as the
// JSON it holds: an agent sends one so now and then.
func (a *toolArgs) object(name string) json.RawMessage {
	raw, ok := a.fields[name]
	if !ok {
		return nil
	}
	raw = bytes.TrimSpace(raw)
	var s string
	if kindOf(raw) == "a string" && json.Unmarshal(raw, &s) == nil {
		if held := bytes.TrimSpace([]byte(s)); kindOf(held) == "an object" && json.Valid(held) {
			return held
		}
	}
	if kindOf(raw) != "an object" {
		a.wrong(name, "an object")
		return nil
	}
	return raw
}

// draft is validate_document's draft: "page", "all", or "" for none. The
// API's own values, true and false, are read as page and none.
func (a *toolArgs) draft() string {
	raw, ok := a.fields["draft"]
	if !ok {
		return ""
	}
	switch string(bytes.TrimSpace(raw)) {
	case `"page"`, `true`:
		return "page"
	case `"all"`:
		return "all"
	case `false`:
		return ""
	}
	if a.bad == "" {
		a.bad = a.tool + ": draft is page, for one page, or all, for every page on one sheet"
	}
	return ""
}

// files reads the files argument. listed is the entries that carry their
// bytes, as the API takes them, nil when there is none. local is each
// entry read from this machine by its path, as --file takes one: PATH,
// or NAME=PATH; nameless is the paths of those with no name.
func (a *toolArgs) files() (listed json.RawMessage, local, nameless []string) {
	raw, ok := a.fields["files"]
	if !ok {
		return nil, nil, nil
	}
	var entries []json.RawMessage
	if kindOf(raw) != "a list" || json.Unmarshal(raw, &entries) != nil {
		a.wrong("files", "a list")
		return nil, nil, nil
	}
	var carried []string
	for i, raw := range entries {
		var entry map[string]json.RawMessage
		if err := json.Unmarshal(raw, &entry); err != nil || entry == nil {
			a.refuse("file %d of files is an object: a name and its data in base64, or a path on this machine", i+1)
			return nil, nil, nil
		}
		if _, onDisk := entry["path"]; !onDisk {
			// The request package reads these as the server does, and
			// says what is wrong with one in the server's words.
			carried = append(carried, string(raw))
			continue
		}
		var path, name string
		for key, value := range entry {
			var s string
			switch {
			case key == "data":
				a.refuse("file %d of files has a path and data: its bytes come from one of them", i+1)
			case key != "path" && key != "name":
				a.refuse("file %d of files has %s, and a file read from this machine has a path and, to say what the document loads it by, a name", i+1, key)
			case json.Unmarshal(value, &s) != nil || s == "":
				a.refuse("file %d of files has a %s that is not a string", i+1, key)
			case key == "path":
				path = s
			default:
				name = s
			}
		}
		switch {
		case a.bad != "":
			return nil, nil, nil
		case name == "" && strings.Contains(path, "="):
			a.refuse("file %d of files has = in its path, so it needs a name: what the document loads it by", i+1)
		case strings.Contains(name, "="):
			a.refuse("file %d of files has = in its name, which a file read from this machine cannot have", i+1)
		case name == "":
			local, nameless = append(local, path), append(nameless, path)
		default:
			if err := request.ValidName(name); err != nil {
				a.refuse("file %d of files is named %s, and %s", i+1, name, err)
			}
			local = append(local, name+"="+path)
		}
	}
	if a.bad != "" {
		return nil, nil, nil
	}
	if len(carried) > 0 {
		listed = json.RawMessage("[" + strings.Join(carried, ",") + "]")
	}
	return listed, local, nameless
}

// einvoice reads the einvoice argument: as the API takes it, with the XML
// in it or a profile alone, whose XML the server writes from the data; or
// with XML read from this machine by its path, as --einvoice reads one.
// inline is the argument as it was written when it has no path, nil
// otherwise; path and profile are a path's, "" when it has none.
func (a *toolArgs) einvoice() (inline json.RawMessage, path, profile string) {
	raw := a.object("einvoice")
	if raw == nil {
		return nil, "", ""
	}
	var e map[string]json.RawMessage
	if json.Unmarshal(raw, &e) != nil {
		a.wrong("einvoice", "an object")
		return nil, "", ""
	}
	_, hasXML := e["xml"]
	_, hasPath := e["path"]
	switch {
	case hasXML && hasPath:
		a.refuse("einvoice has xml and path: the XML comes from one of them")
	case !hasPath:
		// The server reads it, and says what is wrong in its own words.
		return raw, "", ""
	}
	for key, value := range e {
		var s string
		switch {
		case key != "path" && key != "profile":
			a.refuse("einvoice has %s, and one read from this machine has a path and a profile", key)
		case json.Unmarshal(value, &s) != nil || s == "":
			a.refuse("einvoice has a %s that is not a string", key)
		case key == "path":
			path = s
		default:
			profile = s
		}
	}
	if a.bad == "" && profile == "" {
		a.refuse("einvoice has no profile: the Factur-X profile its XML's guideline names, as EN 16931")
	}
	if a.bad != "" {
		return nil, "", ""
	}
	return nil, path, profile
}

// refuse notes what is wrong with the arguments, when nothing was yet.
func (a *toolArgs) refuse(format string, v ...any) {
	if a.bad == "" {
		a.bad = a.tool + ": " + fmt.Sprintf(format, v...)
	}
}

// kindOf is what a JSON value is, in the words a refusal says it in.
func kindOf(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "nothing"
	}
	switch raw[0] {
	case '{':
		return "an object"
	case '[':
		return "a list"
	case '"':
		return "a string"
	case 't', 'f':
		return "true or false"
	case 'n':
		return "null"
	}
	return "a number"
}
