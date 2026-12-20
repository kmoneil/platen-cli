package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/exitcode"
)

// What inspect prints of validate_report: a PDF/A-2b and PDF/UA-1 with a
// title, a form field, a QR code and what it holds, and with --text its
// page's text.
const inspected = "PDF 1.5, 1 page\n" +
	"  page 1  letter, 215.9 by 279.4 mm\n" +
	"\n" +
	"  title     Ticket T-1\n" +
	"  author    none\n" +
	"  subject   none\n" +
	"  keywords  none\n" +
	"  lang      en\n" +
	"  created   2026-12-03T09:00:00Z\n" +
	"  password  none\n" +
	"  pdfa      2b, output intent sRGB IEC61966-2.1\n" +
	"  pdfua     1\n" +
	"  tagged    yes, 5 structure elements\n" +
	"  outline   1 entry\n" +
	"  links     0 to the web, 0 within\n" +
	"  colour    DeviceRGB, DeviceGray\n" +
	"\n" +
	"  fonts (4)\n" +
	"    Liberation Serif 700 normal  HGPYOF+LiberationSerif-Bold  embedded, truetype, subset\n" +
	"    Liberation Serif 400 normal  QXESXG+LiberationSerif       embedded, truetype, subset\n" +
	"    Liberation Sans 400 normal   XQIHHI+LiberationSans        embedded, truetype, subset\n" +
	"    Helvetica 400 normal         Helvetica                    not embedded: the fields' typing font, which PDF/A allows\n" +
	"\n" +
	"  fields (1)\n" +
	"    seat  text  page 1\n" +
	"\n" +
	"  images (1)\n" +
	"    page 1  svg.qr  svg, 20 by 20 mm, qr holds \"https://example.com/t/T-1\"\n"

func TestInspectSaysWhatThePDFHolds(t *testing.T) {
	dir := files(t, map[string]string{"ticket.html": "<h1>Ticket</h1>"})
	s := serveRecordings(t, "validate_report")
	r := in(s, dir).run(table, "inspect", "ticket.html", "--text", "--pdfa", "2b")
	want := inspected + "\ntext of page 1:\n  Ticket T-1\n\n  Seat D14\n"
	if r.code != exitOK || r.stdout != want {
		t.Errorf("exit %d, stdout:\n%s\nwant:\n%s", r.code, r.stdout, want)
	}
	if len(s.sent) != 1 || s.sent[0].path != "/v1/validate" || !strings.Contains(s.sent[0].body, `"pdfa":"2b","text":true`) {
		t.Errorf("sent %+v", s.sent)
	}

	// Without --text, no text is asked for; --json has the report as the
	// server gave it, and no page map, which is validate's.
	s = serveRecordings(t, "validate_report")
	r = in(s, dir).run(table, "inspect", "ticket.html", "--json")
	if len(s.sent) != 1 || strings.Contains(s.sent[0].body, `"text"`) {
		t.Errorf("sent %+v", s.sent)
	}
	var got struct {
		Command string
		Report  json.RawMessage
		PageMap json.RawMessage `json:"page_map"`
	}
	var rec struct{ Report json.RawMessage }
	if err := json.Unmarshal(apitest.Load(t, "validate_report").Body, &rec); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil || got.Command != "inspect" || string(got.Report) != string(rec.Report) || got.PageMap != nil {
		t.Errorf("--json: %v\n%s", err, r.stdout)
	}
}

// A document that would not be made is said as validate says it, and
// stdout has nothing.
func TestInspectOfADocumentThatWouldNotBeMade(t *testing.T) {
	dir := files(t, map[string]string{"a.html": "<p>{% if x %}"})
	r := in(serveRecordings(t, "validate_invalid"), dir).run(table, "inspect", "a.html")
	if r.code != exitcode.MalformedInput.Int() || r.stdout != "" || !strings.Contains(r.stderr, "(template_invalid)") {
		t.Errorf("%+v", r)
	}
	dir = files(t, map[string]string{"r.json": `{"html": "<p>x</p>", "format": "png"}`})
	r = in(serveRecordings(t, "validate_report"), dir).run(table, "inspect", "r.json")
	if r.code != exitcode.Usage.Int() || !strings.Contains(r.stderr, "a PNG is a picture") {
		t.Errorf("a PNG: %+v", r)
	}
}

// recordedReport is the report a recording holds, as --json writes it.
func recordedReport(t *testing.T, name string) string {
	t.Helper()
	var rec struct{ Report json.RawMessage }
	if err := json.Unmarshal(apitest.Load(t, name).Body, &rec); err != nil || rec.Report == nil {
		t.Fatalf("%s has no report: %v", name, err)
	}
	return string(rec.Report)
}

// render, merge and validate carry the report in --json too.
func TestTheJSONOfAVerdictCarriesTheReport(t *testing.T) {
	dir := files(t, map[string]string{"ticket.html": "<h1>Ticket</h1>"})
	r := in(serveRecordings(t, "validate_report"), dir).run(table, "validate", "ticket.html", "--json")
	if !strings.Contains(r.stdout, `"report":{"pages":[{"first":1,`) {
		t.Errorf("validate --json:\n%s", r.stdout)
	}
}

// validate_document with report says what the PDF holds after the
// verdict, as inspect prints it; with text it asks for and says each
// page's text too. Neither goes to the server as itself.
func TestValidateDocumentSaysWhatThePDFHolds(t *testing.T) {
	dir := files(t, map[string]string{"ticket.html": "<h1>Ticket</h1>"})
	srv := serveRecordings(t, "validate_report", "validate_report")
	c := startMCP(t, srv.url, dir)
	text, isError := c.text("validate_document", `{"path":"ticket.html","report":true}`)
	if isError || !strings.HasPrefix(text, "valid, 1 page, letter (default)\n") || !strings.Contains(text, "\nWhat the PDF holds:\n"+inspected) {
		t.Errorf("report: isError %v, text:\n%s", isError, text)
	}
	text, _ = c.text("validate_document", `{"path":"ticket.html","text":true}`)
	if !strings.HasSuffix(text, "\ntext of page 1:\n  Ticket T-1\n\n  Seat D14\n") {
		t.Errorf("text:\n%s", text)
	}
	if len(srv.sent) != 2 || strings.Contains(srv.sent[0].body, `"report"`) || strings.Contains(srv.sent[0].body, `"text"`) || !strings.Contains(srv.sent[1].body, `"text":true`) {
		t.Errorf("sent %+v", srv.sent)
	}
}
