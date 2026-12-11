package request

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A link a browser loads the directory's style sheet by, and nothing else.
func TestLinksStyle(t *testing.T) {
	for html, want := range map[string]bool{
		`<link rel="stylesheet" href="style.css">`:                     true,
		`<LINK REL=StyleSheet HREF=style.css>`:                         true,
		`<link href='./style.css' rel='stylesheet'/>`:                  true,
		"<link\n  rel=\"preload stylesheet\"\n  href=\" style.css \">": true,
		`<link rel=stylesheet media=print href=style.css>`:             true,
		`<p>a</p><!-- old --><link rel=stylesheet href=style.css>`:     true,
		`<link rel="stylesheet" href="style.css?v=2">`:                 false,
		`<link rel="stylesheet" href="/style.css">`:                    false,
		`<link rel="stylesheet" href="css/style.css">`:                 false,
		`<link rel="stylesheet" href="Style.css">`:                     false,
		`<link rel="alternate stylesheet" href="style.css">`:           false,
		`<link rel="preload" href="style.css">`:                        false,
		`<link href="style.css">`:                                      false,
		`<!-- <link rel="stylesheet" href="style.css"> -->`:            false,
		`<!-- never closed <link rel="stylesheet" href="style.css">`:   false,
		`<linkx rel="stylesheet" href="style.css">`:                    false,
		`<link rel="stylesheet" data-x=">" href="other.css">style.css`: false,
		`<style>@import "style.css";</style>`:                          false,
		`<link rel="stylesheet" href="style.css`:                       true,
		`<link`:                                                        false,
		``:                                                             false,
	} {
		if got := linksStyle(html); got != want {
			t.Errorf("linksStyle(%q) = %v, want %v", html, got, want)
		}
	}
}

// A document that links its directory's style sheet is sent it as the
// file its link loads, and not as css as well, whatever `files` lists
// and wherever `shared` reads it from; one that does not link it is
// sent it as css (t106).
func TestALinkedStyleSheetIsSentAsTheFileItsLinkLoads(t *testing.T) {
	const link = `<link rel="stylesheet" href="style.css"><p>x</p>`
	root := tree(t, map[string]string{
		"a/template.html": link, "a/style.css": "p{color:red}", "a/logo.png": "L",
		"b/template.html": "<p>x</p>", "b/style.css": "p{color:red}",
		"c/template.html": link, "c/style.css": "p{color:red}", "c/logo.png": "L", "c/platen.json": `{"files": ["logo.png"]}`,
		"shared/style.css": "p{color:navy}",
		"d/template.html":  link, "d/platen.json": `{"shared": {"style.css": "../shared/style.css"}}`,
	})
	for input, want := range map[string]string{
		"a": `{"html":"<link rel=\"stylesheet\" href=\"style.css\"><p>x</p>","files":[{"name":"logo.png","data":"` + b64("L") + `"},{"name":"style.css","data":"` + b64("p{color:red}") + `"}]}`,
		"b": `{"html":"<p>x</p>","css":"p{color:red}"}`,
		"c": `{"html":"<link rel=\"stylesheet\" href=\"style.css\"><p>x</p>","files":[{"name":"logo.png","data":"` + b64("L") + `"},{"name":"style.css","data":"` + b64("p{color:red}") + `"}]}`,
		"d": `{"html":"<link rel=\"stylesheet\" href=\"style.css\"><p>x</p>","files":[{"name":"style.css","data":"` + b64("p{color:navy}") + `"}]}`,
	} {
		if got := string(mustBuild(t, root, "", input, Options{}).JSON()); got != want {
			t.Errorf("%s: got %s\nwant %s", input, got, want)
		}
	}
	// --css is a sheet besides the one the document links.
	body := mustBuild(t, tree(t, map[string]string{"a/template.html": link, "a/style.css": "p{}", "first.css": "h1{}"}), "", "a", Options{CSS: "first.css"})
	if css, _ := body.Field("css"); string(css) != `"h1{}"` || travelling(t, body) != "style.css" {
		t.Errorf("--css: css %s, files %s", css, travelling(t, body))
	}
}

// Unpacked, a request whose document links style.css and that carries it
// as a file is a directory whose style.css is that file, and it packs to
// the same request again; one that carries it as css says it will go as
// the file.
func TestALinkedStyleSheetUnpacksToTheDirectorysOwn(t *testing.T) {
	const link = `<link rel="stylesheet" href="style.css">`
	files := map[string]string{"a/template.html": link, "a/style.css": "p{}", "a/logo.png": "L", "a/data.json": "{}"}
	sent := mustBuild(t, tree(t, files), "", "a", Options{}).JSON()
	plan, err := Unpack(sent, "req.json")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range plan.Parts {
		names = append(names, p.Name)
	}
	if got := strings.Join(names, " "); got != "template.html style.css data.json logo.png" || len(plan.Moved) != 0 {
		t.Errorf("parts %q, moved %q", names, plan.Moved)
	}
	root := t.TempDir()
	for _, p := range plan.Parts {
		if err := os.WriteFile(filepath.Join(root, p.Name), p.Data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if again := mustBuild(t, root, "", ".", Options{}).JSON(); string(again) != string(sent) {
		t.Errorf("packed again:\n%s\nwas:\n%s", again, sent)
	}

	plan, err = Unpack([]byte(`{"html": "`+`<link rel=stylesheet href=style.css>`+`", "css": "p{}"}`), "req.json")
	if err != nil || len(plan.Moved) != 1 {
		t.Errorf("css: %v, moved %q", err, plan.Moved)
	}
	// Without the link, a file named style.css is still not one a
	// directory can hold.
	if _, err := Unpack([]byte(`{"html": "<p>x</p>", "files": [{"name": "style.css", "data": "cHt9"}]}`), "req.json"); err == nil {
		t.Errorf("a file named style.css, unlinked, unpacked")
	}
}
