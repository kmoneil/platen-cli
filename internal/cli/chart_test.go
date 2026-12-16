package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/request"
)

const salesCSV = "month,revenue,cost,note\nJan,120,80,a\nFeb,150,95,b\n"

// chartSent is the request chart sends for a sheet, with no option but
// the file: bars of each number beside the first column, on a page of
// 640 by 360 pixels with no margin.
const chartSent = `{"html":"<!doctype html>\n<html lang=\"en\">\n<title>revenue, cost by month</title>\n<style>\n` +
	`  @page { size: 640px 360px; margin: 0 }\n` +
	`  body { margin: 0; font-family: \"Liberation Sans\", sans-serif }\n` +
	`  h1 { margin: 0; padding: 12px 16px 0; height: 28px; font-size: 18px; line-height: 28px; overflow: hidden }\n` +
	`  svg.chart { display: block }\n</style>\n` +
	`{{ rows | chart: \"bar\", x: \"month\", y: \"revenue, cost\", width: 640, height: 360 }}\n",` +
	`"data":{"rows":[{"month":"Jan","revenue":120,"cost":80,"note":"a"},{"month":"Feb","revenue":150,"cost":95,"note":"b"}]}}`

func TestChartDrawsASheetOnAPageItsSize(t *testing.T) {
	s := serveRecordings(t, "render_clean")
	dir := files(t, map[string]string{"sales.csv": salesCSV})
	r := in(s, dir).run(table, "chart", "sales.csv")
	if r.code != exitOK || r.stdout != "sales.pdf\n" || r.stderr != left {
		t.Fatalf("%+v", r)
	}
	if len(s.sent) != 1 || s.sent[0].path != "/v1/render" || !sameJSON(t, s.sent[0].body, chartSent) {
		t.Errorf("sent %+v\nwant %s", s.sent, chartSent)
	}
	if _, err := os.Stat(filepath.Join(dir, "sales.pdf")); err != nil {
		t.Error(err)
	}

	// A PNG at a scale, a title over the chart that is never run as
	// template, the page taller by it, and quotes kept in single ones.
	s = serveRecordings(t, "render_png")
	r = in(s, dir).run(table, "chart", "sales.csv", "--type", "line", "--x", "month", "--y", "cost",
		"--title", `Cost {{ x }} & "all"`, "--alt", `the "cost"`, "--locale", "de-CH", "-o", "c.png", "--scale", "2")
	if r.code != exitOK || r.stdout != "c.png\n" {
		t.Fatalf("%+v", r)
	}
	var sent struct {
		HTML   string
		Locale string
		Format string
		Scale  float64
	}
	if err := json.Unmarshal([]byte(s.sent[0].body), &sent); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<html lang="de-CH">`,
		`@page { size: 640px 400px; margin: 0 }`,
		"<h1>Cost &#123;&#123; x &#125;&#125; &amp; &#34;all&#34;</h1>",
		`{{ rows | chart: "line", x: "month", y: "cost", width: 640, height: 360, alt: 'the "cost"' }}`,
	} {
		if !strings.Contains(sent.HTML, want) {
			t.Errorf("the page has no %s:\n%s", want, sent.HTML)
		}
	}
	if sent.Locale != "de-CH" || sent.Format != "png" || sent.Scale != 2 {
		t.Errorf("sent %+v", sent)
	}
}

// -d writes the page and the rows as a template directory, asks nothing,
// and it is one that renders.
func TestChartKeepsATemplateDirectory(t *testing.T) {
	s := serveRecordings(t)
	dir := files(t, map[string]string{"sales.csv": salesCSV})
	r := in(s, dir).run(table, "chart", "sales.csv", "--y", "revenue", "-d", "kept")
	if r.code != exitOK || r.stdout != "kept\n" || len(s.sent) != 0 {
		t.Fatalf("%+v, sent %d", r, len(s.sent))
	}
	if got := listing(t, filepath.Join(dir, "kept")); got != "data.json template.html" {
		t.Errorf("wrote %s", got)
	}
	page, _ := os.ReadFile(filepath.Join(dir, "kept", "template.html"))
	if !strings.Contains(string(page), `y: "revenue", width: 640`) {
		t.Errorf("template.html:\n%s", page)
	}

	s = serveRecordings(t, "render_clean")
	r = in(s, dir).run(table, "render", "kept")
	if r.code != exitOK || len(s.sent) != 1 || !strings.Contains(s.sent[0].body, `"rows":[{"month":"Jan"`) {
		t.Errorf("rendering it: %+v, sent %+v", r, s.sent)
	}
}

func TestChartRefusesWhatItCannotDraw(t *testing.T) {
	dir := files(t, map[string]string{
		"sales.csv": salesCSV,
		"words.csv": "name,city\nAda,Paris\n",
		"one.json":  `{"a": 1}`,
		"none.json": `[]`,
	})
	for _, c := range []struct {
		argv []string
		says string
	}{
		{nil, "platen chart: needs FILE, the rows to draw"},
		{[]string{"a.csv", "b.csv"}, "platen chart: takes one FILE, and was given 2"},
		{[]string{"sales.csv", "--type", "donut"}, "platen chart: --type donut is not a kind drawn from rows: give bar, line, area, pie, scatter"},
		{[]string{"sales.csv", "--x", "day"}, "platen chart: --x day is not a key of the rows of sales.csv, whose keys are month, revenue, cost, note"},
		{[]string{"sales.csv", "--y", "revenue, profit"}, "platen chart: --y profit is not a key of the rows of sales.csv"},
		{[]string{"words.csv"}, "platen chart: the first row of words.csv has no number beside name to draw: name the values with --y"},
		{[]string{"sales.csv", "--x", `a"b'c`}, "platen chart: --x a\"b'c is not a key"},
		{[]string{"sales.csv", "--alt", `a"b'c`}, "platen chart: --alt a\"b'c has both kinds of quote"},
		{[]string{"sales.csv", "--width", "50"}, "platen chart: --width 50: a chart is from 100 to 4000 pixels a side"},
		{[]string{"sales.csv", "--scale", "2"}, "platen chart: --scale is for a picture: name the file .png"},
		{[]string{"sales.csv", "-d", "k", "-o", "k.pdf"}, "platen chart: -d writes a template directory and makes nothing"},
		{[]string{"sales.csv", "--force"}, "platen chart: --force is for -d's directory"},
		{[]string{"sales.csv", "-o", "s.txt"}, "platen chart: `-o s.txt`: the file's extension is the format"},
		{[]string{"-", "--y", "a"}, "platen chart: what is read from stdin has no name"},
	} {
		s := serveRecordings(t)
		w := in(s, dir)
		w.stdin = `[{"a": 1}]`
		r := w.run(table, append([]string{"chart"}, c.argv...)...)
		if r.code != exitcode.Usage.Int() || r.stdout != "" || !strings.HasPrefix(r.stderr, c.says) || len(s.sent) != 0 {
			t.Errorf("%q: %+v", c.argv, r)
		}
	}
	for _, c := range []struct{ file, says string }{
		{"one.json", "platen chart: The rows are not a JSON array: one.json holds an object, and a chart takes a list of objects, a row each"},
		{"none.json", "platen chart: There are no rows: none.json has no rows, and a chart is drawn from at least one row"},
	} {
		r := runWith(table, "chart", filepath.Join(dir, c.file))
		if r.code != exitcode.MalformedInput.Int() || !strings.HasPrefix(r.stderr, strings.Replace(c.says, c.file, filepath.Join(dir, c.file), 1)) {
			t.Errorf("%s: %+v", c.file, r)
		}
	}
}

// The kinds chart takes are the kinds the server draws from rows.
func TestChartKindsAreTheServersRowKinds(t *testing.T) {
	var caps struct {
		Template struct {
			Charts struct {
				RowKinds []string `json:"row_kinds"`
			} `json:"charts"`
		} `json:"template"`
	}
	if err := json.Unmarshal(apitest.Load(t, "capabilities").Body, &caps); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(caps.Template.Charts.RowKinds, request.ChartKinds) {
		t.Errorf("row_kinds %v, chart takes %v", caps.Template.Charts.RowKinds, request.ChartKinds)
	}
}
