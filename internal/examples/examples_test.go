package examples

import (
	"encoding/json"
	"testing"
)

func TestEveryExampleIsARequest(t *testing.T) {
	all := All()
	if len(all) != 17 {
		t.Errorf("%d examples, want the server's 17", len(all))
	}
	seen := map[string]bool{}
	for _, e := range all {
		if seen[e.Slug] {
			t.Errorf("%s is listed twice", e.Slug)
		}
		seen[e.Slug] = true
		if e.Group != Starter && e.Group != Docs {
			t.Errorf("%s: group %q", e.Slug, e.Group)
		}
		if e.Pages < 1 {
			t.Errorf("%s: %d pages", e.Slug, e.Pages)
		}
		raw := Request(e)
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
		if got, ok := Find(e.Slug); !ok || got != e {
			t.Errorf("Find(%q) = %+v, %v", e.Slug, got, ok)
		}
	}
}

func TestFind(t *testing.T) {
	for name, want := range map[string]string{
		"invoice":           "invoice",
		"docs/invoice":      "docs/invoice",
		"page-numbers":      "docs/page-numbers",
		"docs/page-numbers": "docs/page-numbers",
		"codes":             "docs/codes",
		"report":            "report",
	} {
		if e, ok := Find(name); !ok || e.Slug != want {
			t.Errorf("Find(%q) = %q, %v; want %q", name, e.Slug, ok, want)
		}
	}
	for _, name := range []string{"", "Invoice", "docs/receipt", "starter/invoice", "docs/", "../invoice"} {
		if e, ok := Find(name); ok {
			t.Errorf("Find(%q) = %q", name, e.Slug)
		}
	}
	if e, _ := Find("docs/footnotes"); e.Path() != "/docs/examples/footnotes.json" || e.Name() != "footnotes" {
		t.Errorf("%+v: %s", e, e.Path())
	}
	if e, _ := Find("label"); e.Path() != "/templates/label.json" {
		t.Errorf("%s", e.Path())
	}
}
