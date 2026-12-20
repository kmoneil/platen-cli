// Package request turns what a command was given into the one JSON body
// the API takes.
//
// What is given has one of three shapes, and what INPUT is decides which:
//
//	invoice/        a template directory: template.html, and beside it
//	                style.css, data.json, platen.json and the files the
//	                document loads
//	invoice.html    a document; the rest comes by flags
//	invoice.json    a whole request, as the API takes it; - is one on stdin
//
// The flags (--data, --css, --file, --locale, --time-zone, --created-at,
// --strict) go over any shape and replace that part of it.
//
// Only what was named is read: a file reaches the body because it was
// named, or is inside the template directory that was. A path that leaves
// that directory, by .. or through a link, is refused before it is read.
// Nothing is read because a document asks for it.
//
// What a file holds goes into the body as it was written. The data is
// never decoded into numbers and written again, so 1250.50 stays 1250.50
// and a 19-digit id keeps its digits. The body's fields come in one fixed
// order and its files sorted by name, so the same input makes the same
// bytes on every machine.
package request

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// The shapes an INPUT is read as.
const (
	Directory = "directory"
	Document  = "document"
	Whole     = "request"
)

// maxFile is the most read of any one file, or of stdin: far more than
// any plan takes in a whole body, and enough to stop a wrong path (a disk
// image, a log) from being read whole into memory.
const maxFile = 64 << 20

// Source is where the input is read from.
type Source struct {
	// Dir is the working directory, where a relative path starts. "" is
	// the process's own.
	Dir string
	// Stdin is what a path of - reads.
	Stdin io.Reader
}

// Options is what the flags say, over any shape of input. What is unset
// leaves that part of the input as it is.
type Options struct {
	// As says what INPUT is when its name does not: "html" for a
	// document, "request" for a whole request, "" to go by the name.
	As string
	// Theme is the built-in style sheet a Markdown file is drawn in, by
	// its name; "" for the one its front matter names, or DefaultTheme.
	Theme string
	// Data and CSS are files, or - for stdin. Data is a JSON object, or a
	// sheet (.csv, .tsv), which is the data's `rows`.
	Data, CSS string
	// DataNamed is each --data NAME=FILE: a JSON file or a sheet put
	// under a name in the data, over Data or the input's own.
	DataNamed []string
	// CSSLast is a style sheet, a file or - for stdin, laid at the end of
	// the document as its last <style>, so that it wins a tie with the
	// document's own rules, where CSS loses one.
	CSSLast string
	// Files is each --file: PATH, or NAME=PATH to say the name the
	// document loads it by. A directory is taken whole.
	Files []string
	// Locale, TimeZone and CreatedAt are sent as they were typed.
	Locale, TimeZone, CreatedAt *string
	Strict                      *bool
	// PDFA is the level of PDF/A to write the PDF as ("2b"), sent as it
	// was typed: the server says which levels it writes.
	PDFA *string
	// PDFUA is the part of PDF/UA the PDF claims ("1"), tagged for a
	// screen reader, sent as it was typed: the server says which parts.
	PDFUA *string
	// Forms is whether each form control of the document is a field a PDF
	// reader fills in (true), sent as given: false is the server's own
	// way, and is sent too, to go over a platen.json that says true.
	Forms *bool
	// Password is what opens the PDF (platen t229), as Password reads it
	// from --password-file or --password-env, over any the input gives.
	// It is sent as it is: the server says which it takes.
	Password *string
	// EInvoice is --einvoice FILE: an invoice's XML as software reads it
	// (UN/CEFACT CII), sent whole as the request's einvoice, a hybrid
	// e-invoice (Factur-X, ZUGFeRD), with Profile as its Factur-X profile.
	// Both are sent as they were typed: the server says which profiles it
	// takes, and that the XML is well-formed. Profile alone is the profile
	// of the XML the input has, and with none the server writes the XML
	// itself from the data's `invoice` (platen t166).
	EInvoice, Profile string
	// Edits are changes to the data for this request alone (--set,
	// --unset, --repeat), made in the order given, after the data is read
	// from wherever it comes: the input, Over or Data.
	Edits []Edit
	// Over is parts of the request held in memory, each a field of the
	// request as the API takes it and its value as JSON, where the
	// options above name files: an MCP tool's arguments. Each goes over
	// the input as the option of that part does. `files` joins the
	// input's own, each by its name; the keys of `document` go over the
	// input's document; any other field replaces the input's. They are
	// laid before the options above, so of two files of one name the one
	// Files reads from the disk is sent.
	Over map[string]json.RawMessage
}

// Places is the file each part of the body was read from, as its path was
// given, so that a line and column the server counts in a part can be
// printed with the file they are in. For a whole request they are the
// names of its fields: html, css, data.
type Places struct {
	HTML, CSS, Data string
	// LastCSS is where the sheet laid at the end of the document
	// (Options.CSSLast) came from, and LastCSSLine the line of the HTML
	// its first line is: a line from there on is the sheet's. "" and 0
	// when there is none.
	LastCSS     string
	LastCSSLine int
	// Lead is how many lines were put before the HTML's own first line
	// (Expression's <pre>), which a line the server counts is less by.
	Lead int
	// Files is where on disk each of the request's files was read from,
	// by the name it goes by: a partial the server names in a warning is
	// printed as the file it is (platen t188). nil when none was read.
	Files map[string]string
}

// InHTML is the file and line a line the server counts in the HTML it was
// sent is in: the document's, or from where a sheet laid at its end
// starts, that sheet's.
func (p Places) InHTML(line int) (file string, at int) {
	if p.LastCSS != "" && line >= p.LastCSSLine {
		return p.LastCSS, line - p.LastCSSLine + 1
	}
	if p.Lead > 0 {
		line = max(line-p.Lead, 1)
	}
	return p.HTML, line
}

// File is where the request's file of this name was read from, or the
// name itself for one that came in a whole request.
func (p Places) File(name string) string {
	if from, ok := p.Files[name]; ok {
		return from
	}
	return name
}

// Body is a request, ready to send.
type Body struct {
	// Shape is what INPUT was read as: Directory, Document or Whole.
	Shape string
	// Places is where each part came from.
	Places Places
	// Test is a template directory's platen.json `test`, what `platen
	// test` holds, as it was written; nil when it has none. It is never
	// part of the request.
	Test json.RawMessage
	// Notes is what the build changed of what it was given, a line each,
	// for stderr: a file's name sent in NFC (nfc).
	Notes []string
	// Shared is where on disk each entry of a template directory's
	// platen.json `shared` is: files the request was made from that are
	// outside the directory, for `render --changed`.
	Shared []string

	fields map[string]json.RawMessage
}

// order is the body's fields as they are written: the order the server
// lists them in. A field of a whole request that is not one of these is
// written after them, in name order, for the server to refuse by name.
var order = []string{"html", "css", "data", "locale", "time_zone", "files", "strict", "document", "format", "pdfa", "pdfua", "forms", "password", "text", "einvoice", "page", "scale"}

// JSON is the body as it is sent: one line, its fields in a fixed order.
func (b *Body) JSON() []byte {
	var out bytes.Buffer
	out.WriteByte('{')
	n := 0
	write := func(key string) {
		raw, ok := b.fields[key]
		if !ok {
			return
		}
		if n++; n > 1 {
			out.WriteByte(',')
		}
		out.Write(quote(key))
		out.WriteByte(':')
		// Compact takes out the spaces between values and nothing else:
		// a number keeps its digits and a string its bytes.
		if err := json.Compact(&out, raw); err != nil {
			out.Write(raw)
		}
	}
	for _, key := range order {
		write(key)
	}
	var rest []string
	for key := range b.fields {
		if !slices.Contains(order, key) {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	for _, key := range rest {
		write(key)
	}
	out.WriteByte('}')
	return out.Bytes()
}

// Field is one field of the body as it will be sent, and whether it is
// there.
func (b *Body) Field(key string) (json.RawMessage, bool) {
	raw, ok := b.fields[key]
	return raw, ok
}

// Set puts a field in the body, in place of the one it has. raw is the
// value as JSON.
func (b *Body) Set(key string, raw json.RawMessage) { b.fields[key] = raw }

// SetString puts a field that is text in the body.
func (b *Body) SetString(key, value string) { b.fields[key] = quote(value) }

// quote is a string as JSON, with < > and & left as they are: nothing here
// is HTML to a browser, and a document is mostly those.
func quote(s string) json.RawMessage {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimRight(out.Bytes(), "\n")
}

// Error is an input that could not be made into a body. Nothing was sent.
type Error struct {
	// Exit is the status the command ends with.
	Exit exitcode.Code
	// Code, Title, Detail and Hint are the report's error.
	Code, Title, Detail, Hint string
	// File, Line and Column are where in the input it is, when it has a
	// place: the path as given, and the line and character from 1.
	File         string
	Line, Column *int
}

func (e *Error) Error() string { return e.Title + ": " + e.Detail }

// nothingSent ends every hint of a failure found here.
const nothingSent = "nothing was sent to the server"

// Build reads input as opt says and returns the body it makes.
func Build(src Source, input string, opt Options) (*Body, error) {
	b := &builder{src: src, body: &Body{fields: map[string]json.RawMessage{}}}
	shape, err := b.shape(input, opt.As)
	if err != nil {
		return nil, err
	}
	b.body.Shape = shape
	if opt.Theme != "" && shape != Markdown {
		return nil, usage("--theme is the style sheet of a Markdown file, and " + input + " is not one: a file named .md, or --as markdown")
	}
	if (opt.Data != "" || len(opt.DataNamed) > 0) && shape == Markdown {
		return nil, usage("--data fills a template, and a Markdown file is drawn as it is written: " + input + " takes none; --set title=... changes what its front matter gives")
	}
	switch shape {
	case Directory:
		err = b.directory(input)
	case Document:
		err = b.document(input)
	case Markdown:
		err = b.markdown(input, opt.Theme)
	default:
		err = b.whole(input)
	}
	if err == nil {
		err = b.flags(opt)
	}
	if err == nil && opt.CSSLast != "" {
		err = b.cssLast(opt.CSSLast)
	}
	if err != nil {
		return nil, err
	}
	b.putFiles()
	return b.body, nil
}

// putFiles writes the files gathered, if anything set them, as the
// body's, and where on disk each was read from in its places.
func (b *builder) putFiles() {
	if b.files == nil {
		return
	}
	b.body.fields["files"] = filesJSON(b.files)
	for name, f := range b.files {
		if f.From == "" {
			continue
		}
		if b.body.Places.Files == nil {
			b.body.Places.Files = map[string]string{}
		}
		b.body.Places.Files[name] = f.From
	}
}

// builder is one Build under way.
type builder struct {
	src  Source
	body *Body
	// stdin is what read stdin ("INPUT", "--data"), "" while nothing has.
	stdin string
	// base is the directory a --file's name is counted from: the template
	// directory, or the one the document or the request is in.
	base, baseShown string
	// files is the body's files by name, once anything has set them: a
	// template directory, or a --file. nil leaves a whole request's own
	// `files` as it came.
	files map[string]File
}

// File is one of a request's files.
type File struct {
	// Name is what the document loads it by: a relative path with
	// forward slashes.
	Name string `json:"name"`
	// Data is its bytes in base64.
	Data string `json:"data"`
	// ContentType is only what a whole request said; a file read here
	// has none, and the server goes by the name.
	ContentType string `json:"content_type,omitempty"`
	// From is where on disk it was read from, as its path is printed; ""
	// for one that came in a whole request, or in memory. Never sent.
	From string `json:"-"`
}

// listedFile is one entry of a whole request's `files`, and whether it
// says a content_type.
type listedFile struct {
	File
	typed bool
}

// readFiles reads a whole request's `files` as the server reads them: a
// list of objects whose keys are name, data and content_type exactly, each
// a string, and name and data always. Go's own decoding takes `Name` for
// name, which made a request the server refuses into one it takes (t21).
func readFiles(raw json.RawMessage) ([]listedFile, error) {
	var list []map[string]json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil, errors.New("`files` must be a list of files, each a `name` and its `data` in base64")
	}
	out := make([]listedFile, 0, len(list))
	for i, entry := range list {
		f, err := readEntry(entry)
		if err != nil {
			return nil, fmt.Errorf("file %d of `files` %s", i+1, err)
		}
		out = append(out, f)
	}
	return out, nil
}

// readEntry is one entry of readFiles; its error goes after "file N of
// `files`".
func readEntry(entry map[string]json.RawMessage) (listedFile, error) {
	var f listedFile
	keys := make([]string, 0, len(entry))
	for k := range entry {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		var s string
		switch {
		case k != "name" && k != "data" && k != "content_type":
			return f, fmt.Errorf("has `%s`, and a file's keys are name, data and content_type", k)
		case bytes.Equal(entry[k], []byte("null")) || json.Unmarshal(entry[k], &s) != nil:
			return f, fmt.Errorf("has a `%s` that is not a string", k)
		case k == "name":
			f.Name = s
		case k == "data":
			f.Data = s
		default:
			f.ContentType, f.typed = s, true
		}
	}
	_, named := entry["name"]
	_, hasData := entry["data"]
	if !named || !hasData {
		return f, errors.New("must have a `name` and its `data` in base64")
	}
	return f, nil
}

// filesJSON is the files as the body carries them, sorted by name.
func filesJSON(files map[string]File) json.RawMessage {
	list := make([]File, 0, len(files))
	for _, f := range files {
		list = append(list, f)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(list)
	return bytes.TrimRight(out.Bytes(), "\n")
}

// resolve is where a path as it was given is on disk.
func (b *builder) resolve(name string) string {
	if b.src.Dir == "" || filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(b.src.Dir, name)
}

// shape is what INPUT is read as.
func (b *builder) shape(input, as string) (string, error) {
	switch as {
	case "", "html", "request", "markdown":
	default:
		return "", usage(fmt.Sprintf("--as takes html, markdown or request, and was given %q", as))
	}
	if input == "-" {
		switch as {
		case "html":
			return Document, nil
		case "markdown":
			return Markdown, nil
		}
		return Whole, nil
	}
	st, err := os.Stat(b.resolve(input))
	if err != nil {
		return "", unreadable(input, err)
	}
	switch {
	case st.IsDir() && as != "":
		return "", usage(fmt.Sprintf("--as says what a file or stdin is, and %s is a directory", input))
	case st.IsDir():
		return Directory, nil
	case as == "html":
		return Document, nil
	case as == "markdown" || (as == "" && isMarkdown(input)):
		return Markdown, nil
	case as == "request" || strings.EqualFold(filepath.Ext(input), ".json"):
		return Whole, nil
	default:
		return Document, nil
	}
}

// read is a file's bytes, or stdin's for a name of -, and the name to
// print for it. what is who asks, for the error when stdin is asked for
// twice.
func (b *builder) read(name, what string) (data []byte, shown string, err error) {
	if name == "-" {
		if b.stdin != "" {
			return nil, "", usage(fmt.Sprintf("stdin can be read once, and both %s and %s ask for it", b.stdin, what))
		}
		b.stdin = what
		if b.src.Stdin == nil {
			return nil, "stdin", nil
		}
		data, err = io.ReadAll(io.LimitReader(b.src.Stdin, maxFile+1))
		if err != nil {
			return nil, "", unreadable("stdin", err)
		}
		return data, "stdin", tooLarge("stdin", data)
	}
	data, err = readFile(b.resolve(name), maxFile)
	if err != nil {
		return nil, "", unreadable(name, err)
	}
	return data, name, tooLarge(name, data)
}

func tooLarge(shown string, data []byte) error {
	if len(data) <= maxFile {
		return nil
	}
	return &Error{
		Exit: exitcode.File, Code: report.CodeUnreadableInput, Title: "The input could not be read",
		Detail: fmt.Sprintf("%s is larger than %d MB, which is more than platen reads", shown, maxFile>>20),
		Hint:   nothingSent,
	}
}

// document reads INPUT as the document: its bytes are the body's html.
func (b *builder) document(input string) error {
	data, shown, err := b.read(input, "INPUT")
	if err != nil {
		return err
	}
	if err := notUTF8(data, shown, "The document is not UTF-8"); err != nil {
		return err
	}
	b.body.SetString("html", string(data))
	b.body.Places.HTML = shown
	b.setBase(input)
	return nil
}

// setBase names the directory a --file's name is counted from: the one a
// file INPUT is in, and the working directory for stdin.
func (b *builder) setBase(input string) {
	if input == "-" {
		b.base, b.baseShown = b.resolve("."), "the working directory"
		return
	}
	b.base = filepath.Dir(b.resolve(input))
	b.baseShown = filepath.ToSlash(filepath.Dir(input))
	if b.baseShown == "." {
		b.baseShown = "the working directory"
	}
}

// whole reads INPUT as a whole request: a JSON object, each field kept as
// it was written.
func (b *builder) whole(input string) error {
	data, shown, err := b.read(input, "INPUT")
	if err != nil {
		return err
	}
	fields, err := object(data, shown, "The request")
	if err != nil {
		return err
	}
	b.body.fields = fields
	b.body.Places = Places{HTML: "html", CSS: "css", Data: "data"}
	b.setBase(input)
	return nil
}

// flags lays what the options say over the body.
func (b *builder) flags(opt Options) error {
	if err := b.over(opt.Over); err != nil {
		return err
	}
	if err := b.data(opt); err != nil {
		return err
	}
	if opt.CSS != "" {
		data, shown, err := b.read(opt.CSS, "--css")
		if err != nil {
			return err
		}
		if err := notUTF8(data, shown, "The style sheet is not UTF-8"); err != nil {
			return err
		}
		b.body.SetString("css", string(data))
		b.body.Places.CSS = shown
	}
	for _, spec := range opt.Files {
		if err := b.file(spec); err != nil {
			return err
		}
	}
	if opt.Locale != nil {
		b.body.SetString("locale", *opt.Locale)
	}
	if opt.TimeZone != nil {
		b.body.SetString("time_zone", *opt.TimeZone)
	}
	if opt.Strict != nil {
		b.body.fields["strict"] = json.RawMessage(fmt.Sprint(*opt.Strict))
	}
	if opt.PDFA != nil {
		b.body.SetString("pdfa", *opt.PDFA)
	}
	if opt.PDFUA != nil {
		b.body.SetString("pdfua", *opt.PDFUA)
	}
	if opt.Forms != nil {
		b.body.fields["forms"] = json.RawMessage(fmt.Sprint(*opt.Forms))
	}
	if opt.Password != nil {
		b.body.SetString("password", *opt.Password)
	}
	if opt.EInvoice != "" {
		if err := b.einvoice(opt.EInvoice, opt.Profile); err != nil {
			return err
		}
	} else if opt.Profile != "" {
		b.profile(opt.Profile)
	}
	if err := b.edits(opt.Edits); err != nil {
		return err
	}
	if opt.CreatedAt != nil {
		return b.createdAt(*opt.CreatedAt)
	}
	return nil
}

// einvoice reads --einvoice's XML and sets the body's einvoice: the XML
// as a string, which JSON holds only as UTF-8, and the profile.
func (b *builder) einvoice(name, profile string) error {
	data, shown, err := b.read(name, "--einvoice")
	if err != nil {
		return err
	}
	if err := notUTF8(data, shown, "The e-invoice's XML is not UTF-8"); err != nil {
		return err
	}
	b.setEInvoice(quote(string(data)), profile)
	return nil
}

// profile sets the profile of the body's einvoice and keeps the XML the
// input gives it. With none, the server writes it from the data.
func (b *builder) profile(name string) {
	var has struct {
		XML json.RawMessage `json:"xml"`
	}
	if raw, ok := b.body.Field("einvoice"); ok {
		// One that is not an object has no XML to keep.
		_ = json.Unmarshal(raw, &has)
	}
	b.setEInvoice(has.XML, name)
}

// setEInvoice sets the body's einvoice: xml, a JSON string, when there is
// one, and the profile.
func (b *builder) setEInvoice(xml json.RawMessage, profile string) {
	var v bytes.Buffer
	v.WriteByte('{')
	if xml != nil {
		v.WriteString(`"xml":`)
		v.Write(xml)
		v.WriteByte(',')
	}
	v.WriteString(`"profile":`)
	v.Write(quote(profile))
	v.WriteByte('}')
	b.body.Set("einvoice", v.Bytes())
}

// data lays --data over the body: one file as the data whole, a JSON
// object or a sheet, and then each file given by name.
func (b *builder) data(opt Options) error {
	if opt.Data != "" {
		if st, err := os.Stat(b.resolve(opt.Data)); opt.Data != "-" && err == nil && st.IsDir() {
			return usage(fmt.Sprintf("--data %s is a directory: give one data file; `platen render` and `platen validate` take a directory of them, a document each", opt.Data))
		}
		data, shown, err := b.read(opt.Data, "--data")
		if err != nil {
			return err
		}
		var raw json.RawMessage
		if isSheet(opt.Data) {
			// A sheet alone is the data's `rows`.
			rows, err := sheetRows(data, shown)
			if err != nil {
				return err
			}
			raw = append(append([]byte(`{"rows":`), rows...), '}')
		} else if raw, err = dataObject(data, shown); err != nil {
			return err
		}
		b.body.fields["data"], b.body.Places.Data = raw, shown
	}
	for _, spec := range opt.DataNamed {
		if err := b.namedData(spec); err != nil {
			return err
		}
	}
	return nil
}

// cssLast lays a style sheet over the document's own styles. The server
// reads `css` before the document's rules, so they win a tie with it, as
// they should with a template's own sheet; a print sheet laid over a page
// that is not to be edited needs the other order (t67). So it goes at the
// end of the document, as its last <style>, on lines of its own, and the
// places of the HTML from there on are the sheet's. In a template (the
// request has data), a sheet with Liquid's braces is kept from it with
// raw, as `css` is never read as a template.
func (b *builder) cssLast(given string) error {
	data, shown, err := b.read(given, "--css-last")
	if err != nil {
		return err
	}
	if err := notUTF8(data, shown, "The style sheet is not UTF-8"); err != nil {
		return err
	}
	refuse := func(detail string) error {
		return &Error{
			Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "The style sheet cannot go at the end of the document",
			Detail: detail, Hint: nothingSent,
		}
	}
	sheet := strings.TrimRight(string(bytes.TrimPrefix(data, bom)), "\r\n")
	if strings.Contains(strings.ToLower(sheet), "</style") {
		return refuse(shown + " has </style in it, which would end the <style> it goes in")
	}
	var html string
	if raw, ok := b.body.fields["html"]; !ok || json.Unmarshal(raw, &html) != nil {
		return refuse("--css-last goes at the end of the document, and the request's `html` is not a string")
	}
	open, end := "<style>\n", "\n</style>\n"
	if _, template := b.body.fields["data"]; template && (strings.Contains(sheet, "{{") || strings.Contains(sheet, "{%")) {
		if strings.Contains(sheet, "endraw") {
			return refuse(shown + " has Liquid's braces and endraw, so in a template it cannot be kept from being read as one")
		}
		open, end = "<style>{% raw %}\n", "\n{% endraw %}</style>\n"
	}
	if html != "" && !strings.HasSuffix(html, "\n") {
		html += "\n"
	}
	b.body.Places.LastCSS = shown
	b.body.Places.LastCSSLine = strings.Count(html, "\n") + 2
	b.body.SetString("html", html+open+sheet+end)
	return nil
}

// over lays parts held in memory over the body (Options.Over), in the
// order of their names, so that the same parts make the same body.
func (b *builder) over(parts map[string]json.RawMessage) error {
	names := make([]string, 0, len(parts))
	for name := range parts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		raw := parts[name]
		switch name {
		case "files":
			list, err := readFiles(raw)
			if err != nil {
				return &Error{
					Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "The files are not as the server takes them",
					Detail: err.Error(), Hint: nothingSent,
				}
			}
			if err := b.ownFiles("`files` joins the input's own"); err != nil {
				return err
			}
			for _, f := range list {
				b.files[f.Name] = f.File
			}
		case "document":
			var given map[string]json.RawMessage
			if err := json.Unmarshal(raw, &given); err != nil || given == nil {
				return &Error{
					Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "The document is not an object",
					Detail: "`document` is a JSON object, as {\"created_at\": \"2026-12-03T09:00:00Z\"}",
					Hint:   nothingSent,
				}
			}
			if err := b.inDocument(given, "`document` goes over the input's own"); err != nil {
				return err
			}
		default:
			b.body.fields[name] = raw
			switch name {
			case "html":
				b.body.Places.HTML = name
			case "css":
				b.body.Places.CSS = name
			case "data":
				b.body.Places.Data = name
			}
		}
	}
	return nil
}

// createdAt sets document.created_at, and leaves whatever else the
// document object holds.
func (b *builder) createdAt(at string) error {
	return b.inDocument(map[string]json.RawMessage{"created_at": quote(at)}, "--created-at sets document.created_at")
}

// inDocument lays keys over the body's document object, and leaves
// whatever else it holds. what is who asks, for the error of an input
// whose document is not an object.
func (b *builder) inDocument(given map[string]json.RawMessage, what string) error {
	doc := map[string]json.RawMessage{}
	if raw, ok := b.body.fields["document"]; ok {
		if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
			return &Error{
				Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "The request's document is not an object",
				Detail: what + ", and the input's `document` is not a JSON object",
				Hint:   nothingSent,
			}
		}
	}
	for k, v := range given {
		doc[k] = v
	}
	keys := make([]string, 0, len(doc))
	for k := range doc {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out bytes.Buffer
	out.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			out.WriteByte(',')
		}
		out.Write(quote(k))
		out.WriteByte(':')
		out.Write(doc[k])
	}
	out.WriteByte('}')
	b.body.fields["document"] = out.Bytes()
	return nil
}

// file adds one --file to the body's files: PATH, or NAME=PATH.
func (b *builder) file(spec string) error {
	name, given, named := strings.Cut(spec, "=")
	if !named {
		name, given = "", spec
	}
	if given == "" || (named && name == "") {
		return usage(fmt.Sprintf("--file takes PATH or NAME=PATH, and was given %q", spec))
	}
	if named {
		if err := validName(name); err != nil {
			return usage(fmt.Sprintf("--file %s: %s", spec, err))
		}
	}
	onDisk := b.resolve(given)
	st, err := os.Stat(onDisk)
	if err != nil {
		return unreadable(given, err)
	}
	if !named {
		// The name the document loads it by is its path from the
		// document's directory.
		if name, err = b.nameFromBase(onDisk, given); err != nil {
			return err
		}
	}
	if err := b.ownFiles("--file adds to the input's `files`"); err != nil {
		return err
	}
	if !st.IsDir() {
		data, err := readFile(onDisk, maxFile)
		if err != nil {
			return unreadable(given, err)
		}
		if err := tooLarge(given, data); err != nil {
			return err
		}
		if name == "." {
			return usage(fmt.Sprintf("--file %s names no file", spec))
		}
		name = b.nfc(name, given)
		if err := travels(name, given); err != nil {
			return err
		}
		b.files[name] = File{Name: name, Data: base64.StdEncoding.EncodeToString(data), From: filepath.ToSlash(given)}
		return nil
	}
	found, err := walk(onDisk, filepath.ToSlash(given), false)
	if err != nil {
		return err
	}
	if found, err = b.composed(found, name, filepath.ToSlash(given)); err != nil {
		return err
	}
	for _, f := range found {
		b.files[f.Name] = f
	}
	return nil
}

// nfc is a file's name as the request carries it: in NFC, Unicode's
// composed form, as an editor writes the document that loads it (é as one
// character). A disk may hold it otherwise: HFS+ wrote each name
// decomposed (é as e and a combining accent), and a copy or a zip from
// such a disk keeps that. The server matches a name byte for byte, so the
// document's NFC name would not find it. shown is the file as given; a
// name that changes is noted, since the request no longer shows it.
func (b *builder) nfc(name, shown string) string {
	sent := norm.NFC.String(name)
	if sent != name {
		b.body.Notes = append(b.body.Notes, fmt.Sprintf("%s goes as %s, not %s: a file's name is sent in NFC, as a document names it",
			shown, strconv.QuoteToASCII(sent), strconv.QuoteToASCII(name)))
	}
	return sent
}

// composed is the files a walk under shownDir found, as the request names
// them: each under prefix, in NFC (nfc), and checked as travels checks it. Two files whose names are one in NFC, which a disk that keeps
// a name's bytes may hold, are refused, as the request could carry only
// one of them.
func (b *builder) composed(found []File, prefix, shownDir string) ([]File, error) {
	from := make(map[string]string, len(found))
	for i := range found {
		shown := shownDir + "/" + found[i].Name
		name := b.nfc(path.Join(prefix, found[i].Name), shown)
		if other, ok := from[name]; ok {
			return nil, &Error{
				Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "Two files go by one name",
				Detail: fmt.Sprintf("%s and %s are both %s in NFC, the form a file's name is sent in",
					strconv.QuoteToASCII(other), strconv.QuoteToASCII(shown), strconv.QuoteToASCII(name)),
				Hint: "rename one, or leave it out; " + nothingSent,
			}
		}
		if err := travels(name, shown); err != nil {
			return nil, err
		}
		from[name] = shown
		found[i].Name = name
	}
	return found, nil
}

// travels checks the name a file read from the disk at shown goes by in
// the request, as validName does: a file the server would refuse is
// refused here, by its own name, before anything is sent.
func travels(name, shown string) error {
	if err := validName(name); err != nil {
		return &Error{
			Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "A file's name is not one the server takes",
			Detail: fmt.Sprintf("%s goes as %q, and %s", shown, name, err),
			Hint:   "rename it, or leave it out; " + nothingSent,
		}
	}
	return nil
}

// nameFromBase is a path's name as the document loads it: its path from
// the document's directory, with forward slashes. A path outside that
// directory has no such name, and must be given one.
func (b *builder) nameFromBase(onDisk, given string) (string, error) {
	absBase, err1 := filepath.Abs(b.base)
	abs, err2 := filepath.Abs(onDisk)
	rel, err3 := filepath.Rel(absBase, abs)
	if err := errors.Join(err1, err2, err3); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", usage(fmt.Sprintf(
			"--file %s is outside %s, so the document has no name to load it by; say the name: --file %s=%s",
			given, b.baseShown, filepath.Base(given), given))
	}
	return filepath.ToSlash(rel), nil
}

// ownFiles makes the body's files ones this build may add to. A whole
// request's own are read out of it first, so a --file joins them. what is
// who adds, for the error of an input whose files cannot be read.
func (b *builder) ownFiles(what string) error {
	if b.files != nil {
		return nil
	}
	b.files = map[string]File{}
	raw, ok := b.body.fields["files"]
	if !ok {
		return nil
	}
	list, err := readFiles(raw)
	if err != nil {
		return &Error{
			Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "The request's files are not as the server takes them",
			Detail: what + ", and " + err.Error(),
			Hint:   nothingSent,
		}
	}
	for _, f := range list {
		b.files[f.Name] = f.File
	}
	return nil
}

// maxName is the longest name of a file the server takes, in bytes: what a
// disk holds of one part of a path, too.
const maxName = 255

// validName checks a file's name as the document loads it: a relative
// path with forward slashes on every system, so that a directory made on
// one machine draws the same on another. It refuses what the server
// refuses of a name (its nameFits), before anything is written or sent.
func validName(name string) error {
	if err := localPath(name); err != nil {
		return err
	}
	switch {
	case len(name) > maxName:
		return fmt.Errorf("a file's name is %d bytes, and the server takes %d at most", len(name), maxName)
	case strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return errors.New("a file's name has a control character in it")
	case strings.ContainsAny(name, "?#"):
		return errors.New("a file's name has ? or #, which a document's link reads as where its query or its fragment starts")
	}
	if first, _, _ := strings.Cut(name, "/"); strings.Contains(first, ":") {
		return errors.New("a file's name has a colon before its first slash, which a document's link reads as a scheme, as https is")
	}
	return nil
}

// localPath checks that a name is a path that stays where it starts: not
// empty, written with forward slashes, not from a root or a drive, and with
// no part that is empty, . or ... An entry of platen.json's `files`, which
// may be a pattern, is held to this alone; the names it matches are held to
// validName as they join the request.
func localPath(name string) error {
	switch {
	case name == "":
		return errors.New("a file's name is empty")
	case strings.Contains(name, `\`):
		return fmt.Errorf("a file's name is written with forward slashes, as %s", strings.ReplaceAll(name, `\`, "/"))
	case strings.HasPrefix(name, "/"), driveLetter(name):
		return errors.New("a file's name is a path from the document, not from the disk's root")
	}
	for _, part := range strings.Split(name, "/") {
		switch part {
		case "..":
			return errors.New("a file's name cannot leave the directory with `..`")
		case "", ".":
			return errors.New("a file's name has an empty part")
		}
	}
	return nil
}

// usage is a failure in how the flags were given.
func usage(detail string) *Error {
	return &Error{Exit: exitcode.Usage, Code: report.CodeUsage, Title: "The command was called wrongly", Detail: detail}
}

// unreadable is a file that could not be read, in the same words on every
// system.
func unreadable(shown string, err error) *Error {
	var own *Error
	if errors.As(err, &own) {
		return own
	}
	return &Error{
		Exit: exitcode.File, Code: report.CodeUnreadableInput, Title: "The input could not be read",
		Detail: shown + ": " + PathReason(err),
		Hint:   nothingSent,
	}
}

// driveLetter reports whether a name opens as a Windows path from a
// drive does: C:.
func driveLetter(name string) bool {
	if len(name) < 2 || name[1] != ':' {
		return false
	}
	c := name[0] | 0x20
	return 'a' <= c && c <= 'z'
}

// Size is how much of the body one part of it is.
type Size struct {
	// Name is the field (html, css, data), or a file's name.
	Name string
	// Bytes is its length as it is sent: a file's in base64, which is a
	// third more than it is on disk.
	Bytes int
}

// Sizes is the parts of the body, largest first: what to look at when the
// server says the body is too large.
func (b *Body) Sizes() []Size {
	var sizes []Size
	for key, raw := range b.fields {
		if key != "files" {
			sizes = append(sizes, Size{key, len(raw)})
			continue
		}
		var files []File
		if err := json.Unmarshal(raw, &files); err != nil {
			sizes = append(sizes, Size{key, len(raw)})
			continue
		}
		for _, f := range files {
			sizes = append(sizes, Size{f.Name, len(f.Data)})
		}
	}
	sort.Slice(sizes, func(i, j int) bool {
		if sizes[i].Bytes != sizes[j].Bytes {
			return sizes[i].Bytes > sizes[j].Bytes
		}
		return sizes[i].Name < sizes[j].Name
	})
	return sizes
}
