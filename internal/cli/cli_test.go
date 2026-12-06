package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/buildinfo"
)

// result is what one run left behind.
type result struct {
	code           int
	stdout, stderr string
}

func runWith(table []Command, argv ...string) result {
	var out, errb bytes.Buffer
	code := run(context.Background(), argv, Env{
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errb,
		Getenv: func(string) string { return "" },
	}, table)
	return result{code, out.String(), errb.String()}
}

func platen(argv ...string) result { return runWith(table, argv...) }

func TestNoArgumentsIsAUsageErrorWithTheHelp(t *testing.T) {
	r := platen()
	if r.code != exitUsage {
		t.Errorf("exit %d, want %d", r.code, exitUsage)
	}
	if r.stdout != "" {
		t.Errorf("stdout is the result and nothing was asked for, got %q", r.stdout)
	}
	if !strings.Contains(r.stderr, "usage: platen <command>") {
		t.Errorf("stderr lacks the usage:\n%s", r.stderr)
	}
}

func TestHelpListsEveryCommand(t *testing.T) {
	want := platen("help")
	if want.code != exitOK || want.stderr != "" {
		t.Fatalf("help: exit %d, stderr %q", want.code, want.stderr)
	}
	for _, c := range table {
		if !strings.Contains(want.stdout, "  "+c.Name+" ") || !strings.Contains(want.stdout, c.Summary) {
			t.Errorf("help does not list %q with its summary:\n%s", c.Name, want.stdout)
		}
	}
	for _, spelling := range []string{"--help", "-help", "-h"} {
		if got := platen(spelling); got != want {
			t.Errorf("platen %s differs from platen help: %+v", spelling, got)
		}
	}
}

func TestCommandHelpIsOneTextHoweverItIsAsked(t *testing.T) {
	for _, c := range table {
		want := platen("help", c.Name)
		if want.code != exitOK || want.stderr != "" {
			t.Fatalf("help %s: exit %d, stderr %q", c.Name, want.code, want.stderr)
		}
		if !strings.HasPrefix(want.stdout, "usage: platen "+c.Name) {
			t.Errorf("help %s does not open with its usage line:\n%s", c.Name, want.stdout)
		}
		if !strings.Contains(want.stdout, c.Help) || !strings.Contains(want.stdout, "--help") {
			t.Errorf("help %s lacks its help text or --help:\n%s", c.Name, want.stdout)
		}
		for _, argv := range [][]string{{c.Name, "--help"}, {"--help", c.Name}} {
			if got := platen(argv...); got != want {
				t.Errorf("platen %s differs from platen help %s: %+v", strings.Join(argv, " "), c.Name, got)
			}
		}
	}
}

func TestVersion(t *testing.T) {
	want := result{exitOK, buildinfo.Line() + "\n", ""}
	for _, argv := range [][]string{{"version"}, {"--version"}, {"-version"}} {
		if got := platen(argv...); got != want {
			t.Errorf("platen %s = %+v, want %+v", argv[0], got, want)
		}
	}
	if !strings.HasPrefix(want.stdout, "platen ") {
		t.Errorf("the version line does not open with the name: %q", want.stdout)
	}
}

func TestMistakesNameTheNearMiss(t *testing.T) {
	cases := []struct {
		argv []string
		want []string // each must be in stderr
		not  string   // must not be, when set
	}{
		{[]string{"verion"}, []string{"unknown command `verion`; did you mean `version`?", "run `platen help`"}, ""},
		{[]string{"hlep"}, []string{"did you mean `help`?"}, ""},
		{[]string{"ver"}, []string{"did you mean `version`?"}, ""},
		{[]string{"zzzzzz"}, []string{"unknown command `zzzzzz`\n", "run `platen help`"}, "did you mean"},
		{[]string{"help", "verion"}, []string{"unknown command `verion`; did you mean `version`?"}, ""},
		{[]string{"--verion"}, []string{"unknown option `--verion`; did you mean `--version`?"}, ""},
		{[]string{"--nope"}, []string{"unknown option `--nope`\n"}, "did you mean"},
		{[]string{"version", "--hlep"}, []string{"platen version: unknown option `--hlep`; did you mean `--help`?", "run `platen help version`"}, ""},
		{[]string{"version", "now"}, []string{"platen version: takes no arguments, and was given: now"}, ""},
		{[]string{"help", "version", "help"}, []string{"platen help: takes one command, and was given 2: version help"}, ""},
	}
	for _, c := range cases {
		r := platen(c.argv...)
		name := "platen " + strings.Join(c.argv, " ")
		if r.code != exitUsage {
			t.Errorf("%s: exit %d, want %d", name, r.code, exitUsage)
		}
		if r.stdout != "" {
			t.Errorf("%s: a mistake wrote to stdout: %q", name, r.stdout)
		}
		for _, w := range c.want {
			if !strings.Contains(r.stderr, w) {
				t.Errorf("%s: stderr lacks %q:\n%s", name, w, r.stderr)
			}
		}
		if c.not != "" && strings.Contains(r.stderr, c.not) {
			t.Errorf("%s: stderr guesses where nothing is near:\n%s", name, r.stderr)
		}
	}
}

func TestTheTableIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range table {
		if c.Name == "" || c.Name != strings.ToLower(c.Name) || strings.ContainsAny(c.Name, " -") {
			t.Errorf("command name %q: want one lower-case word", c.Name)
		}
		if seen[c.Name] {
			t.Errorf("command %q is in the table twice", c.Name)
		}
		seen[c.Name] = true
		if c.Summary == "" || strings.HasSuffix(c.Summary, ".") || strings.Contains(c.Summary, "\n") {
			t.Errorf("%s: summary %q: want one line with no full stop", c.Name, c.Summary)
		}
		if strings.TrimSpace(c.Help) == "" || c.Help != strings.TrimSpace(c.Help) {
			t.Errorf("%s: help is empty or has space around it", c.Name)
		}
		if c.Bind == nil {
			t.Fatalf("%s: no Bind", c.Name)
		}
		fs := newFlagSet(c.Name)
		if c.Bind(fs) == nil {
			t.Errorf("%s: Bind returned no Run", c.Name)
		}
		fs.VisitAll(func(f *flag.Flag) {
			if f.Name == "help" {
				t.Errorf("%s declares --help, which every command has already", c.Name)
			}
			if f.Usage == "" {
				t.Errorf("%s: option %s says nothing in the help", c.Name, dashed(f.Name))
			}
		})
	}
}

// drawTable holds a command shaped as render will be, to test how options
// are read: a path, two whole numbers one of which is -h, and an option
// that stands alone.
func drawTable(got *string) []Command {
	return []Command{{
		Name:    "draw",
		Summary: "a command for the tests",
		Args:    "FILE",
		Help:    "Draws nothing.",
		Bind: func(fs *flag.FlagSet) Run {
			out := fs.String("o", "", "write the document to `file`")
			w := fs.Int("w", 600, "the width in `pixels`")
			h := fs.Int("h", 400, "the height in `pixels`")
			png := fs.Bool("png", false, "draw one page as a PNG")
			locale := fs.String("locale", "en", "the `name` of a locale")
			return func(_ context.Context, inv *Invocation) int {
				*got = fmt.Sprintf("o=%s w=%d h=%d png=%t locale=%s args=%q", *out, *w, *h, *png, *locale, inv.Args)
				return exitOK
			}
		},
	}, helpCommand}
}

func TestOptionsAreReadWhereverTheyStand(t *testing.T) {
	cases := []struct {
		argv []string
		want string
	}{
		{[]string{"a.json"}, `o= w=600 h=400 png=false locale=en args=["a.json"]`},
		{[]string{"a.json", "-o", "a.pdf"}, `o=a.pdf w=600 h=400 png=false locale=en args=["a.json"]`},
		{[]string{"-o", "a.pdf", "a.json"}, `o=a.pdf w=600 h=400 png=false locale=en args=["a.json"]`},
		{[]string{"-w", "800", "a.json", "-h", "300", "--png", "--locale", "fr"}, `o= w=800 h=300 png=true locale=fr args=["a.json"]`},
		{[]string{"a.json", "--w=800", "-locale=fr", "--png=false"}, `o= w=800 h=400 png=false locale=fr args=["a.json"]`},
		{[]string{"-", "-o", "-"}, `o=- w=600 h=400 png=false locale=en args=["-"]`},
		{[]string{"--png", "a.json", "b.json"}, `o= w=600 h=400 png=true locale=en args=["a.json" "b.json"]`},
		{[]string{"-o", "a.pdf", "--", "-odd-name.json", "--png"}, `o=a.pdf w=600 h=400 png=false locale=en args=["-odd-name.json" "--png"]`},
		{[]string{"-o", "--png", "a.json"}, `o=--png w=600 h=400 png=false locale=en args=["a.json"]`},
	}
	for _, c := range cases {
		var got string
		r := runWith(drawTable(&got), append([]string{"draw"}, c.argv...)...)
		if r.code != exitOK || r.stderr != "" {
			t.Errorf("draw %s: exit %d, stderr %q", strings.Join(c.argv, " "), r.code, r.stderr)
			continue
		}
		if got != c.want {
			t.Errorf("draw %s:\n got %s\nwant %s", strings.Join(c.argv, " "), got, c.want)
		}
	}
}

func TestOptionMistakesSayWhatIsWrong(t *testing.T) {
	cases := []struct {
		argv []string
		want string
	}{
		{[]string{"a.json", "--locle", "fr"}, "platen draw: unknown option `--locle`; did you mean `--locale`?"},
		{[]string{"a.json", "-pngg"}, "unknown option `--pngg`; did you mean `--png`?"},
		{[]string{"a.json", "-x"}, "unknown option `-x`\n"},
		{[]string{"a.json", "-o"}, "option `-o` needs a value"},
		{[]string{"a.json", "-w", "wide"}, "option `-w` does not take \"wide\": not a value it reads"},
		{[]string{"a.json", "--png=maybe"}, "option `--png` does not take \"maybe\""},
		// -h is the height here, so with no number after it this is a
		// missing value and not a request for help.
		{[]string{"a.json", "-h"}, "option `-h` needs a value"},
	}
	for _, c := range cases {
		var got string
		r := runWith(drawTable(&got), append([]string{"draw"}, c.argv...)...)
		name := "draw " + strings.Join(c.argv, " ")
		if r.code != exitUsage || r.stdout != "" || got != "" {
			t.Errorf("%s: exit %d, stdout %q, ran %q; want a usage error and nothing run", name, r.code, r.stdout, got)
		}
		if !strings.Contains(r.stderr, c.want) || !strings.Contains(r.stderr, "run `platen help draw`") {
			t.Errorf("%s: stderr lacks %q or where to look:\n%s", name, c.want, r.stderr)
		}
	}
}

func TestHelpOfACommandListsItsOptions(t *testing.T) {
	var got string
	tbl := drawTable(&got)
	r := runWith(tbl, "draw", "a.json", "--help")
	if r.code != exitOK || r.stderr != "" || got != "" {
		t.Fatalf("draw --help: exit %d, stderr %q, ran %q", r.code, r.stderr, got)
	}
	want := "usage: platen draw FILE\n\nDraws nothing.\n\noptions:\n" +
		"  -h PIXELS      the height in pixels\n" +
		"  --locale NAME  the name of a locale\n" +
		"  -o FILE        write the document to file\n" +
		"  --png          draw one page as a PNG\n" +
		"  -w PIXELS      the width in pixels\n" +
		"  --help         print this\n"
	if r.stdout != want {
		t.Errorf("draw --help:\n got:\n%s\nwant:\n%s", r.stdout, want)
	}
	// A command with no -h of its own reads -h as help.
	if h := runWith(tbl, "help", "-h"); h.code != exitOK || !strings.HasPrefix(h.stdout, "usage: platen help") {
		t.Errorf("help -h: %+v", h)
	}
}

func TestNearest(t *testing.T) {
	names := []string{"render", "validate", "examples", "skill", "version", "help"}
	cases := []struct {
		given string
		want  string
	}{
		{"rendr", "render"},
		{"redner", "render"},
		{"validat", "validate"},
		{"val", "validate"},
		{"example", "examples"},
		{"skil", "skill"},
		{"x", ""},
		{"document", ""},
		{"", ""},
	}
	for _, c := range cases {
		got := strings.Join(nearest(c.given, names), ",")
		if got != c.want {
			t.Errorf("nearest(%q) = %q, want %q", c.given, got, c.want)
		}
	}
	if got := didYouMean([]string{"a", "b", "c"}); got != "; did you mean `a`, `b` or `c`?" {
		t.Errorf("didYouMean of three = %q", got)
	}
}
