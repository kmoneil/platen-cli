// Package examples holds the requests to start from: the server's list of
// its starter templates and docs examples, as GET /v1/examples answers it,
// and the list and each request compiled into the binary, so that one can
// be had with no network.
//
// The files in data are written by tools/genexamples from the server
// (make examples) and are not edited by hand: data/index.json is the
// server's list as it answered it, and data/requests/SLUG.json each
// request. Each validates with nothing to warn about.
package examples

import (
	"embed"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"strings"
	"sync"
)

//go:embed data
var data embed.FS

// Example is one request to start from, an entry of the server's list.
// A field the server adds later is not read, and does no harm.
type Example struct {
	// Slug is its name, and no other entry's, whatever the group of
	// either: "invoice", "page-numbers".
	Slug string `json:"slug"`
	// Group is which list it is of: "starter", a whole document to begin
	// from; "template", the template language at work in a small
	// document; "pdf", what a PDF holds besides its pages (a form's
	// fields); "print", one piece of CSS for print.
	Group string `json:"group"`
	// Name is what it is called on its page: "Shipping label".
	Name string `json:"name"`
	// About is what it is and what it shows, in a sentence or two.
	About string `json:"about"`
	// Pages is how many pages it draws.
	Pages int `json:"pages"`
	// Request is the path on the server of its request:
	// "/templates/invoice.json".
	Request string `json:"request"`
	// PDF is the path on the server of the document it makes.
	PDF string `json:"pdf"`
}

// Index is a list of examples, in the server's order.
type Index []Example

// Parse reads a list as GET /v1/examples answers it: an object whose
// examples is the list. A list that is empty, has an entry with no slug,
// a slug that is not a name a file may have, a slug twice, or a path that
// is not one on the server, is refused, since an entry of it would be
// asked for or kept by that name.
func Parse(raw []byte) (Index, error) {
	var list struct {
		Examples Index `json:"examples"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("its list is not JSON of the form it should be: %v", err)
	}
	if len(list.Examples) == 0 {
		return nil, fmt.Errorf("its list has no examples")
	}
	seen := map[string]bool{}
	for i, e := range list.Examples {
		switch {
		case !Slug(e.Slug):
			return nil, fmt.Errorf("its list's entry %d has the slug %q, which is not a name", i+1, e.Slug)
		case seen[e.Slug]:
			return nil, fmt.Errorf("its list has %s twice", e.Slug)
		case !serverPath(e.Request):
			return nil, fmt.Errorf("its list's %s has the request %q, which is not a path on the server", e.Slug, e.Request)
		}
		seen[e.Slug] = true
	}
	return list.Examples, nil
}

// Slug is whether s may be an example's name: lower-case letters, digits
// and dashes, not first, and not long, so it can name a file too.
func Slug(s string) bool {
	if s == "" || len(s) > 100 || s[0] == '-' {
		return false
	}
	for _, c := range []byte(s) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// serverPath is whether p is a path on the server that answered, as
// "/templates/invoice.json" is: not a URL of another, nor one that climbs
// out with "..".
func serverPath(p string) bool {
	u, err := url.Parse(p)
	return err == nil && u.Scheme == "" && u.Host == "" && u.RawQuery == "" && u.Fragment == "" &&
		strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && path.Clean(p) == p
}

// Find is the example of a slug.
func (x Index) Find(slug string) (Example, bool) {
	for _, e := range x {
		if e.Slug == slug {
			return e, true
		}
	}
	return Example{}, false
}

// Slugs is every slug in the list, for the near misses of one it lacks.
func (x Index) Slugs() []string {
	slugs := make([]string, len(x))
	for i, e := range x {
		slugs[i] = e.Slug
	}
	return slugs
}

// builtin is the list compiled into the binary, read when first asked
// for: tools/genexamples imports this package to rewrite that list, and
// must run whatever state it is in.
var builtin = sync.OnceValue(func() Index {
	x, err := Parse(BuiltinList())
	if err != nil {
		panic("examples: the list built in is not one: " + err.Error())
	}
	return x
})

// Builtin is the list compiled into the binary. The slice is the caller's.
func Builtin() Index { return append(Index(nil), builtin()...) }

// BuiltinList is the list compiled into the binary, as the server
// answered it.
func BuiltinList() []byte {
	raw, err := data.ReadFile("data/index.json")
	if err != nil {
		panic("examples: the list is not in the binary: " + err.Error())
	}
	return raw
}

// Request is the request of a slug compiled into the binary, as the
// server wrote it, ending in a newline; false when the binary has none.
func Request(slug string) ([]byte, bool) {
	if !Slug(slug) {
		return nil, false
	}
	raw, err := data.ReadFile("data/requests/" + slug + ".json")
	return raw, err == nil
}
