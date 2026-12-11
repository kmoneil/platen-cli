package cli

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unnamed is the names nothing in this repository says: the engine that
// draws a document, and what draws a chart in one. The site gives a commit
// and no name, and so does its command line. Each is put together here
// from its parts, so this file does not hold what it looks for.
func unnamed() []string {
	engine := []string{"render", "zig"}
	var names []string
	for _, sep := range []string{".", "-", "_", " ", ""} {
		names = append(names, strings.Join(engine, sep))
	}
	return append(names, "zig"+"-charts", "e"+"charts")
}

// moduleRoot is the directory that holds go.mod, found from the test's own.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the tests")
		}
		dir = parent
	}
}

// notOurs is the directories of a working tree that are not the
// repository's: what a build leaves, and what .gitignore or
// .git/info/exclude keeps out. _reports holds the cold runs, whose agents
// write what they guess the engine is.
var notOurs = map[string]bool{
	"_tmp": true, "_plans": true, "_reviews": true, "_reports": true,
	"bin": true, "dist": true, "vendor": true,
}

// skipped says whether a directory at the root is left out of the walk:
// one notOurs names, or one whose name starts with a dot (git's own, and
// what an editor or a local tool keeps there), but for .github, which
// holds the repository's workflows and is read like the rest.
func skipped(name string) bool {
	return notOurs[name] || (strings.HasPrefix(name, ".") && name != ".github")
}

// TestNothingNamesTheEngine reads every file of the tree, its name and
// its bytes, for the names. A recording of the server's answer, the guide,
// the README and a test are all read: none is an exception.
func TestNothingNamesTheEngine(t *testing.T) {
	root := moduleRoot(t)
	names := unnamed()
	files := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if rel != "." && filepath.Dir(rel) == "." && skipped(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		// CLAUDE.md is a local file that .gitignore keeps out.
		if !d.Type().IsRegular() || rel == "CLAUDE.md" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files++
		for _, text := range [][]byte{[]byte(rel), data} {
			if name, at := firstNamed(text, names); at >= 0 {
				t.Errorf("%s names the engine (%q): ...%s...", rel, name, around(text, at, len(name)))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 10 {
		t.Errorf("read %d files from %s: the walk is not finding the tree", files, root)
	}
}

// firstNamed is the first of the names in text, whatever its case, and
// where; -1 when there is none.
func firstNamed(text []byte, names []string) (string, int) {
	lower := bytes.ToLower(text)
	for _, name := range names {
		if at := bytes.Index(lower, []byte(name)); at >= 0 {
			return name, at
		}
	}
	return "", -1
}

// around is the text either side of a find, on one line.
func around(text []byte, at, n int) string {
	from, to := max(0, at-40), min(len(text), at+n+40)
	return strings.Join(strings.Fields(string(text[from:to])), " ")
}

func TestTheNamesAreFoundWhereTheyAre(t *testing.T) {
	names := unnamed()
	for _, name := range names {
		text := []byte("drawn by " + strings.ToUpper(name[:1]) + name[1:] + " today")
		if got, at := firstNamed(text, names); at != 9 {
			t.Errorf("%q in %q: found %q at %d, want it at 9", name, text, got, at)
		}
	}
	for _, clean := range []string{"", "a PDF, drawn by pdf.littleguy.dev", "render the invoice", "charts in a document"} {
		if got, at := firstNamed([]byte(clean), names); at >= 0 {
			t.Errorf("%q: found %q, and nothing is named there", clean, got)
		}
	}
}
