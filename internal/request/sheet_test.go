package request

import (
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// A sheet is the data's rows: the header's names are each row's keys, in
// their order, and a column is numbers or text, never both.
func TestASheetIsTheDatasRows(t *testing.T) {
	for name, c := range map[string]struct{ file, written, want string }{
		"a column of plain numbers is numbers, as they were written, and an empty cell null": {"s.csv",
			"month,revenue,units\nJan,1200.50,3\nFeb,-980,\n",
			`[{"month":"Jan","revenue":1200.50,"units":3},{"month":"Feb","revenue":-980,"units":null}]`},
		"a column with one cell that is no number is text, every cell": {"s.csv",
			"sku,zip,phone,n,big\n0042,01234,+44 20,1e5,\"1,20\"\n1200,90210,12,7,3\n",
			`[{"sku":"0042","zip":"01234","phone":"+44 20","n":"1e5","big":"1,20"},{"sku":"1200","zip":"90210","phone":"12","n":"7","big":"3"}]`},
		"commas between thousands, as an accounts export quotes them": {"s.csv",
			"a,b,c,d\n\"1,200.00\",\"-12,345,678\",\"0,123\",\"1,2000\"\n980.5,7,\"1,000\",\"1,000\"\n",
			`[{"a":1200.00,"b":-12345678,"c":"0,123","d":"1,2000"},{"a":980.5,"b":7,"c":"1,000","d":"1,000"}]`},
		"a semicolon sheet with a decimal comma that nothing else explains": {"s.csv",
			"name;price;big;n\nBolt;1,5;1.234,50;1.500\nNut;12,500;7;3\n",
			`[{"name":"Bolt","price":1.5,"big":1234.50,"n":1500},{"name":"Nut","price":12.500,"big":7,"n":3}]`},
		"a semicolon sheet with commas between thousands": {"s.csv",
			"name;price\nBolt;1,234.5\nNut;1,200\n", `[{"name":"Bolt","price":1234.5},{"name":"Nut","price":1200}]`},
		"a tab sheet that shows both, or neither, is not guessed": {"s.tsv",
			"a\tb\n1,200\t1,5\n3,400\t1,234.5\n", `[{"a":"1,200","b":"1,5"},{"a":"3,400","b":"1,234.5"}]`},
		"quotes, a comma and a line inside a cell, a short row, a blank line and a mark at the start": {"s.csv",
			"\xef\xbb\xbf name , note\r\n\"Ada \"\"the\"\" first\",\"one,\ntwo\"\r\n\r\nGrace\r\n",
			`[{"name":"Ada \"the\" first","note":"one,\ntwo"},{"name":"Grace","note":""}]`},
		"semicolons where the header has them and no comma": {"s.csv",
			"name;price\nBolt;1,200\n", `[{"name":"Bolt","price":"1,200"}]`},
		"a tsv is split at tabs": {"s.tsv",
			"name\tprice, each\nBolt\t1.5\n", `[{"name":"Bolt","price, each":1.5}]`},
		"a header alone is no rows, and a column of nothing is text": {"s.csv", "a,b\n", `[]`},
		"an empty column is text":                                    {"S.CSV", "a,b\n1,\n", `[{"a":1,"b":""}]`},
	} {
		root := tree(t, map[string]string{"a.html": "<p>", c.file: c.written})
		got := string(mustBuild(t, root, "", "a.html", Options{Data: c.file}).JSON())
		if want := `{"html":"<p>","data":{"rows":` + c.want + `}}`; got != want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
}

// NAME=FILE puts a sheet's rows, or whatever JSON a file holds, under a
// name in the data: over the data whole, a directory's, or none.
func TestDataByNameGoesIntoTheData(t *testing.T) {
	root := tree(t, map[string]string{
		"a.html": "<p>", "base.json": `{"company": {"name": "Acme"}, "sales": 1}`, "q4.csv": "m,v\nOct,1\n", "list.json": " [1, 2.0] \n",
		"t/template.html": "<p>", "t/data.json": `{"own": true}`,
	})
	for name, c := range map[string]struct {
		input string
		opt   Options
		want  string
	}{
		"over the data whole, replacing a field of the name": {"a.html", Options{Data: "base.json", DataNamed: []string{"sales=q4.csv", "tags=list.json"}},
			`{"company":{"name":"Acme"},"sales":[{"m":"Oct","v":1}],"tags":[1, 2.0]}`},
		"inside an object the data has": {"a.html", Options{Data: "base.json", DataNamed: []string{"company.sales=q4.csv"}},
			`{"company":{"name":"Acme","sales":[{"m":"Oct","v":1}]},"sales":1}`},
		"over a directory's own": {"t", Options{DataNamed: []string{"q4=q4.csv"}}, `{"own":true,"q4":[{"m":"Oct","v":1}]}`},
		"with no other data":     {"a.html", Options{DataNamed: []string{"a=list.json", "b=base.json"}}, `{"a":[1, 2.0],"b":{"company": {"name": "Acme"}, "sales": 1}}`},
		"before a --set":         {"a.html", Options{DataNamed: []string{"q=q4.csv"}, Edits: edits(EditSet, "q.0.v=9")}, `{"q":[{"m":"Oct","v":9}]}`},
	} {
		got := string(mustBuild(t, root, "", c.input, c.opt).JSON())
		// A body is sent with no space between its values.
		want := `{"html":"<p>","data":` + strings.NewReplacer(", ", ",", ": ", ":").Replace(c.want) + `}`
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
}

func TestASheetThatCannotBeRead(t *testing.T) {
	root := tree(t, map[string]string{
		"a.html": "<p>", "long.csv": "a,b\n1,2\n\n3,4,5\n", "twice.csv": "a, b ,a\n", "blank.csv": "a,,c\n", "empty.csv": "", "quote.csv": "a\n\"open\n",
		"bytes.csv": "a\n\xff\n", "bad.json": "{\"a\": }", "n.md": "Text\n",
	})
	for file, c := range map[string]struct {
		detail string
		line   int
	}{
		"long.csv":  {"long.csv, line 4: the row has 3 cells and the header names 2 columns", 4},
		"twice.csv": {`twice.csv: columns 1 and 3 are both named "a" in the header`, 1},
		"blank.csv": {"blank.csv: column 2 has no name in the header, the first line", 1},
		"empty.csv": {"empty.csv is empty: its first line is the header, the name of each column", 0},
		"quote.csv": {`quote.csv, line 2, column 7: extraneous or missing " in quoted-field`, 2},
	} {
		for _, opt := range []Options{{Data: file}, {DataNamed: []string{"x=" + file}}} {
			_, e := build(t, root, "", "a.html", opt)
			if e == nil || e.Exit != exitcode.MalformedInput || e.Code != report.CodeMalformedInput || e.Title != "The sheet cannot be read as rows" ||
				e.Detail != c.detail || e.File != file || (c.line == 0) != (e.Line == nil) || (e.Line != nil && *e.Line != c.line) {
				t.Errorf("%s:\n got %+v\nwant %q at line %d", file, e, c.detail, c.line)
			}
		}
	}
	if _, e := build(t, root, "", "a.html", Options{Data: "bytes.csv"}); e == nil || e.Code != report.CodeNotUTF8 || e.Title != "The sheet is not UTF-8" {
		t.Errorf("not UTF-8: %+v", e)
	}
	if _, e := build(t, root, "", "a.html", Options{DataNamed: []string{"x=bad.json"}}); e == nil || e.Code != report.CodeInvalidJSON || e.File != "bad.json" || e.Line == nil {
		t.Errorf("JSON that does not parse: %+v", e)
	}
	for spec, want := range map[string]string{
		"=long.csv": "--data =long.csv: it takes FILE, the data whole, or NAME=FILE, a file under a name in it, as sales=q4.csv",
		"x=":        "--data x=: it takes FILE, the data whole, or NAME=FILE, a file under a name in it, as sales=q4.csv",
	} {
		if _, e := build(t, root, "", "a.html", Options{DataNamed: []string{spec}}); e == nil || e.Exit != exitcode.Usage || e.Detail != want {
			t.Errorf("--data %s: %+v", spec, e)
		}
	}
	if _, e := build(t, root, "", "n.md", Options{DataNamed: []string{"x=long.csv"}}); e == nil || e.Exit != exitcode.Usage || !strings.HasPrefix(e.Detail, "--data fills a template") {
		t.Errorf("a Markdown file with data by name: %+v", e)
	}
}
