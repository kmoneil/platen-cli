package request

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strings"
)

// Chart is the shape of a body made from rows alone (`platen chart`): a
// page the size of one chart, drawn by the chart filter.
const Chart = "chart"

// ChartPlace is what a place in a chart's page is printed as: platen wrote
// the page, and it is in no file until -d writes it as index.html.
const ChartPlace = "the chart"

// ChartKinds is the kinds the chart filter draws from rows, in the order
// capabilities' template.charts.row_kinds lists them.
var ChartKinds = []string{"bar", "line", "area", "pie", "scatter"}

// ChartSeries is the most y keys the chart filter draws from rows.
const ChartSeries = 16

// chartTitle is the height, in CSS pixels, a title takes above the chart.
const chartTitle = 40

// ChartSpec is what to draw: the kind, the key of each row's category and
// of its values, its size in CSS pixels, a title over it and what a screen
// reader says it is. X and Y empty are the rows' first key and the keys
// after it whose values are numbers.
type ChartSpec struct {
	Kind          string
	X             string
	Y             []string
	Width, Height int
	Title, Alt    string
}

// BuildChart makes the body that draws rows as one chart on a page its
// own size: the rows as data `rows`, the page a template with the filter
// call in it, so that -d keeps it as a template directory to change. Of
// opt, the locale, the time zone and the time it is made are read.
func BuildChart(rows []json.RawMessage, shown string, spec ChartSpec, opt Options) (*Body, error) {
	if !slices.Contains(ChartKinds, spec.Kind) {
		return nil, usage(fmt.Sprintf("--type %s is not a kind drawn from rows: give %s", spec.Kind, strings.Join(ChartKinds, ", ")))
	}
	keys := rowKeys(rows)
	if spec.X == "" {
		spec.X = keys[0]
	} else if !slices.Contains(keys, spec.X) {
		return nil, usage(fmt.Sprintf("--x %s is not a key of the rows of %s, whose keys are %s", spec.X, shown, strings.Join(keys, ", ")))
	}
	if len(spec.Y) == 0 {
		spec.Y = numberKeys(rows[0], spec.X)
		if len(spec.Y) == 0 {
			return nil, usage(fmt.Sprintf("the first row of %s has no number beside %s to draw: name the values with --y", shown, spec.X))
		}
		spec.Y = spec.Y[:min(len(spec.Y), ChartSeries)]
	}
	if len(spec.Y) > ChartSeries {
		return nil, usage(fmt.Sprintf("--y names %d keys, and a chart draws up to %d series", len(spec.Y), ChartSeries))
	}
	for _, y := range spec.Y {
		if !slices.Contains(keys, y) {
			return nil, usage(fmt.Sprintf("--y %s is not a key of the rows of %s, whose keys are %s", y, shown, strings.Join(keys, ", ")))
		}
	}
	page, err := chartPage(spec, opt.Locale)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(map[string][]json.RawMessage{"rows": rows})
	if err != nil {
		return nil, err
	}
	b := &builder{body: &Body{Shape: Chart, fields: map[string]json.RawMessage{}}}
	b.body.SetString("html", page)
	b.body.fields["data"] = data
	b.body.Places = Places{HTML: ChartPlace, CSS: "css", Data: shown}
	b.setBase("-")
	if err := b.flags(Options{Locale: opt.Locale, TimeZone: opt.TimeZone, CreatedAt: opt.CreatedAt}); err != nil {
		return nil, err
	}
	return b.body, nil
}

// chartPage is the template of a page the size of the chart and its
// title, with no margin, drawing data `rows`.
func chartPage(spec ChartSpec, locale *string) (string, error) {
	call := []string{"rows | chart: "}
	arg := func(name, value string) error {
		q, err := liquidString(name, value)
		if err != nil {
			return err
		}
		if name == "" {
			call = append(call, q)
		} else {
			call = append(call, ", "+name+": "+q)
		}
		return nil
	}
	if err := arg("", spec.Kind); err != nil {
		return "", err
	}
	if err := arg("x", spec.X); err != nil {
		return "", err
	}
	if err := arg("y", strings.Join(spec.Y, ", ")); err != nil {
		return "", err
	}
	call = append(call, fmt.Sprintf(", width: %d, height: %d", spec.Width, spec.Height))
	if spec.Alt != "" {
		if err := arg("alt", spec.Alt); err != nil {
			return "", err
		}
	}
	lang := "en"
	if locale != nil && *locale != "" {
		lang = *locale
	}
	name := spec.Title
	if name == "" {
		name = strings.Join(spec.Y, ", ") + " by " + spec.X
	}
	height := spec.Height
	heading := ""
	if spec.Title != "" {
		height += chartTitle
		heading = "<h1>" + inHTML(spec.Title) + "</h1>\n"
	}
	var p strings.Builder
	fmt.Fprintf(&p, "<!doctype html>\n<html lang=\"%s\">\n<title>%s</title>\n", inHTML(lang), inHTML(name))
	p.WriteString("<style>\n")
	fmt.Fprintf(&p, "  @page { size: %dpx %dpx; margin: 0 }\n", spec.Width, height)
	p.WriteString("  body { margin: 0; font-family: \"Liberation Sans\", sans-serif }\n")
	fmt.Fprintf(&p, "  h1 { margin: 0; padding: 12px 16px 0; height: %dpx; font-size: 18px; line-height: 28px; overflow: hidden }\n", chartTitle-12)
	p.WriteString("  svg.chart { display: block }\n</style>\n")
	p.WriteString(heading)
	p.WriteString("{{ " + strings.Join(call, "") + " }}\n")
	return p.String(), nil
}

// liquidString is value as a string in a template: in double quotes, or
// in single ones when it holds a double, since a template's string has no
// escape. One that holds both cannot be written.
func liquidString(name, value string) (string, error) {
	switch {
	case !strings.Contains(value, `"`):
		return `"` + value + `"`, nil
	case !strings.Contains(value, "'"):
		return "'" + value + "'", nil
	}
	what := "--type"
	if name != "" {
		what = "--" + name
	}
	return "", usage(fmt.Sprintf("%s %s has both kinds of quote, and a template's string can hold one kind", what, value))
}

// inHTML is text as it goes in the page's HTML: escaped, and with its
// braces as references, so that a title is never run as template.
func inHTML(s string) string {
	return strings.NewReplacer("{", "&#123;", "}", "&#125;").Replace(html.EscapeString(s))
}

// rowKeys is every key of the rows, in the order each is first met.
func rowKeys(rows []json.RawMessage) []string {
	var keys []string
	for _, row := range rows {
		for _, k := range objectKeys(row) {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

// numberKeys is the keys of row, but x, whose values are numbers, in the
// row's order.
func numberKeys(row json.RawMessage, x string) []string {
	var values map[string]json.RawMessage
	if json.Unmarshal(row, &values) != nil {
		return nil
	}
	var keys []string
	for _, k := range objectKeys(row) {
		if v := bytes.TrimSpace(values[k]); k != x && len(v) > 0 && (v[0] == '-' || (v[0] >= '0' && v[0] <= '9')) {
			keys = append(keys, k)
		}
	}
	return keys
}

// objectKeys is the keys of a JSON object in the order it writes them.
func objectKeys(raw json.RawMessage) []string {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return keys
		}
		keys = append(keys, t.(string))
		var skip json.RawMessage
		if d.Decode(&skip) != nil {
			return keys
		}
	}
	return keys
}
