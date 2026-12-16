package cli

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

// chartCommand draws a sheet's rows as one chart, on a page its own size
// (t127). The chart filter draws one from rows already; what a template
// does not do in one line is the page: one the size of the chart, with no
// margin, so the PDF or PNG drops into a slide or a report as it is.
var chartCommand = Command{
	Name:    "chart",
	Summary: "draw a sheet's rows as a chart, a PDF or PNG the chart's size",
	Args:    "FILE",
	Help: "Draws the rows of FILE, a sheet (.csv, .tsv) or a JSON list of objects,\n" +
		"or - for JSON on stdin, as one chart, on a page the chart's own size,\n" +
		"with no margin: a PDF to put in a document, or with -o NAME.png a\n" +
		"picture for a slide.\n" +
		"\n" +
		"    platen chart sales.csv\n" +
		"    platen chart sales.csv --type line --x month --y revenue,cost --title 'Revenue' -o sales.png --scale 2\n" +
		"    platen chart sales.csv --type pie --y revenue -d sales-chart\n" +
		"\n" +
		"--type is bar, line, area, pie or scatter; bar without it. --x is the\n" +
		"key of each row's category (a pie's slice, a scatter's x), the first\n" +
		"column without it. --y is the keys of its values, apart by commas, a\n" +
		"series each, up to 16; without it, each key after --x whose value in\n" +
		"the first row is a number. A cell that is not a number is a gap, and a\n" +
		"filter_note warning names its row.\n" +
		"\n" +
		"--width and --height are the chart's size in CSS pixels, 640 by 360,\n" +
		"and the page's; --title puts a line of 40 pixels over it. --alt is\n" +
		"what a screen reader says it is; without it, its kind and series.\n" +
		"--locale writes its numbers as that place does.\n" +
		"\n" +
		"The chart goes to -o's file, .pdf or .png, or to stdout with -o -; with\n" +
		"no -o, to FILE's name as .pdf. It counts toward the day's documents, as\n" +
		"a render does. -d DIR writes the page and the rows as a template\n" +
		"directory instead, and makes nothing: `platen validate DIR --draft\n" +
		"look.png` for a look that spends none of the day, the page's CSS and\n" +
		"the filter's options to change it (`platen skill charts`), and `platen\n" +
		"render DIR` to make it.",
	Bind: bindChart,
}

// chartOptions is chart's options: where the chart goes, and what it is.
type chartOptions struct {
	out, dir      string
	force         bool
	kind, x, y    string
	width, height int
	title, alt    string
	in            inputOptions
	page          pageOptions
}

func bindChart(fs *flag.FlagSet) Run {
	o := &chartOptions{}
	fs.StringVar(&o.out, "o", "", "write the chart to `file`, .pdf or .png, or - for stdout")
	fs.StringVar(&o.dir, "d", "", "write the page and the rows as a template directory, `dir`, and make nothing")
	fs.BoolVar(&o.force, "force", false, "with -d, write into a directory that is not empty, replacing files of the same names")
	fs.StringVar(&o.kind, "type", "bar", "the `kind` of chart: bar, line, area, pie or scatter")
	fs.StringVar(&o.x, "x", "", "the `key` of each row's category; the first column without it")
	fs.StringVar(&o.y, "y", "", "the `keys` of its values, apart by commas, a series each; each number beside --x without it")
	fs.IntVar(&o.width, "width", 640, "the chart's width in CSS pixels (`px`)")
	fs.IntVar(&o.height, "height", 360, "the chart's height in CSS pixels (`px`)")
	fs.StringVar(&o.title, "title", "", "a `line` over the chart")
	fs.StringVar(&o.alt, "alt", "", "what a screen reader says the chart is (`text`)")
	bindLocale(fs, &o.in)
	fs.Var(&o.page.scale, "scale", "with a PNG, its pixels to a CSS pixel: 1 is 96 dpi, 2 for a slide (`s`)")
	net := bindNet(fs)
	return func(ctx context.Context, inv *Invocation) report.Report {
		if why := o.refused(inv); why != "" {
			return inv.usagef("%s", why)
		}
		input := inv.Args[0]
		rows, shown, err := request.ChartRows(request.Source{Dir: inv.Dir, Stdin: inv.Stdin}, input)
		if err != nil {
			return *inputFailure(inv, err)
		}
		body, err := request.BuildChart(rows, shown, o.spec(), o.in.options())
		if err != nil {
			return *inputFailure(inv, err)
		}
		if o.dir != "" {
			return unpackInto(inv, body.Indented(), request.ChartPlace, o.dir, o.force)
		}
		dest, why := destinationOf(inv, input, o.out, &o.page, false)
		if why != "" {
			return inv.usagef("%s", why)
		}
		c, rep := net.client(inv)
		if rep != nil {
			return *rep
		}
		o.page.apply(body, dest.format)
		return render(ctx, inv, c, input, body, dest)
	}
}

// refused is what is wrong with how chart was called, before its FILE is
// read, or "".
func (o *chartOptions) refused(inv *Invocation) string {
	switch {
	case len(inv.Args) == 0:
		return "needs FILE, the rows to draw: a sheet (.csv, .tsv), a JSON list of objects, or - for JSON on stdin"
	case len(inv.Args) > 1:
		return fmt.Sprintf("takes one FILE, and was given %d: %s", len(inv.Args), strings.Join(inv.Args, " "))
	case o.width < 100 || o.width > 4000:
		return fmt.Sprintf("--width %d: a chart is from 100 to 4000 pixels a side", o.width)
	case o.height < 100 || o.height > 4000:
		return fmt.Sprintf("--height %d: a chart is from 100 to 4000 pixels a side", o.height)
	case o.dir != "" && (o.out != "" || o.page.scale.v != nil):
		return "-d writes a template directory and makes nothing: leave out -o and --scale, or -d"
	case o.force && o.dir == "":
		return "--force is for -d's directory"
	case o.out == "-" && inv.JSON:
		return "--json and `-o -` both want stdout: write the chart to a file, or leave out --json"
	case o.dir == "" && o.page.scale.v != nil && !strings.EqualFold(filepath.Ext(o.out), ".png"):
		return "--scale is for a picture: name the file .png, as `-o chart.png`"
	}
	return ""
}

// spec is what the options say to draw.
func (o *chartOptions) spec() request.ChartSpec {
	spec := request.ChartSpec{Kind: o.kind, X: o.x, Width: o.width, Height: o.height, Title: o.title, Alt: o.alt}
	for _, k := range strings.Split(o.y, ",") {
		if k = strings.TrimSpace(k); k != "" {
			spec.Y = append(spec.Y, k)
		}
	}
	return spec
}
