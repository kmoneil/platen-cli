package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/report"
)

// inspectCommand says what the PDF an input makes holds (t97). Six of
// eight cold runs of 2026-12-10 took a PDF platen made apart with their
// own Python to learn its fonts, boxes, title, PDF/A claim, tags, fields,
// image resolution and what a code holds, 10 to 20 minutes a run. Kevin
// decided (2026-12-11) that the server reports it, since it knows what it
// drew, codes too; the CLI reads no PDF, so a PDF platen did not make is
// not covered.
var inspectCommand = Command{
	Name:    "inspect",
	Summary: "say what the PDF an input makes holds: boxes, fonts, tags, fields, images, codes",
	Args:    "INPUT",
	Help: "Says what the PDF INPUT makes holds, as the server wrote it: each run of\n" +
		"pages and its boxes in millimetres, the PDF's version, title, author,\n" +
		"subject, keywords, language and date, whether a password opens it, its\n" +
		"PDF/A and PDF/UA claims and structure, outline, links, form fields,\n" +
		"files inside it, colour spaces and output intent, each font and whether\n" +
		"it is embedded, and each image with its size as drawn, its resolution,\n" +
		"its smallest text, and for a QR code or a barcode what a reader decodes\n" +
		"from it. It is a validation: the PDF is the one a render with the same\n" +
		"options makes, byte for byte, and none of the day's documents is spent.\n" +
		"\n" +
		inputHelp + "\n" +
		"\n" +
		"    platen inspect invoice --pdfa 2b\n" +
		"    platen inspect tickets --text\n" +
		"\n" +
		"--text adds each page's text as it is drawn, running headers, page\n" +
		"numbers and footnotes with it, to compare with the source. Right-to-left\n" +
		"text comes back in drawn order.\n" +
		"\n" +
		"stdout is the report, a line or a list for each part; with --json it\n" +
		"is `report`, as the server gave it (render, merge and validate carry it\n" +
		"too). Warnings are on stderr and the exit is validate's: 0, 4 with\n" +
		"warnings, and a document that would not be made is said as validate\n" +
		"says it, with nothing on stdout. A PDF platen did not make is not read.",
	Bind: bindInspect,
}

func bindInspect(fs *flag.FlagSet) Run {
	in := bindInput(fs)
	bindEInvoice(fs, in)
	text := fs.Bool("text", false, "add each page's text as it is drawn")
	net := bindNet(fs)
	return func(ctx context.Context, inv *Invocation) report.Report {
		if why := in.einvoiceRefused(false); why != "" {
			return inv.usagef("%s", why)
		}
		input, bad := oneInput(inv, "the template to inspect")
		if bad != nil {
			return *bad
		}
		if rep := in.readPassword(inv, ""); rep != nil {
			return *rep
		}
		c, rep := net.client(inv)
		if rep != nil {
			return *rep
		}
		body, rep := in.body(inv, input)
		if rep != nil {
			return *rep
		}
		if asksForPNG(body) {
			return inv.usagef("a PNG is a picture and holds none of this: inspect the PDF, without format png in the request")
		}
		if *text {
			body.Set("text", []byte("true"))
		}
		out, v := verdict(ctx, inv, c, input, body)
		if v == nil || !v.Valid {
			out.Text = ""
			return out
		}
		out.Text = ""
		if v.Report == nil {
			out.Notes = append(out.Notes, "the server said nothing of what the PDF holds: it may be older than its report (platen t222)")
			return out
		}
		out.Text = reportText(v.Report)
		// What a verdict says beside the report is validate's to print.
		out.PageMap = nil
		return out
	}
}

// pdfReport is a report as the server wrote it, for --json; nil for none.
func pdfReport(r *api.Report) json.RawMessage {
	if r == nil {
		return nil
	}
	return r.Raw
}

// reportText is a report as a person reads it: the PDF's line, then its
// metadata and structure in two columns, then each list under its name.
func reportText(r *api.Report) string {
	var b strings.Builder
	pages := 0
	if n := len(r.Pages); n > 0 {
		pages = r.Pages[n-1].Last
	}
	fmt.Fprintf(&b, "PDF %s, %s\n", r.Version, count(pages, "page"))
	var runs [][]string
	for _, p := range r.Pages {
		runs = append(runs, []string{pageRange(p.First, p.Last), pageSheet(p)})
	}
	writeColumns(&b, runs)

	rows := [][]string{
		{"title", orNone(r.Title)},
		{"author", orNone(r.Author)},
		{"subject", orNone(r.Subject)},
		{"keywords", orNone(r.Keywords)},
		{"lang", orNone(r.Lang)},
		{"created", orNone(r.Created)},
		{"password", encryption(r.Encryption)},
		{"pdfa", claim(r.PDFA, r.OutputIntent)},
		{"pdfua", orNone(r.PDFUA)},
		{"tagged", tagged(r)},
		{"outline", outlineEntries(r.OutlineEntries)},
		{"links", fmt.Sprintf("%d to the web, %d within", r.URILinks, r.InternalLinks)},
		{"colour", strings.Join(r.ColorSpaces, ", ")},
	}
	b.WriteString("\n")
	writeColumns(&b, rows)

	if len(r.Fonts) > 0 {
		fmt.Fprintf(&b, "\n  fonts (%d)\n", len(r.Fonts))
		var fonts [][]string
		for _, f := range r.Fonts {
			fonts = append(fonts, []string{"  " + fontFace(f), f.BaseFont, fontEmbedding(f)})
		}
		writeColumns(&b, fonts)
	}
	if len(r.Fields) > 0 {
		fmt.Fprintf(&b, "\n  fields (%d)\n", len(r.Fields))
		var fields [][]string
		for _, f := range r.Fields {
			fields = append(fields, []string{"  " + f.Name, f.Kind, "page " + strconv.Itoa(f.Page)})
		}
		writeColumns(&b, fields)
	}
	if len(r.Attachments) > 0 {
		fmt.Fprintf(&b, "\n  attachments (%d)\n", len(r.Attachments))
		var files [][]string
		for _, a := range r.Attachments {
			files = append(files, []string{"  " + a.Name, a.MIME, a.Relationship})
		}
		writeColumns(&b, files)
	}
	if n := len(r.Images) + r.ImagesDropped; n > 0 {
		fmt.Fprintf(&b, "\n  images (%d)\n", n)
		var images [][]string
		for _, im := range r.Images {
			images = append(images, []string{"  page " + strconv.Itoa(im.Page), im.Subject, imageText(im)})
		}
		writeColumns(&b, images)
		if r.ImagesDropped > 0 {
			fmt.Fprintf(&b, "    and %d more, not listed\n", r.ImagesDropped)
		}
	}
	for i, t := range r.Text {
		fmt.Fprintf(&b, "\ntext of page %d:\n", i+1)
		for line := range strings.Lines(strings.TrimRight(t, "\n")) {
			if line = strings.TrimRight(line, "\n"); line != "" {
				line = "  " + line
			}
			b.WriteString(line + "\n")
		}
	}
	if r.TextDropped > 0 {
		fmt.Fprintf(&b, "\nthe text stops at 1 MB: of the pages past it, %d, none is given\n", r.TextDropped)
	}
	return b.String()
}

// pageRange is "page 3" or "pages 1 to 4".
func pageRange(first, last int) string {
	if first == last {
		return "page " + strconv.Itoa(first)
	}
	return fmt.Sprintf("pages %d to %d", first, last)
}

// pageSheet is a run's sheet, "A4, 209.89 by 297.01 mm", with its trim
// and bleed boxes when it has them.
func pageSheet(p api.PageRun) string {
	s := fmt.Sprintf("%s by %s mm", mm(p.WidthMM), mm(p.HeightMM))
	if p.Name != nil {
		s = *p.Name + ", " + s
	}
	if p.Landscape {
		s += ", landscape"
	}
	if p.TrimBoxMM != nil {
		s += "; trim box " + box(p.TrimBoxMM)
	}
	if p.BleedBoxMM != nil {
		s += "; bleed box " + box(p.BleedBoxMM)
	}
	return s
}

// box is [left, bottom, right, top] in millimetres, as the PDF has it.
func box(b []float64) string {
	parts := make([]string, len(b))
	for i, v := range b {
		parts[i] = mm(v)
	}
	return "[" + strings.Join(parts, " ") + "] mm"
}

func mm(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func orNone(s *string) string {
	if s == nil {
		return "none"
	}
	return *s
}

// encryption is what opens the PDF: "none" for anyone, or the password
// and how the file is encrypted with it, as "yes, AES-256, revision 6".
func encryption(e *api.Encryption) string {
	if e == nil {
		return "none"
	}
	return fmt.Sprintf("yes, %s, revision %d", e.Cipher, e.Revision)
}

// claim is the PDF/A claim, with the output intent a PDF/A is written
// for.
func claim(pdfa, intent *string) string {
	s := orNone(pdfa)
	if intent != nil {
		s += ", output intent " + *intent
	}
	return s
}

func tagged(r *api.Report) string {
	if !r.Tagged {
		return "no"
	}
	return fmt.Sprintf("yes, %s", count(r.StructureElements, "structure element"))
}

// fontFace is a font as CSS names it: "Inter 700 italic", with what was
// made up for a face the family does not have.
func fontFace(f api.Font) string {
	s := fmt.Sprintf("%s %d %s", f.Family, f.Weight, f.Style)
	if f.SyntheticBold {
		s += ", bold made up"
	}
	if f.SyntheticOblique {
		s += ", slant made up"
	}
	return s
}

// fontEmbedding says whether the font is in the file: one that is not is
// the reader's to supply, which PDF/A does not allow but for the font a
// form's fields are typed in. That line is the server's own at /mcp, word
// for word (platen t258): change both or neither.
func fontEmbedding(f api.Font) string {
	if f.Embedding == "none" {
		if f.UsedFor == "fields" {
			return "not embedded: the fields' typing font, which PDF/A allows"
		}
		return "not embedded"
	}
	s := "embedded, " + f.Embedding
	if f.Subset {
		s += ", subset"
	}
	return s
}

// imageText is an image as drawn: its kind and size, a raster's pixels
// and resolution, an SVG's smallest text, the times it is drawn, and
// what a code holds.
func imageText(im api.Image) string {
	parts := []string{fmt.Sprintf("%s, %s by %s mm", im.Kind, mm(im.WidthMM), mm(im.HeightMM))}
	if len(im.Pixels) == 2 {
		parts = append(parts, fmt.Sprintf("%d by %d px", im.Pixels[0], im.Pixels[1]))
	}
	if im.DPI != nil {
		parts = append(parts, fmt.Sprintf("%s dpi", strconv.FormatFloat(*im.DPI, 'f', 0, 64)))
	}
	if im.SmallestTextPt != nil {
		parts = append(parts, fmt.Sprintf("smallest text %s pt", strconv.FormatFloat(*im.SmallestTextPt, 'f', -1, 64)))
	}
	if im.Drawn > 1 {
		parts = append(parts, fmt.Sprintf("drawn %d times", im.Drawn))
	}
	if im.Code != nil {
		parts = append(parts, fmt.Sprintf("%s holds %s", im.Code.Kind, strconv.Quote(im.Code.Encodes)))
	}
	return strings.Join(parts, ", ")
}

// outlineEntries is "1 entry" or "9 entries".
func outlineEntries(n int) string {
	if n == 1 {
		return "1 entry"
	}
	return fmt.Sprintf("%d entries", n)
}
