// Package examples holds the requests to start from: the server's starter
// templates and its print-CSS examples, compiled into the binary, so that
// one can be had with no network.
//
// The files in data are written by tools/genexamples from the server
// (make examples) and are not edited by hand. Each validates with nothing
// to warn about.
package examples

import (
	"embed"
	"encoding/json"
	"slices"
	"strings"
)

//go:embed data
var data embed.FS

// The two groups.
const (
	// Starter is a whole document of a kind: an invoice, a ticket.
	Starter = "starter"
	// Docs is a small document that shows one thing print CSS does.
	Docs = "docs"
)

// Example is one request to start from.
type Example struct {
	// Slug is its name: a starter's is bare ("invoice") and a docs
	// example's is "docs/page-numbers", as the site names them.
	Slug string `json:"slug"`
	// Group is Starter or Docs.
	Group string `json:"group"`
	// About is what the site says it shows, "" where it says nothing.
	About string `json:"about"`
	// Pages is how many pages it draws.
	Pages int `json:"pages"`
}

// Name is the slug without its group: "page-numbers".
func (e Example) Name() string { return strings.TrimPrefix(e.Slug, Docs+"/") }

// Path is where the server keeps the request.
func (e Example) Path() string {
	if e.Group == Docs {
		return "/docs/examples/" + e.Name() + ".json"
	}
	return "/templates/" + e.Name() + ".json"
}

var all = func() []Example {
	raw, err := data.ReadFile("data/index.json")
	if err != nil {
		panic("examples: the index is not in the binary: " + err.Error())
	}
	var list []Example
	if err := json.Unmarshal(raw, &list); err != nil {
		panic("examples: the index is not JSON: " + err.Error())
	}
	return list
}()

// All is every example, the starters first. The slice is the caller's.
func All() []Example { return slices.Clone(all) }

// Find is the example a name means: a slug, or the bare name of a docs
// example that no starter has ("page-numbers" is docs/page-numbers, and
// "invoice" is the starter).
func Find(name string) (Example, bool) {
	for _, e := range all {
		if e.Slug == name {
			return e, true
		}
	}
	for _, e := range all {
		if e.Group == Docs && e.Name() == name {
			return e, true
		}
	}
	return Example{}, false
}

// Names is every name Find takes, for the near misses of one it does not.
func Names() []string {
	var names []string
	seen := map[string]bool{}
	for _, e := range all {
		for _, n := range []string{e.Slug, e.Name()} {
			if !seen[n] {
				seen[n] = true
				names = append(names, n)
			}
		}
	}
	return names
}

// Request is the example's request as the server wrote it, laid out,
// ending in a newline.
func Request(e Example) []byte {
	raw, err := data.ReadFile("data/" + e.Group + "/" + e.Name() + ".json")
	if err != nil {
		panic("examples: " + e.Slug + " is in the index and not in the binary")
	}
	return raw
}
