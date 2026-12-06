package report

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// clean is whether a line is safe on a terminal: UTF-8, with no character
// a terminal acts on instead of showing, and no line end.
func clean(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if isControl(r) {
			return false
		}
	}
	return true
}

// Whatever a warning, an error or an aside holds (a field of someone's
// data, a file's name, the server's words), a warning is one line, an
// error is lines that each end, an aside keeps its lines, and no line
// passes a control character or bytes that are not UTF-8.
func FuzzLines(f *testing.F) {
	for _, s := range []string{"", "a\nb", "\x1b[31mred", "tab\there", "\r", "\u0085 \u009b2J", "é \xff \xc3", "line\n", "\x7f"} {
		f.Add(s, s, "invoice/template.html", 3, 5, true)
		f.Add("field_missing", "invoice.numbr", s, 0, 0, false)
	}
	f.Fuzz(func(t *testing.T, code, subject, text string, line, col int, placed bool) {
		w := Warning{Code: code, Subject: subject, Message: text, File: subject}
		if placed {
			w.Line, w.Column = &line, &col
		}
		if got := WarningLine(w); !clean(got) {
			t.Errorf("WarningLine(%+v) = %q", w, got)
		}
		if got := oneLine(text); !clean(got) {
			t.Errorf("oneLine(%q) = %q", text, got)
		}
		e := &Error{Code: code, Title: subject, Detail: text, Hint: text, Docs: subject, RequestID: code, File: subject, RetryAfter: line}
		if placed {
			e.Line, e.Column = &line, &col
		}
		for _, command := range []string{"render", ""} {
			got := errorLines(command, e)
			if !strings.HasSuffix(got, "\n") {
				t.Errorf("errorLines(%+v) = %q", e, got)
			}
			for _, l := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
				if !clean(l) {
					t.Errorf("errorLines(%+v) has the line %q", e, l)
				}
			}
		}
		got := eachLine(text)
		if strings.Count(got, "\n") != strings.Count(text, "\n") {
			t.Errorf("eachLine(%q) = %q", text, got)
		}
		for _, l := range strings.Split(got, "\n") {
			if !clean(l) {
				t.Errorf("eachLine(%q) has the line %q", text, l)
			}
		}
	})
}
