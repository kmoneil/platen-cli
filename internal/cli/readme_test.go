package cli

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// theREADME is the repository's README.md, read inside each test that
// asks for it: a file read before the tests start is not one go test's
// cache watches, and a changed README would pass on an old result.
func theREADME(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(moduleRoot(t), "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// sectionOf is the part of a Markdown text under a `## ` heading, up to
// the next.
func sectionOf(t *testing.T, text, heading string) string {
	t.Helper()
	start := strings.Index(text, "\n## "+heading+"\n")
	if start < 0 {
		t.Fatalf("README.md has no section %q", heading)
	}
	rest := text[start+1:]
	if end := strings.Index(rest[3:], "\n## "); end >= 0 {
		return rest[:end+4]
	}
	return rest
}

// readmeCommands is each platen command the README writes as code: a
// `$ platen` line of a console block, a `platen` line of a sh block, and
// inline code that starts `platen ` or is an option.
func readmeCommands(text string) (commands, options []string) {
	inline := regexp.MustCompile("`([^`\n]+)`")
	block := ""
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, "```"):
			if block == "" {
				block = strings.TrimPrefix(line, "```") + " "
			} else {
				block = ""
			}
		case block == "console " && strings.HasPrefix(line, "$ platen "):
			commands = append(commands, strings.TrimPrefix(line, "$ "))
		case block == "sh " && strings.HasPrefix(line, "platen "):
			commands = append(commands, line)
		case block == "":
			for _, m := range inline.FindAllStringSubmatch(line, -1) {
				switch {
				case strings.HasPrefix(m[1], "platen "):
					commands = append(commands, m[1])
				case strings.HasPrefix(m[1], "-") && m[1] != "-":
					options = append(options, strings.Fields(m[1])[0])
				}
			}
		}
	}
	return commands, options
}

// Every platen command the README writes is one, with options it takes;
// each command is named and has a row in the table; and every command of
// a console block prints what is shown under it, against a server that
// answers as the live one does.
func TestEveryCommandTheREADMEShowsDoesWhatItSays(t *testing.T) {
	text := theREADME(t)
	commands, options := readmeCommands(text)
	named := map[string]bool{}
	placeholder := func(w string) bool { return strings.ToUpper(w) == w }
	for _, shown := range commands {
		words := strings.Fields(shown)
		if len(words) < 2 || placeholder(words[1]) {
			continue
		}
		cmd := find(table, words[1])
		// `platen test` is named as what exit 10 is kept for, and is coming.
		if cmd == nil && shown != "platen test" {
			t.Errorf("README.md: `%s`: no command %s", shown, words[1])
		}
		if cmd == nil {
			continue
		}
		named[cmd.Name] = true
		if _, _, err := parse(bind(cmd).fs, words[2:]); err != nil {
			t.Errorf("README.md: `%s`: %v", shown, err)
		}
	}
	for _, option := range options {
		name, _, _ := strings.Cut(strings.TrimLeft(option, "-"), "=")
		taken := false
		for i := range table {
			taken = taken || bind(&table[i]).fs.Lookup(name) != nil
		}
		if !taken {
			t.Errorf("README.md names %s, which no command takes", option)
		}
	}
	rows := sectionOf(t, text, "The loop")
	for _, c := range table {
		if !strings.Contains(rows, "| `platen "+c.Name+"` |") {
			t.Errorf("command %s has no row in the README's table", c.Name)
		}
		if !named[c.Name] {
			t.Errorf("the README never names command %s", c.Name)
		}
	}

	w := &world{env: map[string]string{api.EnvBaseURL: serveTheGuide(t)}, dir: t.TempDir(), cache: t.TempDir()}
	if n := runConsole(t, "README.md", text, w); n < 5 {
		t.Errorf("%d commands in the README's console blocks", n)
	}
}

// The skill is installed where the README says, with the commands as
// they are written there: `~` is a home directory of the test's own.
func TestTheREADMEsInstallOfTheSkillWorks(t *testing.T) {
	commands, _ := readmeCommands(sectionOf(t, theREADME(t), "For AI agents"))
	home := t.TempDir()
	w := &world{dir: t.TempDir()}
	ran := 0
	for _, shown := range commands {
		if !strings.HasPrefix(shown, "platen skill --install ") {
			continue
		}
		argv := strings.Fields(strings.ReplaceAll(shown, "~/", home+"/"))[1:]
		if r := w.run(table, argv...); r.code != 0 {
			t.Errorf("`%s` exits %d: %s", shown, r.code, r.stderr)
		}
		if _, err := os.Stat(filepath.Join(argv[len(argv)-1], "platen", "SKILL.md")); err != nil {
			t.Errorf("`%s` wrote no platen/SKILL.md: %v", shown, err)
		}
		ran++
	}
	if ran != 2 {
		t.Errorf("%d installs of the skill in the README, want the two directories", ran)
	}
}

// The picture at the top is a PNG in the repository, shown at half its
// width so it is sharp on a screen of two pixels to a point.
func TestTheREADMEsPictureIsInTheRepository(t *testing.T) {
	m := regexp.MustCompile(`<img src="([^"]+)" width="(\d+)" alt="[^"]+">`).FindStringSubmatch(theREADME(t))
	if m == nil {
		t.Fatal("README.md has no <img> with a src, a width and an alt")
	}
	data, err := os.ReadFile(filepath.Join(moduleRoot(t), filepath.FromSlash(m[1])))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 24 || !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) || string(data[12:16]) != "IHDR" {
		t.Fatalf("%s is not a PNG", m[1])
	}
	shown, _ := strconv.Atoi(m[2])
	if width := int(binary.BigEndian.Uint32(data[16:20])); width != 2*shown {
		t.Errorf("%s is %d pixels wide and shown at %d: want it shown at %d", m[1], width, shown, width/2)
	}
}

func TestTheREADMEsExitTableIsTheCodes(t *testing.T) {
	section := sectionOf(t, theREADME(t), "Exit status")
	var got []string
	for _, row := range tableRows(section) {
		if _, err := strconv.Atoi(row[0]); err == nil {
			got = append(got, strings.Join(row, " | "))
		}
	}
	var want []string
	for _, c := range exitcode.All() {
		want = append(want, strconv.Itoa(c.Int())+" | "+c.Name()+" | "+c.Description())
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("README.md's exit table is not the code's; it is:\n| %s |", strings.Join(want, " |\n| "))
	}
}

// Every field the README names is one the report has, and every field
// always there is named.
func TestTheREADMEsJSONFieldsAreTheReports(t *testing.T) {
	section := sectionOf(t, theREADME(t), "The JSON report")
	var full, minimal bytes.Buffer
	report.Write(&full, nil, true, report.Report{
		Outputs:  []report.Output{{}},
		Warnings: []report.Warning{{}},
		Limits:   map[string]report.Limit{"day": {}},
		Error:    &report.Error{},
	})
	report.Write(&minimal, nil, true, report.Report{})
	keys := map[string]bool{}
	var collect func(v any)
	collect = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				keys[k] = true
				collect(x)
			}
		case []any:
			for _, x := range v {
				collect(x)
			}
		}
	}
	var v any
	if err := json.Unmarshal(full.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	collect(v)
	delete(keys, "day")
	named := map[string]bool{}
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		for _, m := range regexp.MustCompile("`([a-z_0-9]+)`").FindAllStringSubmatch(line, -1) {
			named[m[1]] = true
			if !keys[m[1]] {
				t.Errorf("README.md names field %s, which the report does not have", m[1])
			}
		}
	}
	var always map[string]any
	if err := json.Unmarshal(minimal.Bytes(), &always); err != nil {
		t.Fatal(err)
	}
	for k := range always {
		if !named[k] {
			t.Errorf("README.md does not name %s, which every report has", k)
		}
	}
	if len(always) != 10 || !strings.Contains(section, "Ten fields are always there") {
		t.Errorf("every report has %d fields", len(always))
	}
}
