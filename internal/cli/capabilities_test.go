package cli

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/exitcode"
)

func TestCapabilitiesListsTheSections(t *testing.T) {
	s := serveRecordings(t, "capabilities")
	r := at(s).run(table, "capabilities")
	if r.code != exitOK || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimRight(r.stdout, "\n"), "\n") {
		names = append(names, strings.Fields(line)[0])
		if len(line) > 80 {
			t.Errorf("a line past 80 columns: %q", line)
		}
	}
	if got := strings.Join(names, " "); got != "renderer formats pdfa pdfua einvoice einvoice_written request template fonts page css never lacks warnings report errors plans" {
		t.Errorf("sections: %s", got)
	}
	for _, want := range []string{
		"  formats           2: pdf, png\n",
		"  fonts             revision, families\n",
		"  einvoice_written  1: EN 16931\n",
		"  errors            21, each with code, status, title\n",
		"  lacks             2: CMYK and PDF/X: every colour is written in RGB, and de...\n",
		"  plans             anonymous, free, paid\n",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the list lacks %q:\n%s", want, r.stdout)
		}
	}
	if len(s.sent) != 1 || s.sent[0].method != "GET" || s.sent[0].path != "/v1/capabilities" {
		t.Errorf("sent %+v", s.sent)
	}
}

func TestCapabilitiesPrintsASection(t *testing.T) {
	s := serveRecordings(t, "capabilities")
	for section, wants := range map[string][]string{
		"formats": {"  pdf, png\n"},
		"fonts": {
			// A table past the width is each row under its name, a long
			// list in it whole where it fits a line.
			"  revision  7\n\n  families\n    Inter\n      version 4.1; licence OFL-1.1; upright 400, 500, 600, 700;\n      italic 400, 700; also system-ui, -apple-system, BlinkMacSystemFont;\n      variable false; web false\n",
			"    Roboto\n      version 3.015; licence OFL-1.1;\n      upright 100, 200, 300, 400, 500, 600, 700, 800, 900;\n",
		},
		"page":     {"  default  letter\n", "    name    width_mm  height_mm\n", "    letter  215.9     279.4\n"},
		"template": {"  language        liquid\n", "\n  tags (21)\n    assign, break, capture,", "  time_zones      source tzdata 2026f, names 597, example Europe/Berlin\n"},
		"never":    {"  - JavaScript: a script in the document is not run. What a page computes, a\n    template computes from the data.\n"},
		"errors":   {"  code                status  title\n", "  strict_failed       422     The document has warnings, and strict is set\n"},
		// The plans are columns and their limits rows.
		"plans": {"                        anonymous  free ", "  per_day               20         none ", "  price_usd             0          0 ", "  merge_documents       5          50 "},
		"css":   {"  sections\n    pass  name ", "\n  kinds\n    keyword\n      verified inherit, initial, revert, revert-layer, unset\n", "    property\n      verified 553; no_reference 56; open 32\n"},
	} {
		r := at(s).run(table, "capabilities", section)
		if r.code != exitOK || r.stderr != "" {
			t.Errorf("%s: %+v", section, r)
		}
		for _, want := range wants {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("%s lacks %q:\n%s", section, want, r.stdout)
			}
		}
	}
	// No line of any section is past the width, but for one word too long
	// to break, such as the renderer's id, which is kept whole to be copied.
	for _, section := range []string{"renderer", "formats", "pdfa", "pdfua", "einvoice", "einvoice_written", "request", "template", "fonts", "page", "css", "never", "lacks", "warnings", "report", "errors", "plans"} {
		for _, line := range strings.Split(at(s).run(table, "capabilities", section).stdout, "\n") {
			if n := utf8.RuneCountInString(line); n > width && strings.Contains(strings.TrimSpace(line), " ") {
				t.Errorf("%s: a line of %d columns: %q", section, n, line)
			}
		}
	}
	var r result
	// Several sections, each under its name.
	r = at(s).run(table, "capabilities", "formats", "request")
	if !strings.HasPrefix(r.stdout, "formats\n  pdf, png\n\nrequest\n  html, css, data,") {
		t.Errorf("two sections:\n%s", r.stdout)
	}
	// css --open is each kind's own list, in full.
	r = at(s).run(table, "capabilities", "css", "--open")
	if r.code != exitOK || !strings.HasPrefix(r.stdout, "  keyword: none\n  at-rule: none\n  property (") || !strings.Contains(r.stdout, "scroll-margin,") || strings.Contains(r.stdout, "sections") {
		t.Errorf("css --open:\n%s", r.stdout)
	}
}

func TestCapabilitiesJSONIsTheAnswerAsItCame(t *testing.T) {
	answer := apitest.Load(t, "capabilities").Body
	for _, argv := range [][]string{{"capabilities", "--json"}, {"capabilities", "fonts", "--json"}} {
		r := at(serveRecordings(t, "capabilities")).run(table, argv...)
		var obj struct {
			Capabilities json.RawMessage `json:"capabilities"`
		}
		if err := json.Unmarshal([]byte(r.stdout), &obj); err != nil {
			t.Fatalf("%v: %v", argv, err)
		}
		var want bytes.Buffer
		if err := json.Compact(&want, answer); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(obj.Capabilities, want.Bytes()) {
			t.Errorf("%v: capabilities is not the server's answer:\n%.200s", argv, obj.Capabilities)
		}
	}
}

func TestCapabilitiesNoSuchSection(t *testing.T) {
	s := serveRecordings(t, "capabilities")
	r := at(s).run(table, "capabilities", "font")
	want := "platen capabilities: the server's capabilities have no section `font`; did you mean `fonts`?\n" +
		"the sections are renderer, formats, pdfa, pdfua, einvoice, einvoice_written, request, template, fonts, page, css, never, lacks, warnings, report, errors, plans\n"
	if r.code != exitUsage || r.stdout != "" || r.stderr != want {
		t.Errorf("exit %d, stderr:\n%s", r.code, r.stderr)
	}
	for _, argv := range [][]string{{"--open"}, {"fonts", "--open"}, {"css", "fonts", "--open"}} {
		r := at(s).run(table, append([]string{"capabilities"}, argv...)...)
		if r.code != exitUsage || !strings.Contains(r.stderr, "--open goes with the section css") {
			t.Errorf("%v: %+v", argv, r)
		}
	}
}

func TestCapabilitiesAreKeptForAsLongAsTheServerSays(t *testing.T) {
	s := serveRecordings(t, "capabilities")
	w := at(s)
	w.cache = t.TempDir()
	first := w.run(table, "capabilities", "fonts")
	w.now = time.Date(2026, 12, 6, 9, 59, 59, 0, time.UTC)
	if again := w.run(table, "capabilities", "fonts"); again.stdout != first.stdout || len(s.sent) != 1 {
		t.Errorf("the copy was not used: %d asked", len(s.sent))
	}
	if w.run(table, "capabilities", "--fresh"); len(s.sent) != 2 {
		t.Errorf("--fresh did not ask")
	}
	w.now = time.Date(2026, 12, 6, 11, 0, 0, 0, time.UTC)
	if w.run(table, "capabilities"); len(s.sent) != 3 {
		t.Errorf("a copy past its hour was used")
	}
	// With no cache directory it works, and asks each time.
	w2 := at(s)
	w2.run(table, "capabilities")
	w2.run(table, "capabilities")
	if len(s.sent) != 5 {
		t.Errorf("with no cache: %d asked, want 5", len(s.sent))
	}
}

// The text is laid out from the answer's shapes, so a section the server
// adds prints with no new platen.
func TestCapabilitiesPrintsWhatItHasNeverSeen(t *testing.T) {
	rec := apitest.Load(t, "capabilities")
	rec.Body = []byte(`{"renderer":"r1","merge":{"max_documents":20,"inputs":["pdf","png"],"modes":[{"name":"append","pages":true},{"name":"overlay","pages":false}],"quota":{"anonymous":{"per_day":1},"paid":{"per_day":50,"burst":2}}},"empty":[],"flag":true,"nothing":null}`)
	w := &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}}
	r := w.run(table, "capabilities")
	want := "  renderer  r1\n  merge     max_documents, inputs, modes, quota\n  empty     0: \n  flag      true\n  nothing   none\n"
	if r.code != exitOK || r.stdout != want {
		t.Errorf("the list:\n%s\nwant:\n%s", r.stdout, want)
	}
	r = w.run(table, "capabilities", "merge")
	want = "  max_documents  20\n" +
		"\n  inputs (2)\n    pdf, png\n" +
		"\n  modes\n    name     pages\n    append   true\n    overlay  false\n" +
		"\n  quota\n             anonymous  paid\n    per_day  1          50\n    burst               2\n"
	if r.stdout != want {
		t.Errorf("merge:\n%s\nwant:\n%s", r.stdout, want)
	}
	// An answer that is no object is not the server's.
	rec.Body = []byte(`{"renderer":`)
	w = &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}}
	if r := w.run(table, "capabilities", "--no-retry"); r.code != exitcode.Unavailable.Int() || !strings.Contains(r.stderr, "(bad_answer)") {
		t.Errorf("a broken answer: %+v", r)
	}
}

// A guide (template.filter_guide) is how each filter is called, a line
// each, and one named after its section is said whole.
func TestCapabilitiesSaysHowAFilterIsCalled(t *testing.T) {
	s := serveRecordings(t, "capabilities")
	r := at(s).run(table, "capabilities", "template")
	for _, want := range []string{
		"\n  filter_guide (74)\n    How each is called: an argument in [ ] may be left out, and one written\n",
		"`platen\n    capabilities template NAME` says one whole",
		"\n    upcase\n",
		"\n    append: text\n",
		"\n    round: [places]\n",
		"\n    money: currency, [display:], [minor:], [decimals:], [locale:]\n",
		"\n    date: [format], [format:], [time:], [time_zone:], [locale:]\n",
		"\n    plural: [zero:], [one:], [two:], [few:], [many:], other:, [decimals:],\n        [locale:]\n",
		"\n    add_days: days, [time_zone:]\n",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("template lacks %q:\n%s", want, r.stdout)
		}
	}

	r = at(s).run(table, "capabilities", "template", "money", "upcase")
	want := "money: currency, [display:], [minor:], [decimals:], [locale:]\n" +
		"  An amount in a currency, as the request's locale writes one, with the\n" +
		"  currency's own count of decimals: `1234.5 | money: \"EUR\"` is `€1,234.50` in\n" +
		"  `en` and `1.234,50 €` in `de`, and `1234.5 | money: \"JPY\"` is `¥1,235`. The\n" +
		"  amount must be a number, or text that is one; else it fails and prints\n" +
		"  nothing.\n" +
		"\n" +
		"  currency (by place, must be given)\n" +
		"    takes    its ISO 4217 code: `\"EUR\"`\n" +
		"\n" +
		"  display: (by name)\n" +
		"    takes    `symbol`, `narrow` (`$` where the locale's own is `CA$`) or\n" +
		"             `code` (`EUR 1,234.50`)\n" +
		"    default  `symbol`\n"
	if r.code != exitOK || r.stderr != "" || !strings.HasPrefix(r.stdout, want) {
		t.Errorf("money:\n%s%s", r.stdout, r.stderr)
	}
	if !strings.HasSuffix(r.stdout, "\n\nupcase\n  The text in capitals, by Unicode's mappings and the request's locale:\n  `straße` is `STRASSE`.\n") {
		t.Errorf("upcase, which takes nothing:\n%s", r.stdout)
	}
	for _, line := range strings.Split(r.stdout, "\n") {
		if n := utf8.RuneCountInString(line); n > width {
			t.Errorf("a line of %d columns: %q", n, line)
		}
	}

	// A name that is neither a filter nor a section, with what is near.
	r = at(s).run(table, "capabilities", "template", "mony")
	want = "platen capabilities: `mony` is nothing the section `template` says how to call, and no section; did you mean `money`?\n" +
		"`platen capabilities template` lists what it has, and `platen capabilities` the sections\n"
	if r.code != exitUsage || r.stdout != "" || r.stderr != want {
		t.Errorf("exit %d:\n%s", r.code, r.stderr)
	}
	// Two sections are still two sections, and a name after a section
	// that says how nothing is called is still looked for among them.
	if r = at(s).run(table, "capabilities", "template", "formats"); !strings.HasPrefix(r.stdout, "template\n  language") || !strings.Contains(r.stdout, "\nformats\n  pdf, png\n") {
		t.Errorf("two sections:\n%s", r.stdout)
	}
	if r = at(s).run(table, "capabilities", "fonts", "money"); r.code != exitUsage || !strings.Contains(r.stderr, "have no section `money`") {
		t.Errorf("a filter after fonts: %+v", r)
	}
}

// A field of a section is named as the server's own words name it, with
// a dot: the filter guide's row for chart points at `template.charts`,
// and a cold run that could not follow it counted it a broken lead
// (t107). The same field after its section, as `template charts`, is
// taken too, and a path that is not there says where it stopped.
func TestCapabilitiesPrintsAFieldOfASection(t *testing.T) {
	s := serveRecordings(t, "capabilities")
	// template.charts as it prints on its own: its short fields, then
	// each list under its name.
	const charts = "  option  an object in the data: series, xAxis, yAxis, legend, title; a\n" +
		"          series' type is one of kinds, and an area is a line with areaStyle\n" +
		"  rows    a list of objects in the data, with a kind of row_kinds by place and\n" +
		"          x: and y: naming their keys: {{ sales | chart: \"bar\", x: \"month\", y:\n" +
		"          \"revenue\" }}, no option written\n" +
		"\n  kinds (26)\n" +
		"    line, bar, pie, scatter, heatmap, radar, funnel, gauge, candlestick,\n" +
		"    boxplot, violin, ridgeline, effectScatter, pictorialBar, tree, treemap,\n" +
		"    sunburst, circlePacking, wordCloud, marimekko, sankey, chord, graph,\n" +
		"    themeRiver, lines, parallel\n" +
		"\n  row_kinds (5)\n" +
		"    bar, line, area, pie, scatter\n"
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"template.charts"}, charts},
		{[]string{"template.cldr"}, "  49.0.0\n"},
		{[]string{"template.barcodes"}, "  code128, gs1128, code39, ean13, ean8, upca, itf, datamatrix, pdf417\n"},
		{[]string{"template", "charts"}, "charts\n" + charts},
		{[]string{"template", "upcase", "charts"}, "upcase\n  The text in capitals, by Unicode's mappings and the request's locale:\n  `straße` is `STRASSE`.\n\ncharts\n" + charts},
		{[]string{"formats", "template.cldr"}, "formats\n  pdf, png\n\ntemplate.cldr\n  49.0.0\n"},
		// A filter by its section, as `template upcase` gives it.
		{[]string{"template.upcase"}, "upcase\n  The text in capitals, by Unicode's mappings and the request's locale:\n  `straße` is `STRASSE`.\n"},
	} {
		r := at(s).run(table, append([]string{"capabilities"}, c.argv...)...)
		if r.code != exitOK || r.stdout != c.want || r.stderr != "" {
			t.Errorf("%v: %+v", c.argv, r)
		}
	}
	// A guide by its path is its calls, and the command for one whole.
	r := at(s).run(table, "capabilities", "template.filter_guide")
	if r.code != exitOK || !strings.HasPrefix(r.stdout, "  How each is called: ") || !strings.Contains(r.stdout, "`platen\n  capabilities template NAME`") || !strings.Contains(r.stdout, "\n  money: currency, [display:], [minor:], [decimals:], [locale:]\n") {
		t.Errorf("a guide by its path: %+v", r)
	}

	for _, c := range []struct {
		path, said string
	}{
		{"template.chrt", "`template` has no field `chrt`; did you mean `charts`?\nits fields are language, revision, when, escapes, tags, filters, filter_guide, locales, default_locale, time_zones, cldr, barcodes, charts\n"},
		{"templat.charts", "the server's capabilities have no section `templat`; did you mean `template`?\nthe sections are renderer, formats, pdfa, pdfua, einvoice, einvoice_written, request, template, fonts, page, css, never, lacks, warnings, report, errors, plans\n"},
		{"template.charts.optoin", "`template.charts` has no field `optoin`; did you mean `option`?\nits fields are option, kinds, rows, row_kinds\n"},
		{"template.cldr.major", "`template.cldr` has no fields, so none is called `major`: `platen capabilities template.cldr` says what it is\nrun `platen help capabilities` for how it is called\n"},
	} {
		r := at(s).run(table, "capabilities", c.path)
		if r.code != exitUsage || r.stdout != "" || r.stderr != "platen capabilities: "+c.said {
			t.Errorf("%s: exit %d:\n%s", c.path, r.code, r.stderr)
		}
	}
}

// What makes a guide is its shape, so one the server adds under another
// name prints the same way, and a list that only looks like one does not.
func TestAGuideIsKnownByItsShape(t *testing.T) {
	rec := apitest.Load(t, "capabilities")
	rec.Body = []byte(`{"template":{"language":"liquid","tag_guide":[{"name":"for","does":"Each item of a list.","arguments":[{"name":"limit","named":true,"takes":"a whole number","default":"all of them"}]}],"near":[{"name":"x","does":"y"}]}}`)
	w := &world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}}
	r := w.run(table, "capabilities", "template")
	if !strings.HasPrefix(r.stdout, "  language  liquid\n\n  near\n    name  does\n    x     y\n\n  tag_guide (1)\n    How each is called") || !strings.HasSuffix(r.stdout, "\n    for: [limit:]\n") {
		t.Errorf("a guide of another name:\n%s", r.stdout)
	}
	r = w.run(table, "capabilities", "template", "for")
	if want := "for: [limit:]\n  Each item of a list.\n\n  limit: (by name)\n    takes    a whole number\n    default  all of them\n"; r.stdout != want {
		t.Errorf("one of it:\n%s", r.stdout)
	}
}

// --find looks through every section for a word, in names and in text,
// whatever its case, and says where each is; finding none is an answer.
func TestCapabilitiesFindsAWord(t *testing.T) {
	s := serveRecordings(t, "capabilities")
	r := at(s).run(table, "capabilities", "--find", "MONEY")
	if r.code != exitOK || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	for _, want := range []string{"  template.filters ", "  template.filter_guide money\n", "  template.filter_guide money.does "} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("--find MONEY lacks %q:\n%s", want, r.stdout)
		}
	}
	// The text after the column of places is an excerpt, 200 characters
	// at most and an ellipsis each side; the places are as long as the
	// server's paths.
	lines := strings.Split(r.stdout, "\n")
	col := strings.LastIndex(lines[0], " ") + 1
	for _, line := range lines {
		if line != strings.TrimRight(line, " ") || (len(line) > col && utf8.RuneCountInString(line[col:]) > 206) {
			t.Errorf("a line that trails or runs on: %q", line)
		}
	}
	r = at(s).run(table, "capabilities", "--find", "xrechnung")
	if r.code != exitOK || r.stdout != "nothing in the server's capabilities holds `xrechnung`: the word is not there, which does not say the thing is not drawn. They name CSS, filters and options as they are written, so try that word for it; `platen capabilities lacks` and `platen capabilities never` list what the server leaves out\n" {
		t.Errorf("%+v", r)
	}
	// A word a person uses is looked for by the server's words for it too.
	r = at(s).run(table, "capabilities", "--find", "RTL")
	if r.code != exitOK || !strings.HasPrefix(r.stdout, "the server's words for `RTL` are `direction`, `unicode-bidi`, looked for too:\n") ||
		!strings.Contains(r.stdout, "  css.kinds property.verified  unicode-bidi\n") {
		t.Errorf("%+v", r)
	}
	// A PDF's outline is its bookmarks, which CSS names bookmark-*: the
	// word finds CSS's own outline and them.
	r = at(s).run(table, "capabilities", "--find", "outline")
	if r.code != exitOK || !strings.Contains(r.stdout, "  outline-color\n") || !strings.Contains(r.stdout, "  bookmark-level\n") {
		t.Errorf("%+v", r)
	}
	// An e-invoice by any of its names is the field einvoice, and a form
	// to fill in is forms (t135): each word alone found nothing, and read
	// as not made.
	for _, word := range []string{"ZUGFeRD", "factur-x", "e-invoice"} {
		r = at(s).run(table, "capabilities", "--find", word)
		if r.code != exitOK || !strings.HasPrefix(r.stdout, "the server's words for `"+word+"` are `einvoice`, looked for too:\n") || !strings.Contains(r.stdout, "einvoice") {
			t.Errorf("%s: %+v", word, r)
		}
	}
	rec := apitest.Load(t, "capabilities")
	rec.Body = bytes.Replace(rec.Body, []byte(`"pdfua",`), []byte(`"pdfua","forms",`), 1)
	r = (&world{env: map[string]string{api.EnvBaseURL: serveBody(t, rec)}}).run(table, "capabilities", "--find", "fillable")
	if r.code != exitOK || !slices.ContainsFunc(strings.Split(r.stdout, "\n"), func(l string) bool { return strings.Join(strings.Fields(l), " ") == "request forms" }) {
		t.Errorf("fillable: %+v", r)
	}
	// A section named is where to look.
	r = at(s).run(table, "capabilities", "template", "--find", "money")
	if r.code != exitOK || !strings.Contains(r.stdout, "  template.filter_guide money\n") {
		t.Errorf("%+v", r)
	}
	for _, line := range strings.Split(strings.TrimRight(r.stdout, "\n"), "\n") {
		if !strings.HasPrefix(line, "  template.") {
			t.Errorf("in template alone, and: %q", line)
		}
	}
	r = at(s).run(table, "capabilities", "plans", "--find", "money")
	if r.code != exitOK || !strings.HasPrefix(r.stdout, "nothing in `plans` of the server's capabilities holds `money`: ") || !strings.Contains(r.stdout, ", or leave out the section") {
		t.Errorf("%+v", r)
	}
	for argv, want := range map[string]string{
		"--find bleed nosuch": "--find bleed nosuch: the server's capabilities have no section `nosuch`; `platen capabilities` lists them",
		"--find bleed --open": "--find looks for a word, and --open lists one section: ask for one of the two",
		"--find=":             "--find takes a word to look for, as `platen capabilities --find bleed`",
	} {
		r := at(s).run(table, append([]string{"capabilities"}, strings.Fields(argv)...)...)
		if r.code != int(exitcode.Usage) || !strings.HasPrefix(r.stderr, "platen capabilities: "+want+"\n") {
			t.Errorf("%s: %+v", argv, r)
		}
	}
}
