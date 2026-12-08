package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// A guide is a list in the server's capabilities that says how each of
// its things is called: a name, a sentence on what it does, and the
// arguments it takes (template.filter_guide). It is known by that shape
// and not by its name, so another the server adds prints the same way,
// and no word of one is kept here: every sentence printed is the
// server's.

// guideArgument is one argument of a guide's entry.
type guideArgument struct {
	Name string `json:"name"`
	// Named is whether it is written `name: value`; one that is not is
	// given by its place, and its name only says what it is.
	Named bool   `json:"named"`
	Takes string `json:"takes"`
	// Default is what stands when it is left out, and nil when it must
	// be given.
	Default *string `json:"default"`
}

// guideEntry is one thing a guide describes.
type guideEntry struct {
	Name      string           `json:"name"`
	Does      *string          `json:"does"`
	Arguments *[]guideArgument `json:"arguments"`
}

// guideOf is a value as a guide, when it has the shape of one: a list,
// not empty, of objects that each have a name, what it does and its
// arguments.
func guideOf(raw json.RawMessage) ([]guideEntry, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return nil, false
	}
	var entries []guideEntry
	if json.Unmarshal(raw, &entries) != nil || len(entries) == 0 {
		return nil, false
	}
	for _, e := range entries {
		if e.Name == "" || e.Does == nil || e.Arguments == nil {
			return nil, false
		}
		for _, a := range *e.Arguments {
			if a.Name == "" {
				return nil, false
			}
		}
	}
	return entries, true
}

// guidesIn is every entry of the guides among a section's own fields.
func guidesIn(section json.RawMessage) []guideEntry {
	fields, err := objectFields(section)
	if err != nil {
		return nil
	}
	var all []guideEntry
	for _, f := range fields {
		if entries, ok := guideOf(f.value); ok {
			all = append(all, entries...)
		}
	}
	return all
}

// call is an entry as a template writes it, on one line: its name, then
// each argument, one given by name with its colon and one that may be
// left out in brackets.
func (e guideEntry) call() string {
	if len(*e.Arguments) == 0 {
		return e.Name
	}
	parts := make([]string, len(*e.Arguments))
	for i, a := range *e.Arguments {
		parts[i] = a.Name
		if a.Named {
			parts[i] += ":"
		}
		if a.Default != nil {
			parts[i] = "[" + parts[i] + "]"
		}
	}
	return e.Name + ": " + strings.Join(parts, ", ")
}

// writeGuide is a guide as a list: how to read it, then each entry's
// call on a line. section is the section it is in, for the command that
// says one entry whole.
func writeGuide(b *strings.Builder, entries []guideEntry, section, lead string) {
	wrap(b, lead, lead, "How each is called: an argument in [ ] may be left out, and one written "+
		"`name:` is given by its name, the others by their place. "+
		"`platen capabilities "+section+" NAME` says one whole: what it does, and what each argument takes.")
	for _, e := range entries {
		wrap(b, lead, lead+"    ", e.call())
	}
}

// writeEntry is one entry whole: its call, what it does, and each
// argument with what it takes and what stands when it is left out.
func writeEntry(b *strings.Builder, e guideEntry) {
	b.WriteString(e.call() + "\n")
	wrap(b, "  ", "  ", *e.Does)
	if len(*e.Arguments) == 0 {
		return
	}
	for _, a := range *e.Arguments {
		how := "by place"
		name := a.Name
		if a.Named {
			how, name = "by name", name+":"
		}
		if a.Default == nil {
			how += ", must be given"
		}
		fmt.Fprintf(b, "\n  %s (%s)\n", name, how)
		wrap(b, "    takes    ", "             ", a.Takes)
		if a.Default != nil {
			wrap(b, "    default  ", "             ", *a.Default)
		}
	}
}

// wrap writes a text on lines no wider than width, broken at its spaces:
// the first after lead, the rest after hang. A word longer than a line
// has a line to itself.
func wrap(b *strings.Builder, lead, hang, text string) {
	wrapWithin(b, lead, hang, text, width)
}

// joined is the no-break space, which keeps two words on one line.
const joined = "\u00a0"

// wrapWithin is wrap to lines of at most a given width. A word is what
// stands between two spaces, so text joined by a no-break space stays on
// one line; it is written as a space.
func wrapWithin(b *strings.Builder, lead, hang, text string, most int) {
	line, has := lead, false
	for _, word := range strings.Split(strings.Join(strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == '\n' || r == '\t' }), " "), " ") {
		if word == "" {
			continue
		}
		word = strings.ReplaceAll(word, joined, " ")
		if has && utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) > most {
			b.WriteString(line + "\n")
			line, has = hang, false
		}
		if has {
			line += " "
		}
		line += word
		has = true
	}
	if has {
		b.WriteString(line + "\n")
	}
}

// tooWide is whether a table has a row past the width a line is let run,
// with room for the two spaces a table inside a section is put further
// in.
func tooWide(table [][]string) bool {
	var b strings.Builder
	writeColumns(&b, table)
	for line := range strings.Lines(b.String()) {
		if utf8.RuneCountInString(strings.TrimRight(line, "\n")) > width-2 {
			return true
		}
	}
	return false
}

// writeEntries is a list of objects that is too wide for a table: each
// under its first value, with its other fields after it, wrapped, a
// semicolon between them. A field with nothing in it is left out, and a
// list is written whole where it fits a line, which a table has no room
// for past a few items.
func writeEntries(b *strings.Builder, raw json.RawMessage) error {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return err
	}
	// Two columns short of the width, for a list inside a section, which
	// is put that much further in.
	const lead, most = "    ", width - 2
	for _, item := range items {
		fields, err := objectFields(item)
		if err != nil {
			return err
		}
		var parts []string
		for i, f := range fields {
			text, err := inline(f.value)
			if err != nil {
				return err
			}
			if utf8.RuneCountInString(f.name)+1+utf8.RuneCountInString(text) >= most-len(lead) {
				// A list past a line is its count, as in a table.
				if text, err = cell(f.value); err != nil {
					return err
				}
			}
			switch {
			case i == 0:
				b.WriteString("  " + text + "\n")
			case text != "":
				part := f.name + " " + text
				// A field stays on one line where it fits one.
				if utf8.RuneCountInString(part) < most-len(lead) {
					part = strings.ReplaceAll(part, " ", joined)
				}
				parts = append(parts, part)
			}
		}
		wrapWithin(b, lead, lead, strings.Join(parts, "; "), most)
	}
	return nil
}
