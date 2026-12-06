package examples

import (
	"net/url"
	"testing"
	"unicode/utf8"
)

// Any list the server answers, or a kept copy of one, is refused or is
// examples each with a slug that may name a file, none twice, and a
// request that, asked of the server that answered, is asked of it and of
// no other.
func FuzzParse(f *testing.F) {
	f.Add(BuiltinList())
	for _, s := range []string{
		`{"examples":[{"slug":"a","request":"/templates/a.json"}]}`, `{"examples":[]}`, `{"examples":[{"slug":"a","request":"//evil.example/a"}]}`,
		`{"examples":[{"slug":"a","request":"/x?y"},{"slug":"a","request":"/b"}]}`, `{"examples":[{"slug":"../a","request":"/a"}]}`,
		`{"examples":[{"slug":"a","request":"/a/../../b"}]}`, `{"examples":[{"slug":"a","request":"/@evil.example"}]}`,
		`{"examples":[{"slug":"a","request":"/%2e%2e/b"}]}`, `{"examples":[{"slug":"a","request":"https://evil.example/a"}]}`, `[]`, ``,
	} {
		f.Add([]byte(s))
	}
	const base = "https://pdf.littleguy.dev"
	f.Fuzz(func(t *testing.T, raw []byte) {
		x, err := Parse(raw)
		if err != nil {
			if !utf8.ValidString(err.Error()) {
				t.Errorf("the error does not read as text: %q", err.Error())
			}
			return
		}
		if len(x) == 0 {
			t.Fatal("an empty list")
		}
		seen := map[string]bool{}
		for _, e := range x {
			if !Slug(e.Slug) || seen[e.Slug] {
				t.Errorf("the slug %q", e.Slug)
			}
			seen[e.Slug] = true
			u, err := url.Parse(base + e.Request)
			if err != nil || u.Scheme != "https" || u.Host != "pdf.littleguy.dev" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				t.Errorf("the request %q is asked as %v (%v)", e.Request, u, err)
			}
		}
	})
}
