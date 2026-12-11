package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

// bindFind declares --find-files, render's and validate's.
func bindFind(fs *flag.FlagSet) *bool {
	return fs.Bool("find-files", false, "send each file the document asks for that is in its directory, found by asking the server (a validate a round, none of the day), each named on stderr")
}

// maxFindRounds is the most validates --find-files sends: a document that
// asks for a style sheet that asks for a font is two, and a third finds
// nothing more of a chain no document has.
const maxFindRounds = 4

// findRefused is why --find-files, when given, cannot be here, "" when
// it can: it is for one document, and says on stderr each file it
// sends, which --json keeps empty.
func findRefused(inv *Invocation, find, several bool) string {
	switch {
	case !find:
		return ""
	case several:
		return "--find-files is for one document: give one INPUT, and name the files of several with --file"
	case inv.JSON:
		return "--find-files names each file it sends on stderr, which --json keeps empty: name the files with --file"
	}
	return ""
}

// found is the body as --find-files makes it when given (findFiles), and
// as it is when not.
func (o *inputOptions) found(ctx context.Context, inv *Invocation, c *api.Client, input string, body *request.Body, find bool) (*request.Body, *report.Report) {
	if !find {
		return body, nil
	}
	return o.findFiles(ctx, inv, c, input, body)
}

// findFiles is --find-files: the files a document asks for that the
// request does not carry, found by asking the server, as rule 12 lets a
// file go only when it was named. The server draws the document in a
// validate (none of the day), and each resource_not_found whose name is
// a file under the document's directory is added as --file NAME=PATH
// would add it, said on stderr before it goes. A file that is a link out
// of the directory is refused, and nothing above the directory is looked
// for. A style sheet or an SVG found may ask for more (a font, an
// image), so the server is asked again until a round finds nothing new;
// files that ask for nothing end it. The body returned carries them all.
//
// Only for a document, as HTML or as Markdown: a template directory sends
// its files already, and a request is sent as it is.
func (o *inputOptions) findFiles(ctx context.Context, inv *Invocation, c *api.Client, input string, body *request.Body) (*request.Body, *report.Report) {
	switch {
	case input == "-":
		rep := inv.usagef("--find-files looks in the document's directory, and a document on stdin has none: name its files with --file")
		return nil, &rep
	case body.Shape == request.Directory:
		rep := inv.usagef("--find-files is for a document: a template directory sends every file in it already")
		return nil, &rep
	case body.Shape != request.Document && body.Shape != request.Markdown:
		rep := inv.usagef("--find-files is for a document: a request is sent as it is, with the files its `files` names")
		return nil, &rep
	}
	dir := filepath.Dir(input)
	// The notes of the first reading of the input, which each reading
	// again would add once more.
	before := len(inv.notes) - len(body.Notes)
	sent := map[string]bool{}
	for range maxFindRounds {
		v, err := c.Validate(ctx, body.JSON())
		if err != nil {
			rep := failure(err, c.BaseURL)
			return nil, &rep
		}
		var found []string
		for _, w := range v.Warnings {
			if w.Code != "resource_not_found" || sent[w.Subject] {
				continue
			}
			path, ok := findBeside(inv, dir, w.Subject)
			if !ok {
				continue
			}
			if err := request.Inside(inv.path(dir), inv.path(path), filepath.ToSlash(path), filepath.ToSlash(dir)); err != nil {
				return nil, inputFailure(inv, err)
			}
			sent[w.Subject] = true
			found = append(found, w.Subject)
			o.files = append(o.files, w.Subject+"="+path)
			fmt.Fprintf(inv.Stderr, "platen %s: sending %s, which the document asks for\n", inv.Command.Name, filepath.ToSlash(path))
		}
		if len(found) == 0 {
			break
		}
		inv.notes = inv.notes[:before]
		var rep *report.Report
		if body, rep = o.body(inv, input); rep != nil {
			return nil, rep
		}
		if !asksForMore(found) {
			break
		}
	}
	return body, nil
}

// findBeside is the file under dir that a document there loads by name,
// and whether there is one: a file, not a directory, by a name that can
// be a request's (fileName) and that --file NAME=PATH can carry.
func findBeside(inv *Invocation, dir, name string) (string, bool) {
	if !fileName(name) || strings.Contains(name, "=") {
		return "", false
	}
	path := filepath.Join(dir, filepath.FromSlash(name))
	st, err := os.Stat(inv.path(path))
	if err != nil || st.IsDir() {
		return "", false
	}
	return path, true
}

// asksForMore is whether one of the files found can itself ask for a
// file: a style sheet (a font, an image) or an SVG (an image).
func asksForMore(names []string) bool {
	for _, n := range names {
		switch strings.ToLower(filepath.Ext(n)) {
		case ".css", ".svg":
			return true
		}
	}
	return false
}
