package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

var packCommand = Command{
	Name:    "pack",
	Summary: "print the request an INPUT makes, as render would send it",
	Args:    "INPUT",
	Help: "Prints, on stdout, the one JSON request that INPUT and the options make:\n" +
		"what `platen render` would send. It asks no server. It is for curl, for\n" +
		"another language's tests, and for seeing what a directory comes to.\n" +
		"\n" +
		"    platen pack invoice/ > invoice.json\n" +
		"    platen pack invoice.html --data order.json --file logo.png\n" +
		"\n" +
		inputHelp + "\n" +
		"\n" +
		"The request is laid out to read, its fields in the server's order;\n" +
		"--compact prints it on one line, the bytes that are sent. `platen unpack`\n" +
		"is the other way: a request to a template directory.",
	Bind: func(fs *flag.FlagSet) Run {
		compact := fs.Bool("compact", false, "print the request on one line, as it is sent")
		in := bindInput(fs)
		bindEInvoice(fs, in)
		return func(_ context.Context, inv *Invocation) report.Report {
			if why := in.einvoiceRefused(false); why != "" {
				return inv.usagef("%s", why)
			}
			input, bad := oneInput(inv, "the template to pack")
			if bad != nil {
				return *bad
			}
			if rep := in.readPassword(inv, ""); rep != nil {
				return *rep
			}
			body, rep := in.body(inv, input)
			if rep != nil {
				return *rep
			}
			out := report.Report{Request: body.JSON()}
			if *compact {
				out.Text = string(body.JSON()) + "\n"
			} else {
				out.Text = string(body.Indented())
			}
			return out
		}
	},
}

var unpackCommand = Command{
	Name:    "unpack",
	Summary: "write a request as a template directory, to edit as files",
	Args:    "REQUEST",
	Help: "Writes the request in REQUEST, a JSON file or - for stdin, as the files\n" +
		"of a template directory: template.html from its html, style.css from its\n" +
		"css, data.json from its data, platen.json for its locale, time_zone,\n" +
		"document and strict, and each of its files under its own name.\n" +
		"\n" +
		"    platen unpack invoice.json -d invoice/\n" +
		"    platen validate invoice/\n" +
		"\n" +
		"The directory is -d's, made if it is not there; with no -d it is named\n" +
		"after REQUEST, in the working directory. One that is not empty is\n" +
		"refused unless --force, which says each file it replaced. stdout is the\n" +
		"directory written, one line.\n" +
		"\n" +
		"format, password, page and scale are how a document is asked for and\n" +
		"not part of a template: they are left out, and stderr says so. A file's\n" +
		"name that would leave the directory, or that the disk refuses, writes\n" +
		"nothing at all. `platen pack` of the directory is the request again.",
	Bind: func(fs *flag.FlagSet) Run {
		dir := fs.String("d", "", "write the files into `dir`")
		force := fs.Bool("force", false, "write into a directory that is not empty, replacing files of the same names")
		return func(_ context.Context, inv *Invocation) report.Report {
			if len(inv.Args) != 1 {
				return inv.usagef("takes one REQUEST, a JSON file or - for stdin, and was given %d", len(inv.Args))
			}
			input := inv.Args[0]
			if *dir == "" {
				if input == "-" {
					return inv.usagef("a request read from stdin has no name to call the directory: give `-d DIR`")
				}
				*dir = stem(inv, input)
				if *dir == filepath.Base(filepath.Clean(input)) {
					return inv.usagef("%s has no extension to take off for the directory's name: give `-d DIR`", input)
				}
			}
			raw, shown, rep := readRequest(inv, input)
			if rep != nil {
				return *rep
			}
			return unpackInto(inv, raw, shown, *dir, *force)
		}
	},
}

// maxRequest is the largest request read to unpack: far past what any
// plan's server takes.
const maxRequest = 256 << 20

// readRequest reads a request from a file, or from stdin for "-".
func readRequest(inv *Invocation, input string) (raw []byte, shown string, rep *report.Report) {
	var r io.Reader = inv.Stdin
	shown = "stdin"
	if input != "-" {
		shown = filepath.ToSlash(input)
		f, err := os.Open(inv.path(input))
		if err != nil {
			return nil, shown, unreadableInput(shown, err)
		}
		defer f.Close()
		r = f
	}
	raw, err := io.ReadAll(io.LimitReader(r, maxRequest+1))
	if err != nil {
		return nil, shown, unreadableInput(shown, err)
	}
	if len(raw) > maxRequest {
		return nil, shown, unreadableInput(shown, errors.New("it is larger than 256 MB"))
	}
	return raw, shown, nil
}

func unreadableInput(shown string, err error) *report.Report {
	return &report.Report{Exit: exitcode.File, Error: &report.Error{
		Code: report.CodeUnreadableInput, Title: "The input could not be read",
		Detail: shown + ": " + request.PathReason(err),
	}}
}

// unpackInto writes a request as a template directory.
func unpackInto(inv *Invocation, raw []byte, shown, dir string, force bool) report.Report {
	plan, err := request.Unpack(raw, shown)
	if err != nil {
		var e *request.Error
		if !errors.As(err, &e) {
			return *unreadableInput(shown, err)
		}
		return report.Report{Exit: e.Exit, Error: &report.Error{
			Code: e.Code, Title: e.Title, Detail: e.Detail, Hint: e.Hint, File: e.File, Line: e.Line, Column: e.Column,
		}}
	}
	shownDir := strings.TrimRight(filepath.ToSlash(dir), "/")
	if shownDir == "" {
		shownDir = filepath.ToSlash(dir)
	}
	root := inv.path(dir)
	if rep := namesTaken(root, shownDir, plan.Parts); rep != nil {
		return *rep
	}
	replaced, rep := checkDirectory(root, shownDir, plan.Parts, force)
	if rep != nil {
		if inv.tool && rep.Error != nil && rep.Error.Hint == notEmptyHint {
			rep.Error.Hint = "name a new directory, or give `force` as true to write into this one, replacing files of the same names"
		}
		return *rep
	}
	out := report.Report{Text: shownDir + "\n"}
	for _, p := range plan.Parts {
		target := filepath.Join(root, filepath.FromSlash(p.Name))
		shownFile := shownDir + "/" + p.Name
		if err := os.MkdirAll(filepath.Dir(target), 0o777); err != nil {
			return unwritable(shownFile, err)
		}
		file, err := create(target)
		if err != nil {
			return unwritable(shownFile, err)
		}
		if err := file.commit(p.Data); err != nil {
			file.discard()
			return unwritable(shownFile, err)
		}
		out.Outputs = append(out.Outputs, report.Output{Path: shownFile, Bytes: int64(len(p.Data))})
	}
	var aside strings.Builder
	for _, name := range replaced {
		fmt.Fprintf(&aside, "platen %s: replaced %s/%s\n", inv.Command.Name, shownDir, name)
	}
	for _, m := range plan.Moved {
		fmt.Fprintf(&aside, "platen %s: %s\n", inv.Command.Name, m)
	}
	if len(plan.LeftOut) > 0 {
		fmt.Fprintf(&aside, "platen %s: left out %s: a template directory has no place for %s\n",
			inv.Command.Name, strings.Join(plan.LeftOut, ", "), itOrThem(len(plan.LeftOut)))
	}
	out.Aside = aside.String()
	return out
}

func itOrThem(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

// checkDirectory sees, before anything is written, that every part can be
// written under root: that root is a directory or can be made, is empty
// unless force, and that no part's path goes through a link or over a
// directory. It returns the names of the files that are there and will be
// replaced.
func checkDirectory(root, shown string, parts []request.Part, force bool) (replaced []string, rep *report.Report) {
	st, err := os.Stat(root)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(root, 0o777); err != nil {
			r := unwritable(shown, err)
			return nil, &r
		}
		return nil, nil
	case err != nil:
		r := unwritable(shown, err)
		return nil, &r
	case !st.IsDir():
		r := unwritable(shown, errors.New("it is a file, and a directory is wanted"))
		return nil, &r
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		r := unwritable(shown, err)
		return nil, &r
	}
	if len(entries) == 0 {
		return nil, nil
	}
	if !force {
		r := report.Report{Exit: exitcode.File, Error: &report.Error{
			Code: report.CodeUnwritableOutput, Title: "The directory is not empty",
			Detail: fmt.Sprintf("%s holds %s already, and nothing was written", shown, count(len(entries), "file")),
			Hint:   notEmptyHint,
		}}
		return nil, &r
	}
	for _, p := range parts {
		was, rep := checkPart(root, shown, p.Name)
		if rep != nil {
			return nil, rep
		}
		if was {
			replaced = append(replaced, p.Name)
		}
	}
	return replaced, nil
}

// namesTaken sees, before anything is written, that the disk takes every
// part's name. The server takes names that a disk refuses: APFS refuses a
// code point Unicode has not assigned (U+0378) or a noncharacter (U+FFFE),
// and takes ones newer than any table Go has, so no table can say which
// (t41). The disk is asked instead: each part of each name is made in a
// directory made for it where the files go, then removed with it.
func namesTaken(root, shown string, parts []request.Part) *report.Report {
	probe, err := os.MkdirTemp(nearestDir(root), ".platen-")
	if err != nil {
		// Nothing can be written there either, and writing says why.
		return nil
	}
	defer os.RemoveAll(probe)
	tried := map[string]bool{}
	for _, p := range parts {
		for _, part := range strings.Split(p.Name, "/") {
			if tried[part] {
				continue
			}
			tried[part] = true
			f, err := os.OpenFile(filepath.Join(probe, part), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if errors.Is(err, fs.ErrExist) {
				// One name to a disk that ignores case or normalisation,
				// as another part is: taken.
				continue
			}
			if err != nil {
				return &report.Report{Exit: exitcode.File, Error: &report.Error{
					Code: report.CodeUnwritableOutput, Title: "The disk refuses a file's name",
					Detail: fmt.Sprintf("%s: %s, and nothing was written", strconv.QuoteToASCII(shown+"/"+p.Name), request.PathReason(err)),
					Hint:   "macOS's disk takes no name with a character Unicode has not assigned, as U+0378, or a noncharacter, as U+FFFE: rename the file in the request",
				}}
			}
			_ = f.Close()
		}
	}
	return nil
}

// nearestDir is path, or the nearest directory above it that is there.
func nearestDir(path string) string {
	for {
		if st, err := os.Stat(path); err == nil && st.IsDir() {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			return path
		}
		path = parent
	}
}

// checkPart sees that one part's path stays under root as the disk has
// it: no directory on the way is a link or a file, and the name itself is
// not a directory. was is whether a file of that name is there.
func checkPart(root, shown, name string) (was bool, rep *report.Report) {
	parts := strings.Split(name, "/")
	at := root
	for i, part := range parts {
		at = filepath.Join(at, part)
		shownAt := shown + "/" + strings.Join(parts[:i+1], "/")
		st, err := os.Lstat(at)
		last := i == len(parts)-1
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return false, nil
		case err != nil:
			r := unwritable(shownAt, err)
			return false, &r
		case st.Mode()&fs.ModeSymlink != 0 && !last:
			r := report.Report{Exit: exitcode.File, Error: &report.Error{
				Code: report.CodeFileOutside, Title: "A file would be written through a link",
				Detail: fmt.Sprintf("%s is a link, and %s/%s would be written through it; nothing was written", shownAt, shown, name),
			}}
			return false, &r
		case last && st.IsDir():
			r := unwritable(shownAt, errors.New("it is a directory, and a file is to be written there"))
			return false, &r
		case !last && !st.IsDir():
			r := unwritable(shownAt, errors.New("it is a file, and a directory is wanted"))
			return false, &r
		}
	}
	return true, nil
}

// notEmptyHint is what to do about a directory that is not empty, as a
// command's run is told it; a tool's caller is told it in the tool's
// arguments (unpackInto).
const notEmptyHint = "name a new directory with -d, or add --force to write into this one, replacing files of the same names"
