package request

import (
	"bytes"
	"errors"
	"io/fs"
	"os"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// Password is the password a PDF is locked with (platen t229), read once
// for a call however many documents it makes: from file, or stdin for -
// (--password-file), or from the environment variable env through getenv
// (--password-env). Nil, with no error, when neither is given. There is no
// option that takes the password itself, which a shell keeps in its
// history and any user of the machine sees in ps.
//
// A line ending at its end, and a byte-order mark at its start, are not
// part of it, since `echo` and an editor write them. What is left is sent
// as it is: the server says which passwords it takes (printable ASCII, 1
// to 127 bytes), in words that never repeat one, and so do these. Nor is
// env said back, since `--password-env "$PW"` is an easy slip; nor a file
// name that names nothing, for `--password-file "$PW"`.
func Password(src Source, file, env string, getenv func(string) string) (*string, error) {
	switch {
	case file != "" && env != "":
		return nil, usage("--password-file and --password-env each give the password: give one of them")
	case file != "":
		return passwordFile(src, file)
	case env == "":
		return nil, nil
	case !envName(env):
		return nil, usage("--password-env takes the name of an environment variable that holds the password, such as PDF_PASSWORD, and was given something that is not a name: the password itself goes in the variable, or in a file for --password-file")
	}
	pw := ""
	if getenv != nil {
		pw = lineOf([]byte(getenv(env)))
	}
	if pw == "" {
		return nil, usage("the variable --password-env names is empty or not set: it is to hold the password that opens the PDF")
	}
	return &pw, nil
}

// passwordFile reads --password-file's password.
func passwordFile(src Source, file string) (*string, error) {
	b := &builder{src: src}
	if file != "-" {
		if _, err := os.Stat(b.resolve(file)); errors.Is(err, fs.ErrNotExist) {
			return nil, &Error{
				Exit: exitcode.File, Code: report.CodeUnreadableInput, Title: "The input could not be read",
				Detail: "--password-file names no file that is there: it takes a file that holds the password, or - for stdin",
				Hint:   nothingSent,
			}
		}
	}
	data, shown, err := b.read(file, "--password-file")
	if err != nil {
		return nil, err
	}
	pw := lineOf(data)
	if pw == "" {
		return nil, &Error{
			Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "The password is empty",
			Detail: shown + " is empty: it is to hold the password that opens the PDF, on a line of its own",
			Hint:   nothingSent, File: shown,
		}
	}
	return &pw, nil
}

// lineOf is a password as it was written: less a byte-order mark before
// it and one line ending after it.
func lineOf(data []byte) string {
	data = bytes.TrimPrefix(data, bom)
	data = bytes.TrimSuffix(data, []byte("\n"))
	return string(bytes.TrimSuffix(data, []byte("\r")))
}

// envName is whether s can name an environment variable as a shell writes
// one: a letter or _, then letters, digits and _.
func envName(s string) bool {
	for i, c := range s {
		switch {
		case c == '_', 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z':
		case '0' <= c && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return s != ""
}
