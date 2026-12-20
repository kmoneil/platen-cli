package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

// inputHelp is how every command that takes an INPUT says what one is.
const inputHelp = "INPUT is one of four things, and what it is decides how it is read:\n" +
	"\n" +
	"  a directory    a template directory: template.html, and beside it\n" +
	"                 style.css (the css), data.json (the data, which makes\n" +
	"                 template.html a Liquid template), platen.json (locale,\n" +
	"                 time_zone, document, strict, pdfa, pdfua, forms, files,\n" +
	"                 shared) and every other file, which the document loads\n" +
	"                 by its path from the directory\n" +
	"  a .json file   a whole request, as the API takes it; - reads one from stdin\n" +
	"  a .md file     Markdown, drawn as it is written in a built-in style sheet:\n" +
	"                 --theme report (the default), letter or brief. Lines of\n" +
	"                 `key: value` between two lines of --- at its start give\n" +
	"                 the title, author, lang, size (A4, letter) and theme\n" +
	"  another file   the document, as HTML; the rest comes by the options\n" +
	"\n" +
	"The options go over any of them and replace that part: --data march.json\n" +
	"draws the same template with other data. Only what is named is sent: a\n" +
	"file reaches the server because it is in the directory, platen.json's\n" +
	"shared names it, or --file does. Nothing is fetched because a document\n" +
	"asks for it.\n" +
	"\n" +
	"--set, --unset and --repeat change the data, wherever it came from, for\n" +
	"this call alone and in the order given: --unset customer.name is the\n" +
	"document without that field, --repeat items=60 with a long list. A path\n" +
	"is written as a template writes one: customer.name, items.0.price.\n" +
	"\n" +
	"--data takes a sheet too: sales.csv (or .tsv) is the data's `rows`, each\n" +
	"row an object of the header's names. A column is numbers when every cell\n" +
	"in it is one (3, -1.50, and \"1,200.00\" with its commas between\n" +
	"thousands; not 007), and text otherwise. --data\n" +
	"NAME=FILE puts a sheet, or a JSON file, under a name in the data, and may\n" +
	"be given again: --data sales=q4.csv --data company=acme.json."

// inputOptions are the options of every command that takes an INPUT.
type inputOptions struct {
	as, css string
	// data is --data FILE, the data whole; dataNamed each --data
	// NAME=FILE, a file under a name in it.
	data      string
	dataNamed []string
	theme     string
	cssLast   string
	files     list
	edits     []request.Edit
	locale    optString
	timeZone  optString
	createdAt optString
	strict    optBool
	pdfa      optString
	pdfua     optString
	forms     optBool
	// einvoice and profile are --einvoice and --profile, which only the
	// commands that make one document bind (bindEInvoice).
	einvoice, profile string
	// passwordFile and passwordEnv are --password-file and --password-env,
	// and password what they gave, read once for the call by
	// readPassword: every document of a run is locked with the one.
	passwordFile, passwordEnv string
	password                  *string
	// over is parts of the request held in memory, laid over the input
	// before the options (request.Options.Over): a merge's row as the data.
	over map[string]json.RawMessage
}

// bindInput declares them on a command's options.
func bindInput(fs *flag.FlagSet) *inputOptions {
	o := &inputOptions{}
	fs.StringVar(&o.as, "as", "", "what INPUT is when its name does not say: `html`, markdown or request")
	fs.StringVar(&o.theme, "theme", "", "the built-in style sheet a Markdown file is drawn in: report, letter or brief (`name`)")
	fs.StringVar(&o.css, "css", "", "a style sheet in `file` (- for stdin), read before the document's own styles, which win a tie")
	fs.StringVar(&o.cssLast, "css-last", "", "a style sheet in `file` (- for stdin), put after the document's own styles as its last <style>, so it wins a tie: print rules over a page not to be edited")
	bindTemplateInput(fs, o)
	fs.Var(&o.strict, "strict", "make nothing, and exit 5, when the document has a warning; nothing is counted")
	fs.Var(&o.pdfa, "pdfa", "write the PDF as PDF/A of this `level`, 2b or 3b, for a file to be archived: not with a PNG")
	fs.Var(&o.forms, "forms", "make each form control a field a PDF reader fills in and saves: an input or a textarea a text field, a checkbox a box, a select a list, named by its name and holding its value; not with a PNG or a draft")
	fs.Var(&o.pdfua, "pdfua", "write the PDF tagged, as PDF/UA of this `part`, 1, for a screen reader: the document needs a <title>, and should have lang on <html> and alt on its images; with --pdfa it is both; not with a PNG")
	fs.StringVar(&o.passwordFile, "password-file", "", "lock the PDF with the password in `file` (- for stdin), its one line: AES-256, and a reader asks for it before it shows a page; not with --pdfa, --einvoice, a PNG or a draft")
	fs.StringVar(&o.passwordEnv, "password-env", "", "lock the PDF with the password the environment variable `name` holds, as --password-file does: for a script or CI, where a secret comes as a variable")
	return o
}

// readPassword reads the password the PDF is locked with, once for the
// call however many documents it makes, so that a pipe or <(...) read for
// the first is not empty for the second. rows is --rows, which reads
// stdin too. What it says never holds the password.
func (o *inputOptions) readPassword(inv *Invocation, rows string) *report.Report {
	if o.passwordFile == "-" {
		if other := o.stdinUser(inv, rows); other != "" {
			rep := inv.usagef("stdin can be read once, and both --password-file and %s ask for it: give one of them by its name", other)
			return &rep
		}
	}
	pw, err := request.Password(request.Source{Dir: inv.Dir, Stdin: inv.Stdin}, o.passwordFile, o.passwordEnv, inv.Getenv)
	if err != nil {
		return inputFailure(inv, err)
	}
	o.password = pw
	return nil
}

// stdinUser is the part of the call besides the password that reads
// stdin, "" for none.
func (o *inputOptions) stdinUser(inv *Invocation, rows string) string {
	named := func(spec string) bool { return strings.HasSuffix(spec, "=-") }
	switch {
	case slices.Contains(inv.Args, "-"):
		return "INPUT"
	case o.data == "-", slices.ContainsFunc(o.dataNamed, named):
		return "--data"
	case o.css == "-":
		return "--css"
	case o.cssLast == "-":
		return "--css-last"
	case o.einvoice == "-":
		return "--einvoice"
	case rows == "-":
		return "--rows"
	}
	return ""
}

// bindTemplateInput declares what a template is run with: its data and
// changes to it, the files it includes, the locale, the time zone and
// the time it is made at. eval binds these alone.
func bindTemplateInput(fs *flag.FlagSet, o *inputOptions) {
	fs.Var(dataFlag{o}, "data", "the template's data: a JSON object in `file` (- for stdin), or a sheet (.csv, .tsv), which is the data's rows; NAME=FILE puts a JSON file or a sheet under a name in the data, and may be given again")
	fs.Var(&o.files, "file", "send `path` as a file the document loads, named by its path from the document; NAME=PATH says the name; a directory is sent whole; may be given again")
	fs.Var(editFlag{request.EditSet, &o.edits}, "set", "put a value in the data, for this call alone: `path=value`, as customer.name=Ada or items.0.quantity=3; the value is JSON when it reads as JSON (3, null, true), text otherwise; may be given again")
	fs.Var(editFlag{request.EditUnset, &o.edits}, "unset", "take a field out of the data, for this call alone, by its `path`: what the document is without it; may be given again")
	fs.Var(editFlag{request.EditRepeat, &o.edits}, "repeat", "make a list in the data this many rows long, for this call alone, by repeating its rows or cutting it: `path=n`, as items=60")
	bindLocale(fs, o)
}

// bindLocale declares the locale, the time zone and the time a document
// is made at: what chart, which writes its own template, takes of them.
func bindLocale(fs *flag.FlagSet, o *inputOptions) {
	fs.Var(&o.locale, "locale", "how numbers, money and dates are written: de-CH, en-GB; en, the US way, without it (`tag`)")
	fs.Var(&o.timeZone, "time-zone", "the `zone` a time written with an offset is shown in: Europe/Berlin")
	fs.Var(&o.createdAt, "created-at", "the `time` the document says it was made, as 2026-12-03T09:00:00Z; set, the same input gives the same bytes")
}

// bindEInvoice declares --einvoice and --profile, on the commands that
// make a document of each request: an e-invoice is one invoice, and the
// server refuses one in a merge.
func bindEInvoice(fs *flag.FlagSet, o *inputOptions) {
	fs.StringVar(&o.einvoice, "einvoice", "", "make an e-invoice (Factur-X, ZUGFeRD): the invoice's XML as software reads it (UN/CEFACT CII) in `file`, put inside the PDF, a PDF/A-3b; with --profile, which alone has the server write the XML")
	fs.StringVar(&o.profile, "profile", "", "the Factur-X profile --einvoice's XML is, as its guideline names it: EN 16931, BASIC and the rest (`platen capabilities einvoice`). Without --einvoice, EN 16931 makes an e-invoice whose XML the server writes from the data's `invoice` (`platen skill einvoice`)")
}

// einvoiceRefused is why --einvoice and --profile cannot be as given, ""
// when they can. several is whether the call makes several documents,
// each of which would carry the one invoice's XML.
func (o *inputOptions) einvoiceRefused(several bool) string {
	switch {
	case o.einvoice == "":
		// --profile alone is XML the server writes, from each document's
		// own data.
		return ""
	case o.profile == "":
		return "--einvoice needs --profile, the Factur-X profile its XML's guideline names; `platen capabilities einvoice` lists them"
	case several:
		return "--einvoice is one invoice's XML, and this would put it in several documents: give one INPUT, without --data DIR; or leave --einvoice out, and the server writes each document's XML from its data's `invoice`"
	}
	return ""
}

// dataDir is --data when it names a directory, of whose files render and
// validate make a document each; "" otherwise.
func (o *inputOptions) dataDir(inv *Invocation) string {
	if o.data == "" || o.data == "-" {
		return ""
	}
	if st, err := os.Stat(inv.path(o.data)); err != nil || !st.IsDir() {
		return ""
	}
	return o.data
}

// body reads INPUT as the options say and returns the request it makes,
// or the report of why it could not be made, in which case nothing has
// been sent.
func (o *inputOptions) body(inv *Invocation, input string) (*request.Body, *report.Report) {
	body, err := request.Build(request.Source{Dir: inv.Dir, Stdin: inv.Stdin}, input, o.options())
	if err == nil {
		inv.notes = append(inv.notes, body.Notes...)
		return body, nil
	}
	return nil, inputFailure(inv, err)
}

// options is what the options say, as the request package takes it.
func (o *inputOptions) options() request.Options {
	return request.Options{
		As:        o.as,
		Theme:     o.theme,
		Data:      o.data,
		DataNamed: o.dataNamed,
		CSS:       o.css,
		CSSLast:   o.cssLast,
		Files:     o.files,
		Edits:     o.edits,
		Locale:    o.locale.v,
		TimeZone:  o.timeZone.v,
		CreatedAt: o.createdAt.v,
		Strict:    o.strict.v,
		PDFA:      o.pdfa.v,
		PDFUA:     o.pdfua.v,
		Forms:     o.forms.v,
		Password:  o.password,
		EInvoice:  o.einvoice,
		Profile:   o.profile,
		Over:      o.over,
	}
}

// inputFailure is the report of an input that could not be made into a
// request: the request package's own refusal as it words it, or the
// input unreadable.
func inputFailure(inv *Invocation, err error) *report.Report {
	var e *request.Error
	if !errors.As(err, &e) {
		rep := report.Report{Exit: exitcode.File, Error: &report.Error{Code: report.CodeUnreadableInput, Title: "The input could not be read", Detail: err.Error()}}
		return &rep
	}
	rep := report.Report{Exit: e.Exit, Error: &report.Error{
		Code: e.Code, Title: e.Title, Detail: e.Detail, Hint: e.Hint,
		File: e.File, Line: e.Line, Column: e.Column,
	}}
	if e.Code == report.CodeUsage {
		rep = inv.usagef("%s", e.Detail)
	}
	return &rep
}

// pageOptions are the options that ask for one page as a picture.
type pageOptions struct {
	png   bool
	page  optPage
	scale optFloat
}

// bindPage declares them on a command's options. drafts is whether the
// command writes drafts, which is where `--page all` means something.
func bindPage(fs *flag.FlagSet, drafts bool) *pageOptions {
	o := &pageOptions{}
	o.page.drafts = drafts
	usage := "with a PNG, the page to draw, from 1 (`n`)"
	if drafts {
		usage = "with a PNG or --draft, the page to draw, from 1; with --draft, all is every page on one sheet (`n`)"
	}
	fs.BoolVar(&o.png, "png", false, "one page as a PNG picture, not the PDF")
	fs.Var(&o.page, "page", usage)
	fs.Var(&o.scale, "scale", "with a PNG, its pixels to a CSS pixel: 1 is 96 dpi, 0.25 a thumbnail (`s`)")
	return o
}

// apply puts the format a command settled on, and the page and the scale,
// into the body. A PDF is the server's default and is only said when the
// request itself said otherwise.
func (o *pageOptions) apply(body *request.Body, format string) {
	if own, ok := body.Field("format"); format == "png" || (ok && string(own) != `"pdf"`) {
		body.SetString("format", format)
	}
	if o.page.v != nil {
		body.Set("page", []byte(strconv.Itoa(*o.page.v)))
	}
	if o.scale.v != nil {
		body.Set("scale", []byte(strconv.FormatFloat(*o.scale.v, 'g', -1, 64)))
	}
}

// asksForPNG reports whether a request's own `format` is png.
func asksForPNG(body *request.Body) bool {
	own, ok := body.Field("format")
	return ok && string(own) == `"png"`
}

// placed names the file each of a report's places is in. The server
// counts a warning's line and column, and a template error's, in the
// HTML it was sent, which here is a file on disk; for a whole request it
// is the request's `html`. A line in the sheet --css-last laid at the end
// of it is that sheet's, counted from its own first line.
func placed(rep report.Report, places request.Places) report.Report {
	for i := range rep.Warnings {
		w := &rep.Warnings[i]
		w.File, w.Line = placeIn(places, w.File, w.Line, w.IncludedAt)
	}
	if e := rep.Error; e != nil {
		e.File, e.Line = placeIn(places, e.File, e.Line, e.IncludedAt)
	}
	return rep
}

// placeIn is one place the server counted, as the report carries it, put
// in the file it is in: a line of the HTML in the file the HTML came from
// (InHTML), and a place in a partial, which the server names by its name
// among the request's files (inPartial), in the file on disk it was read
// from, with where the HTML includes it put as a line of the HTML is
// (platen t188). A place put already, or one in a file of its own, is
// left as it is.
func placeIn(places request.Places, file string, line *int, at *report.Place) (string, *int) {
	if at != nil && at.File == "" && at.Line != nil {
		f, l := places.InHTML(*at.Line)
		at.File, at.Line = f, &l
		return places.File(file), line
	}
	if line != nil && file == "" {
		f, l := places.InHTML(*line)
		return f, &l
	}
	return file, line
}

// drawnHints is hintsFor for a document that was drawn, or would be: the
// warnings' hints, and before them what to do about a template that was
// sent with no data. A request that failed gets hintsFor alone, since its
// error is what to read.
func drawnHints(inv *Invocation, input string, body *request.Body, ws []report.Warning) []string {
	hints := hintsFor(inv, input, body, ws)
	if h := noDataHint(inv, input, body); h != "" {
		hints = append([]string{h}, hints...)
	}
	return hints
}

// hintsFor is what to do next about the warnings whose message says what
// is wrong and not what to change, each made from what the server said
// and what is on disk. Nothing is read to make one: a file is only looked
// for by its name.
func hintsFor(inv *Invocation, input string, body *request.Body, ws []report.Warning) []string {
	var hints []string
	seen := map[string]bool{}
	add := func(h string) {
		if h != "" && !seen[h] {
			seen[h] = true
			hints = append(hints, h)
		}
	}
	for _, w := range ws {
		switch w.Code {
		case "field_missing":
			add(fieldHint(body, w.Subject))
		case "resource_not_found":
			add(besideHint(inv, input, body, w.Subject))
		case "css_refused":
			add(cssRefusedHint)
		case "resource_refused":
			if s := strings.ToLower(w.Subject); strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
				how := "with --file"
				if inv.tool {
					how = "in `files`"
				}
				add("nothing outside the request is fetched: download " + w.Subject + " and send it " + how)
			}
		}
	}
	return hints
}

// cssRefusedHint is what to do about a value the server would not print
// in CSS: the check is for data from outside, and CSS that is meant to
// come from the data is printed as it is with raw.
const cssRefusedHint = "CSS meant to come from the data, as a font list with quotes, is printed as it is with raw: {{ font | raw }}; only for data you trust"

// noDataHint is the hint for a document that has Liquid's braces and was
// sent with no data: the server draws a request without data as it is, so
// the braces are printed, with no warning, since nothing was read as a
// template. A document that means its braces (one that shows a template)
// gets the hint too, and may pass it by.
func noDataHint(inv *Invocation, input string, body *request.Body) string {
	if _, ok := body.Field("data"); ok {
		return ""
	}
	html, _ := body.Field("html")
	if !bytes.Contains(html, []byte("{{")) && !bytes.Contains(html, []byte("{%")) {
		return ""
	}
	h := "the document has {{ }} or {% %} and no data was sent, so it is drawn as it is, braces and all: give the data with --data FILE"
	if inv.tool {
		h = "the document has {{ }} or {% %} and no data was sent, so it is drawn as it is, braces and all: give the data as `data`"
	}
	switch {
	case body.Shape == request.Directory:
		h += ", or as " + filepath.ToSlash(filepath.Join(input, "data.json"))
	case body.Shape == request.Whole && !inv.tool:
		h += ", or as the request's `data`"
	}
	return h + " ({} is data enough for it to be read as a template)"
}

// sendFile is how to send the file at path that the document loads as
// name, "" when it loads it by its own path from the document: the
// command's --file, or an entry of a tool's `files`.
func (inv *Invocation) sendFile(name, path string) string {
	if !inv.tool {
		if name == "" {
			return "add `--file " + path + "`"
		}
		return "add `--file " + name + "=" + path + "`"
	}
	entry := map[string]string{"path": path}
	if name != "" {
		entry["name"] = name
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(entry)
	return "add " + strings.TrimSpace(out.String()) + " to `files`"
}

// fileName is whether a name a document asked for can be a file of the
// request under the document's directory: a path down from it, with no
// step up or in place, and no address. No file of a request can be named
// with `?` or `#` (platen's nameFits): such a subject is an address that
// names none, as `<img src="#">`, which is what a refused value prints.
func fileName(subject string) bool {
	if subject == "" || strings.ContainsAny(subject, `\:?#`) || strings.HasPrefix(subject, "/") {
		return false
	}
	for _, part := range strings.Split(subject, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// besideHint is the hint for a file the document asked for and the
// request did not carry, when a file of that name is on disk where the
// document would look: beside the document, or in the template directory.
func besideHint(inv *Invocation, input string, body *request.Body, subject string) string {
	if input == "-" || !fileName(subject) {
		return ""
	}
	dir := input
	if body.Shape != request.Directory {
		dir = filepath.Dir(input)
	}
	given := filepath.ToSlash(filepath.Join(dir, filepath.FromSlash(subject)))
	if st, err := os.Stat(inv.path(filepath.FromSlash(given))); err != nil || st.IsDir() {
		if body.Shape == request.Directory {
			return outsideHint(inv, input, subject)
		}
		return ""
	}
	if what := request.PartOfDirectory(subject); what != "" && body.Shape == request.Directory {
		// One of the directory's own files, which no list leaves out: it
		// went, as a part of the request the document cannot load.
		if what == "the style sheet" {
			// A <link rel="stylesheet"> to it sends it as the file the
			// link loads (t106), so this is another way of naming it: an
			// @import, a link of another kind.
			return given + " is the directory's style sheet, sent as the request's css and applied without a link; only `<link rel=\"stylesheet\" href=\"style.css\">` loads it as a file"
		}
		return given + " is the directory's " + what[len("the "):] + ", sent as a part of the request and never as a file the document loads"
	}
	if body.Shape == request.Directory {
		return given + " is in the directory and was not sent: platen.json's `files` leaves it out, or its name is one that is passed over (a dot file, a PDF, samples/)"
	}
	return given + " is beside " + filepath.ToSlash(input) + " and was not sent; " + inv.sendFile("", given)
}

// outsideHint is the hint for a file a template directory's document
// asked for that is not in the directory and is one step out of it: in
// the directory it is in, or in the working directory, which is where a
// logo handed over with a template tends to lie. Nothing further away is
// looked for.
func outsideHint(inv *Invocation, input, subject string) string {
	in := filepath.ToSlash(filepath.Clean(input))
	for _, dir := range []string{filepath.Dir(filepath.Clean(input)), "."} {
		found := filepath.ToSlash(filepath.Join(dir, filepath.FromSlash(subject)))
		if st, err := os.Stat(inv.path(filepath.FromSlash(found))); err != nil || st.IsDir() {
			continue
		}
		return found + " is outside " + in + "/, so it was not sent: copy it into " + in + "/, or " + inv.sendFile(subject, found)
	}
	return ""
}

// list is an option that may be given again, each value kept.
type list []string

func (l *list) String() string { return strings.Join(*l, ", ") }

func (l *list) Set(v string) error {
	if v == "" {
		return errors.New("want a path")
	}
	*l = append(*l, v)
	return nil
}

// dataFlag is --data: FILE is the data whole, given once, and NAME=FILE a
// file under a name in it, given as often as wanted.
type dataFlag struct{ o *inputOptions }

func (f dataFlag) String() string { return "" }

func (f dataFlag) Set(v string) error {
	switch {
	case v == "":
		return errors.New("want a file")
	case strings.Contains(v, "="):
		f.o.dataNamed = append(f.o.dataNamed, v)
	case f.o.data != "":
		return errors.New("one file is the data whole, and " + f.o.data + " is it already: give another as NAME=FILE, under a name in the data")
	default:
		f.o.data = v
	}
	return nil
}

// editFlag is one of the options that change the data (--set, --unset,
// --repeat). They share one list, so that the changes are made in the
// order they were typed, whichever option each is.
type editFlag struct {
	op string
	to *[]request.Edit
}

func (f editFlag) String() string { return "" }

func (f editFlag) Set(v string) error {
	*f.to = append(*f.to, request.Edit{Op: f.op, Spec: v})
	return nil
}

// optString is text that may be left unset, so that what is not asked
// for is the input's own, or the server's default.
type optString struct{ v *string }

func (o *optString) String() string {
	if o == nil || o.v == nil {
		return ""
	}
	return *o.v
}

func (o *optString) Set(s string) error {
	o.v = &s
	return nil
}

// optBool is an option that stands alone and may be left unset:
// --strict sets it, --strict=false unsets what the input said.
type optBool struct{ v *bool }

func (o *optBool) String() string {
	if o == nil || o.v == nil {
		return ""
	}
	return strconv.FormatBool(*o.v)
}

func (o *optBool) Set(s string) error {
	b, err := strconv.ParseBool(s)
	if err != nil {
		return errors.New("want true or false")
	}
	o.v = &b
	return nil
}

func (o *optBool) IsBoolFlag() bool { return true }

// optPage is the page a picture shows, which may be left unset: a whole
// number, or `all`, which only a draft takes (every page on one sheet).
type optPage struct {
	v   *int
	all bool
	// drafts is whether the command writes drafts, and so whether a
	// value it cannot read is told of `all`.
	drafts bool
}

func (o *optPage) String() string {
	switch {
	case o == nil:
		return ""
	case o.all:
		return "all"
	case o.v == nil:
		return ""
	}
	return strconv.Itoa(*o.v)
}

func (o *optPage) Set(s string) error {
	if s == "all" {
		o.v, o.all = nil, true
		return nil
	}
	n, err := strconv.Atoi(s)
	if err != nil && o.drafts {
		return errors.New("want a whole number, or all for a draft of every page")
	}
	if err != nil {
		return errors.New("want a whole number")
	}
	o.v, o.all = &n, false
	return nil
}

// allIsADrafts is what to say of `--page all` where no draft is asked for.
const allIsADrafts = "`--page all` is a draft's, every page on one sheet: `platen validate INPUT --draft FILE.png --page all`"

// optFloat is a number that may be left unset.
type optFloat struct{ v *float64 }

func (o *optFloat) String() string {
	if o == nil || o.v == nil {
		return ""
	}
	return strconv.FormatFloat(*o.v, 'g', -1, 64)
}

func (o *optFloat) Set(s string) error {
	f, err := strconv.ParseFloat(s, 64)
	// NaN and the infinities parse, and have no place in JSON.
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return errors.New("want a number, such as 2 or 0.5")
	}
	o.v = &f
	return nil
}
