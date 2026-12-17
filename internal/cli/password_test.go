package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// sentTo is the bodies the fake server was sent at path, in order.
func sentTo(s *server, path string) []string {
	var bodies []string
	for _, x := range s.sent {
		if x.path == path {
			bodies = append(bodies, x.body)
		}
	}
	return bodies
}

// --password-file and --password-env lock the PDF with the password they
// give, sent in the server's place for it; a request's own goes under
// theirs (t152).
func TestThePasswordIsSentFromAFileOrAVariable(t *testing.T) {
	dir := files(t, map[string]string{"pay.html": "<p>Net pay</p>", "pw.txt": "open sesame\n"})
	s := serveRecordings(t, "render_clean")
	r := in(s, dir).run(table, "render", "pay.html", "--password-file", "pw.txt", "--pdfua", "1")
	if r.code != exitOK || r.stdout != "pay.pdf\n" || strings.Contains(r.stderr, "sesame") {
		t.Fatalf("exit %d, stdout %q, stderr:\n%s", r.code, r.stdout, r.stderr)
	}
	if got := sentTo(s, "/v1/render"); len(got) != 1 || got[0] != `{"html":"<p>Net pay</p>","pdfua":"1","password":"open sesame"}` {
		t.Errorf("sent %q", got)
	}

	s = serveRecordings(t, "validate_password")
	w := in(s, dir)
	w.env["PAYSLIP_PW"] = `say "open" \ now`
	r = w.run(table, "validate", "pay.html", "--password-env", "PAYSLIP_PW")
	if r.code != exitOK || !strings.HasPrefix(r.stdout, "valid, 1 page") {
		t.Fatalf("exit %d, stdout %q, stderr:\n%s", r.code, r.stdout, r.stderr)
	}
	if got := sentTo(s, "/v1/validate"); len(got) != 1 || got[0] != `{"html":"<p>Net pay</p>","password":"say \"open\" \\ now"}` {
		t.Errorf("sent %q", got)
	}
}

// The password is read once for the call: from stdin, every document of
// a run has it, and every document of a merge, where it is sent once
// beside them as the whole file's (platen t229).
func TestThePasswordIsReadOnceForEveryDocument(t *testing.T) {
	dir := files(t, map[string]string{"a.html": "<p>a</p>", "b.html": "<p>b</p>"})
	s := serveRecordings(t, "render_clean")
	w := in(s, dir)
	w.stdin = "open sesame\n"
	r := w.run(table, "render", "a.html", "b.html", "-d", "out", "--password-file", "-")
	if r.code != exitOK {
		t.Fatalf("exit %d, stdout %q, stderr:\n%s", r.code, r.stdout, r.stderr)
	}
	got := sentTo(s, "/v1/render")
	if len(got) != 2 || got[0] != `{"html":"<p>a</p>","password":"open sesame"}` || got[1] != `{"html":"<p>b</p>","password":"open sesame"}` {
		t.Errorf("sent %q", got)
	}

	s = serveRecordings(t, "merge_warnings")
	w = in(s, dir)
	w.env["PDF_PASSWORD"] = "open sesame"
	r = w.run(table, "merge", "a.html", "b.html", "-o", "both.pdf", "--password-env", "PDF_PASSWORD")
	if r.stdout != "both.pdf\n" {
		t.Fatalf("exit %d, stdout %q, stderr:\n%s", r.code, r.stdout, r.stderr)
	}
	if got := sentTo(s, "/v1/merge"); len(got) != 1 || got[0] != `{"password":"open sesame","documents":[{"html":"<p>a</p>"},{"html":"<p>b</p>"}]}` {
		t.Errorf("sent %q", got)
	}
}

// What is wrong with how a password was given is said before anything is
// sent, and never holds what may be the password.
func TestAPasswordGivenWronglySendsNothing(t *testing.T) {
	dir := files(t, map[string]string{"pay.html": "<p>Net pay</p>", "rows.csv": "n\n1\n", "empty.txt": ""})
	for _, c := range []struct {
		stdin string
		argv  []string
		code  int
		says  string
	}{
		{"open sesame", []string{"render", "-", "-o", "x.pdf", "--password-file", "-"}, exitUsage,
			"platen render: stdin can be read once, and both --password-file and INPUT ask for it: give one of them by its name"},
		{"open sesame", []string{"validate", "pay.html", "--css", "-", "--password-file", "-"}, exitUsage,
			"stdin can be read once, and both --password-file and --css ask for it"},
		{"open sesame", []string{"merge", "pay.html", "--rows", "-", "-o", "x.pdf", "--password-file", "-"}, exitUsage,
			"stdin can be read once, and both --password-file and --rows ask for it"},
		{"", []string{"render", "pay.html", "--password-file", "sesame.txt"}, 2,
			"--password-file names no file that is there"},
		{"", []string{"render", "pay.html", "--password-file", "empty.txt"}, 3,
			"empty.txt is empty: it is to hold the password that opens the PDF"},
		{"", []string{"render", "pay.html", "--password-env", "open sesame"}, exitUsage,
			"--password-env takes the name of an environment variable"},
		{"", []string{"inspect", "pay.html", "--password-env", "SESAME"}, exitUsage,
			"the variable --password-env names is empty or not set"},
		{"", []string{"pack", "pay.html", "--password-env", "PW", "--password-file", "empty.txt"}, exitUsage,
			"--password-file and --password-env each give the password: give one of them"},
	} {
		s := serveRecordings(t, "render_clean")
		w := in(s, dir)
		w.stdin = c.stdin
		r := w.run(table, c.argv...)
		if r.code != c.code || !strings.Contains(r.stderr, c.says) || len(s.sent) != 0 {
			t.Errorf("%s: exit %d, sent %d, stderr:\n%s\nwant %d and %q", strings.Join(c.argv, " "), r.code, len(s.sent), r.stderr, c.code, c.says)
		}
		if strings.Contains(strings.ToLower(r.stdout+r.stderr), "sesame") {
			t.Errorf("%s: said back:\n%s%s", strings.Join(c.argv, " "), r.stdout, r.stderr)
		}
	}
}

// inspect says whether a password opens the PDF, and how it is encrypted:
// the report's encryption (platen t229), recorded from the live API.
func TestInspectSaysAPasswordOpensThePDF(t *testing.T) {
	dir := files(t, map[string]string{"pay.html": "<p>Net pay</p>", "pw.txt": "open sesame"})
	s := serveRecordings(t, "validate_password")
	r := in(s, dir).run(table, "inspect", "pay.html", "--password-file", "pw.txt")
	if r.code != exitOK || !strings.HasPrefix(r.stdout, "PDF 1.7, 1 page\n") || !strings.Contains(r.stdout, "\n  password  yes, AES-256, revision 6\n  pdfa      none\n") {
		t.Errorf("exit %d, stdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}
}

// The tools take the password as an argument, as the site's own
// render_document does, and say the file is locked with it, in its words.
func TestTheToolsTakeAPassword(t *testing.T) {
	dir := t.TempDir()
	srv := serveRecordings(t, "render_clean", "validate_password")
	c := startMCP(t, srv.url, dir)
	text, isError := c.text("render_document", `{"html":"<p>Net pay</p>","output":"pay.pdf","pdfua":"1","password":"open sesame"}`)
	if isError || !strings.HasPrefix(text, "wrote "+filepath.Join(dir, "pay.pdf")+": a PDF of 1 page, tagged as PDF/UA-1, locked with the password given, on letter (default), ") {
		t.Errorf("isError %v, text:\n%s", isError, text)
	}
	text, isError = c.text("validate_document", `{"html":"<p>Net pay</p>","password":"open sesame","report":true}`)
	if isError || !strings.HasPrefix(text, "valid, 1 page") || !strings.Contains(text, "\n  password  yes, AES-256, revision 6\n") {
		t.Errorf("isError %v, text:\n%s", isError, text)
	}
	want := []string{`{"html":"<p>Net pay</p>","pdfua":"1","password":"open sesame"}`, `{"html":"<p>Net pay</p>","password":"open sesame"}`}
	if len(srv.sent) != 2 || srv.sent[0].body != want[0] || srv.sent[1].body != want[1] {
		t.Errorf("sent %+v\nwant %q", srv.sent, want)
	}
	text, isError = c.text("render_document", `{"html":"<p>x</p>","output":"x.pdf","password":7}`)
	if !isError || text != "render_document: password is a string, and was given a number" {
		t.Errorf("isError %v, text:\n%s", isError, text)
	}
}
