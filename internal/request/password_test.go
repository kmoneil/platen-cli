package request

import (
	"errors"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// The password is read from a file, stdin or a variable, less a byte-order
// mark before it and one line ending after it; the rest is the server's to
// take or refuse (t152).
func TestThePasswordIsReadFromAFileStdinOrAVariable(t *testing.T) {
	dir := tree(t, map[string]string{
		"pw.txt":     "open sesame\n",
		"crlf.txt":   "\xef\xbb\xbfopen sesame\r\n",
		"bare.txt":   "open sesame",
		"two.txt":    "open sesame\n\n",
		"spaces.txt": ` say "open" \ now `,
	})
	env := map[string]string{"PDF_PASSWORD": "open sesame\n", "_pw2": "x"}
	getenv := func(k string) string { return env[k] }
	for _, c := range []struct{ file, env, want string }{
		{"pw.txt", "", "open sesame"},
		{"crlf.txt", "", "open sesame"},
		{"bare.txt", "", "open sesame"},
		// One line ending is the file's; a second is the password's, and
		// the server refuses it.
		{"two.txt", "", "open sesame\n"},
		{"spaces.txt", "", ` say "open" \ now `},
		{"-", "", "from stdin"},
		{"", "PDF_PASSWORD", "open sesame"},
		{"", "_pw2", "x"},
	} {
		src := Source{Dir: dir, Stdin: strings.NewReader("from stdin\r\n")}
		pw, err := Password(src, c.file, c.env, getenv)
		if err != nil || pw == nil || *pw != c.want {
			t.Errorf("file %q env %q: %v, %v; want %q", c.file, c.env, pw, err, c.want)
		}
	}
	if pw, err := Password(Source{Dir: dir}, "", "", getenv); pw != nil || err != nil {
		t.Errorf("neither given: %v, %v", pw, err)
	}
}

// A password that cannot be read is said without the password, and
// without what may have been one: the variable --password-env names, or
// a file name that names nothing (`--password-env "$PW"` is an easy
// slip). Nothing is sent.
func TestAPasswordThatCannotBeReadIsNotSaidBack(t *testing.T) {
	dir := tree(t, map[string]string{
		"pw.txt":    "open sesame\n",
		"empty.txt": "\n",
		"sub/":      "",
	})
	env := map[string]string{"PDF_PASSWORD": "open sesame", "BLANK": "", "NEWLINE": "\n"}
	getenv := func(k string) string { return env[k] }
	const (
		noVariable = "the variable --password-env names is empty or not set: it is to hold the password that opens the PDF"
		notAName   = "--password-env takes the name of an environment variable that holds the password, such as PDF_PASSWORD, and was given something that is not a name: the password itself goes in the variable, or in a file for --password-file"
	)
	for _, c := range []struct {
		file, env string
		stdin     string
		exit      exitcode.Code
		code      string
		detail    string
	}{
		{"pw.txt", "PDF_PASSWORD", "", exitcode.Usage, report.CodeUsage, "--password-file and --password-env each give the password: give one of them"},
		{"sesame.txt", "", "", exitcode.File, report.CodeUnreadableInput, "--password-file names no file that is there: it takes a file that holds the password, or - for stdin"},
		{"empty.txt", "", "", exitcode.MalformedInput, report.CodeMalformedInput, "empty.txt is empty: it is to hold the password that opens the PDF, on a line of its own"},
		{"-", "", "", exitcode.MalformedInput, report.CodeMalformedInput, "stdin is empty: it is to hold the password that opens the PDF, on a line of its own"},
		{"sub", "", "", exitcode.File, report.CodeUnreadableInput, "sub: is a directory"},
		{"", "BLANK", "", exitcode.Usage, report.CodeUsage, noVariable},
		{"", "NEWLINE", "", exitcode.Usage, report.CodeUsage, noVariable},
		{"", "SESAME", "", exitcode.Usage, report.CodeUsage, noVariable},
		{"", "open sesame", "", exitcode.Usage, report.CodeUsage, notAName},
		{"", "9sesame", "", exitcode.Usage, report.CodeUsage, notAName},
		{"", "sesame=1", "", exitcode.Usage, report.CodeUsage, notAName},
	} {
		src := Source{Dir: dir, Stdin: strings.NewReader(c.stdin)}
		pw, err := Password(src, c.file, c.env, getenv)
		var e *Error
		if pw != nil || !errors.As(err, &e) || e.Exit != c.exit || e.Code != c.code || e.Detail != c.detail {
			t.Errorf("file %q env %q: %v, %v\nwant %d %s %q", c.file, c.env, pw, err, c.exit, c.code, c.detail)
			continue
		}
		if strings.Contains(strings.ToLower(e.Title+e.Detail+e.Hint), "sesame") {
			t.Errorf("file %q env %q: said back: %s", c.file, c.env, err)
		}
	}
}

// The password goes over any the input gives, in the server's place for
// it, after forms; and a request's own is sent as it came when none is
// given (t152).
func TestThePasswordGoesOverTheInputsOwn(t *testing.T) {
	dir := tree(t, map[string]string{"r.json": `{"text": true, "password": "old", "forms": true, "html": "<p>"}`})
	body := mustBuild(t, dir, "", "r.json", Options{Password: strp(`say "open" \ now`)})
	want := `{"html":"<p>","forms":true,"password":"say \"open\" \\ now","text":true}`
	if got := string(body.JSON()); got != want {
		t.Errorf("over a request:\n got %s\nwant %s", got, want)
	}
	body = mustBuild(t, dir, "", "r.json", Options{})
	if got := string(body.JSON()); got != `{"html":"<p>","forms":true,"password":"old","text":true}` {
		t.Errorf("the request's own: %s", got)
	}
}
