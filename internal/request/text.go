package request

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// bom is a UTF-8 byte-order mark. It is not part of a JSON text (RFC 8259
// lets a reader skip it), and some editors on Windows write one.
var bom = []byte("\xef\xbb\xbf")

// notUTF8 is the error for bytes that are not UTF-8 text, with the place
// of the first that is not; nil when they are. It is all that is checked
// of a document or a style sheet here: the rest is the server's to find.
// title is the failure's, the server's own words for the document.
func notUTF8(data []byte, shown, title string) error {
	if utf8.Valid(data) {
		return nil
	}
	e := &Error{
		Exit: exitcode.MalformedInput, Code: report.CodeNotUTF8, Title: title,
		Hint: "save it as UTF-8; " + nothingSent, File: shown,
	}
	if bytes.HasPrefix(data, []byte("\xff\xfe")) || bytes.HasPrefix(data, []byte("\xfe\xff")) {
		e.Detail = shown + " is UTF-16 text"
		return e
	}
	// Counted as an editor counts, which shows no mark at the start.
	text := bytes.TrimPrefix(data, bom)
	at := firstInvalid(text)
	line, col := lineColumn(text, at)
	e.Line, e.Column = &line, &col
	e.Detail = fmt.Sprintf("%s, line %d, column %d: the byte 0x%02x is not UTF-8", shown, line, col, text[at])
	return e
}

// firstInvalid is where the first byte that is not part of a UTF-8
// character is.
func firstInvalid(data []byte) int {
	for i := 0; i < len(data); {
		r, size := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return len(data)
}

// lineColumn is a place in data as an editor counts: the line from 1, and
// the character in the line from 1.
func lineColumn(data []byte, at int) (line, col int) {
	before := data[:at]
	line = 1 + bytes.Count(before, []byte("\n"))
	start := bytes.LastIndexByte(before, '\n') + 1
	return line, 1 + utf8.RuneCount(before[start:])
}

// dataObject checks a template's data and returns it as it will be sent:
// the bytes as they were written, less the space around them. It must be
// one JSON object, since sending it is what makes the document a template
// and its fields are what the template names.
func dataObject(data []byte, shown string) (json.RawMessage, error) {
	if _, err := object(data, shown, "The data"); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(bytes.TrimPrefix(data, bom)), nil
}

// object reads a JSON object, each of its fields kept as it was written.
// what names it in an error's title: "The data", "The request".
//
// The error says where: for text that is not JSON, the line and column,
// and for JSON that is not an object, what it is instead.
func object(data []byte, shown, what string) (map[string]json.RawMessage, error) {
	if err := notUTF8(data, shown, what+" is not UTF-8"); err != nil {
		return nil, err
	}
	data = bytes.TrimPrefix(data, bom)
	var fields map[string]json.RawMessage
	err := json.Unmarshal(data, &fields)
	if err == nil && fields != nil {
		return fields, nil
	}
	e := &Error{
		Exit: exitcode.MalformedInput, Code: report.CodeInvalidJSON, Title: what + " is not valid JSON",
		Hint: nothingSent, File: shown,
	}
	var syn *json.SyntaxError
	switch {
	case len(bytes.TrimSpace(data)) == 0:
		e.Detail = shown + " is empty"
	case errors.As(err, &syn):
		line, col := place(data, syn)
		e.Line, e.Column = &line, &col
		e.Detail = fmt.Sprintf("%s, line %d, column %d: %s", shown, line, col, syn.Error())
	default:
		// It is JSON, and not an object: a list, a string, null.
		e.Code, e.Title = report.CodeMalformedInput, what+" is not a JSON object"
		e.Detail = fmt.Sprintf("%s holds %s, and must hold an object: { ... }", shown, kindOf(data))
	}
	return nil, e
}

// kindOf says what a JSON text is, as a sentence names it; "" for no
// text at all.
func kindOf(data []byte) string {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return ""
	}
	switch c := data[0]; {
	case c == '{':
		return "an object"
	case c == '[':
		return "a list"
	case c == '"':
		return "a string"
	case c == 't' || c == 'f':
		return "true or false"
	case c == 'n':
		return "null"
	default:
		return "a number"
	}
}

// place is where in data a syntax error is, as an editor counts: the line
// from 1, and the character in the line from 1.
//
// The decoder's offset is how many bytes it had read when it stopped. For
// a character it did not expect, that one is the last read, whole or in
// part: Go 1.26 stops after the first byte of one that is not ASCII, and
// 1.27 after its last, so the place is the start of the character that
// ends there. Go 1.27 stops after a bad escape's whole \uXXXX, which it
// quotes, so the place is its backslash. For input that ends too soon,
// the place is the end. Whatever the offset, the place is never inside a
// character.
func place(data []byte, err *json.SyntaxError) (line, col int) {
	return placeAt(data, int(err.Offset), err.Error())
}

// placeAt is place for an offset and the decoder's message, so the tests
// can give it either Go's.
func placeAt(data []byte, at int, msg string) (line, col int) {
	switch {
	case at > len(data) || msg == "unexpected end of JSON input":
		at = len(data)
	case at <= 0:
		at = 0
	default:
		if seq := escapeIn(msg); seq != nil && bytes.HasSuffix(data[:at], seq) {
			at -= len(seq)
		} else {
			_, size := utf8.DecodeLastRune(data[:at])
			at -= size
		}
		at = runeStart(data, at)
	}
	return lineColumn(data, at)
}

// escapeIn is the escape sequence a Go 1.27 decoder's message quotes,
// "invalid escape sequence `\uZZZZ` in string", or nil.
func escapeIn(msg string) []byte {
	q, ok := strings.CutPrefix(msg, "invalid escape sequence ")
	if !ok {
		return nil
	}
	if q, ok = strings.CutSuffix(q, " in string"); !ok {
		return nil
	}
	if s, err := strconv.Unquote(q); err == nil && s != "" {
		return []byte(s)
	}
	return nil
}

// runeStart is at, or the start of the character at falls inside: a
// decoder's window can end partway through one.
func runeStart(data []byte, at int) int {
	for s := at - 1; s >= 0 && s >= at-3; s-- {
		if utf8.RuneStart(data[s]) {
			if _, size := utf8.DecodeRune(data[s:]); s+size > at {
				return s
			}
			break
		}
	}
	return at
}
