package request

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// shared is the fields a merge takes beside `documents`, each every
// document's unless the document gives its own (platen t202), in the
// order they are written. Not format, page, scale, draft, clip or einvoice: the
// server refuses those in a merge.
var shared = []string{"html", "css", "data", "locale", "time_zone", "files", "strict", "document", "pdfa", "pdfua", "forms", "password"}

// MergeJSON is the body of a merge of bodies, in order: each field that
// every one of them has, the same to the byte, written once beside
// `documents`, and each document the rest of its own. A field only some
// have stays with each that has it: one beside `documents` would be the
// others' too, and a document with no data would become a template. So
// one template over many rows of data sends the template once, and
// several documents that share nothing are sent as they were.
func MergeJSON(bodies []*Body) []byte {
	var once []string
	for _, key := range shared {
		if sameIn(bodies, key) {
			once = append(once, key)
		}
	}
	top := &Body{fields: map[string]json.RawMessage{}}
	for _, key := range once {
		top.fields[key] = bodies[0].fields[key]
	}
	var docs bytes.Buffer
	docs.WriteByte('[')
	for i, b := range bodies {
		if i > 0 {
			docs.WriteByte(',')
		}
		own := &Body{fields: make(map[string]json.RawMessage, len(b.fields))}
		for key, raw := range b.fields {
			own.fields[key] = raw
		}
		for _, key := range once {
			delete(own.fields, key)
		}
		docs.Write(own.JSON())
	}
	docs.WriteByte(']')
	out := top.JSON()
	out = out[:len(out)-1]
	if len(once) > 0 {
		out = append(out, ',')
	}
	out = append(out, `"documents":`...)
	out = append(out, docs.Bytes()...)
	return append(out, '}')
}

// sameIn is whether every body has the field key, and each the same.
func sameIn(bodies []*Body, key string) bool {
	if len(bodies) == 0 {
		return false
	}
	first, ok := bodies[0].fields[key]
	if !ok {
		return false
	}
	for _, b := range bodies[1:] {
		raw, ok := b.fields[key]
		if !ok || !bytes.Equal(raw, first) {
			return false
		}
	}
	return true
}

// WithData is a copy of the body with data in place of its own: one row
// of a merge's (Rows), whose template, style sheet and files are the
// body's and shared with it, not copied.
func (b *Body) WithData(data json.RawMessage, shown string) *Body {
	out := *b
	out.fields = make(map[string]json.RawMessage, len(b.fields))
	for key, raw := range b.fields {
		out.fields[key] = raw
	}
	out.fields["data"] = data
	out.Places.Data = shown
	return &out
}

// Rows reads a merge's rows, --rows FILE, - for stdin: a JSON array of
// objects, or a sheet (.csv, .tsv) read as --data reads one, each row an
// object of the header's names. Each row is one document's data, whole.
// shown is the name to print for the file.
func Rows(src Source, name string) (rows []json.RawMessage, shown string, err error) {
	return readRows(src, name, rowsUse{
		what:  "--rows",
		takes: "--rows takes a list of objects, one document's data each",
		none:  "a merge is of at least one document: a row each",
		each:  "each row is one document's data, a JSON object",
	})
}

// ChartRows reads a chart's rows (`platen chart FILE`), as Rows reads a
// merge's: each row an object whose keys x: and y: name.
func ChartRows(src Source, name string) (rows []json.RawMessage, shown string, err error) {
	return readRows(src, name, rowsUse{
		what:  "FILE",
		takes: "a chart takes a list of objects, a row each",
		none:  "a chart is drawn from at least one row",
		each:  "each row is a JSON object, whose keys --x and --y name",
	})
}

// rowsUse is what the rows are read for, in the words a refusal says it.
type rowsUse struct{ what, takes, none, each string }

func readRows(src Source, name string, use rowsUse) (rows []json.RawMessage, shown string, err error) {
	b := &builder{src: src}
	data, shown, err := b.read(name, use.what)
	if err != nil {
		return nil, "", err
	}
	bad := func(title, detail string) error {
		return &Error{Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: title, Detail: detail, Hint: nothingSent, File: shown}
	}
	list := json.RawMessage(nil)
	if isSheet(name) {
		if list, err = sheetRows(data, shown); err != nil {
			return nil, "", err
		}
	} else {
		if err := notUTF8(data, shown, "The rows are not UTF-8"); err != nil {
			return nil, "", err
		}
		list = bytes.TrimSpace(bytes.TrimPrefix(data, bom))
		if !json.Valid(list) {
			// object says where JSON that does not parse stops.
			if _, err := object(data, shown, "The rows"); err != nil {
				return nil, "", err
			}
		}
		if kindOf(list) != "a list" {
			return nil, "", bad("The rows are not a JSON array",
				fmt.Sprintf("%s holds %s, and %s: [{...}, {...}], or a sheet (.csv, .tsv)", shown, kindOf(list), use.takes))
		}
	}
	if err := json.Unmarshal(list, &rows); err != nil {
		return nil, "", bad("The rows cannot be read", shown+": "+err.Error())
	}
	if len(rows) == 0 {
		return nil, "", bad("There are no rows", shown+" has no rows, and "+use.none)
	}
	for i, row := range rows {
		if k := kindOf(row); k != "an object" {
			return nil, "", bad("A row is not a JSON object",
				fmt.Sprintf("%s: row %d is %s, and %s", shown, i+1, k, use.each))
		}
	}
	return rows, shown, nil
}

// RowData is the data of one row of a merge (Rows) as a body of input
// under opt would have it: the row in the place of the data whole, and
// then each --data NAME=FILE and each edit laid over it, as Build lays
// them over any other data. A file of opt's is read again for each row.
func RowData(src Source, row json.RawMessage, opt Options) (json.RawMessage, error) {
	b := &builder{src: src, body: &Body{fields: map[string]json.RawMessage{"data": row}}}
	for _, spec := range opt.DataNamed {
		if err := b.namedData(spec); err != nil {
			return nil, err
		}
	}
	if err := b.edits(opt.Edits); err != nil {
		return nil, err
	}
	return b.body.fields["data"], nil
}
