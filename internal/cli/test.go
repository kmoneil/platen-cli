package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

var testCommand = Command{
	Name:    "test",
	Summary: "check that each template still makes the document it holds, for CI",
	Args:    "DIR...",
	Help: "Checks that each template directory still makes the document it holds,\n" +
		"for a repository's CI. Each is checked as validate checks it, which\n" +
		"spends none of the day's documents, and the hash of the PDF it would\n" +
		"make is compared with the one its platen.json holds:\n" +
		"\n" +
		"    platen test invoice/ receipt/\n" +
		"    platen test --update invoice/\n" +
		"\n" +
		"Each directory is a line on stdout: same, changed, or new when its\n" +
		"platen.json holds nothing yet. --update holds each as it is drawn now:\n" +
		"it writes the document's sha256, pages and renderer into platen.json's\n" +
		"`test`, to commit with the template when a change to it is meant.\n" +
		"\n" +
		"A hash holds only when the document's date is fixed, so a directory\n" +
		"whose platen.json has no document.created_at is refused. When another\n" +
		"renderer drew the held document, the line says so: a new renderer may\n" +
		"move bytes with no change to the template.\n" +
		"\n" +
		"The exit is 10 when a document changed or is new, and otherwise 0, or 4\n" +
		"when one has warnings. A directory that fails gives its own exit, and a\n" +
		"limit reached, a key refused or a server not there stops the run.\n" +
		"--png DIR writes page 1 of each changed template as DIR/NAME.png, to\n" +
		"see what moved: each is a document made, as a render is.",
	Bind: bindTest,
}

func bindTest(fs *flag.FlagSet) Run {
	update := fs.Bool("update", false, "hold each document as it is drawn now: write its sha256, pages and renderer into platen.json")
	pictures := fs.String("png", "", "write page 1 of each changed template into `dir` as NAME.png; each is a document made")
	net := bindNet(fs)
	return func(ctx context.Context, inv *Invocation) report.Report {
		if len(inv.Args) == 0 {
			return inv.usagef("name the template directories to test, as in `platen test invoice/ receipt/`")
		}
		if *update && *pictures != "" {
			return inv.usagef("--update holds what is drawn and --png pictures what changed: give one of them")
		}
		for _, input := range inv.Args {
			if st, err := os.Stat(inv.path(input)); err == nil && !st.IsDir() {
				return inv.usagef("`%s` is a file, and platen test takes template directories, each with its platen.json", input)
			}
		}
		c, rep := net.client(inv)
		if rep != nil {
			return *rep
		}
		t := &tester{inv: inv, c: c, update: *update, pictures: *pictures}
		return t.run(ctx, inv.Args)
	}
}

// tester is one run of `platen test`.
type tester struct {
	inv      *Invocation
	c        *api.Client
	update   bool
	pictures string
}

// run tests each directory in turn and puts what each found together: a
// line each on stdout, every warning, and the exit of the worst.
func (t *tester) run(ctx context.Context, inputs []string) report.Report {
	out := report.Report{Exit: exitcode.OK}
	var text strings.Builder
	var failed *report.Report
	differs := false
	var ms int64
	for _, input := range inputs {
		entry, part := t.one(ctx, input)
		out.Tests = append(out.Tests, entry)
		out.Warnings = append(out.Warnings, part.Warnings...)
		out.WarningsDropped += part.WarningsDropped
		out.Hints = append(out.Hints, part.Hints...)
		if part.Limits != nil {
			out.Limits = part.Limits
		}
		if part.Renderer != nil {
			out.Renderer = part.Renderer
			ms += *part.RenderMs
			out.RenderMs = &ms
		}
		text.WriteString(line(entry))
		differs = differs || entry.Result == "changed" || entry.Result == "new"
		if part.Error != nil && failed == nil {
			failed = &part
		}
		if part.Error != nil && stops(part.Exit) {
			break
		}
	}
	out.Text = text.String()
	switch {
	case failed != nil:
		out.Exit, out.Error = failed.Exit, failed.Error
	case differs:
		out.Exit = exitcode.Changed
	case len(out.Warnings) > 0 || out.WarningsDropped > 0:
		out.Exit = exitcode.Warnings
	}
	return out
}

// stops is whether a failure leaves the rest of the run unable to be
// asked: a limit reached, a key refused, or a server not there.
func stops(code exitcode.Code) bool {
	return code == exitcode.Limit || code == exitcode.Auth || code == exitcode.Unavailable
}

// one tests one directory: what it found, and the report of the asking,
// with its warnings, and its error when it failed.
func (t *tester) one(ctx context.Context, input string) (report.Test, report.Report) {
	entry := report.Test{Input: input, Result: "failed"}
	body, held, rep := t.read(input)
	if rep != nil {
		entry.Error = rep.Error
		return entry, *rep
	}
	entry.Held = held
	part, v := verdict(ctx, t.inv, t.c, input, body)
	if part.Error != nil {
		entry.Error = part.Error
		return entry, part
	}
	if v.SHA256 == nil || !sha256Hex.MatchString(*v.SHA256) {
		part.Exit, part.Error = exitcode.Unavailable, &report.Error{
			Code: report.CodeBadAnswer, Title: "The answer was not the server's",
			Detail: "the server's verdict has no sha256, which platen test compares: the server is older than this platen",
		}
		entry.Error = part.Error
		return entry, part
	}
	entry.Drawn = &report.Held{SHA256: *v.SHA256, Pages: v.Pages, Renderer: v.Renderer}
	entry.Result = compare(held, entry.Drawn)
	switch {
	case t.update && (entry.Result != "same" || held.Renderer != entry.Drawn.Renderer):
		if fail := t.hold(input, entry.Drawn); fail != nil {
			entry.Result, entry.Error = "failed", fail.Error
			return entry, *fail
		}
		entry.Result = "held"
	case t.pictures != "" && entry.Result == "changed":
		path, fail := t.picture(ctx, input)
		if fail != nil {
			entry.Error = fail.Error
			fail.Warnings = nil
			return entry, *fail
		}
		entry.Picture = path
	}
	return entry, part
}

// compare is whether what is drawn now is what is held.
func compare(held, drawn *report.Held) string {
	switch {
	case held == nil:
		return "new"
	case held.SHA256 == drawn.SHA256:
		return "same"
	default:
		return "changed"
	}
}

// read builds a directory's request, and reads what its platen.json
// holds; or the report of why it cannot be tested.
func (t *tester) read(input string) (*request.Body, *report.Held, *report.Report) {
	in := &inputOptions{}
	body, rep := in.body(t.inv, input)
	if rep != nil {
		return nil, nil, rep
	}
	config := filepath.ToSlash(filepath.Join(input, "platen.json"))
	if !dated(body) {
		return nil, nil, &report.Report{Exit: exitcode.MalformedInput, Error: &report.Error{
			Code: report.CodeMalformedInput, Title: "The template cannot be held",
			Detail: input + " sets no document.created_at, so each draw is dated when it is made, and its hash is never the same twice",
			Hint:   `add "document": {"created_at": "2026-01-01T00:00:00Z"} to ` + config + ", the date the document says it was made",
			File:   config,
		}}
	}
	if body.Test == nil {
		return body, nil, nil
	}
	var held report.Held
	if json.Unmarshal(body.Test, &held) != nil || !sha256Hex.MatchString(held.SHA256) || held.Pages < 1 || held.Renderer == "" {
		return nil, nil, &report.Report{Exit: exitcode.MalformedInput, Error: &report.Error{
			Code: report.CodeMalformedInput, Title: "platen.json is not as it should be",
			Detail: config + ": `test` is not what platen test --update writes: a sha256, pages and a renderer",
			Hint:   "`platen test --update " + input + "` writes it again, from the document as it is drawn now",
			File:   config,
		}}
	}
	return body, &held, nil
}

// sha256Hex is a SHA-256 as the server writes one.
var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// dated is whether a request sets the time the document says it was
// made, without which no two draws are the same bytes.
func dated(body *request.Body) bool {
	raw, ok := body.Field("document")
	if !ok {
		return false
	}
	var doc struct {
		CreatedAt *string `json:"created_at"`
	}
	return json.Unmarshal(raw, &doc) == nil && doc.CreatedAt != nil && *doc.CreatedAt != ""
}

// hold writes what is drawn into the directory's platen.json `test`.
func (t *tester) hold(input string, drawn *report.Held) *report.Report {
	path := filepath.Join(t.inv.path(input), "platen.json")
	shown := filepath.ToSlash(filepath.Join(input, "platen.json"))
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		rep := unwritable(shown, err)
		return &rep
	}
	held, _ := json.Marshal(drawn)
	data, err := request.WithTest(old, held)
	if err != nil {
		rep := unwritable(shown, err)
		return &rep
	}
	file, err := create(path)
	if err != nil {
		rep := unwritable(shown, err)
		return &rep
	}
	defer file.discard()
	if err := file.commit(data); err != nil {
		rep := unwritable(shown, err)
		return &rep
	}
	return nil
}

// picture draws page 1 of a directory as a PNG in the pictures directory,
// named after it.
func (t *tester) picture(ctx context.Context, input string) (string, *report.Report) {
	in := &inputOptions{}
	body, rep := in.body(t.inv, input)
	if rep != nil {
		return "", rep
	}
	(&pageOptions{}).apply(body, "png")
	if err := os.MkdirAll(t.inv.path(t.pictures), 0o755); err != nil {
		rep := unwritable(t.pictures, err)
		return "", &rep
	}
	path := filepath.ToSlash(filepath.Join(t.pictures, stem(t.inv, input)+".png"))
	part := render(ctx, t.inv, t.c, input, body, destination{path: path, format: "png"})
	if part.Error != nil {
		return "", &part
	}
	return path, nil
}

// line is a directory's line on stdout.
func line(e report.Test) string {
	switch e.Result {
	case "same":
		if e.Held.Renderer != e.Drawn.Renderer {
			return fmt.Sprintf("%s: same, though the renderer changed from %s to %s; --update holds the new one\n",
				e.Input, e.Held.Renderer, e.Drawn.Renderer)
		}
		return e.Input + ": same\n"
	case "changed":
		s := e.Input + ": changed: " + difference(e.Held, e.Drawn) + "\n"
		if e.Picture != "" {
			s += e.Input + ": page 1 is in " + e.Picture + "\n"
		}
		return s
	case "new":
		return fmt.Sprintf("%s: new: nothing is held; `platen test --update %s` holds the document as it is drawn now (%s)\n",
			e.Input, e.Input, count(e.Drawn.Pages, "page"))
	case "held":
		return fmt.Sprintf("%s: held: %s, sha256 %s\n", e.Input, count(e.Drawn.Pages, "page"), short(e.Drawn.SHA256))
	default:
		return fmt.Sprintf("%s: failed: %s (%s)\n", e.Input, e.Error.Title, e.Error.Code)
	}
}

// difference says how a changed document differs from the held one:
// "sha256 9f86d081884c, where 1113eaf58803 is held", its pages too when
// they differ, and first the renderer when another drew the held one.
func difference(held, drawn *report.Held) string {
	s := fmt.Sprintf("sha256 %s, where %s is held", short(drawn.SHA256), short(held.SHA256))
	if held.Pages != drawn.Pages {
		s = fmt.Sprintf("%s and sha256 %s, where %s and %s are held",
			count(drawn.Pages, "page"), short(drawn.SHA256), count(held.Pages, "page"), short(held.SHA256))
	}
	if held.Renderer != drawn.Renderer {
		s = fmt.Sprintf("the renderer changed from %s to %s, and the document with it: %s", held.Renderer, drawn.Renderer, s)
	}
	return s
}

// short is the first twelve characters of a hash, enough to tell two
// apart in a line.
func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
