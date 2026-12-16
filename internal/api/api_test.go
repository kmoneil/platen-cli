package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/exitcode"
)

// seen is one request as the fake server received it.
type seen struct {
	method, path string
	header       http.Header
	body         string
}

// fake is a server that answers with recordings, in order, one a request,
// repeating the last, and keeps what it was sent. The client it returns
// never really sleeps: its waits are kept instead.
type fake struct {
	t      *testing.T
	client *Client
	mu     sync.Mutex
	seen   []seen
	slept  []time.Duration
	waits  []Wait
}

func serve(t *testing.T, names ...string) *fake {
	t.Helper()
	f := &fake{t: t}
	answers := make([]apitest.Recording, len(names))
	for i, n := range names {
		answers[i] = apitest.Load(t, n)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.seen = append(f.seen, seen{r.Method, r.URL.Path, r.Header.Clone(), string(body)})
		a := answers[min(len(f.seen), len(answers))-1]
		f.mu.Unlock()
		a.Write(w)
	}))
	t.Cleanup(srv.Close)
	f.client = New(srv.URL, UserAgent("test"))
	f.client.Sleep = func(_ context.Context, d time.Duration) error {
		f.slept = append(f.slept, d)
		return nil
	}
	f.client.OnWait = func(w Wait) { f.waits = append(f.waits, w) }
	return f
}

func intp(n int) *int { return &n }

// hello is the body the clean recordings were made with. The client sends
// a body as it stands, so what it holds does not matter to these tests.
const hello = `{"html":"<h1>Invoice 0042</h1>","document":{"created_at":"2026-12-03T09:00:00Z"}}`

var ctx = context.Background()

// asRecorded is what every recorded answer of render and validate says of
// the limits: scripts/record.sh writes these numbers in place of the day's.
var asRecorded = []RateLimit{{"minute", 4, 6 * time.Second}, {"day", 12, 28702 * time.Second}}

func TestRenderSendsTheBodyAsItStandsAndReadsThePDF(t *testing.T) {
	f := serve(t, "render_clean")
	// Written oddly on purpose: the body goes as it was built.
	body := "  {\"html\" : \"<h1>Invoice 0042</h1>\",\n\t\"document\":{\"created_at\":\"2026-12-03T09:00:00Z\"} }\n"
	a, err := f.client.Render(ctx, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(a.Bytes, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(a.Bytes), []byte("%%EOF")) {
		t.Errorf("the bytes do not open and close as a PDF: %q", a.Bytes[:min(8, len(a.Bytes))])
	}
	if a.Format != "pdf" || a.Pages != 1 || len(a.Bytes) != 6602 || a.Page != 0 || a.Width != 0 || len(a.Warnings) != 0 || a.WarningsDropped != 0 {
		t.Errorf("answer: %s, %d pages, %d bytes, page %d, %d wide, %d warnings", a.Format, a.Pages, len(a.Bytes), a.Page, a.Width, len(a.Warnings))
	}
	if a.SHA256 != "27d32c772d53816805fbcbb13448918c1fcbe10b449a2764cc137e5b923d26ed" {
		t.Errorf("sha256 %s", a.SHA256)
	}
	if want := apitest.Load(t, "render_clean").Renderer(); a.RenderMs != 12 || want == "" || a.Renderer != want {
		t.Errorf("render_ms %d, renderer %q", a.RenderMs, a.Renderer)
	}
	if !reflect.DeepEqual(a.Limits, asRecorded) {
		t.Errorf("limits %+v, want %+v", a.Limits, asRecorded)
	}
	if len(f.seen) != 1 {
		t.Fatalf("%d requests, want 1", len(f.seen))
	}
	got := f.seen[0]
	if got.method != "POST" || got.path != "/v1/render" {
		t.Errorf("sent %s %s", got.method, got.path)
	}
	if got.body != body {
		t.Errorf("body:\n%q\nwant it as it was given:\n%q", got.body, body)
	}
	for k, v := range map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json",
		"User-Agent":   UserAgent("test"),
	} {
		if got.header.Get(k) != v {
			t.Errorf("%s: %q, want %q", k, got.header.Get(k), v)
		}
	}
	if got.header.Get("Authorization") != "" {
		t.Error("a key was sent, and there are none yet")
	}
}

// The two warnings the flawed recordings carry: one with a place in the
// HTML, and one from the draw with none.
func wantFlawed(t *testing.T, got []Warning) {
	t.Helper()
	want := []Warning{
		{Code: "field_missing", Message: "the data has no invoice.numbr; nothing was printed for it", Subject: "invoice.numbr", Line: intp(1), Column: intp(16)},
		{Code: "resource_not_found", Message: "logo.png is not one of the request's files, so nothing was drawn for it", Subject: "logo.png"},
	}
	if !reflect.DeepEqual(got, want) {
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		t.Errorf("warnings:\n%s\nwant:\n%s", a, b)
	}
}

func TestRenderCarriesEveryWarning(t *testing.T) {
	a, err := serve(t, "render_warnings").client.Render(ctx, []byte(hello))
	if err != nil {
		t.Fatal(err)
	}
	wantFlawed(t, a.Warnings)
	if a.Format != "pdf" || !bytes.HasPrefix(a.Bytes, []byte("%PDF-")) {
		t.Errorf("a document with warnings is still a document: %s", a.Format)
	}
}

func TestRenderOnePageAsAPicture(t *testing.T) {
	a, err := serve(t, "render_png").client.Render(ctx, []byte(hello))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(a.Bytes, []byte("\x89PNG\r\n\x1a\n")) {
		t.Errorf("the bytes do not open as a PNG: % x", a.Bytes[:min(8, len(a.Bytes))])
	}
	if a.Format != "png" || a.Page != 1 || a.Pages != 1 || a.Width != 204 || a.Height != 264 || len(a.Bytes) != 738 {
		t.Errorf("answer: %s, page %d of %d, %dx%d, %d bytes", a.Format, a.Page, a.Pages, a.Width, a.Height, len(a.Bytes))
	}
	if a.SHA256 != "69284ad2efd13d639eb9e4fde684ed74c072c4a61db0d1ab5e2297729cf1ba8c" {
		t.Errorf("sha256 %s", a.SHA256)
	}
}

// An answer whose bytes are not the ones its own hash or size is of was
// changed or cut on the way. It is an error, and no document.
func TestRenderRefusesAnAnswerThatDisagreesWithItself(t *testing.T) {
	pdf := []byte("%PDF-1.4 a document\n%%EOF\n")
	sum := sha256.Sum256(pdf)
	good, b64 := hex.EncodeToString(sum[:]), base64.StdEncoding.EncodeToString(pdf)
	cases := []struct {
		name, body string
		want       string // in the error's detail; "" for no error
	}{
		{"as it should be", fmt.Sprintf(`{"pdf":%q,"pages":1,"size":%d,"sha256":%q}`, b64, len(pdf), good), ""},
		{"the hash in capitals", fmt.Sprintf(`{"pdf":%q,"pages":1,"size":%d,"sha256":%q}`, b64, len(pdf), strings.ToUpper(good)), ""},
		{"no hash and no size said", fmt.Sprintf(`{"pdf":%q,"pages":1}`, b64), ""},
		{"another document's hash", fmt.Sprintf(`{"pdf":%q,"pages":1,"size":%d,"sha256":%q}`, b64, len(pdf), strings.Repeat("0", 64)), "SHA-256"},
		{"a byte lost", fmt.Sprintf(`{"pdf":%q,"pages":1,"size":%d,"sha256":%q}`, b64, len(pdf)+1, good), "bytes"},
		{"a size of nothing", fmt.Sprintf(`{"pdf":%q,"pages":1,"size":0,"sha256":%q}`, b64, good), "bytes"},
		{"no document", `{"pages":1,"warnings":[]}`, "no document"},
		{"an empty document", `{"pdf":"","pages":1}`, "no document"},
		{"two documents", fmt.Sprintf(`{"pdf":%q,"png":%q,"pages":1}`, b64, b64), "a PDF and a PNG"},
		{"bytes that are not base64", `{"pdf":"not base64!","pages":1}`, "not with the JSON of a platen answer"},
	}
	for _, c := range cases {
		client, _ := handler(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, c.body)
		})
		a, err := client.Render(ctx, []byte(hello))
		if c.want == "" {
			if err != nil || a.SHA256 != good || !bytes.Equal(a.Bytes, pdf) {
				t.Errorf("%s: %v, %+v", c.name, err, a)
			}
			continue
		}
		var te *TransportError
		if !errors.As(err, &te) || te.Status != 200 || !strings.Contains(te.Detail, c.want) || a != nil {
			t.Errorf("%s: got %T %v, want a TransportError that says %q", c.name, err, err, c.want)
		}
	}
}

func TestValidate(t *testing.T) {
	f := serve(t, "validate_clean")
	v, err := f.client.Validate(ctx, []byte(hello))
	if err != nil {
		t.Fatal(err)
	}
	if !v.Valid || v.Refused != nil || len(v.Warnings) != 0 || v.Pages != 1 || v.RenderMs != 12 || v.Renderer == "" {
		t.Errorf("clean: %+v", v)
	}
	if !reflect.DeepEqual(v.Limits, asRecorded) {
		t.Errorf("limits %+v", v.Limits)
	}
	if got := f.seen[0]; got.method != "POST" || got.path != "/v1/validate" || got.body != hello {
		t.Errorf("sent %s %s %s", got.method, got.path, got.body)
	}

	v, err = serve(t, "validate_warnings").client.Validate(ctx, []byte(hello))
	if err != nil || !v.Valid || v.Refused != nil {
		t.Fatalf("warnings: %+v, %v", v, err)
	}
	wantFlawed(t, v.Warnings)
}

// A verdict that is not valid is an answer, not an error: status 200, and
// the refusal a render would get, with its place.
func TestValidateGivesTheRefusalARenderWouldGet(t *testing.T) {
	v, err := serve(t, "validate_invalid").client.Validate(ctx, []byte(hello))
	if err != nil {
		t.Fatal(err)
	}
	want := &Refused{
		Code: "template_invalid", Title: "The template is not valid Liquid",
		Detail: "html, line 2, column 10: if is never closed: endif is missing",
		Line:   intp(2), Column: intp(10),
	}
	if v.Valid || !reflect.DeepEqual(v.Refused, want) || v.Pages != 0 {
		t.Errorf("verdict: valid %t, %+v, %d pages", v.Valid, v.Refused, v.Pages)
	}
	// And the render of the same body says the same.
	_, err = serve(t, "template_invalid").client.Render(ctx, []byte(hello))
	var p *Problem
	if !errors.As(err, &p) {
		t.Fatalf("got %T %v", err, err)
	}
	if p.Code != want.Code || p.Title != want.Title || p.Detail != want.Detail || !reflect.DeepEqual(p.Line, want.Line) || !reflect.DeepEqual(p.Column, want.Column) {
		t.Errorf("the render's problem %+v is not the verdict's %+v", p, want)
	}
}

func TestAVerdictWithNoReasonIsNotOne(t *testing.T) {
	c, _ := handler(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"valid":false,"error":null,"warnings":[]}`)
	})
	_, err := c.Validate(ctx, []byte(hello))
	var te *TransportError
	if !errors.As(err, &te) || !strings.Contains(te.Detail, "no reason") {
		t.Errorf("got %T %v", err, err)
	}
}

func TestGetCapabilities(t *testing.T) {
	f := serve(t, "capabilities")
	raw, keep, err := f.client.Get(ctx, "/v1/capabilities")
	if err != nil {
		t.Fatal(err)
	}
	if keep != time.Hour {
		t.Errorf("may be kept %s, want the hour its Cache-Control gives", keep)
	}
	if got := f.seen[0]; got.method != "GET" || got.path != "/v1/capabilities" || got.body != "" || got.header.Get("Content-Type") != "" {
		t.Errorf("sent %s %s %q", got.method, got.path, got.body)
	}
	if !bytes.Equal(raw, apitest.Load(t, "capabilities").Body) {
		t.Error("the answer is not as it came")
	}
	// The answer is the server's list of its own codes: the exit table
	// knows each one, so a code added there fails here until it is placed.
	var caps struct {
		Errors []struct {
			Code string `json:"code"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &caps); err != nil {
		t.Fatal(err)
	}
	var served []string
	for _, e := range caps.Errors {
		served = append(served, e.Code)
	}
	slices.Sort(served)
	if known := exitcode.Problems(); !reflect.DeepEqual(served, known) {
		t.Errorf("the server lists these codes:\n%v\nand the exit table knows these:\n%v", served, known)
	}
}

func TestGetWantsAnObject(t *testing.T) {
	for _, body := range []string{`[1,2]`, `"text"`, `null`} {
		c, _ := handler(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		})
		_, _, err := c.Get(ctx, "/templates/invoice.json")
		var te *TransportError
		if !errors.As(err, &te) || !strings.Contains(te.Detail, "/templates/invoice.json is not a JSON object") {
			t.Errorf("%s: got %T %v", body, err, err)
		}
	}
}

func TestMaxAge(t *testing.T) {
	for header, want := range map[string]time.Duration{
		"public, max-age=3600":          time.Hour,
		"max-age=60":                    time.Minute,
		`max-age="60"`:                  time.Minute,
		"no-store":                      0,
		"max-age=3600, no-cache":        0,
		"":                              0,
		"public":                        0,
		"max-age=-5":                    0,
		"max-age=soon":                  0,
		"max-age=99999999999999999999":  maxDeltaSeconds * time.Second,
		"MAX-AGE=10":                    10 * time.Second,
		"max-age=4294967296":            maxDeltaSeconds * time.Second,
		"s-maxage=10, max-age=20":       20 * time.Second,
		"max-age=0":                     0,
		"private,max-age=5 , immutable": 5 * time.Second,
	} {
		if got := maxAge(header); got != want {
			t.Errorf("maxAge(%q) = %s, want %s", header, got, want)
		}
	}
}

// Every refusal the recordings hold, as the server words it.
func TestProblems(t *testing.T) {
	cases := []struct {
		file          string
		status        int
		code          string
		title, detail string
		retryAfter    int
	}{
		{"invalid_json", 400, "invalid_json", "The body is not valid JSON", "the body, at line 1, column 20", 0},
		{"invalid_request", 422, "invalid_request", "A field is wrong", "tempalte_id is not a field; the fields are html, css, data, locale, time_zone, files, strict, document, format, pdfa, pdfua, forms, text, einvoice, page, scale and draft", 0},
		{"template_invalid", 422, "template_invalid", "The template is not valid Liquid", "html, line 2, column 10: if is never closed: endif is missing", 0},
		{"strict_failed", 422, "strict_failed", "The document has warnings, and strict is set", "strict is set and the document has 1 warning, so it was not made", 0},
		{"quota_exhausted.byhand", 429, "quota_exhausted", "Out of documents for now", "without an account, an address makes 20 documents a day; try again in 7 h 59 min", 28702},
		{"render_failed.byhand", 500, "render_failed", "The document could not be drawn", "the renderer stopped part way through this document", 0},
	}
	for _, c := range cases {
		f := serve(t, c.file)
		f.client.Retries = 0
		_, err := f.client.Render(ctx, []byte(hello))
		var p *Problem
		if !errors.As(err, &p) {
			t.Errorf("%s: got %T %v, want a *Problem", c.file, err, err)
			continue
		}
		if p.Status != c.status || p.Code != c.code || p.Title != c.title || p.Detail != c.detail || p.RetryAfter != c.retryAfter {
			t.Errorf("%s: %+v", c.file, *p)
		}
		if p.Type != "https://pdf.littleguy.dev/docs/errors#"+c.code || p.RequestID != "recorded0request" {
			t.Errorf("%s: type %q, request %q", c.file, p.Type, p.RequestID)
		}
		if p.KeyFrom != "" {
			t.Errorf("%s: a key's place with no key sent: %q", c.file, p.KeyFrom)
		}
		if p.Status/100 == 4 && len(p.Limits) != 2 {
			t.Errorf("%s: limits %+v, want the minute's and the day's", c.file, p.Limits)
		}
	}
}

// strict_failed carries the warnings that stopped the document.
func TestAStrictRefusalCarriesItsWarnings(t *testing.T) {
	_, err := serve(t, "strict_failed").client.Render(ctx, []byte(hello))
	var p *Problem
	if !errors.As(err, &p) {
		t.Fatalf("got %T %v", err, err)
	}
	want := []Warning{{Code: "field_missing", Message: "the data has no invoice.numbr; nothing was printed for it", Subject: "invoice.numbr", Line: intp(1), Column: intp(16)}}
	if !reflect.DeepEqual(p.Warnings, want) || p.WarningsDropped != 0 || p.Line != nil {
		t.Errorf("problem: %+v", *p)
	}
}

func TestAProblemFromTheFrameworkHasNoCode(t *testing.T) {
	_, _, err := serve(t, "not_found").client.Get(ctx, "/v1/nothing-here")
	var p *Problem
	if !errors.As(err, &p) || p.Status != 404 || p.Code != "" || p.Title != "Not Found" || p.Type != "about:blank" {
		t.Errorf("got %#v", err)
	}
}

// A spent day is never asked again, whatever wait it names: a short one
// would spend the retries and still make nothing.
func TestASpentDayIsNotAskedAgainHoweverShortItsWait(t *testing.T) {
	spent := apitest.Load(t, "quota_exhausted.byhand")
	spent.Header = spent.Header.Clone()
	spent.Header.Set("Retry-After", "1")
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n++
		spent.Write(w)
	}))
	t.Cleanup(srv.Close)
	c := New(srv.URL, UserAgent("test"))
	c.Sleep = func(context.Context, time.Duration) error { t.Error("waited"); return nil }
	_, err := c.Render(ctx, []byte(hello))
	var p *Problem
	if !errors.As(err, &p) || p.Code != "quota_exhausted" || p.RetryAfter != 1 || n != 1 {
		t.Errorf("got %v after %d requests", err, n)
	}
}

// A connection that breaks part way through an answer is not asked again:
// the document may have been made and counted.
func TestABrokenAnswerIsNotAskedAgain(t *testing.T) {
	c, n := handler(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "5000")
		_, _ = io.WriteString(w, `{"pdf":"JVBERi0x`)
		w.(http.Flusher).Flush()
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			conn.Close()
		}
	})
	c.Sleep = func(context.Context, time.Duration) error { t.Error("waited"); return nil }
	_, err := c.Render(ctx, []byte(hello))
	var te *TransportError
	if !errors.As(err, &te) || *n != 1 {
		t.Errorf("got %T %v after %d requests, want a TransportError after one", err, err, *n)
	}
}

func TestAShortWaitIsSatThroughAndTheRequestSentAgain(t *testing.T) {
	f := serve(t, "rate_limited", "render_clean")
	a, err := f.client.Render(ctx, []byte(hello))
	if err != nil || a == nil {
		t.Fatalf("after one wait: %v", err)
	}
	if len(f.seen) != 2 || f.seen[0].body != f.seen[1].body {
		t.Errorf("%d requests, want the same one twice", len(f.seen))
	}
	if len(f.slept) != 1 || f.slept[0] != 2*time.Second {
		t.Errorf("slept %v, want the 2 s the server asked for", f.slept)
	}
	if len(f.waits) != 1 || f.waits[0].Try != 1 || f.waits[0].Of != DefaultRetries || f.waits[0].After != 2*time.Second || f.waits[0].Problem.Code != "rate_limited" {
		t.Errorf("OnWait was told %+v", f.waits)
	}

	// A busy server is waited on the same way.
	f = serve(t, "overloaded.byhand", "validate_clean")
	if _, err := f.client.Validate(ctx, []byte(hello)); err != nil || len(f.seen) != 2 {
		t.Errorf("overloaded then clean: %v after %d requests", err, len(f.seen))
	}
}

func TestWaitingHasAnEnd(t *testing.T) {
	f := serve(t, "rate_limited")
	_, err := f.client.Render(ctx, []byte(hello))
	var p *Problem
	if !errors.As(err, &p) || p.Code != "rate_limited" || p.RetryAfter != 2 {
		t.Fatalf("got %v, want the server's rate_limited with its wait", err)
	}
	if len(f.seen) != 1+DefaultRetries || len(f.slept) != DefaultRetries {
		t.Errorf("%d requests and %d waits; want %d and %d", len(f.seen), len(f.slept), 1+DefaultRetries, DefaultRetries)
	}

	f = serve(t, "rate_limited")
	f.client.Retries = 0
	if _, err := f.client.Render(ctx, []byte(hello)); err == nil || len(f.seen) != 1 || len(f.slept) != 0 {
		t.Errorf("with no retries: %v after %d requests and %d waits", err, len(f.seen), len(f.slept))
	}
}

func TestOnlyAShortWaitTheServerNamedIsSatThrough(t *testing.T) {
	for _, name := range []string{
		"quota_exhausted.byhand", // a spent day is the caller's to decide
		"render_failed.byhand",   // a failure that names no wait
		"invalid_request",        // asking again changes nothing
		"html_502.byhand",        // not the server's answer at all
	} {
		f := serve(t, name)
		if _, err := f.client.Render(ctx, []byte(hello)); err == nil {
			t.Errorf("%s: no error", name)
		}
		if len(f.seen) != 1 || len(f.slept) != 0 {
			t.Errorf("%s: %d requests and %d waits; want one request and no wait", name, len(f.seen), len(f.slept))
		}
	}
}

func TestAnInterruptedWaitStops(t *testing.T) {
	f := serve(t, "rate_limited")
	f.client.Sleep = func(context.Context, time.Duration) error { return context.Canceled }
	_, err := f.client.Render(ctx, []byte(hello))
	var te *TransportError
	if !errors.As(err, &te) || !errors.Is(err, context.Canceled) || len(f.seen) != 1 {
		t.Errorf("got %T %v after %d requests", err, err, len(f.seen))
	}
}

func TestAnAnswerThatIsNotTheServersIsNotAProblem(t *testing.T) {
	cases := []struct {
		file   string
		status int
		holds  string
	}{
		{"html_502.byhand", 502, `"pdf.littleguy.dev | 502: Bad gateway"`},
		// A proxy's 403 page is not the server turning a key down.
		{"html_403.byhand", 403, `"Just a moment..."`},
	}
	for _, c := range cases {
		_, err := serve(t, c.file).client.Render(ctx, []byte(hello))
		var te *TransportError
		if !errors.As(err, &te) {
			t.Errorf("%s: got %T (%v), want a *TransportError", c.file, err, err)
			continue
		}
		if te.Status != c.status || !strings.Contains(te.Detail, c.holds) || !strings.Contains(te.Detail, "not with an answer of platen's") {
			t.Errorf("%s: status %d, detail %q", c.file, te.Status, te.Detail)
		}
		if strings.ContainsAny(te.Detail, "\n<") {
			t.Errorf("%s: the page itself is in the detail: %q", c.file, te.Detail)
		}
	}
}

// handler is a client against a server that answers as fn says.
func handler(t *testing.T, fn http.HandlerFunc) (*Client, *int) {
	t.Helper()
	n := new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*n++
		fn(w, r)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, UserAgent("test")), n
}

func TestARedirectIsReportedAndNotFollowed(t *testing.T) {
	c, n := handler(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example/v1/render", http.StatusMovedPermanently)
	})
	_, err := c.Render(ctx, []byte(hello))
	var te *TransportError
	if !errors.As(err, &te) || te.Status != 301 || *n != 1 {
		t.Fatalf("got %T %v after %d requests", err, err, *n)
	}
	for _, part := range []string{"https://elsewhere.example/v1/render", EnvBaseURL, "does not redirect"} {
		if !strings.Contains(te.Detail, part) {
			t.Errorf("detail lacks %q: %s", part, te.Detail)
		}
	}
}

func TestA200ThatIsNotADocumentIsNotOne(t *testing.T) {
	c, _ := handler(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<html><title>Welcome</title></html>")
	})
	_, err := c.Render(ctx, []byte(hello))
	var te *TransportError
	if !errors.As(err, &te) || te.Status != 200 || !strings.Contains(te.Detail, `"Welcome"`) {
		t.Errorf("a page: got %T %v", err, err)
	}
}

func TestNoAnswerInTime(t *testing.T) {
	release := make(chan struct{})
	c, _ := handler(t, func(http.ResponseWriter, *http.Request) { <-release })
	defer close(release)
	c.Timeout = 50 * time.Millisecond
	_, err := c.Render(ctx, []byte(hello))
	var te *TransportError
	if !errors.As(err, &te) || te.Status != 0 || !strings.Contains(te.Detail, "no answer from 127.0.0.1") || !strings.Contains(te.Detail, "within 50ms") {
		t.Errorf("got %T %v", err, err)
	}
}

func TestNoServerThere(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	_, err := New(url, UserAgent("test")).Validate(ctx, []byte(hello))
	var te *TransportError
	if !errors.As(err, &te) || te.Status != 0 || !strings.Contains(te.Detail, "could not be reached") || te.Err == nil {
		t.Errorf("got %T %v", err, err)
	}
	if strings.Contains(te.Detail, "Post \"") {
		t.Errorf("the detail repeats the request line: %s", te.Detail)
	}
}

func TestAnInterruptStopsTheRequest(t *testing.T) {
	release := make(chan struct{})
	c, _ := handler(t, func(http.ResponseWriter, *http.Request) { <-release })
	defer close(release)
	cancelled, cancel := context.WithCancel(ctx)
	time.AfterFunc(30*time.Millisecond, cancel)
	_, err := c.Render(cancelled, []byte(hello))
	var te *TransportError
	if !errors.As(err, &te) || !errors.Is(err, context.Canceled) || !strings.Contains(te.Detail, "interrupted") {
		t.Errorf("got %T %v", err, err)
	}
}

func TestAuthorizeSeesEveryRequestAndCanStopOne(t *testing.T) {
	f := serve(t, "rate_limited", "validate_clean")
	f.client.Authorize = func(r *http.Request) (string, error) {
		r.Header.Set("Authorization", "Bearer k")
		return "the test", nil
	}
	if _, err := f.client.Validate(ctx, []byte(hello)); err != nil {
		t.Fatal(err)
	}
	for i, s := range f.seen {
		if s.header.Get("Authorization") != "Bearer k" {
			t.Errorf("request %d went without what Authorize added", i)
		}
	}

	f = serve(t, "validate_clean")
	refused := errors.New("no key over plain http")
	f.client.Authorize = func(*http.Request) (string, error) { return "", refused }
	if _, err := f.client.Validate(ctx, []byte(hello)); !errors.Is(err, refused) || len(f.seen) != 0 {
		t.Errorf("got %v after %d requests; want Authorize's error and nothing sent", err, len(f.seen))
	}
}

func TestResolveBaseURL(t *testing.T) {
	good := map[string]string{
		"":                            DefaultBaseURL,
		"  ":                          DefaultBaseURL,
		"http://127.0.0.1:4000":       "http://127.0.0.1:4000",
		"http://127.0.0.1:4000/":      "http://127.0.0.1:4000",
		" https://pdf.example ":       "https://pdf.example",
		"https://example.com/platen/": "https://example.com/platen",
	}
	for in, want := range good {
		if got, err := ResolveBaseURL(in); err != nil || got != want {
			t.Errorf("ResolveBaseURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"127.0.0.1:4000", "pdf.littleguy.dev", "ftp://example.com", "https://", "http://[::1",
		"https://example.com?x=1", "https://example.com#top", "https://user:pass@example.com",
	} {
		got, err := ResolveBaseURL(in)
		if err == nil || got != "" || !strings.Contains(err.Error(), EnvBaseURL) {
			t.Errorf("ResolveBaseURL(%q) = %q, %v; want an error that names %s", in, got, err, EnvBaseURL)
		}
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	cases := map[string]int{
		"":                              0,
		"2":                             2,
		" 3600 ":                        3600,
		"0":                             0,
		"-5":                            0,
		"soon":                          0,
		"Wed, 02 Dec 2026 12:00:20 GMT": 20,
		"Wed, 02 Dec 2026 11:59:00 GMT": 0,
		// Past 2^31 s, a wait is 2^31 s: a date in 2700 came back as
		// minus 292 years (t35), and 9223372037 s overflows as a Duration.
		"Wed, 01 Oct 2700 00:00:00 GMT": maxDeltaSeconds,
		"2147483647":                    maxDeltaSeconds - 1,
		"2147483648":                    maxDeltaSeconds,
		"9223372037":                    maxDeltaSeconds,
		"18446744074":                   maxDeltaSeconds,
		"99999999999999999999":          maxDeltaSeconds,
		"-99999999999999999999":         0,
	}
	for header, want := range cases {
		if got := retryAfter(header, now); got != want {
			t.Errorf("retryAfter(%q) = %d, want %d", header, got, want)
		}
	}
	if got := retryAfter("Wed, 02 Dec 2026 12:00:01 GMT", now.Add(600*time.Millisecond)); got != 1 {
		t.Errorf("a wait of 0.4 s reads as %d s, want 1", got)
	}
}

func TestExcerpt(t *testing.T) {
	cases := map[string]string{
		"<html><head><TITLE> 502 &amp; Bad\n gateway </TITLE></head></html>": `"502 & Bad gateway"`,
		"\n\n  upstream connect error  \nmore":                               `"upstream connect error"`,
		"":                                                                   "an empty body",
		" \n\t\n":                                                            "an empty body",
		"\xff\xfe\x00":                                                       "3 bytes that are not text",
		"<title></title>plain":                                               `"<title></title>plain"`,
		strings.Repeat("x", 200):                                             `"` + strings.Repeat("x", 120) + `"...`,
		"line with \x1b[31mcolour\x1b[0m end":                                `"line with \x1b[31mcolour\x1b[0m end"`,
		// Letters whose lowercase is shorter or longer move nothing: the
		// title is found where it is.
		strings.Repeat("İ", 10) + "<title>Gateway</title>": `"Gateway"`,
		strings.Repeat("Ⱥ", 10) + "<TITLE>Gateway</TITLE>": `"Gateway"`,
		"<title>İstanbul Ⱥ</title>":                        `"İstanbul Ⱥ"`,
	}
	for in, want := range cases {
		if got := excerpt([]byte(in)); got != want {
			t.Errorf("excerpt(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestUserAgent(t *testing.T) {
	ua := UserAgent("0.1.0")
	if !strings.HasPrefix(ua, "platen-cli/0.1.0 (") || !strings.HasSuffix(ua, ")") || !strings.Contains(ua, "/") {
		t.Errorf("UserAgent = %q", ua)
	}
}

func TestARefusalSaysWhereTheKeySentCameFrom(t *testing.T) {
	f := serve(t, "unauthorized")
	f.client.Authorize = func(r *http.Request) (string, error) {
		r.Header.Set("Authorization", "Bearer k")
		return "PLATEN_KEY", nil
	}
	_, err := f.client.Validate(ctx, []byte(hello))
	var p *Problem
	if !errors.As(err, &p) || p.Status != http.StatusUnauthorized || p.KeyFrom != "PLATEN_KEY" {
		t.Errorf("got %#v", err)
	}
	// With no key sent, it says none was.
	f = serve(t, "unauthorized")
	_, err = f.client.Validate(ctx, []byte(hello))
	if !errors.As(err, &p) || p.KeyFrom != "" {
		t.Errorf("got %#v", err)
	}
}

// A short wait is one a 429 or a 503 names, of MaxWait or less, counted
// in seconds: 9223372037 s and 18446744074 s overflowed as a Duration into
// a wait of less than none and of 290 ms, and were sat through and asked
// again (t35).
func TestShortWait(t *testing.T) {
	for _, c := range []struct {
		status, after int
		want          bool
	}{
		{429, 1, true},
		{503, 10, true},
		{429, 11, false},
		{429, 0, false},
		{400, 5, false},
		{429, maxDeltaSeconds, false},
		{429, 9223372037, false},
		{503, 18446744074, false},
	} {
		p := &Problem{Status: c.status, RetryAfter: c.after}
		if got := p.shortWait(); got != c.want {
			t.Errorf("%d with Retry-After %d: shortWait %v, want %v", c.status, c.after, got, c.want)
		}
	}
}
