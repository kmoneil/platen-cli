// Package api is the one place that talks to the platen server: the
// requests it makes, the answers it reads, and the errors a failure comes
// back as.
//
// The server is the authority. Nothing here copies its limits or second
// guesses its answers: a body is sent as it was built, and is never read or
// reshaped here, and a refusal is handed back in the server's own words as
// a *Problem. What never became an answer of the server's (no network, a
// timeout, a proxy's error page) is a *TransportError.
//
// Nothing of a body or an answer is logged or kept.
package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is where platen lives.
const DefaultBaseURL = "https://pdf.littleguy.dev"

// EnvBaseURL names the environment variable that points the client at
// another server: a dev server (http://127.0.0.1:4000) or a test's.
const EnvBaseURL = "PLATEN_URL"

const (
	// DefaultTimeout is how long one request may take, start to finish.
	// The longest any plan gives a document to draw is 15 s, so an answer
	// that has not come in a minute is not coming.
	DefaultTimeout = 60 * time.Second
	// DefaultRetries is how many times a request the server asked to wait
	// on is sent again.
	DefaultRetries = 2
	// MaxWait is the longest wait the client sits through by itself. A
	// longer one (the hours of a day's quota) is the caller's to decide.
	MaxWait = 10 * time.Second

	// The most bytes read of an answer: a document in base64, with room
	// to spare; an error is a few hundred bytes, and a proxy's error page
	// a few thousand.
	maxAnswer  = 256 << 20
	maxProblem = 1 << 20
)

// Client talks to one platen server.
type Client struct {
	// BaseURL is the server's address with no slash at its end.
	BaseURL string
	// UserAgent says who is calling. See UserAgent.
	UserAgent string
	// Timeout is how long one request may take, each try counted alone.
	Timeout time.Duration
	// Retries is how many times a request is sent again after a 429 or 503
	// that says to wait MaxWait or less. 0 sends each request once.
	Retries int
	// OnWait, when set, is told of each wait before it starts.
	OnWait func(Wait)
	// OnRateLimits, when set, is told what each answer's RateLimit header
	// said, a refusal's as well as a document's, as soon as it is read:
	// a run of several paces itself by it.
	OnRateLimits func([]RateLimit)
	// Authorize, when set, is called with each request before it is sent
	// and may add the caller's key to it. It returns where the key came
	// from ("" for no key), which a refusal carries as KeyFrom. An error
	// stops the request.
	Authorize func(*http.Request) (from string, err error)
	// HTTP sends the requests. New gives it one that follows no redirects.
	HTTP *http.Client
	// Sleep is the wait before a request is sent again: d, or less with
	// the context's error when ctx ends. nil is the real clock's, the
	// package's Sleep; the CLI gives its own, so a test of a wait need
	// not sit through it.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Wait is one pause before a request is sent again.
type Wait struct {
	// After is how long the server asked for.
	After time.Duration
	// Try is which resend this will be, from 1, and Of how many may be made.
	Try, Of int
	// Problem is the answer that asked for the wait.
	Problem *Problem
}

// New is a client for the server at baseURL (see ResolveBaseURL), calling
// itself userAgent, with the default timeout and retries.
func New(baseURL, userAgent string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 10 * time.Second
	transport.TLSClientConfig = tlsConfig()
	return &Client{
		BaseURL:   baseURL,
		UserAgent: userAgent,
		Timeout:   DefaultTimeout,
		Retries:   DefaultRetries,
		HTTP: &http.Client{
			Transport: transport,
			// The API never redirects. An answer that does comes from
			// something in between, or from a PLATEN_URL that is nearly
			// right (http for https), and following it would turn a POST
			// into a GET and could carry a key to another host. It is
			// reported instead, with where it pointed.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// UserAgent is how platen names itself to the server:
// "platen-cli/0.1.0 (darwin/arm64)".
func UserAgent(version string) string {
	return "platen-cli/" + version + " (" + runtime.GOOS + "/" + runtime.GOARCH + ")"
}

// ResolveBaseURL is the server's address: fromEnv, the value of
// PLATEN_URL, when it is set, and the public server otherwise. The
// address is returned with no slash at its end.
func ResolveBaseURL(fromEnv string) (string, error) {
	if strings.TrimSpace(fromEnv) == "" {
		return DefaultBaseURL, nil
	}
	raw := strings.TrimSpace(fromEnv)
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "", fmt.Errorf("%s is %q, which is not a URL: %v", EnvBaseURL, raw, err)
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("%s is %q; it must start with http:// or https://", EnvBaseURL, raw)
	case u.Host == "":
		return "", fmt.Errorf("%s is %q, which names no host", EnvBaseURL, raw)
	case u.RawQuery != "" || u.Fragment != "" || u.User != nil:
		return "", fmt.Errorf("%s is %q; it is the server's address alone, with no query, fragment or user", EnvBaseURL, raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// Warning is one thing the server found in a document. Line and Column
// are where in the HTML it is, nil for a warning from the draw, which has
// no place in the source.
type Warning struct {
	// Code is stable and is what to branch on: field_missing.
	Code    string `json:"code"`
	Message string `json:"message"`
	// Subject is what the warning is about: a field of the data, a file.
	Subject string `json:"subject"`
	Line    *int   `json:"line"`
	Column  *int   `json:"column"`
	// File is the request's file a warning from a partial is in, by its
	// name in `files`, the innermost where partials include partials, and
	// FileLine and FileColumn its place there; Line and Column are then
	// where html includes it, the outermost include (platen t188). "" and
	// nil for a warning in html or from the draw.
	File       string `json:"file"`
	FileLine   *int   `json:"file_line"`
	FileColumn *int   `json:"file_column"`
	// Document is the document of a merge the warning is of, from 0; nil
	// outside a merge.
	Document *int `json:"document"`
}

// Answer is a document, made.
type Answer struct {
	// Format is "pdf", or "png" for one page as a picture.
	Format string
	// Bytes is the PDF's or the PNG's bytes.
	Bytes []byte
	// SHA256 is the hash of Bytes in hex, worked out here and found equal
	// to the one the server sent.
	SHA256 string
	// Pages is how many pages the document has.
	Pages int
	// Page is the page a PNG shows, from 1, and Width and Height its
	// pixels; 0 for a PDF.
	Page, Width, Height int
	// RenderMs is how long the server took to draw it.
	RenderMs int64
	// Renderer is the server's word for the build that drew it.
	Renderer string
	Warnings []Warning
	// WarningsDropped is how many more warnings there were than are
	// listed.
	WarningsDropped int
	// Sheet is the paper of the first page, or of a PNG's own page, nil
	// when the server said none.
	Sheet *Sheet
	// StandIns is each family the document names that one of another
	// name draws.
	StandIns []StandIn
	// Fallbacks is each family that drew characters none of the fonts the
	// CSS names has.
	Fallbacks []Fallback
	// Report is what the PDF holds, nil for a PNG or when the server said
	// nothing.
	Report *Report
	// Limits is what the answer's RateLimit header said.
	Limits []RateLimit
}

// Sheet is the paper a page is on, as the PDF has it.
type Sheet struct {
	// Name is the size as `@page { size }` names it, nil for a size
	// that has no name.
	Name      *string `json:"name"`
	Landscape bool    `json:"landscape"`
	WidthMM   float64 `json:"width_mm"`
	HeightMM  float64 `json:"height_mm"`
	// Default is whether no @page rule set a size, so the sheet is the
	// one the server draws on without one.
	Default bool `json:"default"`
}

// StandIn is a font family the document names and the family that draws
// it.
type StandIn struct {
	Named  string `json:"named"`
	Family string `json:"family"`
}

// Fallback is a family that drew characters none of the fonts the CSS
// names has, as a browser falls back to another font for them (platen
// t192): `10⁻³` in Liberation Serif draws its `⁻` in Inter. Not a
// warning, since the text is drawn.
type Fallback struct {
	Family string `json:"family"`
	// Characters is the first character of each run of text that fell
	// back to Family, each once in the order met, up to 16: it may have
	// drawn more.
	Characters string `json:"characters"`
}

// PageStart is one page as the document was laid out to it (platen
// t211). An element is named as a warning's subject names one: its tag,
// then its id or classes (section#terms, table.fees), or after the
// nearest element around it with one (div.card p).
type PageStart struct {
	Page int `json:"page"`
	// Starts is the first element that begins on the page, the outermost;
	// nil when none does, as on a page of the rest of a long paragraph.
	Starts *string `json:"starts"`
	// Continues is the element the page goes on with from the page
	// before, broken across the break, the innermost; nil when the page
	// starts afresh.
	Continues *string `json:"continues"`
	// FilledPercent is how much of the page area its content fills, from
	// the top to where it ends, in whole percent: past 100 for an element
	// taller than the page, 0 on a blank page.
	FilledPercent int `json:"filled_percent"`
	// Blank is a page left blank so that the next starts on the side it
	// asks for (break-before: right).
	Blank bool `json:"blank"`
}

// answer is a render's answer as the server writes it: one of pdf and png,
// in base64.
type answer struct {
	PDF             []byte     `json:"pdf"`
	PNG             []byte     `json:"png"`
	Pages           int        `json:"pages"`
	Sheet           *Sheet     `json:"sheet"`
	StandIns        []StandIn  `json:"stand_ins"`
	Fallbacks       []Fallback `json:"fallbacks"`
	Page            int        `json:"page"`
	Width           int        `json:"width"`
	Height          int        `json:"height"`
	Size            *int64     `json:"size"`
	SHA256          string     `json:"sha256"`
	RenderMs        int64      `json:"render_ms"`
	Renderer        string     `json:"renderer"`
	Warnings        []Warning  `json:"warnings"`
	WarningsDropped int        `json:"warnings_dropped"`
	Report          *Report    `json:"report"`
}

// Verdict is what a render of a body would be, nothing made.
type Verdict struct {
	// Valid is whether a render would make a document.
	Valid bool `json:"valid"`
	// Refused is why it would not, nil when Valid.
	Refused *Refused `json:"error"`
	// Warnings is every warning a render would come with.
	Warnings        []Warning `json:"warnings"`
	WarningsDropped int       `json:"warnings_dropped"`
	// Pages is how many pages the document has, 0 when it was not drawn.
	Pages int `json:"pages"`
	// Sheet is the first page's paper, nil when it is not valid,
	// StandIns each family the document names that another draws, and
	// Fallbacks each that drew characters no font the CSS names has.
	Sheet     *Sheet     `json:"sheet"`
	StandIns  []StandIn  `json:"stand_ins"`
	Fallbacks []Fallback `json:"fallbacks"`
	// PageMap is each page laid out, in order: given when Valid, for
	// too_many_pages (every page, past the plan's too) and for
	// strict_failed; empty for any other refusal.
	PageMap []PageStart `json:"page_map"`
	// Report is what the PDF a render would write holds, nil when it is
	// not valid.
	Report *Report `json:"report"`
	// Draft is a page as a picture, marked DRAFT, when the request asked
	// for one with `draft`, or every page on one sheet for `"all"`: nil
	// without it, when not Valid, for a page the document does not have,
	// and for a sheet that fits the plan's pixels at no scale.
	Draft *Draft `json:"draft"`
	// Size and SHA256 are those of the file a render of the same body
	// would answer, nil when it is not valid. With document.created_at
	// set they are the same whenever they are asked for.
	Size     *int64  `json:"size"`
	SHA256   *string `json:"sha256"`
	RenderMs int64   `json:"render_ms"`
	Renderer string  `json:"renderer"`
	// Limits is what the answer's RateLimit header said.
	Limits []RateLimit `json:"-"`
	// RequestID is the server's name for the request, from the answer's
	// X-Request-Id header: a verdict that is not valid is a refusal, and
	// is given with its request as a problem document is.
	RequestID string `json:"-"`
}

// Report is what a PDF holds as the server wrote it (platen t222, t242):
// its pages' boxes, what its Info and catalog say, its fonts, fields,
// links, images and the codes drawn, and with `"text": true` each page's
// text. A PNG has none.
type Report struct {
	// Pages is the document in runs of pages on one size of sheet.
	Pages   []PageRun `json:"pages"`
	Version string    `json:"version"`
	// Encryption is how the file is encrypted when the request gave a
	// password (platen t229), nil for a PDF anyone opens.
	Encryption *Encryption `json:"encryption"`
	// Title, Author, Subject, Keywords and Lang are the file's, nil when
	// it does not say; Created is when it says it was made (ISO 8601).
	Title    *string `json:"title"`
	Author   *string `json:"author"`
	Subject  *string `json:"subject"`
	Keywords *string `json:"keywords"`
	Lang     *string `json:"lang"`
	Created  *string `json:"created"`
	// PDFA is the PDF/A part and conformance it claims ("2b"), PDFUA the
	// PDF/UA part ("1"); nil for none.
	PDFA              *string      `json:"pdfa"`
	PDFUA             *string      `json:"pdfua"`
	Tagged            bool         `json:"tagged"`
	StructureElements int          `json:"structure_elements"`
	OutlineEntries    int          `json:"outline_entries"`
	URILinks          int          `json:"uri_links"`
	InternalLinks     int          `json:"internal_links"`
	Fields            []Field      `json:"fields"`
	Attachments       []Attachment `json:"attachments"`
	Fonts             []Font       `json:"fonts"`
	ColorSpaces       []string     `json:"color_spaces"`
	// OutputIntent is the colour profile a PDF/A is written for, nil for
	// none.
	OutputIntent *string `json:"output_intent"`
	// Images is each image drawn, 64 at most, and ImagesDropped the rest.
	Images        []Image `json:"images"`
	ImagesDropped int     `json:"images_dropped"`
	// Text is each page's text as it is drawn, the first page's first,
	// when the request asked for it with `"text": true`; 1 MB at most,
	// and TextDropped the pages at the end past that.
	Text        []string `json:"text"`
	TextDropped int      `json:"text_dropped"`

	// Raw is the report as the server wrote it, fields this platen does
	// not know of yet with the rest, for --json.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON reads a report and keeps it as it came, in Raw.
func (r *Report) UnmarshalJSON(data []byte) error {
	type plain Report
	var p plain
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*r = Report(p)
	r.Raw = append(json.RawMessage(nil), data...)
	return nil
}

// Encryption is how a PDF with a password is encrypted: the cipher
// ("AES-256") and the standard security handler's revision (6, PDF 2.0's).
type Encryption struct {
	Cipher   string `json:"cipher"`
	Revision int    `json:"revision"`
}

// PageRun is pages First to Last, each on one size of sheet. A box is
// [left, bottom, right, top] in millimetres; TrimBox and BleedBox are nil
// but for a page with @page bleed or marks.
type PageRun struct {
	First      int       `json:"first"`
	Last       int       `json:"last"`
	Name       *string   `json:"name"`
	Landscape  bool      `json:"landscape"`
	WidthMM    float64   `json:"width_mm"`
	HeightMM   float64   `json:"height_mm"`
	MediaBoxMM []float64 `json:"media_box_mm"`
	TrimBoxMM  []float64 `json:"trim_box_mm"`
	BleedBoxMM []float64 `json:"bleed_box_mm"`
}

// Field is a form field a reader fills in: Kind is text, password,
// textarea, checkbox, radio, select or listbox.
type Field struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Page int    `json:"page"`
}

// Attachment is a file inside the PDF: an e-invoice's XML, whose
// Relationship is Data or Alternative.
type Attachment struct {
	Name         string `json:"name"`
	MIME         string `json:"mime"`
	Relationship string `json:"relationship"`
}

// Font is a font as the PDF writes it. Embedding is truetype, cff or
// none, a font the reader must supply. UsedFor is fields for the font a
// reader types a form's fields in and text for every other (platen t256),
// "" from a server older than it.
type Font struct {
	BaseFont         string `json:"base_font"`
	Family           string `json:"family"`
	Weight           int    `json:"weight"`
	Style            string `json:"style"`
	SyntheticBold    bool   `json:"synthetic_bold"`
	SyntheticOblique bool   `json:"synthetic_oblique"`
	Embedding        string `json:"embedding"`
	Subset           bool   `json:"subset"`
	UsedFor          string `json:"used_for"`
}

// Image is one image as drawn, once for each name and size, Drawn the
// times. Kind is raster or svg; Pixels and DPI are a raster's, nil for an
// SVG; SmallestTextPt is an SVG's smallest text as printed.
type Image struct {
	Kind           string   `json:"kind"`
	Subject        string   `json:"subject"`
	Page           int      `json:"page"`
	Drawn          int      `json:"drawn"`
	WidthMM        float64  `json:"width_mm"`
	HeightMM       float64  `json:"height_mm"`
	Pixels         []int    `json:"pixels"`
	DPI            *float64 `json:"dpi"`
	SmallestTextPt *float64 `json:"smallest_text_pt"`
	// Code is what a code the qr or barcode filter drew holds, as a
	// reader decodes it; nil for any other image.
	Code *Code `json:"code"`
}

// Code is a QR code's or a barcode's kind, qr or one the barcode filter
// names, and what a reader decodes from it.
type Code struct {
	Kind    string `json:"kind"`
	Encodes string `json:"encodes"`
}

// Draft is one page of a document as a PNG with DRAFT written over it,
// or every page so marked, side by side on one sheet: for looking at,
// and never the document.
type Draft struct {
	PNG []byte `json:"png"`
	// Page is the page it shows, from 1, and a sheet's first; Width and
	// Height are its pixels.
	Page int `json:"page"`
	// Pages is how many pages it shows, up to 20 for a sheet, and
	// Columns how many of them a row has: 1 and 1 for one page.
	Pages   int `json:"pages"`
	Columns int `json:"columns"`
	// Scale is the one it was drawn at: for a sheet, lowered from the
	// one asked for until the whole of it fits the plan's pixels; for a
	// clip, the one asked or the most up to 4 at which it has no more
	// pixels than the whole page at 1, nor than the plan's.
	Scale  float64 `json:"scale"`
	Width  int     `json:"width"`
	Height int     `json:"height"`
	// Clip is the part of the page drawn when the request asked for one
	// with `clip` (platen t264): the one asked, cut to the page, to the
	// hundredth of a millimetre. Nil without it.
	Clip *Clip `json:"clip"`
}

// Clip is part of a page in millimetres from its top left corner: the
// paper's, not the margin's.
type Clip struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Refused is a verdict's reason: what the problem document of a render
// would say.
type Refused struct {
	Code   string `json:"code"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	// Line and Column are where in the HTML it is, for a template's; for
	// one in a partial, where html includes it, and File, FileLine and
	// FileColumn where in the partial, as a Warning's.
	Line       *int   `json:"line"`
	Column     *int   `json:"column"`
	File       string `json:"file"`
	FileLine   *int   `json:"file_line"`
	FileColumn *int   `json:"file_column"`
}

// Render makes a document: POST /v1/render, asking for the bytes, their
// hash and every warning in one JSON answer. body is the request as
// internal/request built it.
//
// The bytes are hashed here and the hash compared with the server's, and
// their length with the server's `size`: an answer that disagrees with
// itself was changed or cut on the way, and is an error, not a file.
func (c *Client) Render(ctx context.Context, body []byte) (*Answer, error) {
	return c.draw(ctx, "/v1/render", body)
}

// Merge makes one PDF of several documents, in order: POST /v1/merge,
// body {"documents": [...]}, each a /v1/render body. It is answered as a
// render is, and checked as Render checks it; Pages is the file's, and
// each warning's Document says whose it is.
func (c *Client) Merge(ctx context.Context, body []byte) (*Answer, error) {
	return c.draw(ctx, "/v1/merge", body)
}

// draw is Render and Merge: a document asked for at path.
func (c *Client) draw(ctx context.Context, path string, body []byte) (*Answer, error) {
	var a answer
	header, err := c.call(ctx, http.MethodPost, path, body, &a)
	if err != nil {
		return nil, err
	}
	out := &Answer{
		Format: "pdf", Bytes: a.PDF,
		Pages: a.Pages, Page: a.Page, Width: a.Width, Height: a.Height,
		Sheet: a.Sheet, StandIns: a.StandIns, Fallbacks: a.Fallbacks,
		RenderMs: a.RenderMs, Renderer: a.Renderer,
		Warnings: a.Warnings, WarningsDropped: a.WarningsDropped,
		Report: a.Report, Limits: RateLimits(header),
	}
	switch {
	case len(a.PDF) > 0 && len(a.PNG) > 0:
		return nil, badAnswer("the server's answer holds a PDF and a PNG, and a render makes one")
	case len(a.PNG) > 0:
		out.Format, out.Bytes = "png", a.PNG
	case len(a.PDF) == 0:
		return nil, badAnswer("the server's answer holds no document: neither `pdf` nor `png`")
	}
	if a.Size != nil && *a.Size != int64(len(out.Bytes)) {
		return nil, badAnswer(fmt.Sprintf("the server's answer says the document is %d bytes and holds %d; nothing was written", *a.Size, len(out.Bytes)))
	}
	sum := sha256.Sum256(out.Bytes)
	out.SHA256 = hex.EncodeToString(sum[:])
	if a.SHA256 != "" && !strings.EqualFold(a.SHA256, out.SHA256) {
		return nil, badAnswer("the document's bytes do not have the SHA-256 the server's answer gives for them; nothing was written")
	}
	return out, nil
}

func badAnswer(detail string) error {
	return &TransportError{Status: http.StatusOK, Detail: detail}
}

// Validate says what a render of body would be, and makes nothing: POST
// /v1/validate.
func (c *Client) Validate(ctx context.Context, body []byte) (*Verdict, error) {
	var v Verdict
	header, err := c.call(ctx, http.MethodPost, "/v1/validate", body, &v)
	if err != nil {
		return nil, err
	}
	if !v.Valid && v.Refused == nil {
		return nil, badAnswer("the server's verdict is not valid and gives no reason")
	}
	v.Limits = RateLimits(header)
	v.RequestID = header.Get("X-Request-Id")
	return &v, nil
}

// Get is a JSON object the server keeps at path (/v1/capabilities,
// /templates/invoice.json), as it came, and how long the server says it
// may be kept: its Cache-Control max-age, 0 for not at all.
func (c *Client) Get(ctx context.Context, path string) (json.RawMessage, time.Duration, error) {
	var raw json.RawMessage
	header, err := c.call(ctx, http.MethodGet, path, nil, &raw)
	if err != nil {
		return nil, 0, err
	}
	if len(raw) == 0 || raw[0] != '{' {
		return nil, 0, badAnswer("the server's answer for " + path + " is not a JSON object: " + excerpt(raw))
	}
	return raw, maxAge(header.Get("Cache-Control")), nil
}

// maxAge is how long a Cache-Control header lets an answer be kept: its
// max-age, or 0 when it has none or says no-store or no-cache. A max-age
// past 2^31 seconds is taken as 2^31, as RFC 9111 has a cache do, rather
// than overflow a Duration into nonsense.
func maxAge(header string) time.Duration {
	age := time.Duration(0)
	for _, part := range strings.Split(header, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch strings.ToLower(name) {
		case "no-store", "no-cache":
			return 0
		case "max-age":
			if n, err := strconv.ParseUint(strings.Trim(value, `"`), 10, 64); err == nil && n > 0 {
				age = time.Duration(min(n, maxDeltaSeconds)) * time.Second
			} else if errors.Is(err, strconv.ErrRange) {
				age = maxDeltaSeconds * time.Second
			}
		}
	}
	return age
}

// maxDeltaSeconds is the largest max-age or wait read: 2^31, about 68 years.
const maxDeltaSeconds = 1 << 31

// call sends a request, again when the server asks for a short wait, and
// decodes its answer into out. body is nil for a GET.
//
// Only an answer that says nothing was made is sent again. A connection
// that broke part way through an answer is not: the document may have been
// made and counted, and nothing here can tell.
func (c *Client) call(ctx context.Context, method, path string, body []byte, out any) (http.Header, error) {
	for try := 0; ; try++ {
		header, err := c.once(ctx, method, path, body, out)
		var p *Problem
		if !errors.As(err, &p) || try >= c.Retries || !p.shortWait() {
			return header, err
		}
		after := time.Duration(p.RetryAfter) * time.Second
		if c.OnWait != nil {
			c.OnWait(Wait{After: after, Try: try + 1, Of: c.Retries, Problem: p})
		}
		wait := c.Sleep
		if wait == nil {
			wait = Sleep
		}
		if err := wait(ctx, after); err != nil {
			return nil, &TransportError{Detail: "interrupted while waiting to ask again", Err: err}
		}
	}
}

// once sends a request one time, and returns the answer's headers with
// what it decoded.
func (c *Client) once(ctx context.Context, method, path string, body []byte, out any) (http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return nil, &TransportError{Detail: fmt.Sprintf("the request to %s could not be made: %v", c.BaseURL, err), Err: err}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.UserAgent)
	keyFrom := ""
	if c.Authorize != nil {
		from, err := c.Authorize(req)
		if err != nil {
			return nil, err
		}
		keyFrom = from
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, c.unreached(ctx, req, err)
	}
	defer res.Body.Close()
	if c.OnRateLimits != nil {
		if limits := RateLimits(res.Header); len(limits) > 0 {
			c.OnRateLimits(limits)
		}
	}

	if res.StatusCode/100 != 2 {
		err := refusal(res)
		var p *Problem
		if errors.As(err, &p) {
			p.KeyFrom = keyFrom
		}
		return res.Header, err
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	switch {
	case err != nil:
		return nil, c.unreached(ctx, req, err)
	case len(data) > maxAnswer:
		return nil, &TransportError{Status: res.StatusCode, Detail: fmt.Sprintf("the server's answer is larger than %d MB, more than any document is", maxAnswer>>20)}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return nil, &TransportError{Status: res.StatusCode, Detail: "the server answered " + res.Status + ", but not with the JSON of a platen answer: " + excerpt(data)}
	}
	return res.Header, nil
}

// unreached is the error for a request that got no answer, or lost it
// part way.
func (c *Client) unreached(ctx context.Context, req *http.Request, err error) error {
	host := req.URL.Host
	var uerr *url.Error
	if errors.As(err, &uerr) {
		err = uerr.Err
	}
	switch {
	case errors.Is(err, context.Canceled):
		return &TransportError{Detail: "interrupted before " + host + " answered", Err: err}
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		return &TransportError{Detail: fmt.Sprintf("no answer from %s within %s", host, c.Timeout), Err: err}
	default:
		return &TransportError{Detail: fmt.Sprintf("%s could not be reached: %v", host, err), Err: err}
	}
}

// Sleep waits d on the real clock, or until ctx ends, and then returns
// the context's error. A wait of nothing or less does not wait.
func Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
