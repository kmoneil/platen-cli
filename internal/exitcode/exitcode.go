// Package exitcode is the table of exit statuses, each with one meaning that
// never changes.
//
// The table is a public interface: scripts and agents branch on these
// numbers. A status may be added. One that has shipped is never given a
// second meaning, renumbered or renamed, and exitcode_test.go holds each to
// its number so that a change here fails there first.
//
// The numbers are chartshot's, the command line of the same site's charts,
// so one habit serves both tools: 0 and 4 say a document was written.
package exitcode

import "slices"

// Code is an exit status.
type Code int

const (
	// OK: done, and nothing to report.
	OK Code = 0
	// Usage: a command, option or argument platen does not have.
	Usage Code = 1
	// File: a file could not be read, or the output could not be written.
	File Code = 2
	// MalformedInput: the input cannot be read as what it should be.
	MalformedInput Code = 3
	// Warnings: done, with warnings.
	Warnings Code = 4
	// StrictRefusal: warnings under --strict, so nothing was made.
	StrictRefusal Code = 5
	// Refused: the server read it and will not draw it as asked.
	Refused Code = 6
	// Limit: too many requests too fast, or no documents left for now.
	Limit Code = 7
	// Auth: a key is needed and missing, or the server refused it.
	Auth Code = 8
	// Unavailable: the server could not be reached, or failed.
	Unavailable Code = 9
	// Changed: `platen test` drew a document that is not the one it holds, or it holds none.
	// In the table from the first release; nothing returns it until that
	// command is built.
	Changed Code = 10
)

var table = []struct {
	code        Code
	name        string
	description string
}{
	{OK, "ok", "done, and nothing to report"},
	{Usage, "usage", "a command, option or argument platen does not have"},
	{File, "file", "a file could not be read, or the output could not be written"},
	{MalformedInput, "malformed_input", "the input is not what it should be: JSON that does not parse, text that is not UTF-8, a template that is not valid Liquid"},
	{Warnings, "warnings", "done, with warnings; a document asked for was written"},
	{StrictRefusal, "strict_refusal", "warnings under --strict; nothing was made, and nothing counted"},
	{Refused, "refused", "the server will not draw this as asked: a wrong field, past a limit of size, or a template that stopped"},
	{Limit, "limit", "too many requests too fast, or no documents left for now; the error says how long to wait"},
	{Auth, "auth", "a key is needed and missing, or the server refused it"},
	{Unavailable, "unavailable", "the server could not be reached, or failed; the same call may work later"},
	{Changed, "changed", "`platen test` drew a document that is not the one it holds, or it holds none"},
}

// Int is the status as the process exits with it.
func (c Code) Int() int { return int(c) }

// Name is the status's name, as the help and `help --json` give it, or
// "unknown" for a number that is not in the table.
func (c Code) Name() string {
	for _, row := range table {
		if row.code == c {
			return row.name
		}
	}
	return "unknown"
}

// Description is one line on when the status is returned, or "" for a
// number that is not in the table.
func (c Code) Description() string {
	for _, row := range table {
		if row.code == c {
			return row.description
		}
	}
	return ""
}

// All is every status, in order. The slice is the caller's own.
func All() []Code {
	all := make([]Code, len(table))
	for i, row := range table {
		all[i] = row.code
	}
	return all
}

// problems maps each `code` the server puts in a problem document, or in a
// validation's verdict, to the status a command exits with.
var problems = map[string]Code{
	"invalid_json":       MalformedInput,
	"not_utf8":           MalformedInput,
	"template_invalid":   MalformedInput,
	"strict_failed":      StrictRefusal,
	"invalid_request":    Refused,
	"body_too_large":     Refused,
	"too_many_files":     Refused,
	"too_many_documents": Refused,
	"too_many_pages":     Refused,
	"render_too_large":   Refused,
	"render_timeout":     Refused,
	"document_refused":   Refused,
	"einvoice_invalid":   Refused,
	"page_not_found":     Refused,
	"png_too_large":      Refused,
	"template_failed":    Refused,
	"rate_limited":       Limit,
	"quota_exhausted":    Limit,
	"unauthorized":       Auth,
	"overloaded":         Unavailable,
	"render_failed":      Unavailable,
}

// Problems is every `code` from the server this build knows, sorted.
func Problems() []string {
	codes := make([]string, 0, len(problems))
	for code := range problems {
		codes = append(codes, code)
	}
	slices.Sort(codes)
	return codes
}

// ForProblem is the status for a refusal from the server, given the `code`
// of its problem document and the HTTP status it came with.
//
// A code this build has never heard of is placed by its HTTP status, so a
// code added on the server next month still exits with the right kind of
// failure here: 401 and 403 are auth, 429 a limit, any other 4xx a refusal,
// and everything else the server's trouble.
func ForProblem(code string, status int) Code {
	if c, ok := problems[code]; ok {
		return c
	}
	switch {
	case status == 401 || status == 403:
		return Auth
	case status == 429:
		return Limit
	case status >= 400 && status < 500:
		return Refused
	default:
		return Unavailable
	}
}

// Worst is the exit of a run of several, given each one's: the highest
// failure when any failed, else Warnings when any was made with
// warnings, else OK. A failure outranks Warnings whatever its number, so
// 0 and 4 still mean that every document was written.
func Worst(codes ...Code) Code {
	worst := OK
	for _, c := range codes {
		switch {
		case c == OK:
		case c == Warnings:
			if worst == OK {
				worst = Warnings
			}
		case worst == OK || worst == Warnings || c > worst:
			worst = c
		}
	}
	return worst
}
