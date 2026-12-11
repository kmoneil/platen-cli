package request

import (
	"embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/near"
	"github.com/kmoneil/platen-cli/internal/report"
)

// Markdown is the shape of an INPUT that is a Markdown file: the server's
// `markdown` filter draws its text, in a template and a style sheet that
// are built in here.
const Markdown = "markdown"

//go:embed themes/*.css
var themeFiles embed.FS

// DefaultTheme is the style sheet a Markdown file is drawn in when
// neither --theme nor its front matter names one.
const DefaultTheme = "report"

// Theme is one of the built-in style sheets for a Markdown file.
type Theme struct {
	// Name is what --theme takes.
	Name string
	// About is its first line's comment: what it is for.
	About string
}

// Themes lists the built-in style sheets, in name order.
func Themes() []Theme {
	entries, _ := themeFiles.ReadDir("themes")
	var themes []Theme
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".css")
		if name == "base" {
			continue
		}
		css, _ := themeFiles.ReadFile("themes/" + e.Name())
		first, _, _ := strings.Cut(string(css), "\n")
		about := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(first, "/*"), "*/"))
		themes = append(themes, Theme{name, strings.TrimPrefix(about, name+": ")})
	}
	sort.Slice(themes, func(i, j int) bool { return themes[i].Name < themes[j].Name })
	return themes
}

// themeCSS is a theme's style sheet: what every theme shares, then its
// own rules.
func themeCSS(name string) (string, bool) {
	own, err := themeFiles.ReadFile("themes/" + name + ".css")
	if err != nil || name == "base" {
		return "", false
	}
	base, _ := themeFiles.ReadFile("themes/base.css")
	return string(base) + string(own), true
}

// isMarkdown is whether a file's name says it holds Markdown.
func isMarkdown(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown":
		return true
	}
	return false
}

// pageSize is what front matter's `size` may hold: a sheet's name, with
// landscape or portrait, or two lengths. It goes into a style sheet, so
// it is held to what a size is written with.
var pageSize = regexp.MustCompile(`^[A-Za-z0-9.]+( [A-Za-z0-9.]+)?$`)

// markdown reads INPUT as a Markdown file. Its text is the data's `body`,
// which the built-in template hands to the server's markdown filter, and
// a theme is the style sheet. Front matter (a block of `key: value` lines
// between two lines of ---, at the very start) gives the title, author,
// language, sheet and theme; the option's theme goes over the file's.
func (b *builder) markdown(input, theme string) error {
	data, shown, err := b.read(input, "INPUT")
	if err != nil {
		return err
	}
	if err := notUTF8(data, shown, "The document is not UTF-8"); err != nil {
		return err
	}
	bad := func(detail string) error {
		return &Error{
			Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "The Markdown file's front matter cannot be used",
			Detail: detail, Hint: nothingSent, File: shown,
		}
	}
	meta, text := frontMatter(strings.TrimPrefix(string(data), string(bom)))
	if theme == "" {
		theme = meta["theme"]
	}
	if theme == "" {
		theme = DefaultTheme
	}
	css, ok := themeCSS(theme)
	if !ok {
		names := themeNames()
		detail := fmt.Sprintf("there is no theme %q: the themes are %s%s", theme, strings.Join(names, ", "), near.DidYouMean(near.Nearest(theme, names)))
		if meta["theme"] == theme {
			return bad(shown + ": " + detail)
		}
		return usage("--theme: " + detail)
	}
	if size := meta["size"]; size != "" {
		if !pageSize.MatchString(size) {
			return bad(fmt.Sprintf("%s: size is %q, and a sheet is a name (A4, letter, A4 landscape) or two lengths (100mm 150mm)", shown, size))
		}
		css += "@page { size: " + size + " }\n"
	}
	title := meta["title"]
	if title == "" {
		title = firstHeading(text)
	}
	if title == "" && input != "-" {
		base := filepath.Base(input)
		title = strings.TrimSuffix(base, filepath.Ext(base))
	}
	lang := meta["lang"]
	if lang == "" {
		lang = "en"
	}
	fields := map[string]string{"body": text, "title": title, "lang": lang}
	html := "<!doctype html>\n<html lang=\"{{ lang }}\">\n<meta charset=\"utf-8\">\n<title>{{ title }}</title>\n"
	if author := meta["author"]; author != "" {
		fields["author"] = author
		html += "<meta name=\"author\" content=\"{{ author }}\">\n"
	}
	html += "<div class=\"doc-title\">{{ title }}</div>\n<main>{{ body | markdown }}</main>\n"
	b.body.SetString("html", html)
	b.body.SetString("css", css)
	b.body.fields["data"] = stringsObject(fields)
	b.body.Places = Places{HTML: "the built-in Markdown template", CSS: "the " + theme + " theme", Data: shown}
	b.setBase(input)
	return nil
}

// themeNames is the themes' names, in order.
func themeNames() []string {
	var names []string
	for _, t := range Themes() {
		names = append(names, t.Name)
	}
	return names
}

// stringsObject is a JSON object of text fields, in key order.
func stringsObject(fields map[string]string) json.RawMessage {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out strings.Builder
	out.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			out.WriteByte(',')
		}
		out.Write(quote(k))
		out.WriteByte(':')
		out.Write(quote(fields[k]))
	}
	out.WriteByte('}')
	return json.RawMessage(out.String())
}

// frontMatter splits a Markdown file into its front matter's fields and
// the text after it. Front matter is a first line of ---, lines of `key:
// value`, and a line of --- (or ...). Only a plain `key: value` line is
// read, its value with or without quotes: a list, a nested block or a
// comment is passed by, so a file written for another tool still draws.
// A file that does not open with --- and close it has none, and is all
// text.
func frontMatter(text string) (map[string]string, string) {
	meta := map[string]string{}
	first, rest, ok := strings.Cut(text, "\n")
	if !ok || strings.TrimRight(first, " \t\r") != "---" {
		return meta, text
	}
	for rest != "" {
		var line string
		line, rest, _ = strings.Cut(rest, "\n")
		line = strings.TrimRight(line, " \t\r")
		if line == "---" || line == "..." {
			return meta, rest
		}
		key, value, isField := strings.Cut(line, ":")
		if !isField || key == "" || strings.ContainsAny(key[:1], " \t#-") {
			continue
		}
		value = strings.TrimSpace(value)
		if n := len(value); n >= 2 && (value[0] == '"' || value[0] == '\'') && value[n-1] == value[0] {
			value = value[1 : n-1]
		}
		meta[strings.ToLower(strings.TrimSpace(key))] = value
	}
	// Never closed: it was not front matter.
	return map[string]string{}, text
}

// firstHeading is the text of a Markdown file's first heading of the top
// level, written with one #; "" when it has none.
func firstHeading(text string) string {
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fenced = !fenced
		}
		if !fenced && strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(line[2:]), "#"))
		}
	}
	return ""
}
