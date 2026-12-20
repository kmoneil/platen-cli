package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/cred"
	"github.com/kmoneil/platen-cli/internal/examples"
)

// mcpClient drives `platen mcp` over a pipe, as a client does: a request
// written, its reply read, then the next.
type mcpClient struct {
	t    *testing.T
	in   *io.PipeWriter
	out  *bufio.Reader
	done chan int
	next int

	mu     sync.Mutex
	stderr bytes.Buffer
}

// lockedWriter is stderr, written by the server and read by the test.
type lockedWriter struct{ c *mcpClient }

func (w lockedWriter) Write(p []byte) (int, error) {
	w.c.mu.Lock()
	defer w.c.mu.Unlock()
	return w.c.stderr.Write(p)
}

// startMCP runs `platen mcp` in dir against the server at base, with
// whatever more the environment holds, a name and its value in turn.
func startMCP(t *testing.T, base, dir string, env ...string) *mcpClient {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &mcpClient{t: t, in: inW, out: bufio.NewReader(outR), done: make(chan int, 1)}
	vars := map[string]string{api.EnvBaseURL: base}
	for i := 0; i+1 < len(env); i += 2 {
		vars[env[i]] = env[i+1]
	}
	go func() {
		code := run(context.Background(), []string{"mcp"}, Env{
			Stdin:     inR,
			Stdout:    outW,
			Stderr:    lockedWriter{c},
			Getenv:    func(k string) string { return vars[k] },
			Dir:       dir,
			CacheDir:  func() (string, error) { return "", nil },
			ConfigDir: func() (string, error) { return "", nil },
			Now:       func() time.Time { return time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC) },
			Sleep:     func(context.Context, time.Duration) error { return nil },
		}, table)
		_ = outW.Close()
		c.done <- code
	}()
	t.Cleanup(func() { _ = inW.Close() })
	return c
}

// ask sends a request and returns its reply.
func (c *mcpClient) ask(method, params string) map[string]any {
	c.t.Helper()
	c.next++
	if params == "" {
		params = "{}"
	}
	if _, err := fmt.Fprintf(c.in, `{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`+"\n", c.next, method, params); err != nil {
		c.t.Fatal(err)
	}
	line, err := c.out.ReadBytes('\n')
	if err != nil {
		c.t.Fatalf("%s: no reply: %v", method, err)
	}
	var reply map[string]any
	if err := json.Unmarshal(line, &reply); err != nil || reply["jsonrpc"] != "2.0" || reply["id"] != float64(c.next) {
		c.t.Fatalf("%s: the reply is not its own: %s", method, line)
	}
	return reply
}

// tell sends a notification, which has no reply.
func (c *mcpClient) tell(method string) {
	c.t.Helper()
	if _, err := fmt.Fprintf(c.in, `{"jsonrpc":"2.0","method":%q}`+"\n", method); err != nil {
		c.t.Fatal(err)
	}
}

// call calls a tool, and returns its content and whether it is an error.
func (c *mcpClient) call(tool, args string) ([]map[string]any, bool) {
	c.t.Helper()
	r := c.ask("tools/call", `{"name":"`+tool+`","arguments":`+args+`}`)
	res, _ := r["result"].(map[string]any)
	if res == nil {
		c.t.Fatalf("%s: %v", tool, r)
	}
	var content []map[string]any
	for _, b := range res["content"].([]any) {
		content = append(content, b.(map[string]any))
	}
	return content, res["isError"] == true
}

// text calls a tool whose answer is one text, and returns it.
func (c *mcpClient) text(tool, args string) (string, bool) {
	c.t.Helper()
	content, isError := c.call(tool, args)
	if len(content) != 1 || content[0]["type"] != "text" {
		c.t.Fatalf("%s %s: not one text: %v", tool, args, content)
	}
	return content[0]["text"].(string), isError
}

// end closes stdin, as a client leaving does, and returns the exit and
// what was left on stdout and stderr.
func (c *mcpClient) end() (int, string, string) {
	c.t.Helper()
	_ = c.in.Close()
	rest, _ := io.ReadAll(c.out)
	code := <-c.done
	c.mu.Lock()
	defer c.mu.Unlock()
	return code, string(rest), c.stderr.String()
}

// key is a value in a decoded reply, by the keys that lead to it.
func key(m any, keys ...string) any {
	for _, k := range keys {
		o, _ := m.(map[string]any)
		m = o[k]
	}
	return m
}

// quoted is a string as JSON writes it.
func quoted(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

// The done line: a client lists the tools, makes a document and reads its
// warnings, over a pipe.
func TestAnMCPClientListsMakesAndReadsTheWarnings(t *testing.T) {
	srv := serveRecordings(t, "render_warnings")
	dir := files(t, flawedTree)
	c := startMCP(t, srv.url, dir)

	init := c.ask("initialize", `{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}`)
	if key(init, "result", "serverInfo", "name") != "platen" || !strings.HasPrefix(key(init, "result", "instructions").(string), "platen makes a PDF from HTML and CSS") {
		t.Errorf("initialize: %v", init)
	}
	c.tell("notifications/initialized")

	var names []string
	for _, tool := range key(c.ask("tools/list", ""), "result", "tools").([]any) {
		names = append(names, key(tool, "name").(string))
		if key(tool, "inputSchema", "type") != "object" || key(tool, "description") == "" {
			t.Errorf("%v", tool)
		}
	}
	if !slices.Equal(names, []string{"validate_document", "render_document", "document_reference"}) {
		t.Errorf("tools %q", names)
	}

	text, isError := c.text("render_document", `{"path":"docs/invoice.html","data":{"invoice":{"number":42}},"output":"march.pdf"}`)
	pdf, sum := recorded(t, "render_warnings")
	want := fmt.Sprintf("wrote %s: a PDF of 1 page on letter (default), %d bytes\nsha256 %s\n", filepath.Join(dir, "march.pdf"), len(pdf), sum) +
		"2 warnings, and the document was written all the same:\n" +
		"warning field_missing docs/invoice.html:1:16: the data has no invoice.numbr; nothing was printed for it\n" +
		"warning resource_not_found logo.png: logo.png is not one of the request's files, so nothing was drawn for it\n" +
		"hint: invoice.numbr; did you mean `invoice.number`?\n" +
		"hint: docs/logo.png is beside docs/invoice.html and was not sent; add {\"path\":\"docs/logo.png\"} to `files`\n" + left
	if isError || text != want {
		t.Errorf("isError %v, text:\n%s\nwant:\n%s", isError, text, want)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "march.pdf")); err != nil || !bytes.Equal(got, pdf) {
		t.Errorf("the file is not the document the server sent: %d bytes, %v", len(got), err)
	}
	wantSent := `{"html":"<h1>Invoice {{ invoice.numbr }}</h1>\n<p>Thank you.</p>\n<img src=\"logo.png\">","data":{"invoice":{"number":42}}}`
	if len(srv.sent) != 1 || srv.sent[0].path != "/v1/render" || srv.sent[0].body != wantSent {
		t.Errorf("sent:\n%+v\nwant one POST /v1/render of:\n%s", srv.sent, wantSent)
	}
	if code, rest, stderr := c.end(); code != 0 || rest != "" || stderr != "" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, rest, stderr)
	}
}

// A document given whole in the arguments is sent as the API takes it,
// with the files read from this machine among those that carry their
// bytes; one page as a picture is asked for by the output's name.
func TestRenderDocumentSendsTheArgumentsAsTheRequest(t *testing.T) {
	dir := files(t, map[string]string{"art/logo.png": "L", "seal.png": "S"})
	srv := serveRecordings(t, "render_clean", "render_png")
	c := startMCP(t, srv.url, dir)
	args := `{"html":"<h1>{{ n }}</h1><img src=\"art/logo.png\"><img src=\"s.png\"><img src=\"q.png\">","css":"h1 { color: red }",` +
		`"data":{"n":1},"locale":"de-CH","time_zone":"Europe/Zurich","strict":false,"document":{"created_at":"2026-12-03T09:00:00Z"},` +
		`"files":[{"path":"art/logo.png"},{"name":"s.png","path":"seal.png"},{"name":"q.png","data":"UQ=="}],"output":"a.pdf","pdfa":"2b","pdfua":"1","forms":true}`
	text, isError := c.text("render_document", args)
	if isError || !strings.HasPrefix(text, "wrote "+filepath.Join(dir, "a.pdf")+": a PDF/A-2b of 1 page, tagged as PDF/UA-1, with fields to fill in, on letter (default), 6602 bytes\nsha256 ") || !strings.HasSuffix(text, "\n"+left) {
		t.Errorf("isError %v, text:\n%s", isError, text)
	}
	want := `{"html":"<h1>{{ n }}</h1><img src=\"art/logo.png\"><img src=\"s.png\"><img src=\"q.png\">","css":"h1 { color: red }",` +
		`"data":{"n":1},"locale":"de-CH","time_zone":"Europe/Zurich","strict":false,` +
		`"files":[{"name":"art/logo.png","data":"TA=="},{"name":"q.png","data":"UQ=="},{"name":"s.png","data":"Uw=="}],` +
		`"document":{"created_at":"2026-12-03T09:00:00Z"},"pdfa":"2b","pdfua":"1","forms":true}`
	if len(srv.sent) != 1 || !sameJSON(t, srv.sent[0].body, want) {
		t.Errorf("sent:\n%+v\nwant:\n%s", srv.sent, want)
	}

	text, isError = c.text("render_document", `{"html":"<p>x</p>","output":"page.png","page":2,"scale":0.25}`)
	if isError || !strings.HasPrefix(text, "wrote "+filepath.Join(dir, "page.png")+": page 1 of 1 as a PNG, 204 by 264 pixels on letter (default), 738 bytes\nsha256 ") {
		t.Errorf("isError %v, text:\n%s", isError, text)
	}
	if got := srv.sent[len(srv.sent)-1].body; got != `{"html":"<p>x</p>","format":"png","page":2,"scale":0.25}` {
		t.Errorf("sent %s", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "page.png")); !bytes.HasPrefix(got, []byte("\x89PNG")) {
		t.Errorf("the file does not open as a PNG")
	}
}

// validate_document says what is left, and whose key it is a count of,
// as `platen validate` does (t84): it was the CLI's alone (t90).
func TestValidateDocumentSaysWhoseKeyAndWhatIsLeft(t *testing.T) {
	dir := files(t, invoiceTree)
	s := serveUncounted(t, "validate_clean")
	c := startMCP(t, s.url, dir, cred.EnvKey, testKey)
	want := "valid, 1 page, letter (default)\n" + uncountedLine
	if text, isError := c.text("validate_document", `{"path":"invoice"}`); isError || text != want || leaks(text) {
		t.Errorf("a key with no count: isError %v, text:\n%s", isError, text)
	}
	// Nothing in it changes, so a session says it once (t103).
	if text, isError := c.text("validate_document", `{"path":"invoice"}`); isError || text != "valid, 1 page, letter (default)\n" {
		t.Errorf("a key with no count, again: isError %v, text:\n%s", isError, text)
	}
	if got := strings.Join(s.paths(), ", "); got != "POST /v1/validate, GET /v1/capabilities, POST /v1/validate" {
		t.Errorf("asked: %s", got)
	}

	c = startMCP(t, serveBody(t, apitest.Load(t, "validate_clean")), dir, cred.EnvKey, testKey)
	want = "valid, 1 page, letter (default)\n12 of the day's documents are left, for the key from PLATEN_KEY\n"
	if text, isError := c.text("validate_document", `{"path":"invoice"}`); isError || text != want {
		t.Errorf("a key that is counted: isError %v, text:\n%s", isError, text)
	}

	c = startMCP(t, serveBody(t, apitest.Load(t, "validate_invalid")), dir)
	if text, _ := c.text("validate_document", `{"path":"invoice"}`); strings.Contains(text, "left") {
		t.Errorf("not valid:\n%s", text)
	}
}

// validate_document answers with the verdict: valid, valid with warnings,
// or not valid and where, none of them a failed call.
func TestValidateDocumentAnswersTheVerdict(t *testing.T) {
	dir := files(t, flawedTree)
	srv := serveRecordings(t, "validate_clean", "validate_warnings", "validate_invalid")
	c := startMCP(t, srv.url, dir)
	for i, want := range []string{
		"valid, 1 page, letter (default)\n" + left,
		"valid, 1 page, letter (default), 2 warnings\n" +
			"warning field_missing docs/invoice.html:1:16: the data has no invoice.numbr; nothing was printed for it\n" +
			"warning resource_not_found logo.png: logo.png is not one of the request's files, so nothing was drawn for it\n" +
			"hint: invoice.numbr; did you mean `invoice.number`?\n" +
			"hint: docs/logo.png is beside docs/invoice.html and was not sent; add {\"path\":\"docs/logo.png\"} to `files`\n" + left,
		"not valid: The template is not valid Liquid: if is never closed: endif is missing (template_invalid)\n" +
			"at docs/invoice.html:2:10\n" +
			"see https://pdf.littleguy.dev/docs/errors#template_invalid\n" +
			"request recorded0request\n",
	} {
		text, isError := c.text("validate_document", `{"path":"docs/invoice.html","data":{"invoice":{"number":42}}}`)
		if isError || text != want {
			t.Errorf("%d: isError %v, text:\n%s\nwant:\n%s", i, isError, text, want)
		}
	}
	if len(srv.sent) != 3 || srv.sent[0].path != "/v1/validate" {
		t.Errorf("sent %+v", srv.sent)
	}

	// A document given whole has its places in the argument it came in,
	// and no file on this machine to hint at.
	srv = serveRecordings(t, "validate_warnings")
	c = startMCP(t, srv.url, dir)
	text, _ := c.text("validate_document", `{"html":"<h1>{{ invoice.numbr }}</h1><img src=\"logo.png\">","data":{}}`)
	if !strings.Contains(text, "\nwarning field_missing html:1:16: ") || strings.Contains(text, "logo.png is beside") {
		t.Errorf("a whole document's places:\n%s", text)
	}
}

// With draft the picture comes back in the answer, before the verdict,
// and the request asks as validate --draft does.
func TestValidateDocumentReturnsADraftToLookAt(t *testing.T) {
	dir := files(t, invoiceTree)
	for _, c := range []struct {
		recording, args, sent, said string
	}{
		{"validate_draft", `"draft":"page","page":1,"scale":0.25`, `"draft":true,"page":1,"scale":0.25`,
			"valid, 1 page, letter (default)\ndraft of page 1 of 1, in the picture: 204 by 264 pixels\n" + left},
		{"validate_draft", `"draft":true`, `"draft":true`, "valid, 1 page, letter (default)\ndraft of page 1 of 1, in the picture: 204 by 264 pixels\n" + left},
		{"validate_draft_all", `"draft":"all"`, `"draft":"all"`, ""},
	} {
		srv := serveRecordings(t, c.recording)
		client := startMCP(t, srv.url, dir)
		content, isError := client.call("validate_document", `{"path":"invoice",`+c.args+`}`)
		if isError || len(content) != 2 || content[0]["type"] != "image" || content[0]["mimeType"] != "image/png" {
			t.Fatalf("%s: %v %.300v", c.args, isError, content)
		}
		png, err := base64.StdEncoding.DecodeString(content[0]["data"].(string))
		if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
			t.Errorf("%s: not a PNG: %v", c.args, err)
		}
		said, _ := content[1]["text"].(string)
		if c.said != "" && said != c.said || !strings.Contains(said, ", in the picture: ") {
			t.Errorf("%s: said:\n%s", c.args, said)
		}
		if c.recording == "validate_draft_all" && !strings.Contains(said, "\ndraft of pages 1 to ") {
			t.Errorf("%s: said:\n%s", c.args, said)
		}
		if want := strings.TrimSuffix(invoiceRequest, "}") + "," + c.sent + "}"; len(srv.sent) != 1 || !sameJSON(t, srv.sent[0].body, want) {
			t.Errorf("%s: sent %+v, want %s", c.args, srv.sent, want)
		}
		if got := listing(t, dir); got != "invoice/data.json invoice/logo.png invoice/platen.json invoice/template.html" {
			t.Errorf("%s: a draft was written to disk: %s", c.args, got)
		}
	}

	// A draft drawn lower than asked says so, in the tools' words (t104).
	rec := apitest.Load(t, "validate_draft")
	rec.Body = bytes.Replace(rec.Body, []byte(`"scale":0.25,"width"`), []byte(`"scale":1,"width"`), 1)
	client := startMCP(t, serveBody(t, rec), dir)
	for args, want := range map[string]string{
		`"draft":"page","scale":2`:          "note: the draft is at scale 1, not 2: a draft's most; render_document with an output named .png and scale 2 draws more, as one of the day's documents\n",
		`"draft":"page","page":1,"scale":3`: "note: the draft is at scale 1, not 3: a draft's most; render_document with an output named .png, page 1, and scale 3 draws more, as one of the day's documents\n",
		`"draft":"page","scale":1`:          "",
	} {
		content, isError := client.call("validate_document", `{"path":"invoice",`+args+`}`)
		said, _ := content[len(content)-1]["text"].(string)
		if isError || len(content) != 2 || said != "valid, 1 page, letter (default)\ndraft of page 1 of 1, in the picture: 204 by 264 pixels\n"+want+left {
			t.Errorf("%s: %v\n%s", args, isError, said)
		}
	}
}

// With clip, the picture is that part of the page drawn larger (platen
// t264), and its line says which part, as the server's own /mcp says
// it. The clip goes to the server as it was given, and one that misses
// the page is a note.
func TestValidateDocumentDraftsAClip(t *testing.T) {
	dir := files(t, invoiceTree)
	srv := serveRecordings(t, "validate_draft_clip")
	client := startMCP(t, srv.url, dir)
	content, isError := client.call("validate_document", `{"path":"invoice","draft":"page","clip":{"x":10,"y":10,"width":40,"height":10}}`)
	if isError || len(content) != 2 || content[0]["type"] != "image" || content[0]["mimeType"] != "image/png" {
		t.Fatalf("%v %.300v", isError, content)
	}
	said, _ := content[1]["text"].(string)
	if want := "valid, 1 page, letter (default)\ndraft of 40 by 10 mm of page 1 of 1, from 10 mm across and 10 mm down, at 4 pixels a CSS pixel, in the picture: 605 by 152 pixels\n" + left; said != want {
		t.Errorf("said:\n%s\nwant:\n%s", said, want)
	}
	if want := strings.TrimSuffix(invoiceRequest, "}") + `,"draft":true,"clip":{"x":10,"y":10,"width":40,"height":10}}`; len(srv.sent) != 1 || !sameJSON(t, srv.sent[0].body, want) {
		t.Errorf("sent %+v, want %s", srv.sent, want)
	}

	// Lowered from the scale asked, it says so in the same words as
	// validate --clip.
	rec := apitest.Load(t, "validate_draft_clip")
	rec.Body = bytes.Replace(rec.Body, []byte(`"scale":4,"width"`), []byte(`"scale":2.5,"width"`), 1)
	client = startMCP(t, serveBody(t, rec), dir)
	content, _ = client.call("validate_document", `{"path":"invoice","draft":"page","scale":4,"clip":{"x":10,"y":10,"width":40,"height":10}}`)
	said, _ = content[len(content)-1]["text"].(string)
	if !strings.Contains(said, ", at 2.5 pixels a CSS pixel, in the picture: 605 by 152 pixels\nnote: the draft is at scale 2.5, not 4: the most at which the clip has no more pixels than the whole page at 1, nor than the plan's; a smaller clip is drawn larger\n") {
		t.Errorf("lowered:\n%s", said)
	}

	client = startMCP(t, serveRecordings(t, "validate_draft_clip_off").url, dir)
	text, isError := client.text("validate_document", `{"path":"invoice","draft":"page","clip":{"x":300,"y":10,"width":20,"height":20}}`)
	if isError || !strings.HasPrefix(text, "valid, 1 page, letter (default)\nnote: no draft was written: the clip, from 300 mm across and 10 mm down, misses page 1, which is 215.9 by 279.4 mm\n") {
		t.Errorf("%v\n%s", isError, text)
	}
}

// Past the plan's pages the verdict is not valid and has its draft all
// the same (platen t177): the picture first, then the refusal's lines and
// the draft's, as the server's own /mcp has them. A page further on has
// none, and a note says why.
func TestValidateDocumentDraftsADocumentPastThePlansPages(t *testing.T) {
	dir := files(t, invoiceTree)
	client := startMCP(t, serveRecordings(t, "validate_too_many_pages_draft").url, dir)
	content, isError := client.call("validate_document", `{"path":"invoice","draft":"page","page":6,"scale":0.25}`)
	if isError || len(content) != 2 || content[0]["type"] != "image" || content[0]["mimeType"] != "image/png" {
		t.Fatalf("%v %.300v", isError, content)
	}
	said, _ := content[1]["text"].(string)
	if !strings.HasPrefix(said, "not valid: The document has too many pages: the document has 7 pages, more than the 5 this plan draws (too_many_pages)\n") ||
		!strings.HasSuffix(said, "\nrequest recorded0request\n"+sevenPages+"draft of page 6 of 7, in the picture: 204 by 264 pixels\n") {
		t.Errorf("said:\n%s", said)
	}

	client = startMCP(t, serveRecordings(t, "validate_too_many_pages").url, dir)
	text, isError := client.text("validate_document", `{"path":"invoice","draft":"page","page":7}`)
	if isError || !strings.HasPrefix(text, "note: no draft was written: page 7 was asked for, and a document past the plan's pages is drafted no further than the first page past them\nnot valid: ") {
		t.Errorf("%v\n%s", isError, text)
	}
}

// A refusal is a failed call, in the lines stderr would have: the
// server's detail, the wait, and what to do next in the tools' words.
func TestARefusalIsAToolErrorInTheToolsWords(t *testing.T) {
	dir := files(t, map[string]string{"t/template.html": "<h1>{{ invoice.numbr }}</h1>", "t/data.json": "{}", "t.pdf": "the document that was there"})
	srv := serveRecordings(t, "quota_exhausted.byhand", "strict_failed", "unauthorized")
	c := startMCP(t, srv.url, dir)

	text, isError := c.text("render_document", `{"path":"t","output":"t.pdf"}`)
	if !isError || !strings.HasPrefix(text, "platen render_document: Out of documents for now: ") ||
		!strings.Contains(text, "try again in 7 h 59 min (quota_exhausted)\nvalidate_document spends none of the day: it still says what a render would be\n") {
		t.Errorf("%v\n%s", isError, text)
	}
	text, isError = c.text("render_document", `{"path":"t","output":"t.pdf","strict":true}`)
	want := "warning field_missing t/template.html:1:16: the data has no invoice.numbr; nothing was printed for it\n" +
		"platen render_document: The document has warnings, and strict is set: strict is set and the document has 1 warning, so it was not made (strict_failed)\n" +
		"nothing was made and nothing counted; fix each warning, or draw it without `strict`\n"
	if !isError || !strings.HasPrefix(text, want) {
		t.Errorf("%v\n%s\nwant:\n%s", isError, text, want)
	}
	if got := srv.sent[len(srv.sent)-1].body; got != `{"html":"<h1>{{ invoice.numbr }}</h1>","data":{},"strict":true}` {
		t.Errorf("sent %s", got)
	}
	text, isError = c.text("validate_document", `{"path":"t"}`)
	if !isError || !strings.Contains(text, "(unauthorized)\nno key was sent; give one in PLATEN_KEY\n") {
		t.Errorf("%v\n%s", isError, text)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "t.pdf")); string(got) != "the document that was there" {
		t.Errorf("a refusal changed the file that was there: %q", got)
	}
	if got := listing(t, dir); got != "t/data.json t/template.html t.pdf" {
		t.Errorf("left on disk: %s", got)
	}
}

// Nothing a tool says names a command or one of its options: an agent
// with only the tools has neither. Each refusal, and each hint a warning
// brings, for a document given each way.
func TestNoToolAnswerNamesACommandOrAnOption(t *testing.T) {
	dir := files(t, map[string]string{
		"docs/invoice.html": "<h1>{{ invoice.numbr }}</h1><img src=\"logo.png\"><img src=\"../shared/seal.png\">",
		"docs/logo.png":     "L",
		"t/template.html":   "<h1>{{ a }}</h1><img src=\"../shared/seal.png\">",
		"shared/seal.png":   "S",
	})
	warnings := `{"valid":true,"error":null,"warnings":[` +
		`{"code":"resource_not_found","message":"m","subject":"logo.png","line":null,"column":null},` +
		`{"code":"resource_not_found","message":"m","subject":"../shared/seal.png","line":null,"column":null},` +
		`{"code":"resource_refused","message":"m","subject":"https://example.com/a.png","line":null,"column":null}],` +
		`"warnings_dropped":0,"pages":1,"sheet":null,"stand_ins":[],"size":1,"sha256":"00","render_ms":1,"renderer":"r","draft":null}`
	bases := []string{serveSite(t, &site{requests: map[string]string{"/v1/validate": warnings}}).url}
	for _, recording := range []string{"quota_exhausted.byhand", "strict_failed", "validate_too_many_pages", "validate_no_page",
		"invalid_request", "body_too_large", "rate_limited", "template_invalid", "unauthorized", "validate_draft"} {
		bases = append(bases, serveRecordings(t, recording).url)
	}
	hinted := 0
	for _, base := range bases {
		c := startMCP(t, base, dir)
		for _, document := range []string{`"path":"docs/invoice.html"`, `"path":"t"`, `"html":"<p>{{ a }}</p>"`} {
			for tool, more := range map[string]string{"validate_document": `,"draft":"page","page":9`, "render_document": `,"output":"o.png","page":9,"scale":4`} {
				content, _ := c.call(tool, "{"+document+more+"}")
				for _, block := range content {
					said, _ := block["text"].(string)
					hinted += strings.Count(said, "hint: ")
					for _, word := range []string{"--", "`-", "`platen ", "platen validate ", "platen render ", "platen examples", "platen capabilities", "platen skill", "platen help"} {
						if strings.Contains(said, word) {
							t.Errorf("%s {%s}: a tool said %q:\n%s", tool, document, word, said)
						}
					}
				}
			}
		}
	}
	if hinted < 6 {
		t.Errorf("%d hints were said, so the ones a warning brings were not tried", hinted)
	}
}

// Arguments that are not the schema's are said in the tool's own words,
// and send nothing.
func TestArgumentsNotTheSchemasAreRefusedAndSendNothing(t *testing.T) {
	dir := files(t, map[string]string{"invoice/template.html": "<p>", "logo.png": "L", "out.html": "<p>"})
	srv := serveRecordings(t, "validate_clean")
	c := startMCP(t, srv.url, dir)
	for _, k := range []struct{ tool, args, want string }{
		{"validate_document", `{}`, "validate_document: give the document as html, or as path"},
		{"validate_document", `[1]`, "validate_document: the arguments are a JSON object, and were given a list"},
		{"validate_document", `{"html":"<p>","path":"invoice"}`, "validate_document: path and html both say the document: give one of them"},
		{"validate_document", `{"html":2}`, "validate_document: html is a string, and was given a number"},
		{"validate_document", `{"html":"<p>","data":[1]}`, "validate_document: data is an object, and was given a list"},
		{"validate_document", `{"html":"<p>","data":"{not json"}`, "validate_document: data is an object, and was given a string"},
		{"validate_document", `{"html":"<p>","strict":"yes"}`, "validate_document: strict is true or false, and was given a string"},
		{"validate_document", `{"html":"<p>","colour":"red"}`, "validate_document has no argument called `colour`; its arguments are clip, css, data, document, draft, einvoice, files, forms, html, locale, page, password, path, pdfa, pdfua, report, scale, strict, text, time_zone"},
		{"validate_document", `{"html":"<p>","dat":{}}`, "validate_document has no argument called `dat`; did you mean `data`?"},
		{"validate_document", `{"html":"<p>","output":"a.pdf"}`, "validate_document has no argument called `output`"},
		{"validate_document", `{"html":"<p>","page":2}`, "validate_document: page, scale and clip are a draft's"},
		{"validate_document", `{"html":"<p>","clip":{"x":0,"y":0,"width":10,"height":10}}`, "validate_document: page, scale and clip are a draft's: give draft, as page or all"},
		{"validate_document", `{"html":"<p>","draft":"all","clip":{"x":0,"y":0,"width":10,"height":10}}`, "validate_document: a draft of all is every page on one sheet, and clip is part of one page: give draft page"},
		{"validate_document", `{"html":"<p>","draft":"page","clip":[20,40,80,60]}`, "validate_document: clip is an object, and was given a list"},
		{"validate_document", `{"html":"<p>","draft":"all","page":2}`, "validate_document: a draft of all is every page on one sheet, and page chooses one"},
		{"validate_document", `{"html":"<p>","draft":"every"}`, "validate_document: draft is page, for one page, or all, for every page on one sheet"},
		{"validate_document", `{"html":"<p>","draft":"page","page":1.5}`, "validate_document: page is a whole number, and was given a number"},
		{"validate_document", `{"html":"<p>","files":{"name":"a"}}`, "validate_document: files is a list, and was given an object"},
		{"validate_document", `{"html":"<p>","files":["logo.png"]}`, "validate_document: file 1 of files is an object: a name and its data in base64, or a path on this machine"},
		{"validate_document", `{"html":"<p>","files":[{"path":"logo.png","data":"TA=="}]}`, "validate_document: file 1 of files has a path and data: its bytes come from one of them"},
		{"validate_document", `{"path":"nowhere"}`, "platen validate_document: "},
		{"validate_document", `{"html":"<p>","files":[{"path":"gone.png"}]}`, "platen validate_document: "},
		{"validate_document", `{"html":"<p>","files":[{"name":"a.png","data":"TA==","size":1}]}`, "platen validate_document: The files are not as the server takes them: file 1 of `files` has `size`"},
		{"render_document", `{"html":"<p>"}`, "render_document: output is the file to write the document to, as invoice.pdf"},
		{"render_document", `{"html":"<p>","output":"-"}`, "render_document: output is a file on this machine"},
		{"render_document", `{"html":"<p>","output":"a.docx"}`, "render_document: output is a.docx, and the file's extension is the format: platen writes .pdf, and .png for one page as a picture"},
		{"render_document", `{"html":"<p>","output":"a.pdf","page":2}`, "render_document: page and scale are for one page as a picture: name the output .png"},
		{"render_document", `{"html":"<p>","output":"a.pdf","draft":"page"}`, "render_document has no argument called `draft`"},
		{"render_document", `{"html":"<p>","output":"a.pdf","einvoice":{"xml":"<a/>","path":"i.xml","profile":"EN 16931"}}`, "render_document: einvoice has xml and path: the XML comes from one of them"},
		{"render_document", `{"html":"<p>","output":"a.pdf","einvoice":{"path":"i.xml"}}`, "render_document: einvoice has no profile: the Factur-X profile its XML's guideline names, as EN 16931"},
		{"validate_document", `{"html":"<p>","einvoice":{"path":"i.xml","profile":"EN 16931","lang":"de"}}`, "validate_document: einvoice has lang, and one read from this machine has a path and a profile"},
		{"validate_document", `{"html":"<p>","einvoice":[1]}`, "validate_document: einvoice is an object, and was given a list"},
		{"render_document", `{"path":"out.html","output":"out.html"}`, "render_document: output is out.html, and the file's extension is the format"},
		{"render_document", `{"html":"<p>","output":"missing/a.pdf"}`, "platen render_document: The output could not be written"},
		{"document_reference", `{"directory":"x"}`, "document_reference: directory writes one example as files: give its name, as invoice"},
		{"document_reference", `{"name":"invoice","force":true}`, "document_reference: force goes with directory"},
		{"document_reference", `{"type":"invoice"}`, "document_reference has no argument called `type`; its arguments are directory, force, name"},
	} {
		text, isError := c.text(k.tool, k.args)
		if !isError || !strings.HasPrefix(text, k.want) {
			t.Errorf("%s %s: isError %v, text:\n%s\nwant it to open:\n%s", k.tool, k.args, isError, text, k.want)
		}
		if strings.Contains(text, "--") {
			t.Errorf("%s %s names an option:\n%s", k.tool, k.args, text)
		}
	}
	if n := len(srv.sent); n != 0 {
		t.Errorf("%d requests sent: %+v", n, srv.sent)
	}
	if got := listing(t, dir); got != "invoice/template.html logo.png out.html" {
		t.Errorf("left on disk: %s", got)
	}

	// An object sent as a string of JSON is the JSON it holds, and an
	// argument that is null is one not given.
	if text, isError := c.text("validate_document", `{"html":"<p>","data":`+quoted(`{"a":1}`)+`,"css":null,"draft":null}`); isError || srv.sent[0].body != `{"html":"<p>","data":{"a":1}}` {
		t.Errorf("a string of JSON: %v %s, sent %+v", isError, text, srv.sent)
	}
}

// document_reference's topics are what an agent with the tools and no
// shell could not reach (t92): a part of the guide under the legend, with
// what the server says of it now; a section of the capabilities; a filter
// whole.
func TestDocumentReferenceGivesTheReferenceByTopic(t *testing.T) {
	srv := serveRecordings(t, "capabilities")
	c := startMCP(t, srv.url, t.TempDir())
	part := func(topic string) string {
		text, ok := guidePart(topic)
		if !ok {
			t.Fatalf("the guide has no %s", topic)
		}
		return text
	}
	for _, tc := range []struct {
		topic string
		want  []string
	}{
		{"directory", []string{guideLegend + part("pack"), "`style.css` or\n`data.json` there is that part"}},
		{"template", []string{guideAgain + part("template"), "What the server says of template now (`platen capabilities template`):\n\n", "\n    money: currency, "}},
		{"limits", []string{guideAgain + "## Limits\n", "What the server says of plans now", "\n  per_day "}},
		{"files", []string{guideAgain + part("files"), "\nThe fonts the server has, each family and its weights: topic fonts.\n"}},
		{"date", []string{"date: [format], [format:], [time:], [time_zone:], [locale:]\n  A date or a time"}},
		{"capabilities", []string{"each section is a topic of document_reference.\n\n", "\n  fonts "}},
		{"page", []string{"sizes"}},
		{"template.charts", []string{"  option  an object in the data: series, xAxis, yAxis, legend, title; a\n"}},
	} {
		text, isError := c.text("document_reference", `{"topic":"`+tc.topic+`"}`)
		if tc.topic != "directory" && strings.Contains(text, guideLegend) || tc.topic == "files" && strings.Contains(text, "What the server says of fonts") {
			t.Errorf("%s: the legend again, or the fonts in files:\n%.600s", tc.topic, text)
		}
		for _, want := range tc.want {
			if isError || !strings.Contains(text, want) {
				t.Errorf("%s: isError %v, no %q in:\n%.600s", tc.topic, isError, want, text)
			}
		}
	}
	// One ask a topic that says what the server has (the test keeps no
	// answer: startMCP has no cache directory), and none for directory or
	// files, whose fonts are a topic of their own (t94).
	asked := 0
	for _, s := range srv.sent {
		if s.method == "GET" && s.path == "/v1/capabilities" {
			asked++
		}
	}
	if asked != 6 || len(srv.sent) != 6 {
		t.Errorf("asked %d times, of %d requests: one for each topic but directory and files", asked, len(srv.sent))
	}

	for args, want := range map[string]string{
		`{"topic":"filters"}`:                  "document_reference: no topic is called `filters`; did you mean `files`?\nthe topics are template (the language, its filters and locales), einvoice, print",
		`{"topic":"print","name":"invoice"}`:   "document_reference: topic gives a part of the reference, and name an example: give one of them",
		`{"topic":"print","directory":"here"}`: "document_reference: topic gives a part of the reference",
	} {
		if text, isError := c.text("document_reference", args); !isError || !strings.HasPrefix(text, want) {
			t.Errorf("%s: isError %v:\n%s", args, isError, text)
		}
	}

	// A server that cannot be asked leaves the guide's part, and says what
	// is missing.
	c = startMCP(t, "http://127.0.0.1:9", t.TempDir())
	text, isError := c.text("document_reference", `{"topic":"template"}`)
	if isError || !strings.HasPrefix(text, guideLegend+part("template")) || !strings.Contains(text, "The server's own template could not be had: ") {
		t.Errorf("no server: isError %v:\n%s", isError, text)
	}
}

// document_reference gives the server's examples, and with no server the
// built-in ones, in a first text to copy whole, with a second that says
// so.
func TestDocumentReferenceListsGivesAndWritesAWorkingDocument(t *testing.T) {
	invoice, _ := examples.Builtin().Find("invoice")
	request, _ := examples.Request("invoice")
	served := serveSite(t, &site{list: listWith(t, menu), requests: map[string]string{invoice.Request: string(request)}})
	for _, base := range []string{served.url, "http://127.0.0.1:9"} {
		dir := t.TempDir()
		c := startMCP(t, base, dir)
		content, isError := c.call("document_reference", `{}`)
		list, _ := content[0]["text"].(string)
		if isError || !strings.HasPrefix(list, "Each example is a working request: call document_reference with its name (the first column) for it.\n\n") ||
			!strings.Contains(list, "\n  invoice ") || !strings.Contains(list, "\n  page-numbers ") || strings.Contains(list, "\n  menu ") != (base == served.url) ||
			!strings.HasSuffix(list, topicsText()) || !strings.Contains(list, "\n  directory  a template directory: its files, and platen.json's keys") {
			t.Errorf("%s: %v\n%s", base, isError, list)
		}
		wantNote := base != served.url
		if note, _ := content[len(content)-1]["text"].(string); (len(content) == 2) != wantNote || wantNote && !strings.HasPrefix(note, "The ") {
			t.Errorf("%s: %d texts, the last %q", base, len(content), note)
		}

		content, isError = c.call("document_reference", `{"name":"invoice"}`)
		text, _ := content[0]["text"].(string)
		if isError || !strings.HasPrefix(text, "invoice (starter, 2 pages): "+invoice.About+"\nIts fields are the arguments of validate_document and render_document (with directory, it is written as files instead, easier to read).") || !strings.HasSuffix(text, "\n\n"+string(request)) {
			t.Errorf("%s: %v\n%.600s", base, isError, text)
		}

		content, isError = c.call("document_reference", `{"name":"invoice","directory":"mine"}`)
		text, _ = content[0]["text"].(string)
		if isError || !strings.Contains(text, "\nWritten to mine as a template directory, files to edit; give it as path to validate_document and render_document:\n\n  mine/template.html\n") {
			t.Errorf("%s: %v\n%s", base, isError, text)
		}
		if got := listing(t, dir); !strings.HasPrefix(got, "mine/data.json ") || !strings.Contains(got, "mine/template.html") {
			t.Errorf("%s: written: %s", base, got)
		}
		// Again there, it refuses a directory that is not empty, in the
		// tool's argument, and writes with force.
		text, isError = c.text("document_reference", `{"name":"invoice","directory":"mine"}`)
		if !isError || strings.Contains(text, "--") || !strings.Contains(text, "force") {
			t.Errorf("%s: a directory that is not empty: %v\n%s", base, isError, text)
		}
		if _, isError = c.call("document_reference", `{"name":"invoice","directory":"mine","force":true}`); isError {
			t.Errorf("%s: force did not write", base)
		}

		text, isError = c.text("document_reference", `{"name":"invoic"}`)
		if !isError || !strings.HasPrefix(text, "document_reference: no example is called `invoic`; did you mean `invoice`") || !strings.HasSuffix(text, "\ndocument_reference with no name lists them") {
			t.Errorf("%s: %v %q", base, isError, text)
		}
		if code, _, stderr := c.end(); code != 0 || stderr != "" {
			t.Errorf("%s: exit %d, stderr %q", base, code, stderr)
		}
	}
}

// The directory an example was written to is what path then takes.
func TestWhatDocumentReferenceWritesIsWhatPathTakes(t *testing.T) {
	dir := t.TempDir()
	srv := serveRecordings(t, "not_found", "validate_clean")
	c := startMCP(t, srv.url, dir)
	if content, isError := c.call("document_reference", `{"name":"page-numbers","directory":"pages"}`); isError {
		t.Fatalf("%v", content)
	}
	n := len(srv.sent)
	text, isError := c.text("validate_document", `{"path":"pages"}`)
	if isError || text != "valid, 1 page, letter (default)\n"+left {
		t.Errorf("%v %s", isError, text)
	}
	request, _ := examples.Request("page-numbers")
	if len(srv.sent) != n+1 || !sameJSON(t, srv.sent[n].body, string(request)) {
		t.Errorf("sent %+v, want the example's request", srv.sent[n:])
	}
}

// The key is the environment's, sent with each call and never said.
func TestTheToolsSendTheEnvironmentsKeyAndNeverSayIt(t *testing.T) {
	srv := serveRecordings(t, "validate_clean", "unauthorized")
	c := startMCP(t, srv.url, t.TempDir(), cred.EnvKey, testKey)
	var said string
	for range 2 {
		content, _ := c.call("validate_document", `{"html":"<p>"}`)
		said += fmt.Sprint(content)
	}
	if len(srv.sent) != 2 || srv.sent[0].header.Get("Authorization") != "Bearer "+testKey {
		t.Errorf("sent %+v", srv.sent)
	}
	_, rest, stderr := c.end()
	if leaks(said + rest + stderr) {
		t.Errorf("the key was said:\n%s\n%s\n%s", said, rest, stderr)
	}
}

// A 2026-07-28 client asks with no handshake.
func TestA2026ClientCallsWithNoHandshake(t *testing.T) {
	srv := serveRecordings(t, "validate_clean")
	c := startMCP(t, srv.url, t.TempDir())
	r := c.ask("tools/call", `{"name":"validate_document","arguments":{"html":"<p>"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}`)
	if key(r, "result", "resultType") != "complete" || key(r, "result", "isError") != false {
		t.Errorf("%v", r)
	}
}

// toolArgFlags is the option of render or validate each argument of the
// tools stands for, "" for one that no option does: html and path are the
// command's INPUT, and report and text are what inspect says, as
// validate_document's answer.
var toolArgFlags = map[string]string{
	"html": "", "path": "", "document": "created-at", "report": "", "text": "",
	"css": "css", "data": "data", "locale": "locale", "time_zone": "time-zone", "files": "file", "strict": "strict",
	"pdfa": "pdfa", "pdfua": "pdfua", "forms": "forms", "password": "password-file", "einvoice": "einvoice", "output": "o", "page": "page", "scale": "scale", "draft": "draft", "clip": "clip",
}

// notToolArgs is the options of render and validate no tool has an
// argument for, and why.
var notToolArgs = map[string]string{
	"json":     "a tool's answer is text for an agent to read",
	"as":       "html or path says what the document is",
	"png":      "the output's name says so",
	"css-last": "it is no field of the request, which is what the site's tools copy: the sheet goes in the html, as its last <style>",
	"timeout":  "the one who starts the server sets how long it waits",
	"no-retry": "the one who starts the server sets whether it asks again",
	// A call makes one document: an agent that wants several calls again.
	"d": "a call makes one document", "jobs": "a call makes one document",
	"fail-fast": "a call makes one document", "changed": "a call makes one document",
	"partial": "a call makes one document", "rows": "a call checks one document",
	// Each file it sends is said on stderr before it goes, and a tool's
	// stderr is the server's log, which the agent does not read.
	"find-files": "an agent names each file it sends, in `files`",
	// They save a shell writing a second data file; an agent with tools
	// holds the data and gives it changed.
	"set": "an agent gives the data as it wants it, in `data`", "unset": "an agent gives the data as it wants it, in `data`",
	"repeat":  "an agent gives the data as it wants it, in `data`",
	"theme":   "a Markdown file given as path names its theme in its front matter",
	"profile": "einvoice holds it, as its profile",
	// The password comes in the call; a variable of the server's
	// environment would lock every document of the session.
	"password-env": "password holds it, in the call",
}

// The tools' arguments and the options of render and validate are held
// one for one: an option one of them gains is a tool's argument, or is
// said here not to be, and each schema has what its tool reads. The
// document's own arguments are the request's fields by their names,
// which the site's tools copy (platen t49).
func TestTheToolsArgumentsAreTheCommandsOptions(t *testing.T) {
	properties := func(schema string) map[string]bool {
		var s struct {
			Properties map[string]any `json:"properties"`
			Required   []string       `json:"required"`
		}
		if err := json.Unmarshal([]byte(schema), &s); err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for name := range s.Properties {
			names[name] = true
		}
		return names
	}
	for tool, schema := range map[string]json.RawMessage{"render": renderSchema, "validate": validateSchema} {
		fs := bind(find(table, tool)).fs
		args := properties(string(schema))
		stood := map[string]bool{}
		for name := range args {
			option, ok := toolArgFlags[name]
			switch {
			case !ok:
				t.Errorf("%s_document takes %s, which toolArgFlags does not place", tool, name)
			case option != "" && fs.Lookup(option) == nil:
				t.Errorf("%s_document's %s stands for an option %s does not take, %s", tool, name, tool, option)
			}
			stood[option] = true
		}
		fs.VisitAll(func(f *flag.Flag) {
			if _, said := notToolArgs[f.Name]; stood[f.Name] == said {
				t.Errorf("%s takes the option %s: it is an argument of %s_document, or notToolArgs says why not, and one of the two only", tool, f.Name, tool)
			}
		})
	}
	got := slices.Sorted(maps.Keys(properties("{\"properties\": {" + requestArgs + "}}")))
	if want := []string{"css", "data", "document", "files", "html", "locale", "path", "strict", "time_zone"}; !slices.Equal(got, want) {
		t.Errorf("the document's arguments are %v, want the request's fields and path: %v", got, want)
	}
	var render struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(renderSchema, &render); err != nil || !slices.Equal(render.Required, []string{"output"}) {
		t.Errorf("render_document requires %v, %v", render.Required, err)
	}
}

func TestMCPCalledWronglyServesNothing(t *testing.T) {
	for _, argv := range [][]string{{"mcp", "--json"}, {"mcp", "now"}} {
		var out, errb bytes.Buffer
		code := run(context.Background(), argv, Env{
			Stdin:  strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n"),
			Stdout: &out, Stderr: &errb, Getenv: func(string) string { return "" },
		}, table)
		if code != exitUsage || strings.Contains(out.String(), `"id":1`) {
			t.Errorf("%q: exit %d, stdout %q", argv, code, out.String())
		}
	}
	r := platen("help", "mcp")
	for _, part := range []string{"claude mcp add platen -- platen mcp\n", `{"mcpServers": {"platen": {"command": "platen", "args": ["mcp"]}}}`, "PLATEN_KEY", "validate_document", "render_document", "document_reference"} {
		if !strings.Contains(r.stdout, part) {
			t.Errorf("help mcp lacks %q:\n%s", part, r.stdout)
		}
	}
}

// An e-invoice's XML is read from this machine by its path, as
// --einvoice reads it, or sent as it was given; the answer names it as
// the site's own render_document does.
func TestRenderDocumentMakesAnEInvoice(t *testing.T) {
	dir := files(t, map[string]string{"i.xml": "<rsm:CrossIndustryInvoice/>\n"})
	srv := serveRecordings(t, "render_clean", "render_clean")
	c := startMCP(t, srv.url, dir)
	text, isError := c.text("render_document", `{"html":"<title>Invoice</title>","output":"i.pdf","einvoice":{"path":"i.xml","profile":"EN 16931"}}`)
	if isError || !strings.HasPrefix(text, "wrote "+filepath.Join(dir, "i.pdf")+": an e-invoice, Factur-X EN 16931 with its XML inside: a PDF/A-3b of 1 page on letter (default), ") {
		t.Errorf("isError %v, text:\n%s", isError, text)
	}
	if want := `{"html":"<title>Invoice</title>","einvoice":{"xml":"<rsm:CrossIndustryInvoice/>\n","profile":"EN 16931"}}`; len(srv.sent) != 1 || !sameJSON(t, srv.sent[0].body, want) {
		t.Errorf("sent %+v\nwant %s", srv.sent, want)
	}
	text, isError = c.text("render_document", `{"html":"<title>Invoice</title>","output":"j.pdf","pdfua":"1","einvoice":{"xml":"<a/>","profile":"BASIC"}}`)
	if isError || !strings.Contains(text, ": an e-invoice, Factur-X BASIC with its XML inside: a PDF/A-3b of 1 page, tagged as PDF/UA-1, on") {
		t.Errorf("isError %v, text:\n%s", isError, text)
	}
	if want := `{"html":"<title>Invoice</title>","pdfua":"1","einvoice":{"xml":"<a/>","profile":"BASIC"}}`; len(srv.sent) != 2 || !sameJSON(t, srv.sent[1].body, want) {
		t.Errorf("sent %+v\nwant %s", srv.sent, want)
	}
	// A profile alone: the server writes the XML from the data (t157).
	srv = serveRecordings(t, "render_clean")
	c = startMCP(t, srv.url, dir)
	text, isError = c.text("render_document", `{"html":"<title>Invoice</title>","output":"k.pdf","data":{"invoice":{"number":"1"}},"einvoice":{"profile":"EN 16931"}}`)
	if isError || !strings.Contains(text, ": an e-invoice, Factur-X EN 16931 with its XML inside: a PDF/A-3b of 1 page") {
		t.Errorf("isError %v, text:\n%s", isError, text)
	}
	if want := `{"html":"<title>Invoice</title>","data":{"invoice":{"number":"1"}},"einvoice":{"profile":"EN 16931"}}`; len(srv.sent) != 1 || !sameJSON(t, srv.sent[0].body, want) {
		t.Errorf("sent %+v\nwant %s", srv.sent, want)
	}
}
