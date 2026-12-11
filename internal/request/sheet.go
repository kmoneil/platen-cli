package request

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// isSheet is whether a file's name says it holds rows: a CSV or a TSV.
func isSheet(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".csv", ".tsv":
		return true
	}
	return false
}

// plainNumber is a cell that is a number as JSON writes one and a person
// types one: digits, with a sign or a fraction. Not 007 or +44, which are
// codes, and not 1e5 or 1,200, which a sheet may mean either way.
var plainNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?$`)

// sheetRows reads a CSV or TSV file as a JSON list of rows: the first
// line is the header, and each row after it an object of the header's
// names, in their order.
//
// A column is numbers when every cell in it that is not empty reads as a
// number, plain or with the sheet's marks between thousands (marksOf), and
// then an empty cell is null; any other column is text, every cell as it
// was written. So a column is of one kind, which is what
// a template's comparisons and `sort` need: they refuse, or misorder,
// numbers written as text. A .tsv is split at tabs. A .csv is split at
// commas, or at semicolons when its header has those and no comma, as a
// spreadsheet writes one where the comma is the decimal mark.
func sheetRows(data []byte, shown string) (json.RawMessage, error) {
	if err := notUTF8(data, shown, "The sheet is not UTF-8"); err != nil {
		return nil, err
	}
	bad := func(detail string, line, col int) error {
		e := &Error{
			Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "The sheet cannot be read as rows",
			Detail: detail, Hint: nothingSent, File: shown,
		}
		if line > 0 {
			e.Line, e.Column = &line, &col
		}
		return e
	}
	data = bytes.TrimPrefix(data, bom)
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.Comma = separator(data, shown)
	// Each record with the line it starts on, for a row that is too long.
	var records [][]string
	var lines []int
	var err error
	for {
		var record []string
		if record, err = r.Read(); err != nil {
			break
		}
		line, _ := r.FieldPos(0)
		records, lines = append(records, record), append(lines, line)
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	var perr *csv.ParseError
	if errors.As(err, &perr) {
		return nil, bad(fmt.Sprintf("%s, line %d, column %d: %s", shown, perr.Line, perr.Column, perr.Err), perr.Line, perr.Column)
	}
	if err != nil {
		return nil, bad(shown+": "+err.Error(), 0, 0)
	}
	if len(records) == 0 {
		return nil, bad(shown+" is empty: its first line is the header, the name of each column", 0, 0)
	}
	header, err := sheetHeader(records[0], shown)
	if err != nil {
		return nil, bad(err.Error(), 1, 1)
	}
	rows := records[1:]
	for n, row := range rows {
		if len(row) > len(header) {
			line := lines[n+1]
			return nil, bad(fmt.Sprintf("%s, line %d: the row has %d cells and the header names %d columns", shown, line, len(row), len(header)), line, 1)
		}
	}
	m := marksOf(rows, r.Comma)
	return writeRows(header, rows, numberColumns(len(header), rows, m), m), nil
}

// sheetHeader is a sheet's first line as the names of its columns, each
// without the space around it: none empty, and no two the same.
func sheetHeader(first []string, shown string) ([]string, error) {
	seen := map[string]int{}
	header := make([]string, len(first))
	for i, name := range first {
		header[i] = strings.TrimSpace(name)
		if header[i] == "" {
			return nil, fmt.Errorf("%s: column %d has no name in the header, the first line", shown, i+1)
		}
		if at, twice := seen[header[i]]; twice {
			return nil, fmt.Errorf("%s: columns %d and %d are both named %q in the header", shown, at, i+1, header[i])
		}
		seen[header[i]] = i + 1
	}
	return header, nil
}

// How a sheet writes its numbers past the plain ones.
type marks int

const (
	// plainMarks: only a plain number is one.
	plainMarks marks = iota
	// commaGroups: commas between thousands, a point before the
	// fraction, as 1,200.50.
	commaGroups
	// commaDecimal: a comma before the fraction, points between
	// thousands, as 1.200,50.
	commaDecimal
)

var (
	// 1,200 and 12,000.50: thousands grouped by commas.
	groupedByComma = regexp.MustCompile(`^-?[1-9][0-9]{0,2}(,[0-9]{3})+(\.[0-9]+)?$`)
	// 1.200 and 12.000,50: thousands grouped by points.
	groupedByPoint = regexp.MustCompile(`^-?[1-9][0-9]{0,2}(\.[0-9]{3})+(,[0-9]+)?$`)
	// 1,5 and 0,25: a comma before the fraction.
	commaFraction = regexp.MustCompile(`^-?(0|[1-9][0-9]*),[0-9]+$`)
	// What only commas between thousands explain: 1,234.5 and 1,234,567.
	onlyGroups = regexp.MustCompile(`^-?[1-9][0-9]{0,2}((,[0-9]{3})+\.[0-9]+|(,[0-9]{3}){2,})$`)
	// What only a decimal comma explains: 1.234,5.
	onlyDecimal = regexp.MustCompile(`^-?[1-9][0-9]{0,2}(\.[0-9]{3})+,[0-9]+$`)
)

// marksOf is how a sheet writes its numbers. One split at commas has its
// commas between thousands: a cell with one is in quotes, as an accounts
// export writes "1,200.00". One split at semicolons or tabs may mean a
// comma either way, so it is read from the cells: a decimal comma when a
// cell shows one that nothing else explains (1,5 or 1.234,5) and none
// shows commas between thousands (1,234.5), those when it is the other
// way about, and neither, so text, when the sheet does not say: 1,200
// alone is 1200 or 1.2.
func marksOf(rows [][]string, comma rune) marks {
	if comma == ',' {
		return commaGroups
	}
	groups, decimal := false, false
	for _, row := range rows {
		for _, cell := range row {
			switch {
			case onlyGroups.MatchString(cell):
				groups = true
			case onlyDecimal.MatchString(cell), commaFraction.MatchString(cell) && !groupedByComma.MatchString(cell):
				decimal = true
			}
		}
	}
	switch {
	case groups && !decimal:
		return commaGroups
	case decimal && !groups:
		return commaDecimal
	}
	return plainMarks
}

// number is a cell as JSON writes the number it is, and whether it is
// one, in a sheet that marks its numbers so.
func number(cell string, m marks) (string, bool) {
	switch {
	case m == commaDecimal && groupedByPoint.MatchString(cell):
		return strings.Replace(strings.ReplaceAll(cell, ".", ""), ",", ".", 1), true
	case plainNumber.MatchString(cell):
		return cell, true
	case m == commaGroups && groupedByComma.MatchString(cell):
		return strings.ReplaceAll(cell, ",", ""), true
	case m == commaDecimal && commaFraction.MatchString(cell):
		return strings.Replace(cell, ",", ".", 1), true
	}
	return "", false
}

// numberColumns is which columns are numbers: those with a cell that is
// not empty, and none that is not a number.
func numberColumns(columns int, rows [][]string, m marks) []bool {
	numbers := make([]bool, columns)
	for c := range numbers {
		filled := false
		numbers[c] = true
		for _, row := range rows {
			if c >= len(row) || row[c] == "" {
				continue
			}
			filled = true
			if _, is := number(row[c], m); !is {
				numbers[c] = false
				break
			}
		}
		numbers[c] = numbers[c] && filled
	}
	return numbers
}

// writeRows is the rows as a JSON list of objects.
func writeRows(header []string, rows [][]string, numbers []bool, m marks) json.RawMessage {
	var out bytes.Buffer
	out.WriteByte('[')
	for n, row := range rows {
		if n > 0 {
			out.WriteByte(',')
		}
		out.WriteByte('{')
		for c, name := range header {
			if c > 0 {
				out.WriteByte(',')
			}
			out.Write(quote(name))
			out.WriteByte(':')
			cell := ""
			if c < len(row) {
				cell = row[c]
			}
			switch {
			case !numbers[c]:
				out.Write(quote(cell))
			case cell == "":
				out.WriteString("null")
			default:
				written, _ := number(cell, m)
				out.WriteString(written)
			}
		}
		out.WriteByte('}')
	}
	out.WriteByte(']')
	return out.Bytes()
}

// separator is what splits a sheet's cells.
func separator(data []byte, shown string) rune {
	if strings.EqualFold(filepath.Ext(shown), ".tsv") {
		return '\t'
	}
	first, _, _ := bytes.Cut(data, []byte("\n"))
	if bytes.ContainsRune(first, ';') && !bytes.ContainsRune(first, ',') {
		return ';'
	}
	return ','
}

// namedData puts a file under a name in the data: NAME=FILE, as --data
// was given. A sheet is its rows, and any other file is JSON, whatever
// value it holds. The name is a path as --set takes one, so a file can go
// inside an object the data has.
func (b *builder) namedData(spec string) error {
	name, file, _ := strings.Cut(spec, "=")
	segs, ok := pathSegments(name)
	if !ok || file == "" {
		return usage("--data " + spec + ": it takes FILE, the data whole, or NAME=FILE, a file under a name in it, as sales=q4.csv")
	}
	data, shown, err := b.read(file, "--data")
	if err != nil {
		return err
	}
	var value json.RawMessage
	if isSheet(file) {
		if value, err = sheetRows(data, shown); err != nil {
			return err
		}
	} else {
		if err := notUTF8(data, shown, "The data is not UTF-8"); err != nil {
			return err
		}
		value = bytes.TrimSpace(bytes.TrimPrefix(data, bom))
		if !json.Valid(value) {
			// object says where JSON that does not parse stops.
			if _, err := object(data, shown, "The data"); err != nil {
				return err
			}
		}
	}
	raw, has := b.body.fields["data"]
	if !has {
		raw = json.RawMessage("{}")
	}
	if kindOf(raw) != "an object" || !json.Valid(raw) {
		return usage("--data " + spec + " goes into the data, and the request's `data` is not a JSON object")
	}
	e := &edit{op: EditSet, spec: spec, segs: segs, value: value}
	if raw, err = e.at(raw, 0); err != nil {
		return err
	}
	b.body.fields["data"] = raw
	return nil
}
