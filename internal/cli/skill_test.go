package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/api/apitest"
	"github.com/kmoneil/platen-cli/internal/cred"
	"github.com/kmoneil/platen-cli/internal/examples"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/skill"
)

func TestSkillPrintsTheShortGuideATopicOrTheWhole(t *testing.T) {
	w := &world{}
	short := w.run(table, "skill")
	if short.code != 0 || short.stdout != skill.Short() || short.stderr != "" {
		t.Fatalf("%+v", short)
	}
	render, _ := skill.Topic("render")
	print, _ := skill.Topic("print")
	if r := w.run(table, "skill", "render"); r.code != 0 || r.stdout != render {
		t.Errorf("skill render: %+v", r)
	}
	if r := w.run(table, "skill", "render", "print"); r.code != 0 || r.stdout != render+print {
		t.Errorf("skill render print: %d, %d bytes", r.code, len(r.stdout))
	}
	if r := w.run(table, "skill", "--all"); r.code != 0 || r.stdout != skill.Text {
		t.Errorf("skill --all: %d, %d bytes", r.code, len(r.stdout))
	}
	if r := w.run(table, "skill", "--json", "print"); !strings.Contains(r.stdout, `"guide":"## CSS for print: platen print\n`) {
		t.Errorf("--json: %.200s", r.stdout)
	}
}

func TestSkillMistakes(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want string
	}{
		{[]string{"skill", "rendr"}, "platen skill: no topic `rendr`; did you mean `render`?\nthe topics are render, validate, inspect, examples,"},
		{[]string{"skill", "--all", "print"}, "--all prints every topic: give it, or the topics, not both"},
		{[]string{"skill", "--install", "x", "print"}, "--install writes the skill, and prints no part of the guide"},
		{[]string{"skill", "--instal", "x"}, "unknown option `--instal`; did you mean `--install`?"},
	} {
		r := (&world{dir: t.TempDir()}).run(table, c.argv...)
		if r.code != exitUsage || r.stdout != "" || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%q: %+v", c.argv, r)
		}
	}
}

func TestSkillInstallWritesTheStubAndNoCopy(t *testing.T) {
	dir := files(t, map[string]string{"file": ""})
	w := &world{dir: dir}
	r := w.run(table, "skill", "--install", "skills")
	want := filepath.Join("skills", "platen", "SKILL.md")
	if r.code != 0 || r.stdout != want+"\n" || r.stderr != "" {
		t.Fatalf("%+v", r)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, want)); string(got) != skill.Stub() {
		t.Errorf("wrote:\n%s", got)
	}
	// Again, over the first: an upgrade's install.
	if r := w.run(table, "skill", "--install", "skills"); r.code != 0 {
		t.Errorf("again: %+v", r)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "skills", "platen")); err != nil || len(entries) != 1 {
		t.Errorf("left behind: %v, %v", entries, err)
	}
	if r := w.run(table, "skill", "--install", "skills", "--json"); !strings.Contains(r.stdout, `"installed":`+strconv.Quote(want)) {
		t.Errorf("--json: %s", r.stdout)
	}
	// A directory that cannot be made is the output's failure.
	if r := w.run(table, "skill", "--install", "file"); r.code != exitcode.File.Int() || !strings.Contains(r.stderr, "(unwritable_output)") {
		t.Errorf("into a file: %+v", r)
	}
}

// A link where the skill goes is how another install put it there:
// --install refuses it rather than write into what it points to, and
// names that, whether it exists or not.
func TestSkillInstallRefusesALink(t *testing.T) {
	dir := files(t, map[string]string{"keg/skill/SKILL.md": "the keg's own\n", "skills/keep": ""})
	keg := filepath.Join(dir, "keg", "skill")
	if err := os.Symlink(keg, filepath.Join(dir, "skills", "platen")); err != nil {
		t.Skipf("no symlink here: %v", err)
	}
	w := &world{dir: dir}
	r := w.run(table, "skill", "--install", "skills")
	if r.code != exitcode.File.Int() || r.stdout != "" ||
		!strings.Contains(r.stderr, "is a link to "+keg+", and --install does not write through one (unwritable_output)") ||
		!strings.Contains(r.stderr, "remove the link itself, not what it points to") {
		t.Errorf("%+v", r)
	}
	if got, _ := os.ReadFile(filepath.Join(keg, "SKILL.md")); string(got) != "the keg's own\n" {
		t.Errorf("wrote through the link: %q", got)
	}
	// A link to nothing is refused too: writing through it would make
	// the folder it names, wherever that is.
	if err := os.RemoveAll(keg); err != nil {
		t.Fatal(err)
	}
	if r := w.run(table, "skill", "--install", "skills"); r.code != exitcode.File.Int() || !strings.Contains(r.stderr, "is a link to ") {
		t.Errorf("dangling: %+v", r)
	}
	if _, err := os.Lstat(keg); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("made what the link points to: %v", err)
	}
}

// step is one command a console block of the guide shows, and what the
// block shows coming of it.
type step struct {
	shown string
	// pipeline is each platen command of the line, the output of one the
	// input of the next.
	pipeline [][]string
	// to is the file stdout is sent to, "" for the terminal.
	to string
	// echo is `echo $?`: the last command's exit status.
	echo bool
	want []string
}

// consoleSteps reads the ```console blocks of where's text: a `$ ` line
// is a command and the lines up to the next are what it prints. Only
// what the test can run is allowed in one: platen commands, a pipe
// between them, `> FILE`, and `echo $?`.
func consoleSteps(t *testing.T, where, text string) []step {
	t.Helper()
	var steps []step
	in := false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case line == "```console":
			in = true
		case line == "```":
			in = false
		case !in:
		case line == "$ echo $?":
			steps = append(steps, step{shown: line, echo: true})
		case strings.HasPrefix(line, "$ "):
			s := step{shown: line}
			cmd := strings.TrimPrefix(line, "$ ")
			if before, file, ok := strings.Cut(cmd, " > "); ok {
				cmd, s.to = before, file
			}
			for _, part := range strings.Split(cmd, " | ") {
				words := strings.Fields(part)
				if len(words) == 0 || words[0] != "platen" || strings.ContainsAny(part, `'"\$;&<`) {
					t.Fatalf("%s shows a command this test cannot run: %s", where, line)
				}
				s.pipeline = append(s.pipeline, words[1:])
			}
			steps = append(steps, s)
		case len(steps) == 0:
			t.Fatalf("%s: a console block opens with output: %q", where, line)
		default:
			steps[len(steps)-1].want = append(steps[len(steps)-1].want, line)
		}
	}
	return steps
}

// serveTheGuide is a server that answers as the live one would for what
// the guide shows: the examples from the copies built in, a verdict or a
// document chosen by what the body holds, and the recorded capabilities.
func serveTheGuide(t *testing.T) string {
	t.Helper()
	pagesOf := func(body []byte) int {
		var sent struct {
			HTML string `json:"html"`
		}
		_ = json.Unmarshal(body, &sent)
		for _, e := range examples.Builtin() {
			var own struct {
				HTML string `json:"html"`
			}
			raw, _ := examples.Request(e.Slug)
			if json.Unmarshal(raw, &own) == nil && own.HTML == sent.HTML {
				return e.Pages
			}
		}
		return 1
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		validate := r.URL.Path == "/v1/validate"
		flawed := bytes.Contains(body, []byte("invoice.numbr"))
		strict := bytes.Contains(body, []byte(`"strict":true`))
		name := ""
		switch {
		case r.URL.Path == "/v1/capabilities":
			name = "capabilities"
		case r.URL.Path == "/v1/examples":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write(examples.BuiltinList())
			return
		case strings.HasPrefix(r.URL.Path, "/templates/"), strings.HasPrefix(r.URL.Path, "/docs/examples/"):
			i := slices.IndexFunc(examples.Builtin(), func(e examples.Example) bool { return e.Request == r.URL.Path })
			if i < 0 {
				http.NotFound(w, r)
				return
			}
			raw, _ := examples.Request(examples.Builtin()[i].Slug)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write(raw)
			return
		case validate && bytes.Contains(body, []byte("{% if invoice.paid %}Paid</p>")):
			name = "validate_invalid"
		case validate && flawed && strict:
			name = "validate_strict"
		case validate && flawed:
			name = "validate_warnings"
		case validate:
			name = "validate_clean"
		case r.URL.Path == "/v1/merge":
			name = "merge_warnings"
		case r.URL.Path != "/v1/render":
			http.NotFound(w, r)
			return
		case flawed && strict:
			name = "strict_failed"
		case flawed:
			name = "render_warnings"
		case bytes.Contains(body, []byte(`"format":"png"`)):
			name = "render_png"
		default:
			name = "render_clean"
		}
		rec := apitest.Load(t, name)
		if name == "validate_clean" {
			rec.Body = bytes.Replace(rec.Body, []byte(`"pages":1`), []byte(`"pages":`+strconv.Itoa(pagesOf(body))), 1)
			// The sheets of the examples the guide and the README validate,
			// as the server answered on 2026-12-08; any other document is
			// on the recording's, the default.
			for mark, sheet := range map[string]string{
				`size: A4`:          `{"name":"A4","landscape":false,"width_mm":209.89,"height_mm":297.01,"default":false}`,
				`size: 80mm 178mm`:  `{"name":null,"landscape":false,"width_mm":80.09,"height_mm":178.14,"default":false}`,
				`size: 105mm 148mm`: `{"name":null,"landscape":false,"width_mm":105.16,"height_mm":148.17,"default":false}`,
			} {
				if bytes.Contains(body, []byte(mark)) {
					rec.Body = bytes.Replace(rec.Body, []byte(`"sheet":{"name":"letter","landscape":false,"width_mm":215.9,"height_mm":279.4,"default":true}`), []byte(`"sheet":`+sheet), 1)
				}
			}
		}
		rec.Write(w)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// Every command the guide shows is run, in the guide's order, in one
// directory, and prints each line the guide shows under it.
func TestEveryCommandTheGuideShowsDoesWhatItSays(t *testing.T) {
	// What the guide's examples take as there: a document with two
	// mistakes in it, and a template with a tag never closed.
	dir := files(t, map[string]string{
		"docs/invoice.html":    "<h1>Invoice {{ invoice.numbr }}</h1>\n<p>Thank you.</p>\n<img src=\"logo.png\">",
		"docs/order.json":      `{"invoice": {"number": 42}}`,
		"docs/logo.png":        "L",
		"broken/template.html": "<h1>Invoice</h1>\n<p>{% if invoice.paid %}Paid</p>",
		"broken/data.json":     "{}",
		// One template over a directory of data files.
		"statement/template.html": "<p>{{ name }}</p>",
		"customers/acme.json":     `{"name": "Acme"}`,
		"customers/globex.json":   `{"name": "Globex"}`,
	})
	w := &world{env: map[string]string{api.EnvBaseURL: serveTheGuide(t)}, dir: dir, cache: t.TempDir()}
	if n := runConsole(t, "the guide", skill.Text, w); n < 15 {
		t.Fatalf("%d commands in the guide's console blocks", n)
	}
}

// runConsole runs every command of where's console blocks in w, in
// order, and checks each prints each line shown under it; it returns how
// many it ran.
func runConsole(t *testing.T, where, text string, w *world) int {
	t.Helper()
	steps := consoleSteps(t, where, text)
	last := 0
	for _, s := range steps {
		if s.echo {
			if len(s.want) != 1 || s.want[0] != strconv.Itoa(last) {
				t.Errorf("%s shows exit %v, and the command before it exits %d", where, s.want, last)
			}
			continue
		}
		var r result
		for _, argv := range s.pipeline {
			w.stdin = r.stdout
			r = w.run(table, argv...)
		}
		w.stdin = ""
		last = r.code
		printed := r.stdout + r.stderr
		if s.to != "" {
			if err := os.WriteFile(filepath.Join(w.dir, s.to), []byte(r.stdout), 0o644); err != nil {
				t.Fatal(err)
			}
			printed = r.stderr
		}
		lines := strings.Split(printed, "\n")
		for _, want := range s.want {
			// A path platen prints is the system's, as out\acme.pdf on
			// Windows, where the guide shows out/acme.pdf.
			if want != "..." && !slices.Contains(lines, want) && !slices.Contains(lines, filepath.FromSlash(want)) {
				t.Errorf("%s\n  %s shows %q, and it printed:\n%s", s.shown, where, want, printed)
			}
		}
		if len(s.want) == 0 && r.code != 0 {
			t.Errorf("%s\n  exits %d: %s", s.shown, r.code, r.stderr)
		}
	}
	return len(steps)
}

// mention is a command of platen's, or an option, that the guide names.
var (
	commandMention = regexp.MustCompile("platen ([a-z]+)")
	optionMention  = regexp.MustCompile("(^|[\\s`(])(--[a-z][a-z-]*)")
)

func TestEveryCommandAndOptionTheGuideNamesExists(t *testing.T) {
	options := map[string]bool{"--json": true, "--help": true, "--version": true}
	commands := map[string]bool{}
	for _, c := range table {
		commands[c.Name] = true
		fs := flag.NewFlagSet(c.Name, flag.ContinueOnError)
		if c.Bind != nil {
			c.Bind(fs)
		}
		fs.VisitAll(func(f *flag.Flag) {
			if len(f.Name) > 1 {
				options["--"+f.Name] = true
			}
		})
	}
	for _, m := range commandMention.FindAllStringSubmatch(skill.Text, -1) {
		// `platen test` is named once, as what exit 10 is kept for, and
		// "platen is", "platen sits" are prose.
		prose := []string{"test", "is", "sits", "stands", "command", "never", "does", "installed", "s"}
		// A topic's heading ends `platen TOPIC`.
		if !commands[m[1]] && !slices.Contains(prose, m[1]) && !slices.Contains(skill.Topics(), m[1]) {
			t.Errorf("the guide names `platen %s`, which is no command", m[1])
		}
	}
	for _, m := range optionMention.FindAllStringSubmatch(skill.Text, -1) {
		if !options[m[2]] {
			t.Errorf("the guide names %s, which no command takes", m[2])
		}
	}
	// And every command has a line in the short guide, and a topic or a
	// line in one.
	short := skill.Short()
	for _, c := range table {
		if !strings.Contains(short, "`platen "+c.Name) {
			t.Errorf("the short guide has no line for `platen %s`", c.Name)
		}
	}
}

// tableRows is the rows of each Markdown table in text, without the
// header and the rule under it.
func tableRows(text string) [][]string {
	var rows [][]string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "|---") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		rows = append(rows, cells)
	}
	return rows
}

func TestTheGuidesExitTableIsTheExitTable(t *testing.T) {
	start := strings.Index(skill.Text, "\n## Exit status\n")
	end := strings.Index(skill.Text, "\n## Limits\n")
	var got []string
	for _, row := range tableRows(skill.Text[start:end]) {
		if row[0] != "Exit" {
			got = append(got, row[0]+" "+row[1])
		}
	}
	var want []string
	for _, c := range exitcode.All() {
		want = append(want, strconv.Itoa(c.Int())+" "+c.Name())
	}
	if !slices.Equal(got, want) {
		t.Errorf("the guide's exits:\n%q\nthe table's:\n%q", got, want)
	}
}

// Every code the guide names is one there is, with the exit it has; and
// every code the server has is in the guide.
func TestEveryCodeTheGuideNamesExistsWithItsExit(t *testing.T) {
	var caps struct {
		Warnings []string `json:"warnings"`
		Errors   []struct {
			Code   string `json:"code"`
			Status int    `json:"status"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(apitest.Load(t, "capabilities").Body, &caps); err != nil {
		t.Fatal(err)
	}
	status := map[string]int{}
	for _, e := range caps.Errors {
		status[e.Code] = e.Status
	}
	own := map[string]exitcode.Code{
		report.CodeUsage: exitcode.Usage, report.CodeUnreadableInput: exitcode.File, report.CodeUnwritableOutput: exitcode.File,
		report.CodeFileOutside: exitcode.File, report.CodeMalformedInput: exitcode.MalformedInput,
		report.CodeNetwork: exitcode.Unavailable, report.CodeBadAnswer: exitcode.Unavailable,
		cred.CodeInsecure: exitcode.Auth, cred.CodeUnsafe: exitcode.Auth, cred.CodeUnreadable: exitcode.Auth,
	}
	topic, _ := skill.Topic("errors")
	named := map[string]bool{}
	for _, row := range tableRows(topic) {
		code := row[0]
		named[code] = true
		switch {
		case code == "Code" || code == "Warning":
		case len(row) == 2:
			if !slices.Contains(caps.Warnings, code) {
				t.Errorf("the guide names the warning %s, which the server does not have", code)
			}
		default:
			want, isOwn := own[code]
			if st, ok := status[code]; ok {
				want = exitcode.ForProblem(code, st)
			} else if !isOwn {
				t.Errorf("the guide names the error %s, which nothing gives", code)
				continue
			}
			if row[1] != strconv.Itoa(want.Int()) {
				t.Errorf("the guide says %s exits %s, and it exits %d", code, row[1], want.Int())
			}
		}
	}
	for code := range status {
		if !named[code] {
			t.Errorf("the guide has no row for the server's error %s", code)
		}
	}
	for _, code := range caps.Warnings {
		if !named[code] {
			t.Errorf("the guide has no row for the server's warning %s", code)
		}
	}
	for code := range own {
		if !named[code] {
			t.Errorf("the guide has no row for platen's own %s", code)
		}
	}
}

// Every example the guide names is one there is.
func TestEveryExampleTheGuideNamesExists(t *testing.T) {
	topic, _ := skill.Topic("print")
	for _, m := range regexp.MustCompile("\\(`([a-z-]+)`\\)").FindAllStringSubmatch(topic, -1) {
		if e, ok := examples.Builtin().Find(m[1]); !ok || e.Group != "print" {
			t.Errorf("the print topic points at the example %s, which is not one of the print group", m[1])
		}
	}
	list, _ := skill.Topic("examples")
	for _, e := range examples.Builtin() {
		if !strings.Contains(list, "`"+e.Slug+"`") {
			t.Errorf("the examples topic does not name %s", e.Slug)
		}
	}
}

// The charts part names only kinds the server draws: each series' type
// is one of template.charts.kinds, and the kinds from rows are its
// row_kinds, in its order. Each option it writes whole is JSON, so one
// copied from it is not refused as not an option. Each was drawn with
// no warning on the live server when it was written (t126).
func TestChartsInTheGuideAreWhatTheServerDraws(t *testing.T) {
	var caps struct {
		Template struct {
			Charts struct {
				Kinds    []string `json:"kinds"`
				RowKinds []string `json:"row_kinds"`
			} `json:"charts"`
		} `json:"template"`
	}
	if err := json.Unmarshal(apitest.Load(t, "capabilities").Body, &caps); err != nil {
		t.Fatal(err)
	}
	part, ok := skill.Topic("charts")
	if !ok {
		t.Fatal("the guide has no part charts")
	}
	types := regexp.MustCompile(`"type": "([A-Za-z]+)"`).FindAllStringSubmatch(part, -1)
	if len(types) < 10 {
		t.Errorf("the part names %d series types; want the options it shows", len(types))
	}
	for _, m := range types {
		if m[1] != "category" && m[1] != "value" && !slices.Contains(caps.Template.Charts.Kinds, m[1]) {
			t.Errorf("the part names the type %q, which template.charts.kinds does not have", m[1])
		}
	}
	rk := caps.Template.Charts.RowKinds
	if len(rk) != 5 {
		t.Fatalf("row_kinds %v", rk)
	}
	if rows := "`" + strings.Join(rk[:4], "`, `") + "` or `" + rk[4] + "`"; !strings.Contains(part, "The kind is "+rows+".") {
		t.Errorf("the part does not name the row kinds as %s", rows)
	}
	for _, block := range regexp.MustCompile("(?s)```json\n(.*?)```").FindAllStringSubmatch(part, -1) {
		if !json.Valid([]byte("{" + block[1] + "}")) {
			t.Errorf("an option in the part is not JSON:\n%s", block[1])
		}
	}
	series := regexp.MustCompile("`(\\{\"type\": [^`]*\\})`").FindAllStringSubmatch(part, -1)
	if len(series) < 5 {
		t.Errorf("the part writes %d series whole", len(series))
	}
	for _, m := range series {
		if !json.Valid([]byte(m[1])) {
			t.Errorf("a series in the part is not JSON: %s", m[1])
		}
	}
}
