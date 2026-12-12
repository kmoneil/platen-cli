package examples

import (
	"encoding/json"
	"io/fs"
	"strings"
	"testing"
)

func TestTheBuiltInListHasARequestForEachEntry(t *testing.T) {
	all := Builtin()
	if len(all) != 23 {
		t.Errorf("%d examples, want the server's 23", len(all))
	}
	listed := map[string]bool{}
	for _, e := range all {
		listed[e.Slug+".json"] = true
		if e.Group != "starter" && e.Group != "template" && e.Group != "pdf" && e.Group != "print" {
			t.Errorf("%s: group %q", e.Slug, e.Group)
		}
		if e.Pages < 1 || e.Name == "" || e.About == "" {
			t.Errorf("%s: %d pages, name %q, about %q", e.Slug, e.Pages, e.Name, e.About)
		}
		raw, ok := Request(e.Slug)
		if !ok {
			t.Errorf("%s has no request built in", e.Slug)
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Errorf("%s: %v", e.Slug, err)
			continue
		}
		if _, ok := fields["html"]; !ok {
			t.Errorf("%s has no html", e.Slug)
		}
		if raw[len(raw)-1] != '\n' {
			t.Errorf("%s does not end in a newline", e.Slug)
		}
		if got, ok := all.Find(e.Slug); !ok || got != e {
			t.Errorf("Find(%q) = %+v, %v", e.Slug, got, ok)
		}
	}
	// And nothing is built in that the list does not name.
	files, err := fs.ReadDir(data, "data/requests")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !listed[f.Name()] {
			t.Errorf("data/requests/%s is in no entry of the list", f.Name())
		}
	}
	if _, ok := all.Find("docs/invoice"); ok {
		t.Error("a name with a slash is found")
	}
	if _, ok := Request("../index"); ok {
		t.Error("Request reads outside data/requests")
	}
	all[0].Slug = "changed"
	if Builtin()[0].Slug == "changed" {
		t.Error("Builtin hands out its own list")
	}
}

func TestParseTakesTheServersList(t *testing.T) {
	x, err := Parse([]byte(`{"examples": [
		{"slug": "invoice", "group": "starter", "name": "Invoice", "about": "An invoice.", "pages": 2,
		 "request": "/templates/invoice.json", "pdf": "/templates/invoice.pdf", "sheet": "a field added later"},
		{"slug": "menu", "group": "a-group-added-later", "name": "Menu", "about": "", "pages": 1,
		 "request": "/templates/menu.json", "pdf": "/templates/menu.pdf"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := Example{Slug: "invoice", Group: "starter", Name: "Invoice", About: "An invoice.", Pages: 2,
		Request: "/templates/invoice.json", PDF: "/templates/invoice.pdf"}
	if len(x) != 2 || x[0] != want || strings.Join(x.Slugs(), " ") != "invoice menu" {
		t.Errorf("%+v", x)
	}
}

func TestParseRefusesAListThatCannotBeOne(t *testing.T) {
	entry := func(slug, request string) string {
		return `{"slug": "` + slug + `", "group": "starter", "pages": 1, "request": "` + request + `"}`
	}
	for _, c := range []struct{ list, want string }{
		{`not json`, "is not JSON"},
		{`[]`, "is not JSON"},
		{`{}`, "has no examples"},
		{`{"examples": []}`, "has no examples"},
		{`{"examples": [` + entry("", "/a.json") + `]}`, `entry 1 has the slug ""`},
		{`{"examples": [` + entry("../index", "/a.json") + `]}`, `entry 1 has the slug "../index"`},
		{`{"examples": [` + entry("Invoice", "/a.json") + `]}`, `entry 1 has the slug "Invoice"`},
		{`{"examples": [` + entry("a", "/a.json") + `, ` + entry("a", "/b.json") + `]}`, "has a twice"},
		{`{"examples": [` + entry("a", "") + `]}`, `the request "", which is not a path`},
		{`{"examples": [` + entry("a", "templates/a.json") + `]}`, "not a path on the server"},
		{`{"examples": [` + entry("a", "https://elsewhere.example/a.json") + `]}`, "not a path on the server"},
		{`{"examples": [` + entry("a", "//elsewhere.example/a.json") + `]}`, "not a path on the server"},
		{`{"examples": [` + entry("a", "/templates/../../a.json") + `]}`, "not a path on the server"},
		{`{"examples": [` + entry("a", "/a.json?x=1") + `]}`, "not a path on the server"},
	} {
		if _, err := Parse([]byte(c.list)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want it to say %q", c.list, err, c.want)
		}
	}
}

func TestSlug(t *testing.T) {
	for _, ok := range []string{"invoice", "invoice-de", "a1", strings.Repeat("a", 100)} {
		if !Slug(ok) {
			t.Errorf("%q is refused", ok)
		}
	}
	for _, bad := range []string{"", "-a", "a/b", "A", "a b", "a.json", "..", strings.Repeat("a", 101)} {
		if Slug(bad) {
			t.Errorf("%q is taken", bad)
		}
	}
}
