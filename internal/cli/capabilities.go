package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/near"
	"github.com/kmoneil/platen-cli/internal/report"
)

var capabilitiesCommand = Command{
	Name:    "capabilities",
	Summary: "say what the server draws, a section at a time",
	Args:    "[SECTION[.FIELD]...] | SECTION NAME...",
	Help: "Prints what the server says it can do. It is the server's own answer,\n" +
		"made when the server was built, so it is current where a list in a guide\n" +
		"would have aged.\n" +
		"\n" +
		"    platen capabilities             the sections, a line each\n" +
		"    platen capabilities fonts       one section\n" +
		"    platen capabilities template    the tags, filters, locales and codes\n" +
		"    platen capabilities template money date\n" +
		"                                    a filter whole: what it does, and what\n" +
		"                                    each argument takes\n" +
		"    platen capabilities template.charts\n" +
		"                                    one field of a section, as the\n" +
		"                                    server's words name one\n" +
		"    platen capabilities css --open  the CSS that no test holds yet\n" +
		"    platen capabilities plans       each plan's limits\n" +
		"    platen capabilities --find bleed\n" +
		"                                    every name and text that holds a word,\n" +
		"                                    with where it is; or that none does\n" +
		"    platen capabilities css --find break\n" +
		"                                    the same, in one section\n" +
		"\n" +
		"The sections are the answer's own fields, so one the server adds shows\n" +
		"here with no new platen. With --json the report's `capabilities` is the\n" +
		"whole answer as it came, whatever section was named.\n" +
		"\n" +
		"The server says how long the answer may be kept (an hour), and it is kept\n" +
		"that long in the user's cache directory, so asking again costs nothing.\n" +
		"--fresh asks the server even so.",
	Bind: func(fs *flag.FlagSet) Run {
		fresh := fs.Bool("fresh", false, "ask the server, even when a copy it said may be kept is still current")
		open := fs.Bool("open", false, "with the section css, list each thing no test holds yet")
		var find optString
		fs.Var(&find, "find", "list every name and text in the capabilities that holds this `word`, each with where it is; in the sections named, or in all")
		net := bindNet(fs)
		return func(ctx context.Context, inv *Invocation) report.Report {
			if find.v != nil {
				if why := findUsage(*find.v, inv.Args, *open); why != "" {
					return inv.usagef("%s", why)
				}
			}
			if *open && !slices.Equal(inv.Args, []string{"css"}) {
				return inv.usagef("--open goes with the section css: `platen capabilities css --open`")
			}
			c, rep := net.client(inv)
			if rep != nil {
				return *rep
			}
			raw, err := capabilitiesOf(ctx, inv, c, *fresh)
			if err != nil {
				return failure(err, c.BaseURL)
			}
			sections, err := objectFields(raw)
			if err != nil {
				return unreadableCapabilities(err, c.BaseURL)
			}
			if find.v != nil {
				if unknown := findWithin(sections, inv.Args); unknown != "" {
					return inv.usagef("--find %s %s: the server's capabilities have no section `%s`; `platen capabilities` lists them", *find.v, unknown, unknown)
				}
				return report.Report{Capabilities: raw, Text: findText(sections, strings.TrimSpace(*find.v), inv.Args)}
			}
			text, bad, err := capabilitiesText(inv, sections, *open)
			switch {
			case bad != nil:
				return *bad
			case err != nil:
				return unreadableCapabilities(err, c.BaseURL)
			}
			return report.Report{Capabilities: raw, Text: text}
		}
	},
}

func unreadableCapabilities(err error, base string) report.Report {
	return failure(&api.TransportError{Status: 200, Detail: "the server's capabilities could not be read: " + err.Error()}, base)
}

// answerCapabilities is GET /v1/capabilities.
var answerCapabilities = answer{dir: "capabilities"}

// capabilitiesOf is the server's capabilities: the copy kept while the
// server said it may be, unless fresh, and otherwise its answer, then
// kept.
func capabilitiesOf(ctx context.Context, inv *Invocation, c *api.Client, fresh bool) (json.RawMessage, error) {
	if !fresh {
		if raw := inv.kept(c.BaseURL, answerCapabilities); raw != nil {
			return raw, nil
		}
	}
	raw, age, err := c.Get(ctx, "/v1/capabilities")
	if err != nil {
		return nil, err
	}
	inv.keep(c.BaseURL, answerCapabilities, raw, age)
	return raw, nil
}

// keyHeld is what a document is held to under a key no count holds: the
// paid plan's pages and body size, as the server's capabilities give
// them, since an operator's key is drawn under that plan's numbers
// (platen t213; before it, the plan without an account's), and the
// design's rule 8 has the server's word for a limit, never a copy here. They come from the
// kept copy, or are asked for and kept as long as the server says (an
// hour), with no wait sat through: the line is not worth one. nil when
// they cannot be had, and the line says it in words.
func keyHeld(ctx context.Context, inv *Invocation, c *api.Client) *report.DocumentLimits {
	quiet := *c
	quiet.Retries, quiet.OnWait = 0, nil
	raw, err := capabilitiesOf(ctx, inv, &quiet, false)
	if err != nil {
		return nil
	}
	var caps struct {
		Plans map[string]struct {
			Limits struct {
				Pages     int   `json:"pages"`
				BodyBytes int64 `json:"body_bytes"`
			} `json:"limits"`
		} `json:"plans"`
	}
	if json.Unmarshal(raw, &caps) != nil {
		return nil
	}
	l := caps.Plans["paid"].Limits
	if l.Pages <= 0 || l.BodyBytes <= 0 {
		return nil
	}
	return &report.DocumentLimits{Pages: l.Pages, BodyBytes: l.BodyBytes}
}

// capabilitiesText is what stdout carries: the sections a line each when
// none is named, and otherwise each named one, laid out from its shape.
// bad is the usage error of a name that is no section.
func capabilitiesText(inv *Invocation, sections []field, open bool) (text string, bad *report.Report, err error) {
	if len(inv.Args) == 0 {
		var rows [][]string
		for _, s := range sections {
			rows = append(rows, []string{s.name, summary(s.value)})
		}
		var b strings.Builder
		writeColumns(&b, rows)
		return b.String(), nil, nil
	}
	var names []string
	for _, s := range sections {
		names = append(names, s.name)
	}
	if text, bad, ok := entriesText(inv, sections, names); ok {
		return text, bad, nil
	}
	var b strings.Builder
	for i, name := range inv.Args {
		value, stopped, had := fieldAt(sections, name)
		entry, isEntry := entryAt(sections, name)
		if value == nil && !isEntry {
			rep := noField(inv, name, stopped, had)
			return "", &rep, nil
		}
		if len(inv.Args) > 1 {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(name + "\n")
		}
		var body string
		switch {
		case value == nil:
			var e strings.Builder
			writeEntry(&e, entry)
			body = e.String()
		case open:
			body, err = openText(value)
		default:
			body, err = fieldText(name, value)
		}
		if err != nil {
			return "", nil, fmt.Errorf("%s: %w", name, err)
		}
		b.WriteString(body)
	}
	return b.String(), nil, nil
}

// fieldAt is the value a name gives: a section, or a path into one with a
// dot before each field, as the server's own words point at one
// (`template.charts`, in the filter guide's row for chart). When it is not
// there, value is nil, stopped is the path up to where it stopped ("" for
// no such section) and had is the names there were to choose from there.
func fieldAt(sections []field, path string) (value json.RawMessage, stopped string, had []string) {
	fields := sections
	for i, name := range strings.Split(path, ".") {
		at := slices.IndexFunc(fields, func(f field) bool { return f.name == name })
		if at < 0 {
			for _, f := range fields {
				had = append(had, f.name)
			}
			return nil, strings.Join(strings.Split(path, ".")[:i], "."), had
		}
		value = fields[at].value
		if fields, _ = objectFields(value); fields == nil {
			fields = []field{}
		}
	}
	return value, "", nil
}

// entryAt is the entry of a section's guides that SECTION.NAME names, as
// `platen capabilities SECTION NAME` takes it: `template.chart` is the
// filter, where `template.charts` is a field.
func entryAt(sections []field, path string) (guideEntry, bool) {
	section, name, ok := strings.Cut(path, ".")
	at := slices.IndexFunc(sections, func(s field) bool { return s.name == section })
	if !ok || at < 0 {
		return guideEntry{}, false
	}
	for _, e := range guidesIn(sections[at].value) {
		if e.Name == name {
			return e, true
		}
	}
	return guideEntry{}, false
}

// noField is the usage error of a name fieldAt did not find.
func noField(inv *Invocation, path, stopped string, had []string) report.Report {
	if stopped == "" {
		name, _, _ := strings.Cut(path, ".")
		rep := inv.usagef("the server's capabilities have no section `%s`%s", name, near.DidYouMean(near.Nearest(name, had)))
		rep.Error.Hint = "the sections are " + strings.Join(had, ", ")
		return rep
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(path, stopped+"."), ".")
	if len(had) == 0 {
		return inv.usagef("`%s` has no fields, so none is called `%s`: `platen capabilities %s` says what it is", stopped, name, stopped)
	}
	rep := inv.usagef("`%s` has no field `%s`%s", stopped, name, near.DidYouMean(near.Nearest(name, had)))
	rep.Error.Hint = "its fields are " + strings.Join(had, ", ")
	return rep
}

// fieldText is a section or a field of one laid out: a guide as its
// calls, and anything else as sectionText lays a section out. path is
// where it is, whose section is the one a guide's entries are asked of.
func fieldText(path string, raw json.RawMessage) (string, error) {
	section, _, _ := strings.Cut(path, ".")
	if entries, ok := guideOf(raw); ok {
		var b strings.Builder
		writeGuide(&b, entries, section, "  ")
		return b.String(), nil
	}
	return sectionText(section, raw)
}

// width is how wide a wrapped list is let run.
const width = 78

// longList is the most items a list has and is still written out inside
// a table or a summary; a longer one is its count.
const longList = 8

// summary is a section in a few words, for the list of them.
func summary(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	switch {
	case len(raw) == 0:
		return ""
	case raw[0] == '[':
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return ""
		}
		if len(items) > 0 && bytes.TrimSpace(items[0])[0] == '{' {
			fields, _ := objectFields(items[0])
			return fmt.Sprintf("%d, each with %s", len(items), fieldNames(fields))
		}
		text, _ := inline(raw)
		return clip(fmt.Sprintf("%d: %s", len(items), text))
	case raw[0] == '{':
		fields, _ := objectFields(raw)
		return clip(fieldNames(fields))
	default:
		text, _ := inline(raw)
		return clip(text)
	}
}

func fieldNames(fields []field) string {
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = f.name
	}
	return strings.Join(names, ", ")
}

// clip is a text cut to a line's worth, at a character.
func clip(s string) string {
	const most = 60
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	r := []rune(s)
	return strings.TrimRight(string(r[:most-3]), " ,") + "..."
}

// valueText is a value laid out from its shape: a list of words wrapped
// on lines, a list of sentences one to a line, a list of objects as a
// table, an object of objects as a table with a column for each, and any
// other object field by field, an object or a table in it further in.
func valueText(raw json.RawMessage) (string, error) {
	return valueTextWithin(raw, width)
}

// valueTextWithin is valueText on lines of at most most columns: an
// object inside another has two fewer, since it is put that much further
// in.
func valueTextWithin(raw json.RawMessage, most int) (string, error) {
	raw = bytes.TrimSpace(raw)
	var b strings.Builder
	switch {
	case isTable(raw):
		table, err := tableOf(raw)
		if err != nil {
			return "", err
		}
		if raw[0] == '[' && tooWide(table) {
			if err := writeEntries(&b, raw); err != nil {
				return "", err
			}
			break
		}
		writeColumns(&b, table)
	case len(raw) > 0 && raw[0] == '[':
		if err := writeList(&b, raw, "  ", most); err != nil {
			return "", err
		}
	case len(raw) > 0 && raw[0] == '{':
		fields, err := objectFields(raw)
		if err != nil {
			return "", err
		}
		if err := writeFields(&b, fields, most); err != nil {
			return "", err
		}
	default:
		text, err := inline(raw)
		if err != nil {
			return "", err
		}
		b.WriteString("  " + text + "\n")
	}
	return b.String(), nil
}

// writeFields is an object's fields: the short ones a line each, in
// columns, then each list and each table under its name, on lines of at
// most most columns.
func writeFields(b *strings.Builder, fields []field, most int) error {
	var rows [][]string
	var tail strings.Builder
	for _, f := range fields {
		v := bytes.TrimSpace(f.value)
		switch {
		case isTable(v) || (len(v) > 0 && v[0] == '{' && holdsLists(v)):
			text, err := valueTextWithin(v, most-2)
			if err != nil {
				return fmt.Errorf("%s: %w", f.name, err)
			}
			tail.WriteString("\n  " + f.name + "\n" + indent(text))
		case len(v) > 0 && v[0] == '[':
			var items []json.RawMessage
			if err := json.Unmarshal(v, &items); err != nil {
				return fmt.Errorf("%s: %w", f.name, err)
			}
			fmt.Fprintf(&tail, "\n  %s (%d)\n", f.name, len(items))
			if err := writeList(&tail, v, "    ", most); err != nil {
				return fmt.Errorf("%s: %w", f.name, err)
			}
		default:
			text, err := inline(v)
			if err != nil {
				return fmt.Errorf("%s: %w", f.name, err)
			}
			rows = append(rows, []string{f.name, text})
		}
	}
	// Two columns, the second wrapped under itself where it is long.
	named := 0
	for _, r := range rows {
		named = max(named, len(r[0]))
	}
	for _, r := range rows {
		wrapWithin(b, fmt.Sprintf("  %-*s  ", named, r[0]), strings.Repeat(" ", named+4), r[1], most)
	}
	b.WriteString(tail.String())
	return nil
}

// holdsLists is whether an object has a list or an object in it, so that
// it reads better as a section of its own than on one line.
func holdsLists(raw json.RawMessage) bool {
	fields, err := objectFields(raw)
	if err != nil {
		return false
	}
	for _, f := range fields {
		if v := bytes.TrimSpace(f.value); len(v) > 0 && (v[0] == '[' || v[0] == '{') {
			return true
		}
	}
	return false
}

// indent puts a text two spaces further in.
func indent(text string) string {
	var b strings.Builder
	for line := range strings.Lines(text) {
		if line != "\n" {
			line = "  " + line
		}
		b.WriteString(line)
	}
	return b.String()
}

// writeList is a list of plain values: words wrapped on lines with commas
// between, or, when any has a space in it, one to a line, of at most most
// columns.
func writeList(b *strings.Builder, raw json.RawMessage, lead string, most int) error {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return err
	}
	texts := make([]string, len(items))
	sentences := false
	for i, item := range items {
		text, err := inline(item)
		if err != nil {
			return err
		}
		texts[i] = text
		sentences = sentences || strings.Contains(text, " ")
	}
	if sentences {
		for _, t := range texts {
			wrapWithin(b, lead+"- ", lead+"  ", t, most)
		}
		return nil
	}
	line := lead
	for i, t := range texts {
		if i < len(texts)-1 {
			t += ","
		}
		if line != lead && utf8.RuneCountInString(line)+1+utf8.RuneCountInString(t) > most {
			b.WriteString(line + "\n")
			line = lead
		}
		if line != lead {
			line += " "
		}
		line += t
	}
	if line != lead {
		b.WriteString(line + "\n")
	}
	return nil
}

// openText is what a section's lists called `open` hold, each under the
// name of the thing it is in: for css, what no test holds yet, by kind.
func openText(raw json.RawMessage) (string, error) {
	fields, err := objectFields(raw)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	found := false
	for _, f := range fields {
		var items []json.RawMessage
		if v := bytes.TrimSpace(f.value); len(v) == 0 || v[0] != '[' || json.Unmarshal(v, &items) != nil {
			continue
		}
		for _, item := range items {
			had, err := writeOpen(&b, item)
			if err != nil {
				return "", err
			}
			found = found || had
		}
	}
	if !found {
		return "", errors.New("it has no list called open")
	}
	return b.String(), nil
}

// writeOpen writes one thing's `open` list under its name, which is its
// first field. had is whether it has one.
func writeOpen(b *strings.Builder, item json.RawMessage) (had bool, err error) {
	in, err := objectFields(item)
	if err != nil {
		return false, nil
	}
	at := slices.IndexFunc(in, func(x field) bool { return x.name == "open" })
	if at < 0 {
		return false, nil
	}
	var open []json.RawMessage
	if err := json.Unmarshal(in[at].value, &open); err != nil {
		return false, err
	}
	name, err := inline(in[0].value)
	if err != nil {
		return false, err
	}
	if len(open) == 0 {
		fmt.Fprintf(b, "  %s: none\n", name)
		return true, nil
	}
	fmt.Fprintf(b, "  %s (%d)\n", name, len(open))
	return true, writeList(b, in[at].value, "    ", width)
}

// isTable is whether a value prints as a table: an object whose values
// are all objects (the plans), or a list of objects, neither empty.
func isTable(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	var values []json.RawMessage
	switch {
	case len(raw) > 0 && raw[0] == '[':
		if json.Unmarshal(raw, &values) != nil {
			return false
		}
	default:
		fields, err := objectFields(raw)
		if err != nil {
			return false
		}
		for _, f := range fields {
			values = append(values, f.value)
		}
	}
	for _, v := range values {
		if v = bytes.TrimSpace(v); len(v) == 0 || v[0] != '{' {
			return false
		}
	}
	return len(values) > 0
}

// tableOf is a value that isTable as a table: a list's objects a row
// each, and an object's a column each (a row for each of their names),
// so that the plans are columns and their limits rows.
func tableOf(raw json.RawMessage) ([][]string, error) {
	if raw = bytes.TrimSpace(raw); raw[0] == '[' {
		return listTable(raw)
	}
	return columnsTable(raw)
}

// listTable is a list of objects, a row for each and a column for each
// name in them, in the order they first appear, under a row of the names.
func listTable(raw json.RawMessage) ([][]string, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	var names []string
	cells := make([]map[string]string, len(items))
	for i, item := range items {
		fields, err := objectFields(item)
		if err != nil {
			return nil, err
		}
		cells[i] = map[string]string{}
		for _, f := range fields {
			if !slices.Contains(names, f.name) {
				names = append(names, f.name)
			}
			if cells[i][f.name], err = cell(f.value); err != nil {
				return nil, err
			}
		}
	}
	table := [][]string{names}
	for _, c := range cells {
		row := make([]string, len(names))
		for j, n := range names {
			row[j] = c[n]
		}
		table = append(table, row)
	}
	return table, nil
}

// columnsTable is an object of objects, a column for each and a row for
// each name in them. An object inside one (a plan's limits) gives a row
// for each of its own names.
func columnsTable(raw json.RawMessage) ([][]string, error) {
	columns, err := objectFields(raw)
	if err != nil {
		return nil, err
	}
	header := []string{""}
	var names []string
	values := map[string][]string{}
	for _, c := range columns {
		header = append(header, c.name)
		leaves, err := leavesOf(c.value)
		if err != nil {
			return nil, err
		}
		for _, l := range leaves {
			if _, ok := values[l.name]; !ok {
				names = append(names, l.name)
			}
			text, err := cell(l.value)
			if err != nil {
				return nil, err
			}
			for len(values[l.name]) < len(header)-2 {
				values[l.name] = append(values[l.name], "")
			}
			values[l.name] = append(values[l.name], text)
		}
	}
	table := [][]string{header}
	for _, n := range names {
		for len(values[n]) < len(header)-1 {
			values[n] = append(values[n], "")
		}
		table = append(table, append([]string{n}, values[n]...))
	}
	return table, nil
}

// leavesOf is an object's fields, those of an object in it in its place.
func leavesOf(raw json.RawMessage) ([]field, error) {
	fields, err := objectFields(raw)
	if err != nil {
		return nil, err
	}
	var out []field
	for _, f := range fields {
		if v := bytes.TrimSpace(f.value); len(v) > 0 && v[0] == '{' {
			in, err := leavesOf(v)
			if err != nil {
				return nil, err
			}
			out = append(out, in...)
			continue
		}
		out = append(out, f)
	}
	return out, nil
}

// cell is a value in a table: on one line, and a long list as its count.
func cell(raw json.RawMessage) (string, error) {
	if v := bytes.TrimSpace(raw); len(v) > 0 && v[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(v, &items); err != nil {
			return "", err
		}
		if len(items) > longList {
			return strconv.Itoa(len(items)), nil
		}
	}
	return inline(raw)
}

// inline is a value on one line: a list joined with commas, an object
// as its names and values, null as "none".
func inline(raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	switch {
	case len(raw) == 0:
		return "", errors.New("no value")
	case string(raw) == "null":
		return "none", nil
	case raw[0] == '"':
		var s string
		err := json.Unmarshal(raw, &s)
		return s, err
	case raw[0] == '[':
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil {
			return "", err
		}
		parts := make([]string, len(list))
		for i, v := range list {
			text, err := inline(v)
			if err != nil {
				return "", err
			}
			parts[i] = text
		}
		return strings.Join(parts, ", "), nil
	case raw[0] == '{':
		fields, err := objectFields(raw)
		if err != nil {
			return "", err
		}
		parts := make([]string, len(fields))
		for i, f := range fields {
			text, err := inline(f.value)
			if err != nil {
				return "", err
			}
			parts[i] = f.name + " " + text
		}
		return strings.Join(parts, ", "), nil
	default:
		// A number or a boolean, as the server wrote it.
		return string(raw), nil
	}
}

// field is one name and value of a JSON object.
type field struct {
	name  string
	value json.RawMessage
}

// objectFields is a JSON object's fields in the order they were written,
// which a Go map would lose.
func objectFields(raw json.RawMessage) ([]field, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var fields []field
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, _ := t.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		fields = append(fields, field{name, value})
	}
	return fields, nil
}

// sectionText is a section laid out from its shape, with each guide
// among its fields as a list of calls after the rest.
func sectionText(name string, raw json.RawMessage) (string, error) {
	fields, err := objectFields(raw)
	if err != nil {
		return valueText(raw)
	}
	var rest []field
	var guides strings.Builder
	for _, f := range fields {
		entries, ok := guideOf(f.value)
		if !ok {
			rest = append(rest, f)
			continue
		}
		fmt.Fprintf(&guides, "\n  %s (%d)\n", f.name, len(entries))
		writeGuide(&guides, entries, name, "    ")
	}
	if guides.Len() == 0 {
		return valueText(raw)
	}
	var b strings.Builder
	if err := writeFields(&b, rest, width); err != nil {
		return "", err
	}
	b.WriteString(guides.String())
	return b.String(), nil
}

// entriesText is what `platen capabilities SECTION NAME...` prints: each
// named entry of the section's guides, whole. ok is whether the
// arguments ask for that: a section that has a guide, then names that
// are no sections. bad is the usage error of a name no guide has.
func entriesText(inv *Invocation, sections []field, names []string) (text string, bad *report.Report, ok bool) {
	if len(inv.Args) < 2 {
		return "", nil, false
	}
	section := inv.Args[0]
	at := slices.IndexFunc(sections, func(s field) bool { return s.name == section })
	if at < 0 {
		return "", nil, false
	}
	entries := guidesIn(sections[at].value)
	if len(entries) == 0 {
		return "", nil, false
	}
	for _, name := range inv.Args[1:] {
		if slices.Contains(names, name) {
			return "", nil, false
		}
	}
	has := make([]string, len(entries))
	for i, e := range entries {
		has[i] = e.Name
	}
	var b strings.Builder
	for i, name := range inv.Args[1:] {
		if i > 0 {
			b.WriteString("\n")
		}
		at := slices.Index(has, name)
		if at >= 0 {
			writeEntry(&b, entries[at])
			continue
		}
		// A field of the section is taken as SECTION.FIELD is, under its
		// name: `template charts` is what an agent tried for
		// `template.charts` (t107).
		if value, _, _ := fieldAt(sections, section+"."+name); value != nil {
			text, err := fieldText(section+"."+name, value)
			if err == nil {
				b.WriteString(name + "\n" + text)
				continue
			}
		}
		rep := inv.usagef("`%s` is nothing the section `%s` says how to call, and no section%s",
			name, section, near.DidYouMean(near.Nearest(name, append(slices.Clone(has), names...))))
		rep.Error.Hint = "`platen capabilities " + section + "` lists what it has, and `platen capabilities` the sections"
		return "", &rep, true
	}
	return b.String(), nil, true
}
