package request

import (
	"strings"
	"testing"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

const notes = "---\ntitle: \"Q4: the plan\"\nauthor: Ada\nlang: en-GB\nsize: A4 landscape\ntags: [a, b]\nnested:\n  key: no\n# a comment\n---\n# Heading\n\nText with {{ braces }} & <b>.\n"

// A Markdown file is a template built in here, the file's text as its
// data, and a theme as its style sheet.
func TestAMarkdownFileIsDrawnByABuiltInTemplate(t *testing.T) {
	root := tree(t, map[string]string{"notes.md": notes, "plain.markdown": "Just text.\n", "page.txt": "# From stdin\n", "logo.png": "L"})
	body := mustBuild(t, root, "", "notes.md", Options{Files: []string{"logo.png"}})
	got := string(body.JSON())
	wantHTML := `{"html":"<!doctype html>\n<html lang=\"{{ lang }}\">\n<meta charset=\"utf-8\">\n<title>{{ title }}</title>\n<meta name=\"author\" content=\"{{ author }}\">\n<div class=\"doc-title\">{{ title }}</div>\n<main>{{ body | markdown }}</main>\n","css":"`
	wantData := `"data":{"author":"Ada","body":"# Heading\n\nText with {{ braces }} & <b>.\n","lang":"en-GB","title":"Q4: the plan"},"files":[{"name":"logo.png","data":"` + b64("L") + `"}]}`
	if !strings.HasPrefix(got, wantHTML) || !strings.HasSuffix(got, wantData) {
		t.Errorf("notes.md:\n%s", got)
	}
	if body.Shape != Markdown || body.Places.Data != "notes.md" || body.Places.CSS != "the report theme" {
		t.Errorf("shape %s, places %+v", body.Shape, body.Places)
	}
	css, _ := body.Field("css")
	for _, part := range []string{`@page { size: A4 landscape }\n"`, `.doc-title { position: running(doctitle) }`, `/* report: `} {
		if !strings.Contains(string(css), part) {
			t.Errorf("the style sheet lacks %s", part)
		}
	}
	// With no front matter: the first heading is the title, or the file's
	// name, the language is English and no author is said.
	for input, title := range map[string]string{"plain.markdown": "plain"} {
		got := string(mustBuild(t, root, "", input, Options{Theme: "letter"}).JSON())
		if !strings.Contains(got, `"data":{"body":"Just text.\n","lang":"en","title":"`+title+`"}`) || strings.Contains(got, "author") || !strings.Contains(got, "/* letter: ") {
			t.Errorf("%s: %s", input, got)
		}
	}
	for _, c := range []struct{ input, stdin string }{{"page.txt", ""}, {"-", "# From stdin\n"}} {
		got := string(mustBuild(t, root, c.stdin, c.input, Options{As: "markdown"}).JSON())
		if !strings.Contains(got, `"data":{"body":"# From stdin\n","lang":"en","title":"From stdin"}`) {
			t.Errorf("--as markdown %s: %s", c.input, got)
		}
	}
	// The option's theme goes over the file's, and --css is a sheet of
	// one's own in place of any theme.
	themed := tree(t, map[string]string{"n.md": "---\ntheme: brief\n---\nText\n", "own.css": "p{}"})
	for theme, want := range map[string]string{"": "/* brief: ", "letter": "/* letter: "} {
		if css, _ := mustBuild(t, themed, "", "n.md", Options{Theme: theme}).Field("css"); !strings.Contains(string(css), want) {
			t.Errorf("--theme %q: the sheet has no %s", theme, want)
		}
	}
	if css, _ := mustBuild(t, themed, "", "n.md", Options{CSS: "own.css"}).Field("css"); string(css) != `"p{}"` {
		t.Errorf("--css: %s", css)
	}
	// --set reaches what the front matter gave.
	if got := string(mustBuild(t, themed, "", "n.md", Options{Edits: edits(EditSet, "title=Other")}).JSON()); !strings.Contains(got, `"title":"Other"`) {
		t.Errorf("--set title: %s", got)
	}
}

func TestFrontMatterIsPlainFieldsBetweenTwoRules(t *testing.T) {
	for text, want := range map[string]string{
		"---\ntitle: A\n---\nBody":               "title=A|Body",
		"---\r\nTitle:  'A: b'  \r\n...\r\nBody": "title=A: b|Body",
		"---\n---\nBody":                         "|Body",
		"---\ntitle: A\nBody with no end":        "|---\ntitle: A\nBody with no end",
		"Text\n---\ntitle: A\n---\n":             "|Text\n---\ntitle: A\n---\n",
		"---":                                    "|---",
		"":                                       "|",
		"---\n- list\n  indented: x\n: none\n---\n": "|",
	} {
		meta, body := frontMatter(text)
		var got []string
		for _, k := range []string{"title"} {
			if v, ok := meta[k]; ok {
				got = append(got, k+"="+v)
			}
		}
		if s := strings.Join(got, ",") + "|" + body; s != want || (want[0] == '|' && len(meta) != 0) {
			t.Errorf("%q: %q with %v, want %q", text, s, meta, want)
		}
	}
	for text, want := range map[string]string{"# One\n# Two": "One", "text\n```\n# code\n```\n# Real ##\n": "Real", "## Second only": "", "#No space": ""} {
		if got := firstHeading(text); got != want {
			t.Errorf("firstHeading(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestWhatAMarkdownFileCannotTake(t *testing.T) {
	root := tree(t, map[string]string{
		"n.md": "Text\n", "a.html": "<p>", "d.json": "{}", "t/template.html": "<p>",
		"theme.md": "---\ntheme: fancy\n---\nText\n", "size.md": "---\nsize: A4 } body { color: red\n---\nText\n", "bad.md": "\xff",
	})
	for _, c := range []struct {
		input string
		opt   Options
		want  string
	}{
		{"n.md", Options{Theme: "reprot"}, "--theme: there is no theme \"reprot\": the themes are brief, letter, report; did you mean `report`?"},
		{"n.md", Options{Data: "d.json"}, "--data fills a template, and a Markdown file is drawn as it is written: n.md takes none; --set title=... changes what its front matter gives"},
		{"a.html", Options{Theme: "brief"}, "--theme is the style sheet of a Markdown file, and a.html is not one: a file named .md, or --as markdown"},
		{"t", Options{Theme: "brief"}, "--theme is the style sheet of a Markdown file, and t is not one: a file named .md, or --as markdown"},
		{"a.html", Options{As: "pdf"}, `--as takes html, markdown or request, and was given "pdf"`},
	} {
		_, e := build(t, root, "", c.input, c.opt)
		if e == nil || e.Exit != exitcode.Usage || e.Detail != c.want {
			t.Errorf("%s %+v:\n got %+v\nwant %q", c.input, c.opt, e, c.want)
		}
	}
	for input, want := range map[string]string{
		"theme.md": "theme.md: there is no theme \"fancy\": the themes are brief, letter, report",
		"size.md":  "size.md: size is \"A4 } body { color: red\", and a sheet is a name (A4, letter, A4 landscape) or two lengths (100mm 150mm)",
	} {
		_, e := build(t, root, "", input, Options{})
		if e == nil || e.Exit != exitcode.MalformedInput || e.Code != report.CodeMalformedInput || e.Detail != want || e.File != input {
			t.Errorf("%s:\n got %+v\nwant %q", input, e, want)
		}
	}
	if _, e := build(t, root, "", "bad.md", Options{}); e == nil || e.Code != report.CodeNotUTF8 {
		t.Errorf("not UTF-8: %+v", e)
	}
	if got := Themes(); len(got) != 3 || got[0].Name != "brief" || !strings.HasPrefix(got[2].About, "a document of sections") {
		t.Errorf("Themes() = %+v", got)
	}
}
