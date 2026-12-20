// Package report writes what a command has to say.
//
// A command builds one Report and returns it; Write puts it out, once, at
// the end. With --json that is one JSON object on stdout and nothing on
// stderr. Without it, the result goes to stdout (a path, a request, a
// list) and each warning and the error go to stderr, a line each.
//
// The JSON object is a public interface. Its shape is versioned by its first
// field, "platen": a field may be added under the same number, and none is
// renamed, removed or given a new meaning without the number going up. Its
// names are snake_case, as every field of the server's API is, since the
// server's own objects (a warning, an error) are carried in it as they came.
package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kmoneil/platen-cli/internal/exitcode"
)

// Schema is the version of the --json object.
const Schema = 1

// Report is everything one run has to say.
//
// The fields down to Error are in every --json object, from every command.
// The fields after them belong to one command each and are absent elsewhere.
type Report struct {
	Schema  int           `json:"platen"`
	Command string        `json:"command"`
	Exit    exitcode.Code `json:"exit"`
	// Outputs is each file written: empty when none was, never null.
	Outputs []Output `json:"outputs"`
	// Warnings is what the server found in the document. Never null.
	Warnings []Warning `json:"warnings"`
	// WarningsDropped is how many more there were than the server listed.
	WarningsDropped int `json:"warnings_dropped"`
	// RenderMs is how long the server took to draw, null when nothing
	// was drawn.
	RenderMs *int64 `json:"render_ms"`
	// Renderer is the server's word for the build that drew, null when
	// it said none.
	Renderer *string `json:"renderer"`
	// Limits is what is left of each of the caller's limits, by the
	// limit's name ("minute", "day"), as the answer's RateLimit header
	// had it; null when the server said nothing of them.
	Limits map[string]Limit `json:"limits"`
	// KeyFrom is where the key a render was sent with came from, "" when
	// none went: for the line that says why an answer named no limit.
	// Never the key, and not in --json, whose null limits say it.
	KeyFrom string `json:"-"`
	// KeyHeld is what each document is held to when no count holds the
	// key (Uncounted): the paid plan's, as the server's
	// capabilities give it. nil when they could not be read. Not in
	// --json, where `platen capabilities plans` gives every plan's.
	KeyHeld *DocumentLimits `json:"-"`
	// Error is why the run failed, null when it did not.
	Error *Error `json:"error"`

	// Hints is what to do next about a warning whose message does not
	// say: a file that is beside the document and was not sent.
	Hints []string `json:"hints,omitempty"`

	// Valid and Pages are `validate`'s: whether a render would make a
	// document, and of how many pages (0 when it would not).
	Valid *bool `json:"valid,omitempty"`
	Pages *int  `json:"pages,omitempty"`
	// Bytes and SHA256 are `validate`'s too: the size and the hash of the
	// file a render of the same input would write, left out when it
	// would write none. They are the same from one run to the next only
	// when the document's date is set (document.created_at).
	Bytes  *int64  `json:"bytes,omitempty"`
	SHA256 *string `json:"sha256,omitempty"`

	// Sheet is the paper of the document a render made or a validation
	// would: its first page's, or a PNG's own page's. StandIns is each
	// font family the document names that one of another name draws, and
	// Fallbacks each family that drew characters none of the fonts the
	// CSS names has. Sheet is left out when the server said none, and
	// StandIns and Fallbacks when there are none.
	Sheet     *Sheet     `json:"sheet,omitempty"`
	StandIns  []StandIn  `json:"stand_ins,omitempty"`
	Fallbacks []Fallback `json:"fallbacks,omitempty"`
	// PageMap is `validate`'s: each page the document was laid out to, as
	// the server gave it, for a document it would make, one past the
	// plan's pages and one strict refused. Left out when it gave none.
	// Without --json, a line a page on stderr for more than one page.
	PageMap []PageStart `json:"page_map,omitempty"`

	// PDF is what the PDF made, or the one a render would make, holds, as
	// the server reported it (render, merge, validate, inspect): its
	// pages' boxes, metadata, fonts, fields, images and codes. Left out
	// for a PNG and a verdict that is not valid.
	PDF json.RawMessage `json:"report,omitempty"`

	// Evaluated is `eval`'s: the text the expression came to, as it is
	// drawn. Empty is an answer; nil is none, when it was not valid.
	Evaluated *string `json:"text,omitempty"`

	// Examples is `examples`': the list, or the one that was named.
	Examples []Example `json:"examples,omitempty"`
	// Request is a request as it would be sent: an example's, from
	// `examples NAME`, or the one `pack` made.
	Request json.RawMessage `json:"request,omitempty"`

	// Capabilities is `capabilities`': the server's answer as it came.
	Capabilities json.RawMessage `json:"capabilities,omitempty"`

	// Tests is `test`'s: each template directory, in the order given.
	Tests []Test `json:"tests,omitempty"`

	// Inputs is `render`'s when it is given several inputs, or -d: a row
	// for each, in the order given. Left out of a render of one.
	Inputs []Input `json:"inputs,omitempty"`

	// Guide is `skill`'s: the part of the guide that was asked for.
	Guide string `json:"guide,omitempty"`
	// Installed is where `skill --install` wrote the skill.
	Installed string `json:"installed,omitempty"`

	// Build is `version`'s answer.
	Build *Build `json:"build,omitempty"`
	// Commands and Exits are `help`'s: the command table, and with no
	// command named, the exit statuses.
	Commands []Command `json:"commands,omitempty"`
	Exits    []Exit    `json:"exits,omitempty"`

	// Text is what stdout carries without --json, written as it stands.
	Text string `json:"-"`
	// Notes is what platen changed of what it was given, written to
	// stderr without --json, a `note:` line each, before the warnings: a
	// file's name sent in NFC.
	Notes []string `json:"-"`
	// Aside is written to stderr without --json, in place of the error's
	// own lines.
	Aside string `json:"-"`
}

// Output is one file a command wrote.
type Output struct {
	// Path is where it was written, as the path was given; "-" for stdout.
	Path string `json:"path"`
	// Format is "pdf" or "png"; "" for a file of a template directory
	// that `unpack` wrote.
	Format string `json:"format"`
	Bytes  int64  `json:"bytes"`
	// Pages is how many pages the document has, whichever was written.
	Pages int `json:"pages"`
	// SHA256 is the hash of the bytes, as the server gave it.
	SHA256 string `json:"sha256"`
	// Page is the page a PNG shows, and Width and Height its pixels;
	// null for a PDF.
	Page   *int `json:"page"`
	Width  *int `json:"width"`
	Height *int `json:"height"`
	// Draft is true for a picture `validate --draft` wrote: a page with
	// DRAFT over it, for looking at, and not a document. Left out
	// otherwise.
	Draft bool `json:"draft,omitempty"`
	// Shown is how many pages a draft shows, from Page on, and Columns
	// how many of them a row has: 1 and 1 for one page, more for the
	// sheet `--page all` asks for. Left out of what is not a draft.
	Shown   int `json:"shown,omitempty"`
	Columns int `json:"columns,omitempty"`
	// Clip is the part of the page a draft of a clip shows, in
	// millimetres from the page's top left corner. Left out of any
	// other output.
	Clip *Clip `json:"clip,omitempty"`
	// Input is the input the file was made from, in a render of several;
	// left out of a render of one.
	Input string `json:"input,omitempty"`
}

// Clip is part of a page, in millimetres from its top left corner.
type Clip struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Input is one input of a render of several, as it went.
type Input struct {
	// Input is the input as it was given.
	Input string `json:"input"`
	// Result is one of the Result constants.
	Result string `json:"result"`
	// Exit is what a render of this input alone would have exited with;
	// for one not asked for, the exit of the input the run stopped at.
	Exit exitcode.Code `json:"exit"`
	// Output is the file written, or for one unchanged the file that is
	// there; "" when there is none.
	Output string `json:"output"`
	// Warnings is this input's own. Never null.
	Warnings []Warning `json:"warnings"`
	// Error is why it was not made, null when it was.
	Error *Error `json:"error"`
	// Pages and Sheet are a valid verdict's, in a validate of several:
	// how many pages the document would have, and the sheet its first is
	// on. Left out of a render's row.
	Pages *int   `json:"pages,omitempty"`
	Sheet *Sheet `json:"sheet,omitempty"`
	// PageMap is the verdict's, in a validate of several, as Report's;
	// left out when the server gave none.
	PageMap []PageStart `json:"page_map,omitempty"`
}

// What became of an input of a render of several.
const (
	// ResultMade: the document was written.
	ResultMade = "made"
	// ResultValid: validate's, for a document a render would make.
	ResultValid = "valid"
	// ResultUnchanged: --changed found its document newer than every
	// file it is made from, and nothing was asked.
	ResultUnchanged = "unchanged"
	// ResultFailed: it was not made, or validate found it would not be;
	// Error says why.
	ResultFailed = "failed"
	// ResultNotAsked: the run stopped before it, and the server was never
	// asked for it.
	ResultNotAsked = "not_asked"
)

// Warning is one thing the server found in the document. Code, Message,
// Subject, Line and Column are the server's own; File is added here.
type Warning struct {
	// Code is stable and is what to branch on (field_missing).
	Code    string `json:"code"`
	Message string `json:"message"`
	// Subject is what the warning is about: a field of the data, a file.
	Subject string `json:"subject"`
	// File is the file Line and Column count in, as its path was given;
	// "html" for a request whose document is a string inside it; "" for
	// a warning with no place.
	File string `json:"file"`
	// Line and Column are null for a warning from the draw, which has
	// no place in the source.
	Line   *int `json:"line"`
	Column *int `json:"column"`
	// IncludedAt is, for a warning in a partial, where the document
	// includes it ({% render %}, {% include %}), the outermost include;
	// File, Line and Column are then the partial's. Left out for one that
	// is not in a partial.
	IncludedAt *Place `json:"included_at,omitempty"`
	// Input is the input the warning is of, in a render of several; left
	// out of a render of one.
	Input string `json:"input,omitempty"`
}

// Place is a place in a file: the file as its path was given, and its
// line and column, each null when not known.
type Place struct {
	File   string `json:"file"`
	Line   *int   `json:"line"`
	Column *int   `json:"column"`
}

// Sheet is the paper a page is on, as the PDF has it.
type Sheet struct {
	// Name is the size as `@page { size }` names it (A4, letter), null
	// for a size that has no name.
	Name      *string `json:"name"`
	Landscape bool    `json:"landscape"`
	WidthMM   float64 `json:"width_mm"`
	HeightMM  float64 `json:"height_mm"`
	// Default is whether no @page rule set a size, so the sheet is the
	// one the server draws on without one.
	Default bool `json:"default"`
}

// String is a sheet in a few words: `A4`, `A4 landscape`, `100 x 150 mm`,
// and `letter (default)` for the one a document gets by setting none. A
// size with no name is to the half millimetre: a PDF counts in points,
// so the 80 mm asked for comes back as 80.09, and the report's own
// fields keep that.
func (s Sheet) String() string {
	half := func(mm float64) float64 { return math.Round(mm*2) / 2 }
	text := fmt.Sprintf("%g x %g mm", half(s.WidthMM), half(s.HeightMM))
	if s.Name != nil && *s.Name != "" {
		text = *s.Name
		if s.Landscape {
			text += " landscape"
		}
	}
	if s.Default {
		text += " (default)"
	}
	return text
}

// StandIn is a font family the document names and the family that draws
// it.
type StandIn struct {
	Named  string `json:"named"`
	Family string `json:"family"`
}

// Fallback is a family that drew characters none of the fonts the CSS
// names has, and the first character of each run of text it drew, each
// once, up to 16.
type Fallback struct {
	Family     string `json:"family"`
	Characters string `json:"characters"`
}

// PageStart is one page as the document was laid out to it: the element
// that begins on it and the one it goes on with from the page before,
// each named as a warning's subject is, null for none; how much of its
// page area it fills, in whole percent; and whether it was left blank.
type PageStart struct {
	Page          int     `json:"page"`
	Starts        *string `json:"starts"`
	Continues     *string `json:"continues"`
	FilledPercent int     `json:"filled_percent"`
	Blank         bool    `json:"blank"`
}

// PageLines is a line for each page of a map of more than one page, as
// the server's own validate_document words them (platen t211): `page 2
// (7% full): goes on with table.entries; begins table.entries tr`, `page
// 4: blank`. A page of one is said by the verdict's line already. The
// pages are what to read for which part ran over: an agent split a
// template a section a file to find it (2026-12-11).
func PageLines(m []PageStart) []string {
	if len(m) < 2 {
		return nil
	}
	lines := make([]string, len(m))
	for i, p := range m {
		if p.Blank {
			lines[i] = fmt.Sprintf("page %d: blank", p.Page)
			continue
		}
		l, sep := fmt.Sprintf("page %d (%d%% full)", p.Page, p.FilledPercent), ": "
		if p.Continues != nil {
			l += sep + "goes on with " + oneLine(*p.Continues)
			sep = "; "
		}
		if p.Starts != nil {
			l += sep + "begins " + oneLine(*p.Starts)
		}
		lines[i] = l
	}
	return lines
}

// DocumentLimits is what one document is held to: its pages, and the
// bytes of the request it is drawn from.
type DocumentLimits struct {
	Pages     int
	BodyBytes int64
}

// Limit is one of the caller's limits as an answer left it.
type Limit struct {
	// Left is how many more the limit allows.
	Left int64 `json:"left"`
	// ResetsIn is the seconds until it is whole again.
	ResetsIn int64 `json:"resets_in"`
}

// Error is why a run failed: the server's problem document, or the same
// shape made here for what never reached the server. Every field is always
// present.
type Error struct {
	// Code is stable and is what to branch on: the server's
	// (invalid_request, rate_limited) or one of this program's own (the
	// Code constants).
	Code string `json:"code"`
	// Title is the kind of failure in a few words.
	Title string `json:"title"`
	// Detail is this failure in a sentence.
	Detail string `json:"detail"`
	// Hint is what to do next, "" when there is nothing to add.
	Hint string `json:"hint"`
	// Status is the HTTP status of the answer it came in, 0 when no
	// answer came from the server: 200 for a validate's verdict that the
	// document is not valid.
	Status int `json:"status"`
	// RetryAfter is the seconds to wait before asking again, 0 for none.
	RetryAfter int `json:"retry_after"`
	// Docs is the page that explains the code, "" when there is none.
	Docs string `json:"docs"`
	// RequestID is the server's name for the request, to give with a bug.
	RequestID string `json:"request_id"`
	// File, Line and Column are where in the input the failure is, as a
	// warning's are: "" and null when it has no place.
	File   string `json:"file"`
	Line   *int   `json:"line"`
	Column *int   `json:"column"`
	// IncludedAt is, for a template that failed in a partial, where the
	// document includes it, as a Warning's; left out otherwise.
	IncludedAt *Place `json:"included_at,omitempty"`
	// Input is the input the failure is of, in a merge, when the server
	// said which document it refused; left out otherwise.
	Input string `json:"input,omitempty"`
}

// The codes of errors made here, for what never reached the server. A local
// check that finds what the server would have found uses the server's code
// (invalid_json, not_utf8), so one code has one meaning.
const (
	CodeUsage            = "usage"
	CodeUnreadableInput  = "unreadable_input"
	CodeUnwritableOutput = "unwritable_output"
	// CodeFileOutside: a path that leaves the directory it was named
	// under, by .. or by a link. Nothing of it was read.
	CodeFileOutside = "file_outside"
	// CodeNetwork: nothing came back from the server.
	CodeNetwork = "network"
	// CodeBadAnswer: something came back, and it was not the server's
	// answer (a proxy's error page, a redirect).
	CodeBadAnswer = "bad_answer"
	// CodeNotAsked: an input of a render of several that the run stopped
	// before. CodeTooFewLeft: fewer documents are left of the day, or the
	// month, than the run would make.
	CodeNotAsked   = "not_asked"
	CodeTooFewLeft = "too_few_left"
	// CodeMalformedInput: the input is text that can be read, and is not
	// the shape it must be: data that is a list and not an object, a key
	// platen.json does not have.
	CodeMalformedInput = "malformed_input"
	// The server's own, for what is found here before anything is sent.
	CodeInvalidJSON = "invalid_json"
	CodeNotUTF8     = "not_utf8"
)

// Test is one template directory as `platen test` found it.
type Test struct {
	// Input is the directory as it was given.
	Input string `json:"input"`
	// Result is what was found: "same", "changed", "new" (nothing is
	// held), "held" (--update wrote it), or "failed" (Error says why).
	Result string `json:"result"`
	// Drawn is the document as the server would make it now, nil when it
	// could not be had.
	Drawn *Held `json:"drawn"`
	// Held is what platen.json held before, nil when it held nothing.
	Held *Held `json:"held"`
	// Picture is the PNG of page 1 that --png wrote, "" for none.
	Picture string `json:"picture"`
	// Error is why it failed, nil when it did not.
	Error *Error `json:"error"`
}

// Held is a document as `platen test` holds it, in platen.json's `test`:
// the hash of its bytes, its pages, and the renderer that drew it.
type Held struct {
	SHA256   string `json:"sha256"`
	Pages    int    `json:"pages"`
	Renderer string `json:"renderer"`
}

// Example is one request to start from, as `examples` lists it.
type Example struct {
	Slug  string `json:"slug"`
	Group string `json:"group"`
	Name  string `json:"name"`
	About string `json:"about"`
	Pages int    `json:"pages"`
}

// Build is which platen ran.
type Build struct {
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Modified bool   `json:"modified"`
	Go       string `json:"go"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
}

// Command is one command as `help --json` gives it.
type Command struct {
	Name    string   `json:"name"`
	Summary string   `json:"summary"`
	Usage   string   `json:"usage"`
	Help    string   `json:"help"`
	Options []Option `json:"options"`
}

// Option is one option of a command. Value is what follows it ("FILE"), ""
// for an option that stands alone.
type Option struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Help  string `json:"help"`
}

// Exit is one exit status as `help --json` gives it.
type Exit struct {
	Exit        int    `json:"exit"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Usage is the report of a command called wrongly. hint says where the
// right way is written.
func Usage(detail, hint string) Report {
	return Report{
		Exit: exitcode.Usage,
		Error: &Error{
			Code:   CodeUsage,
			Title:  "The command was called wrongly",
			Detail: detail,
			Hint:   hint,
		},
	}
}

// Write puts a report out: as one JSON object on stdout when asJSON, and
// otherwise as text, the result on stdout and the rest on stderr.
func Write(stdout, stderr io.Writer, asJSON bool, r Report) {
	if asJSON {
		writeJSON(stdout, r)
		return
	}
	writeText(stdout, stderr, r)
}

func writeJSON(w io.Writer, r Report) {
	r.Schema = Schema
	if r.Outputs == nil {
		r.Outputs = []Output{}
	}
	if r.Warnings == nil {
		r.Warnings = []Warning{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// A message quotes the document ("<img src=logo.png>"); leave < > &
	// as they are instead of as <, since nothing here is HTML.
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r); err != nil {
		// Every field is a string, a number, a bool or a slice or map of
		// them, so this cannot happen; if it ever does, say so in the
		// same shape.
		fmt.Fprintf(w, `{"platen":%d,"command":%q,"exit":%d,"outputs":[],"warnings":[],"warnings_dropped":0,"render_ms":null,"renderer":null,"limits":null,"error":{"code":"internal","title":"The report could not be written","detail":%q,"hint":"","status":0,"retry_after":0,"docs":"","request_id":"","file":"","line":null,"column":null}}`+"\n",
			Schema, r.Command, r.Exit.Int(), err.Error())
		return
	}
	_, _ = io.WriteString(w, shown(buf.String()))
}

func writeText(stdout, stderr io.Writer, r Report) {
	if r.Text != "" {
		_, _ = io.WriteString(stdout, shown(r.Text))
	}
	for _, n := range r.Notes {
		fmt.Fprintln(stderr, "note: "+oneLine(n))
	}
	for _, l := range warningLines(r.Warnings) {
		fmt.Fprintln(stderr, l)
	}
	if r.WarningsDropped > 0 {
		fmt.Fprintf(stderr, "warning: %d more, which the server did not list\n", r.WarningsDropped)
	}
	for _, h := range r.Hints {
		fmt.Fprintln(stderr, "hint: "+oneLine(h))
	}
	for _, l := range PageLines(r.PageMap) {
		fmt.Fprintln(stderr, l)
	}
	if l := leftLine(r); l != "" {
		fmt.Fprintln(stderr, l)
	}
	switch {
	case r.Aside != "":
		_, _ = io.WriteString(stderr, eachLine(r.Aside))
	case r.Error != nil:
		_, _ = io.WriteString(stderr, errorLines(r.Command, r.Error))
	}
}

// leftLine is what is left of the documents a render counts toward, after
// one that made a document: the day's for an address without an account,
// the month's for a plan that counts by the month. Only --json said it
// before, and a limit of twenty a day is one to see without asking. It is
// the limit's count, which others at the same address spend too, so it
// is not worded as this run's own. A render sent with a key whose answer
// named no limit at all (an operator's key, which no count holds) says
// that, since the guide promises a line and agents went looking for it,
// and what a document is held to all the same: "no limit" alone was read
// as no limit of pages either. Those are named (KeyHeld), since every
// cold run of 2026-12-10 found the line long and empty, and guessed the
// pages from refusals (t103).
// "" when the server named no such limit without a key, and when no
// answer said (answered).
//
// A key that is counted is named, so that whose count it is, is known.
func leftLine(r Report) string {
	if !answered(r) {
		return ""
	}
	if r.Uncounted() {
		head := "the key from " + r.KeyFrom + ": no documents counted; each held to "
		if h := r.KeyHeld; h != nil && h.Pages > 0 && h.BodyBytes > 0 {
			return head + fmt.Sprintf("%d pages, counted in sheets, and a body of %s, as the paid plan", h.Pages, LimitBytes(h.BodyBytes))
		}
		return head + "the pages and body size of the paid plan"
	}
	whose := ""
	if r.KeyFrom != "" {
		whose = ", for the key from " + r.KeyFrom
	}
	for _, span := range []string{"day", "month"} {
		l, ok := r.Limits[span]
		if !ok {
			continue
		}
		switch {
		case l.Left <= 0:
			return fmt.Sprintf("none of the %s's documents are left%s; the count starts again in %s", span, whose, SpanText(l.ResetsIn))
		case l.Left == 1:
			return fmt.Sprintf("1 of the %s's documents is left%s", span, whose)
		}
		return fmt.Sprintf("%d of the %s's documents are left%s", l.Left, span, whose)
	}
	return ""
}

// Uncounted is whether the line of what is left is the one of a key no
// count holds: an answer that says what is left (answered), sent with a
// key, named no limit. Its caller fills KeyHeld for it.
func (r Report) Uncounted() bool {
	return answered(r) && len(r.Limits) == 0 && r.KeyFrom != ""
}

// LimitBytes is a limit of bytes as the server's plans are written, in
// MB of 2^20 bytes: 1 MB, 32 MB, and 1.5 MB for one between.
func LimitBytes(n int64) string {
	const mb, kb = 1 << 20, 1 << 10
	switch {
	case n >= mb && n%mb == 0:
		return fmt.Sprintf("%d MB", n/mb)
	case n >= mb:
		return strconv.FormatFloat(float64(n)/mb, 'f', 1, 64) + " MB"
	case n >= kb && n%kb == 0:
		return fmt.Sprintf("%d KB", n/kb)
	}
	return fmt.Sprintf("%d bytes", n)
}

// answered is whether the report is of an answer that says what is left:
// a render or a merge that made its document, or a validate that found
// one valid, of one input or of any of several. A validate spends none, and says it
// all the same, so that the count, and the key it is a count of, are
// known before a render spends one: agents learned a key was in use only
// from the line after their first render, and rationed for nothing (cold
// runs of 2026-12-10, t84).
func answered(r Report) bool {
	switch r.Command {
	case "render", "merge":
		return r.Error == nil && len(r.Outputs) > 0
	case "chart":
		// -d writes files, and makes no document.
		return r.Error == nil && len(r.Outputs) > 0 && r.Outputs[0].Format != ""
	case "validate":
		if r.Valid != nil {
			return *r.Valid
		}
		for _, in := range r.Inputs {
			if in.Result == ResultValid {
				return true
			}
		}
	}
	return false
}

// SpanText is a wait as a person reads one, and as the server writes one
// in a refusal's detail: 40 s, 12 min, 10 h 51 min.
func SpanText(seconds int64) string {
	switch {
	case seconds < 60:
		return fmt.Sprintf("%d s", max(seconds, 0))
	case seconds < 3600:
		return fmt.Sprintf("%d min", (seconds+59)/60)
	}
	minutes := (seconds + 59) / 60
	if minutes%60 == 0 {
		return fmt.Sprintf("%d h", minutes/60)
	}
	return fmt.Sprintf("%d h %d min", minutes/60, minutes%60)
}

// warningLines is a line for each warning, in the order sent, and one
// for a warning sent more than once, which says how many times: a field
// missing inside a loop is the same warning at the same place once an
// iteration, and five of one buried the others (cold runs of 2026-12-09
// and 2026-12-10, t86). Warnings are the same when their lines are.
// --json keeps each as the server sent it.
func warningLines(ws []Warning) []string {
	var lines []string
	times := map[string]int{}
	for _, w := range ws {
		l := WarningLine(w)
		if times[l] == 0 {
			lines = append(lines, l)
		}
		times[l]++
	}
	for i, l := range lines {
		if n := times[l]; n > 1 {
			lines[i] = fmt.Sprintf("%s (%d times)", l, n)
		}
	}
	return lines
}

// WarningLine is a warning as stderr carries it, as a compiler writes one:
// `warning CODE FILE:LINE:COLUMN: MESSAGE` for one with a place, and
// `warning CODE SUBJECT: MESSAGE` for one from the draw, which has none.
// Always one line.
func WarningLine(w Warning) string {
	head := "warning"
	if w.Code != "" {
		head += " " + oneLine(w.Code)
	}
	where := place(w.File, w.Line, w.Column)
	if where != "" {
		where += included(w.IncludedAt)
	}
	switch {
	case where == "":
		where = oneLine(w.Subject)
		if w.Input != "" {
			// One with no place names no file, so of several inputs it
			// says whose it is.
			where = strings.TrimSpace(where + " in " + oneLine(w.Input))
		}
	case w.Input != "" && !within(w.File, w.Input):
		// A place in a file that is not its input's says whose it is too:
		// one template drawn over several data files has the template's
		// place in every one.
		where += " in " + oneLine(w.Input)
	}
	if where != "" {
		head += " " + where
	}
	return head + ": " + oneLine(w.Message)
}

// within is whether file is input itself or a file under it, as their
// paths were given: a place that says already whose it is.
func within(file, input string) bool {
	f, in := path.Clean(filepath.ToSlash(file)), path.Clean(filepath.ToSlash(input))
	if in == "." {
		return f != ".." && !strings.HasPrefix(f, "../") && !path.IsAbs(f)
	}
	return f == in || strings.HasPrefix(f, in+"/")
}

// included is " (included at FILE:LINE:COLUMN)" for a place in a partial,
// where the document includes it, as a compiler says where a header was
// included from; "" for one that is not in a partial.
func included(at *Place) string {
	if at == nil {
		return ""
	}
	if where := place(at.File, at.Line, at.Column); where != "" {
		return " (included at " + where + ")"
	}
	return ""
}

// place is FILE:LINE:COLUMN, with as much of it as there is: the file
// alone, or the line and column alone. "" when there is no line and no
// file.
func place(file string, line, column *int) string {
	s := oneLine(file)
	if line == nil {
		return s
	}
	if s != "" {
		s += ":"
	}
	s += fmt.Sprint(*line)
	if column != nil {
		s += ":" + fmt.Sprint(*column)
	}
	return s
}

// errorLines is an error as stderr carries it: what failed, then a line
// each, where there is one, for the place, the wait, what to do next, the
// page that explains it and the request's id.
//
//	platen render: The template is not valid Liquid: an {% if %} is never closed (template_invalid)
//	at invoice/template.html:2:12
//	see https://pdf.littleguy.dev/docs/errors#template_invalid
//	request 6ZOI4tqRL-PIZOQq
//
// A usage error is its detail alone, since its title and code would say
// only that it is one.
func ErrorLines(command string, e *Error) string { return errorLines(command, e) }

func errorLines(command string, e *Error) string {
	var b strings.Builder
	b.WriteString("platen")
	if command != "" {
		b.WriteString(" " + command)
	}
	b.WriteString(": ")
	where := place(e.File, e.Line, e.Column)
	detail := e.Detail
	if where != "" && e.File != "" && e.Line != nil && e.Column != nil {
		// The server opens a template error with its place in the HTML
		// it was sent. The next line says it in the file it came from,
		// so it is said once. The report's detail keeps the server's.
		detail = strings.TrimPrefix(detail, fmt.Sprintf("html, line %d, column %d: ", *e.Line, *e.Column))
	}
	if e.IncludedAt != nil && where != "" {
		// One in a partial opens with its place there and the include's:
		// "row.liquid, line 2, column 10, included at html, line 5,
		// column 3: ". The next line says both, in their files.
		if head, rest, ok := strings.Cut(detail, ", included at html, line "); ok && !strings.Contains(head, ": ") {
			if _, after, ok := strings.Cut(rest, ": "); ok {
				detail = after
			}
		}
		where += included(e.IncludedAt)
	}
	switch {
	case e.Code == CodeUsage:
		b.WriteString(oneLine(e.Detail))
	case e.Title != "" && detail != "":
		b.WriteString(oneLine(e.Title) + ": " + oneLine(detail))
	default:
		b.WriteString(oneLine(e.Title + e.Detail))
	}
	if e.Code != CodeUsage && e.Code != "" {
		b.WriteString(" (" + oneLine(e.Code) + ")")
	}
	b.WriteString("\n")
	switch {
	case where != "" && e.Input != "" && !within(e.File, e.Input):
		b.WriteString("at " + where + " in " + oneLine(e.Input) + "\n")
	case where != "":
		b.WriteString("at " + where + "\n")
	case e.Input != "":
		// No place names no file, so of several inputs it says whose.
		b.WriteString("in " + oneLine(e.Input) + "\n")
	}
	if e.RetryAfter > 0 && !saysWait(detail) {
		b.WriteString("try again in " + SpanText(int64(e.RetryAfter)) + "\n")
	}
	if e.Hint != "" {
		// A hint may name what came from outside: a path, a field.
		b.WriteString(oneLine(e.Hint) + "\n")
	}
	if e.Docs != "" {
		b.WriteString("see " + oneLine(e.Docs) + "\n")
	}
	if e.RequestID != "" {
		b.WriteString("request " + oneLine(e.RequestID) + "\n")
	}
	return b.String()
}

// saysWait is whether a detail already says how long to wait. Each of the
// server's refusals with a Retry-After ends "; try again in 20 s" or "in
// 7 h 59 min" (platen's handlers/admission.zig), and a line under it with
// the same wait in seconds said it twice. "try again in a moment" names no
// time, so the line still gives one.
func saysWait(detail string) bool {
	rest := strings.ToLower(detail)
	for {
		_, after, ok := strings.Cut(rest, "try again in ")
		if !ok {
			return false
		}
		if after != "" && after[0] >= '0' && after[0] <= '9' {
			return true
		}
		rest = after
	}
}

// eachLine is oneLine for text of several lines, an aside: each line is
// made safe and the line ends are kept. An aside may name what came from
// outside too.
func eachLine(s string) string {
	lines := strings.SplitAfter(s, "\n")
	for i, line := range lines {
		text, end := strings.CutSuffix(line, "\n")
		lines[i] = oneLine(text)
		if end {
			lines[i] += "\n"
		}
	}
	return strings.Join(lines, "")
}

// oneLine makes text from outside this program safe to put on one line of a
// terminal. A warning's subject is a field of someone's data or a file's
// name, and a message may quote the document, so either can hold a
// newline, which would break the one-line-each shape, or an escape
// sequence, which a terminal would obey. Each control character is written
// out as Go would quote it, and so is a byte that is not UTF-8: a file's
// name need not be, and a lone 0x9b is a control to some terminals.
func oneLine(s string) string {
	clean := utf8.ValidString(s)
	for _, r := range s {
		if isControl(r) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case isControl(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

// shown is what stdout carries made safe on a terminal, where it may hold
// the server's words (a capability's name, an example's about, the
// renderer): each character a terminal acts on instead of showing, but the
// line end and the tab, is written as a JSON escape, \u001b, which inside
// a JSON string is the same character; a byte that is not UTF-8 is U+FFFD,
// as a JSON decoder reads it; and a carriage return ends the line, as
// \r\n does, which is all one can be outside a JSON string. So JSON that
// stdout carries (pack, an example's request, --json) is JSON of the same
// meaning still. A document's bytes (render -o -) never come here.
func shown(s string) string {
	clean := utf8.ValidString(s)
	for _, r := range s {
		if clean && r != '\n' && r != '\t' && isControl(r) {
			clean = false
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			b.WriteRune(utf8.RuneError)
		case r == '\r':
			if !strings.HasPrefix(s[i+1:], "\n") {
				b.WriteByte('\n')
			}
		case r == '\n', r == '\t', !isControl(r):
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
		i += size
	}
	return b.String()
}

// isControl is the C0 controls, DEL and the C1 controls: what a terminal
// acts on instead of showing.
func isControl(r rune) bool {
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0)
}
