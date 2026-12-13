package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/exitcode"
)

func write(asJSON bool, r Report) (stdout, stderr string) {
	var out, errb bytes.Buffer
	Write(&out, &errb, asJSON, r)
	return out.String(), errb.String()
}

func ms(n int64) *int64 { return &n }
func at(n int) *int     { return &n }
func str(s string) *string {
	return &s
}

const renderer = "dff340f+f3+l5+cldr49.0.0+tz2026f"

// The golden objects below are the contract, field for field and in order.
// A change to one is a change to what scripts and agents parse.

func TestJSONOfACleanRender(t *testing.T) {
	out, errb := write(true, Report{
		Command:  "render",
		Exit:     exitcode.OK,
		Outputs:  []Output{{Path: "invoice.pdf", Format: "pdf", Bytes: 25279, Pages: 2, SHA256: "0b8401b2"}},
		RenderMs: ms(12),
		Renderer: str(renderer),
		Limits:   map[string]Limit{"minute": {Left: 4, ResetsIn: 6}, "day": {Left: 12, ResetsIn: 28702}},
		Text:     "invoice.pdf\n",
	})
	want := `{"platen":1,"command":"render","exit":0,` +
		`"outputs":[{"path":"invoice.pdf","format":"pdf","bytes":25279,"pages":2,"sha256":"0b8401b2","page":null,"width":null,"height":null}],` +
		`"warnings":[],"warnings_dropped":0,"render_ms":12,"renderer":"dff340f+f3+l5+cldr49.0.0+tz2026f",` +
		`"limits":{"day":{"left":12,"resets_in":28702},"minute":{"left":4,"resets_in":6}},"error":null}` + "\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	if errb != "" {
		t.Errorf("--json wrote to stderr: %q", errb)
	}
}

func TestJSONOfAPageAsAPictureWithWarnings(t *testing.T) {
	out, errb := write(true, Report{
		Command: "render",
		Exit:    exitcode.Warnings,
		Outputs: []Output{{Path: "invoice.png", Format: "png", Bytes: 2048, Pages: 2, SHA256: "ab12", Page: at(1), Width: at(1240), Height: at(1754)}},
		Warnings: []Warning{
			{Code: "field_missing", Message: "the data has no invoice.po_number; nothing was printed for it", Subject: "invoice.po_number", File: "invoice/template.html", Line: at(27), Column: at(7)},
			{Code: "resource_not_found", Message: "logo.png is not one of the request's files, so nothing was drawn for it", Subject: "logo.png"},
		},
		WarningsDropped: 3,
		RenderMs:        ms(0),
	})
	want := `{"platen":1,"command":"render","exit":4,` +
		`"outputs":[{"path":"invoice.png","format":"png","bytes":2048,"pages":2,"sha256":"ab12","page":1,"width":1240,"height":1754}],` +
		`"warnings":[{"code":"field_missing","message":"the data has no invoice.po_number; nothing was printed for it","subject":"invoice.po_number","file":"invoice/template.html","line":27,"column":7},` +
		`{"code":"resource_not_found","message":"logo.png is not one of the request's files, so nothing was drawn for it","subject":"logo.png","file":"","line":null,"column":null}],` +
		`"warnings_dropped":3,"render_ms":0,"renderer":null,"limits":null,"error":null}` + "\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	if errb != "" {
		t.Errorf("--json wrote to stderr: %q", errb)
	}
}

func TestJSONOfARefusal(t *testing.T) {
	out, errb := write(true, Report{
		Command: "render",
		Exit:    exitcode.Limit,
		Limits:  map[string]Limit{"minute": {Left: 0, ResetsIn: 20}},
		Error: &Error{
			Code:       "rate_limited",
			Title:      "Too many requests too fast",
			Detail:     "an address makes 10 requests a minute; try again in 20 s",
			Status:     429,
			RetryAfter: 20,
			Docs:       "https://pdf.littleguy.dev/docs/errors#rate_limited",
			RequestID:  "6ZOI4tqRL-PIZOQq",
		},
	})
	want := `{"platen":1,"command":"render","exit":7,"outputs":[],"warnings":[],"warnings_dropped":0,"render_ms":null,"renderer":null,` +
		`"limits":{"minute":{"left":0,"resets_in":20}},` +
		`"error":{"code":"rate_limited","title":"Too many requests too fast",` +
		`"detail":"an address makes 10 requests a minute; try again in 20 s","hint":"","status":429,"retry_after":20,` +
		`"docs":"https://pdf.littleguy.dev/docs/errors#rate_limited","request_id":"6ZOI4tqRL-PIZOQq","file":"","line":null,"column":null}}` + "\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	if errb != "" {
		t.Errorf("--json wrote to stderr: %q", errb)
	}
}

func TestJSONOfAnErrorWithAPlace(t *testing.T) {
	out, _ := write(true, Report{
		Command: "validate",
		Exit:    exitcode.MalformedInput,
		Error: &Error{
			Code: "template_invalid", Title: "The template is not valid Liquid", Detail: "an {% if %} is never closed",
			Status: 422, File: "invoice/template.html", Line: at(2), Column: at(12),
		},
	})
	want := `{"platen":1,"command":"validate","exit":3,"outputs":[],"warnings":[],"warnings_dropped":0,"render_ms":null,"renderer":null,"limits":null,` +
		`"error":{"code":"template_invalid","title":"The template is not valid Liquid","detail":"an {% if %} is never closed","hint":"","status":422,"retry_after":0,` +
		`"docs":"","request_id":"","file":"invoice/template.html","line":2,"column":12}}` + "\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestJSONOfAUsageError(t *testing.T) {
	out, _ := write(true, func() Report {
		r := Usage("unknown option `--locle`; did you mean `--locale`?", "run `platen help render` for how it is called")
		r.Command = "render"
		return r
	}())
	want := `{"platen":1,"command":"render","exit":1,"outputs":[],"warnings":[],"warnings_dropped":0,"render_ms":null,"renderer":null,"limits":null,` +
		`"error":{"code":"usage","title":"The command was called wrongly",` +
		"\"detail\":\"unknown option `--locle`; did you mean `--locale`?\",\"hint\":\"run `platen help render` for how it is called\"," +
		`"status":0,"retry_after":0,"docs":"","request_id":"","file":"","line":null,"column":null}}` + "\n"
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
}

func TestJSONIsOneLineAndLeavesAnglesAlone(t *testing.T) {
	const message = "'<img src=\"logo.png\">' & more\nsecond line"
	out, _ := write(true, Report{
		Command:  "validate",
		Exit:     exitcode.Warnings,
		Warnings: []Warning{{Code: "resource_not_found", Subject: "logo.png", Message: message}},
	})
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Errorf("want one line ending in a newline, got %q", out)
	}
	if !strings.Contains(out, `'<img src=\"logo.png\">' & more\nsecond line`) {
		t.Errorf("the message was not kept as written (escaped only as JSON needs): %s", out)
	}
	var back Report
	if err := json.Unmarshal([]byte(out), &back); err != nil {
		t.Fatalf("the object does not parse: %v", err)
	}
	if back.Warnings[0].Message != message {
		t.Errorf("the message did not survive: %q", back.Warnings[0].Message)
	}
}

// Every name in the object is snake_case, as the server's are.
func TestJSONNamesAreSnakeCase(t *testing.T) {
	out, _ := write(true, Report{
		Command:  "help",
		Outputs:  []Output{{Page: at(1)}},
		Warnings: []Warning{{}},
		Limits:   map[string]Limit{"day": {}},
		Error:    &Error{},
		Build:    &Build{},
		Commands: []Command{{Options: []Option{{}}}},
		Exits:    []Exit{{}},
	})
	dec := json.NewDecoder(strings.NewReader(out))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		name, ok := tok.(string)
		if !ok || name == "" {
			continue
		}
		if strings.ToLower(name) != name || strings.ContainsAny(name, "- ") {
			// Values here are all empty or lower case, so any string
			// with a capital is a field's name.
			t.Errorf("%q is not snake_case", name)
		}
	}
}

func TestTextOfACleanResult(t *testing.T) {
	out, errb := write(false, Report{
		Command: "render", Text: "invoice.pdf\n", RenderMs: ms(5),
		Limits: map[string]Limit{"day": {Left: 12, ResetsIn: 28702}},
	})
	if out != "invoice.pdf\n" || errb != "" {
		t.Errorf("stdout %q, stderr %q; want the path on stdout and nothing else", out, errb)
	}
}

func TestTextOfWarningsIsOneLineEach(t *testing.T) {
	out, errb := write(false, Report{
		Command: "render",
		Exit:    exitcode.Warnings,
		Text:    "invoice.pdf\n",
		Warnings: []Warning{
			{Code: "field_missing", Message: "the data has no invoice.po_number; nothing was printed for it", Subject: "invoice.po_number", File: "invoice/template.html", Line: at(27), Column: at(7)},
			{Code: "resource_not_found", Message: "logo.png is not one of the request's files, so nothing was drawn for it", Subject: "logo.png"},
			{Code: "field_missing", Message: "a\nb", Subject: "x", File: "html", Line: at(1), Column: at(22)},
			{Code: "filter_note", Message: "no place and no subject"},
			{Code: "glyph_not_found", Message: "bell\x07 and\ttab", Subject: "a\x1b[31mred"},
			{Code: "field_missing", Message: "a line and no column", Subject: "y", File: "row.liquid", Line: at(3)},
			{Code: "font_not_found", Message: "a file and no line", Subject: "Brand", File: "style.css"},
			{Code: "field_missing", Message: "a line and no file", Subject: "z", Line: at(4), Column: at(2)},
		},
	})
	want := "warning field_missing invoice/template.html:27:7: the data has no invoice.po_number; nothing was printed for it\n" +
		"warning resource_not_found logo.png: logo.png is not one of the request's files, so nothing was drawn for it\n" +
		"warning field_missing html:1:22: a\\nb\n" +
		"warning filter_note: no place and no subject\n" +
		"warning glyph_not_found a\\x1b[31mred: bell\\x07 and\\ttab\n" +
		"warning field_missing row.liquid:3: a line and no column\n" +
		"warning font_not_found style.css: a file and no line\n" +
		"warning field_missing 4:2: a line and no file\n"
	if errb != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", errb, want)
	}
	if out != "invoice.pdf\n" {
		t.Errorf("stdout %q, want the path alone", out)
	}
}

// Of several inputs, a warning whose place is in another input's file
// says whose it is: one template drawn over each of a directory of data
// files has the template's place in every one. A place in the input's
// own file, or in a file under its directory, says it already.
func TestAWarningPlacedOutsideItsInputSaysWhoseItIs(t *testing.T) {
	w := Warning{Code: "field_missing", Message: "m", File: "statement/template.html", Line: at(1), Column: at(16)}
	for input, want := range map[string]string{
		"customers/acme.json":     "warning field_missing statement/template.html:1:16 in customers/acme.json: m",
		"statement":               "warning field_missing statement/template.html:1:16: m",
		"statement/":              "warning field_missing statement/template.html:1:16: m",
		"./statement":             "warning field_missing statement/template.html:1:16: m",
		"statement/template.html": "warning field_missing statement/template.html:1:16: m",
		"state":                   "warning field_missing statement/template.html:1:16 in state: m",
		"":                        "warning field_missing statement/template.html:1:16: m",
	} {
		w.Input = input
		if got := WarningLine(w); got != want {
			t.Errorf("input %q:\n got %s\nwant %s", input, got, want)
		}
	}
	// A request's document has the place html, which is no file: the
	// input is said.
	w.File, w.Input = "html", "march.json"
	if got := WarningLine(w); got != "warning field_missing html:1:16 in march.json: m" {
		t.Errorf("a request's: %s", got)
	}
}

// No command hides a warning: the ones the server counted and did not
// list are said too.
func TestTextSaysHowManyWarningsWereNotListed(t *testing.T) {
	_, errb := write(false, Report{
		Command:         "validate",
		Exit:            exitcode.Warnings,
		Warnings:        []Warning{{Code: "field_missing", Message: "m", Subject: "a.b"}},
		WarningsDropped: 12,
	})
	want := "warning field_missing a.b: m\n" +
		"warning: 12 more, which the server did not list\n"
	if errb != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", errb, want)
	}
}

func TestTextOfErrors(t *testing.T) {
	cases := []struct {
		name string
		r    Report
		want string
	}{
		{
			"the server's refusal",
			Report{Command: "render", Exit: exitcode.Refused, Error: &Error{
				Code: "invalid_request", Title: "A field is wrong",
				Detail: "tempalte_id is not a field; the fields are html, css and data", Status: 422,
				Docs: "https://pdf.littleguy.dev/docs/errors#invalid_request", RequestID: "mV3NdEsZh4h3VKnA",
			}},
			"platen render: A field is wrong: tempalte_id is not a field; the fields are html, css and data (invalid_request)\n" +
				"see https://pdf.littleguy.dev/docs/errors#invalid_request\n" +
				"request mV3NdEsZh4h3VKnA\n",
		},
		{
			"a template's, with its place, and every line there can be, in order",
			Report{Command: "render", Exit: exitcode.MalformedInput, Error: &Error{
				Code: "template_invalid", Title: "The template is not valid Liquid", Detail: "an {% if %} is never closed",
				Status: 422, File: "invoice/template.html", Line: at(2), Column: at(12),
				RetryAfter: 3, Hint: "close it with {% endif %}",
				Docs: "https://pdf.littleguy.dev/docs/errors#template_invalid", RequestID: "6ZOI4tqRL-PIZOQq",
			}},
			"platen render: The template is not valid Liquid: an {% if %} is never closed (template_invalid)\n" +
				"at invoice/template.html:2:12\n" +
				"try again in 3 s\n" +
				"close it with {% endif %}\n" +
				"see https://pdf.littleguy.dev/docs/errors#template_invalid\n" +
				"request 6ZOI4tqRL-PIZOQq\n",
		},
		{
			"a limit, with its wait",
			Report{Command: "render", Exit: exitcode.Limit, Error: &Error{
				Code: "rate_limited", Title: "Too many requests too fast",
				Detail: "an address makes 10 requests a minute", Status: 429, RetryAfter: 20,
			}},
			"platen render: Too many requests too fast: an address makes 10 requests a minute (rate_limited)\n" +
				"try again in 20 s\n",
		},
		{
			"a wait the detail says is said once, in its words",
			Report{Command: "render", Exit: exitcode.Limit, Error: &Error{
				Code: "quota_exhausted", Title: "Out of documents for now",
				Detail: "without an account, an address makes 20 documents a day; try again in 7 h 59 min",
				Status: 429, RetryAfter: 28702, RequestID: "r",
			}},
			"platen render: Out of documents for now: without an account, an address makes 20 documents a day; try again in 7 h 59 min (quota_exhausted)\n" +
				"request r\n",
		},
		{
			"a detail's wait of no time still gets the line's",
			Report{Command: "render", Exit: exitcode.Unavailable, Error: &Error{
				Code: "overloaded", Title: "Busy, try again in a moment",
				Detail: "every renderer is busy; try again in a moment", Status: 503, RetryAfter: 2,
			}},
			"platen render: Busy, try again in a moment: every renderer is busy; try again in a moment (overloaded)\n" +
				"try again in 2 s\n",
		},
		{
			"a usage error is its detail and where to look",
			func() Report {
				r := Usage("unknown option `--locle`; did you mean `--locale`?", "run `platen help render` for how it is called")
				r.Command = "render"
				return r
			}(),
			"platen render: unknown option `--locle`; did you mean `--locale`?\n" +
				"run `platen help render` for how it is called\n",
		},
		{
			"no command was found",
			Usage("unknown command `rendr`; did you mean `render`?", "run `platen help` for the commands"),
			"platen: unknown command `rendr`; did you mean `render`?\n" +
				"run `platen help` for the commands\n",
		},
		{
			"one of this program's own",
			Report{Command: "render", Exit: exitcode.File, Error: &Error{
				Code: CodeUnreadableInput, Title: "The file could not be read", Detail: "invoice.html: no such file or directory",
			}},
			"platen render: The file could not be read: invoice.html: no such file or directory (unreadable_input)\n",
		},
		{
			"a detail and a place from outside cannot break the line or colour the terminal",
			Report{Command: "render", Exit: exitcode.Unavailable, Error: &Error{
				Code: "render_failed", Title: "The document could not be drawn", Detail: "boom\n\x1b[2Jgone", Status: 500,
				File: "odd\x1b[31m.html", Line: at(1), Column: at(1),
			}},
			"platen render: The document could not be drawn: boom\\n\\x1b[2Jgone (render_failed)\n" +
				"at odd\\x1b[31m.html:1:1\n",
		},
		{
			"an aside stands in for the error's lines",
			func() Report {
				r := Usage("no command given", "run `platen help` for the commands")
				r.Aside = "the help\n"
				return r
			}(),
			"the help\n",
		},
	}
	for _, c := range cases {
		out, errb := write(false, c.r)
		if out != "" {
			t.Errorf("%s: an error wrote to stdout: %q", c.name, out)
		}
		if errb != c.want {
			t.Errorf("%s: stderr:\n%s\nwant:\n%s", c.name, errb, c.want)
		}
	}
}

func TestWarningsComeBeforeTheError(t *testing.T) {
	_, errb := write(false, Report{
		Command:  "render",
		Exit:     exitcode.StrictRefusal,
		Warnings: []Warning{{Code: "field_missing", Subject: "invoice.numbr", Message: "the data has no invoice.numbr", File: "invoice.html", Line: at(1), Column: at(22)}},
		Error:    &Error{Code: "strict_failed", Title: "The document has warnings, and strict is set", Detail: "1 warning; nothing was made", Status: 422},
	})
	want := "warning field_missing invoice.html:1:22: the data has no invoice.numbr\n" +
		"platen render: The document has warnings, and strict is set: 1 warning; nothing was made (strict_failed)\n"
	if errb != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", errb, want)
	}
}

// A hint and an aside can name what came from outside (a path, a field of
// the data), so they are written out as a warning's subject is. An aside
// keeps its own line ends.
func TestTextOfAHintAndAnAsideIsMadeSafe(t *testing.T) {
	_, errb := write(false, Report{
		Command: "render",
		Exit:    exitcode.Usage,
		Error:   &Error{Code: CodeUsage, Detail: "--file names `nope`", Hint: "the directory has logo.png, \x1b[31mRED\x1b[0m\nmore"},
	})
	want := "platen render: --file names `nope`\n" +
		"the directory has logo.png, \\x1b[31mRED\\x1b[0m\\nmore\n"
	if errb != want {
		t.Errorf("stderr:\n%q\nwant:\n%q", errb, want)
	}

	_, errb = write(false, Report{
		Command: "render",
		Aside:   "platen render: waiting for \x1b[2J a moment\nplaten render: a note\x07\n",
	})
	want = "platen render: waiting for \\x1b[2J a moment\nplaten render: a note\\x07\n"
	if errb != want {
		t.Errorf("stderr:\n%q\nwant:\n%q", errb, want)
	}
}

func TestOneLine(t *testing.T) {
	cases := map[string]string{
		"plain":            "plain",
		"facture.n° 日本":    "facture.n° 日本",
		"a\nb\r\nc":        `a\nb\r\nc`,
		"\x00\x7f":         `\x00\x7f`,
		"csi \u009b0m":     `csi \x9b0m`,
		"":                 "",
		"not\xffutf8\x1b!": "not\\xffutf8\\x1b!",
		"not\xffutf8":      "not\\xffutf8",
	}
	for in, want := range cases {
		if got := oneLine(in); got != want {
			t.Errorf("oneLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// stdout carries the server's words safe on a terminal, and JSON of the
// same meaning (t21, t38: a capability named DEL went out as it was).
func TestShown(t *testing.T) {
	for in, want := range map[string]string{
		"plain\ttext\n":          "plain\ttext\n",
		"a\x1b[31mred":           `a\u001b[31mred`,
		"  \x7f  0\n":            "  \\u007f  0\n",
		"r\u009b2":               `r\u009b2`,
		"{\"a\":\"\u0085\"}\r\n": "{\"a\":\"\\u0085\"}\n",
		"lone\rcarriage":         "lone\ncarriage",
		"not\xffutf8":            "not\uFFFDutf8",
		"\"already \\u001b\"\n":  "\"already \\u001b\"\n",
	} {
		if got := shown(in); got != want {
			t.Errorf("shown(%q) = %q, want %q", in, got, want)
		}
	}
}

// A render that made a document says what is left of the limit it counts
// toward, on stderr, where only --json said it before.
func TestTextSaysWhatIsLeftAfterARender(t *testing.T) {
	made := []Output{{Path: "a.pdf", Format: "pdf"}}
	for _, c := range []struct {
		name string
		r    Report
		want string
	}{
		{"the day", Report{Command: "render", Outputs: made, Limits: map[string]Limit{"day": {Left: 19, ResetsIn: 39000}, "minute": {Left: 4, ResetsIn: 6}}},
			"19 of the day's documents are left\n"},
		{"one", Report{Command: "render", Outputs: made, Limits: map[string]Limit{"day": {Left: 1, ResetsIn: 39000}}},
			"1 of the day's documents is left\n"},
		{"none", Report{Command: "render", Outputs: made, Limits: map[string]Limit{"day": {Left: 0, ResetsIn: 39060}}},
			"none of the day's documents are left; the count starts again in 10 h 51 min\n"},
		{"the month", Report{Command: "render", Outputs: made, Limits: map[string]Limit{"month": {Left: 88, ResetsIn: 900000}, "minute": {Left: 29, ResetsIn: 2}}},
			"88 of the month's documents are left\n"},
		// The minute's limit alone is not a count of documents.
		{"the minute alone", Report{Command: "render", Outputs: made, Limits: map[string]Limit{"minute": {Left: 4, ResetsIn: 6}}}, ""},
		{"nothing said", Report{Command: "render", Outputs: made}, ""},
		// A validation spends none, and a render that failed made none.
		{"validate", Report{Command: "validate", Limits: map[string]Limit{"day": {Left: 19}}}, ""},
		{"a failure", Report{Command: "render", Exit: exitcode.Refused, Error: &Error{Code: "invalid_request"}, Limits: map[string]Limit{"day": {Left: 19}}}, "platen render:  (invalid_request)\n"},
		// A key no count holds: what a document is held to, when it is
		// known, and in words when it is not (t103).
		{"a key not counted", Report{Command: "render", Outputs: made, KeyFrom: "PLATEN_KEY", KeyHeld: &DocumentLimits{Pages: 5, BodyBytes: 4 << 20}},
			"the key from PLATEN_KEY: no documents counted; each held to 5 pages, counted in sheets, and a body of 4 MB, as the paid plan\n"},
		{"a key not counted, limits unknown", Report{Command: "render", Outputs: made, KeyFrom: "PLATEN_KEY"},
			"the key from PLATEN_KEY: no documents counted; each held to the pages and body size of the paid plan\n"},
		{"a key counted", Report{Command: "render", Outputs: made, KeyFrom: "PLATEN_KEY", KeyHeld: &DocumentLimits{Pages: 5, BodyBytes: 1 << 20}, Limits: map[string]Limit{"day": {Left: 3}}},
			"3 of the day's documents are left, for the key from PLATEN_KEY\n"},
	} {
		if _, stderr := write(false, c.r); stderr != c.want {
			t.Errorf("%s: stderr %q, want %q", c.name, stderr, c.want)
		}
		if _, stderr := write(true, c.r); stderr != "" {
			t.Errorf("%s: stderr under --json: %q", c.name, stderr)
		}
	}
	for seconds, want := range map[int64]string{0: "0 s", 59: "59 s", 60: "1 min", 61: "2 min", 3600: "1 h", 3601: "1 h 1 min", 86400: "24 h"} {
		if got := SpanText(seconds); got != want {
			t.Errorf("SpanText(%d) = %q, want %q", seconds, got, want)
		}
	}
	// As the server's plans are written: in MB of 2^20 bytes.
	for n, want := range map[int64]string{1 << 20: "1 MB", 32 << 20: "32 MB", 3 << 19: "1.5 MB", 512 << 10: "512 KB", 1000: "1000 bytes"} {
		if got := LimitBytes(n); got != want {
			t.Errorf("LimitBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestASheetInAFewWords(t *testing.T) {
	name := func(s string) *string { return &s }
	for want, s := range map[string]Sheet{
		"A4":               {Name: name("A4"), WidthMM: 209.89, HeightMM: 297.01},
		"A4 landscape":     {Name: name("A4"), Landscape: true, WidthMM: 297.01, HeightMM: 209.89},
		"letter (default)": {Name: name("letter"), WidthMM: 215.9, HeightMM: 279.4, Default: true},
		// A size with no name, to the half millimetre: the PDF's points
		// make 80 mm 80.09.
		"80 x 178 mm":          {WidthMM: 80.09, HeightMM: 178.14},
		"100 x 150 mm":         {WidthMM: 99.82, HeightMM: 149.94},
		"76.5 x 127 mm":        {WidthMM: 76.55, HeightMM: 127.0},
		"210 x 99 mm":          {Name: name(""), Landscape: true, WidthMM: 210.02, HeightMM: 99.1},
		"50 x 50 mm (default)": {WidthMM: 50, HeightMM: 50, Default: true},
	} {
		if got := s.String(); got != want {
			t.Errorf("%+v is %q, want %q", s, got, want)
		}
	}
}

// A template error's place is said once on stderr, in the file it came
// from; the server's own "html, line N, column M" opens the detail only
// where there is no file to name, and the JSON keeps it always.
func TestAPlacedErrorNamesItsPlaceOnce(t *testing.T) {
	n := func(i int) *int { return &i }
	const detail = "html, line 2, column 10: if is never closed; line 5, column 3: there is no filter called x"
	for file, want := range map[string]string{
		"inv/template.html": "platen validate: T: if is never closed; line 5, column 3: there is no filter called x (template_invalid)\nat inv/template.html:2:10\n",
		"letter.html":       "platen validate: T: if is never closed; line 5, column 3: there is no filter called x (template_invalid)\nat letter.html:2:10\n",
		// A request read from stdin: its `html` is the only name there is.
		"html": "platen validate: T: if is never closed; line 5, column 3: there is no filter called x (template_invalid)\nat html:2:10\n",
		"":     "platen validate: T: " + detail + " (template_invalid)\nat 2:10\n",
	} {
		e := &Error{Code: "template_invalid", Title: "T", Detail: detail, File: file, Line: n(2), Column: n(10)}
		if got := errorLines("validate", e); got != want {
			t.Errorf("file %q:\n%s\nwant:\n%s", file, got, want)
		}
		var out bytes.Buffer
		Write(&out, nil, true, Report{Command: "validate", Error: e})
		if !strings.Contains(out.String(), `"detail":"`+detail+`"`) {
			t.Errorf("the object's detail is not the server's: %s", out.String())
		}
	}
	// Another place than the error's own is not its place: left as it is.
	e := &Error{Code: "template_invalid", Title: "T", Detail: "html, line 9, column 1: x", File: "a.html", Line: n(2), Column: n(10)}
	if got := errorLines("validate", e); !strings.Contains(got, "T: html, line 9, column 1: x") {
		t.Errorf("%s", got)
	}
}

// A warning the server sends once for each pass of a loop is said once,
// with how many times, where the first of them was; one that differs in
// anything said is its own line. --json keeps each (t86).
func TestAWarningSentSeveralTimesIsSaidOnce(t *testing.T) {
	loop := Warning{Code: "field_missing", Message: "the data has no x", Subject: "x", File: "t.html", Line: at(4), Column: at(9)}
	other := Warning{Code: "resource_not_found", Message: "logo.png is not one of the request's files", Subject: "logo.png"}
	elsewhere := loop
	elsewhere.Line = at(5)
	r := Report{Command: "validate", Exit: exitcode.Warnings, Warnings: []Warning{loop, other, loop, elsewhere, loop}}
	_, errb := write(false, r)
	want := "warning field_missing t.html:4:9: the data has no x (3 times)\n" +
		"warning resource_not_found logo.png: logo.png is not one of the request's files\n" +
		"warning field_missing t.html:5:9: the data has no x\n"
	if errb != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", errb, want)
	}
	out, _ := write(true, r)
	if n := strings.Count(out, `"code":"field_missing"`); n != 4 {
		t.Errorf("--json has %d of the field_missing warnings, want each of the 4:\n%s", n, out)
	}
}

// Each page is a line on stderr, as the server's own validate_document
// words it (platen t211): what it goes on with, then what begins on it,
// how full it is, and a page left blank as that alone; after the hints
// and before what is left and the error. A map of one page says nothing
// the verdict does not, and --json carries the map as it came.
func TestEachPageIsALine(t *testing.T) {
	r := Report{
		Command: "validate",
		Hints:   []string{"look at page 3"},
		Error:   &Error{Code: "too_many_pages", Title: "The document has too many pages", Detail: "7 pages"},
		PageMap: []PageStart{
			{Page: 1, Starts: str("section#s1"), FilledPercent: 97},
			{Page: 2, Starts: str("table.entries tr"), Continues: str("table.entries"), FilledPercent: 7},
			{Page: 3, Continues: str("p.long\nline"), FilledPercent: 104},
			{Page: 4, Blank: true},
			{Page: 5, FilledPercent: 1},
		},
	}
	_, stderr := write(false, r)
	want := "hint: look at page 3\n" +
		"page 1 (97% full): begins section#s1\n" +
		"page 2 (7% full): goes on with table.entries; begins table.entries tr\n" +
		`page 3 (104% full): goes on with p.long\nline` + "\n" +
		"page 4: blank\n" +
		"page 5 (1% full)\n" +
		"platen validate: The document has too many pages: 7 pages (too_many_pages)\n"
	if stderr != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", stderr, want)
	}

	one := Report{Command: "validate", PageMap: []PageStart{{Page: 1, Starts: str("h1"), FilledPercent: 100}}}
	if _, stderr := write(false, one); stderr != "" {
		t.Errorf("a page of one: %q", stderr)
	}
	stdout, _ := write(true, one)
	if !strings.Contains(stdout, `"page_map":[{"page":1,"starts":"h1","continues":null,"filled_percent":100,"blank":false}]`) {
		t.Errorf("--json: %s", stdout)
	}
	if stdout, _ := write(true, Report{Command: "validate"}); strings.Contains(stdout, "page_map") {
		t.Errorf("no map, and --json has one: %s", stdout)
	}
}

// A warning in a partial is placed in it, with where it is included, as a
// compiler says where a header came from; of several inputs, whose it is
// comes after (platen t188).
func TestAWarningInAPartialSaysWhereItIsIncluded(t *testing.T) {
	w := Warning{Code: "field_missing", Message: "the data has no nothere", File: "t/parts/country.liquid", Line: at(2), Column: at(7),
		IncludedAt: &Place{File: "t/template.html", Line: at(3), Column: at(11)}}
	if got, want := WarningLine(w), "warning field_missing t/parts/country.liquid:2:7 (included at t/template.html:3:11): the data has no nothere"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	w.Input = "customers/acme.json"
	if got, want := WarningLine(w), "warning field_missing t/parts/country.liquid:2:7 (included at t/template.html:3:11) in customers/acme.json: the data has no nothere"; got != want {
		t.Errorf("of several:\ngot  %s\nwant %s", got, want)
	}
	stdout, _ := write(true, Report{Command: "validate", Warnings: []Warning{w}})
	if want := `"included_at":{"file":"t/template.html","line":3,"column":11}`; !strings.Contains(stdout, want) {
		t.Errorf("--json lacks %s:\n%s", want, stdout)
	}
	w.IncludedAt = nil
	if stdout, _ := write(true, Report{Command: "validate", Warnings: []Warning{w}}); strings.Contains(stdout, "included_at") {
		t.Errorf("not in a partial, and --json says included_at: %s", stdout)
	}
}
