package cli

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kmoneil/platen-cli/internal/near"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

// A name one edit from right is the commonest thing wrong with a template,
// and platen holds what it takes to say which was meant: the data that was
// sent, and the server's list of filters when it has been kept. Nothing is
// fetched or read from disk to make either hint, and none is made when
// nothing is near, since a wrong guess costs a reader more than no guess.

// segment is one step of a field's path as a template writes it: a name,
// and the indexes after it (lines[0]).
type segment struct {
	name    string
	indexes []int
}

var segmentForm = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*)((?:\[\d{1,9}\])*)$`)

// fieldPath is a warning's subject as steps, or nil when it is not a plain
// path of names and numbered indexes (a["key"], a[i]).
func fieldPath(subject string) []segment {
	var out []segment
	for _, part := range strings.Split(subject, ".") {
		m := segmentForm.FindStringSubmatch(part)
		if m == nil {
			return nil
		}
		s := segment{name: m[1]}
		for _, idx := range strings.FieldsFunc(m[2], func(r rune) bool { return r == '[' || r == ']' }) {
			n, _ := strconv.Atoi(idx)
			s.indexes = append(s.indexes, n)
		}
		out = append(out, s)
	}
	return out
}

// fieldHint is the hint for a field the data does not have, when the data
// has one near it: at the same place (customer.nmae, beside
// customer.name), or, for a path that starts at a name the template made
// (a loop's `line`), in any object of the data.
func fieldHint(body *request.Body, subject string) string {
	raw, ok := body.Field("data")
	if !ok {
		return ""
	}
	path := fieldPath(subject)
	if path == nil {
		return ""
	}
	var data any
	if json.Unmarshal(raw, &data) != nil {
		return ""
	}
	parts := strings.Split(subject, ".")
	at, i := walk(data, path)
	if i < 0 {
		return ""
	}
	// The step that failed, when it was looked for in an object: the keys
	// near it there, kept only when the whole path then leads somewhere.
	// `line.name` in a loop over `lines` is near `lines.name`, which is
	// nothing, and so is no guess.
	if v, ok := at.(map[string]any); ok {
		var meant []string
		for _, m := range near.Nearest(path[i].name, keysOf(v)) {
			tried := append([]segment{}, path...)
			tried[i].name = m
			if _, failed := walk(data, tried); failed < 0 {
				whole := append(append(append([]string{}, parts[:i]...), m+strings.TrimPrefix(parts[i], path[i].name)), parts[i+1:]...)
				meant = append(meant, strings.Join(whole, "."))
			}
		}
		if len(meant) > 0 {
			return subject + near.DidYouMean(meant)
		}
	}
	if i == 0 && len(path) > 1 {
		return anywhereHint(data, subject, path[len(path)-1].name)
	}
	return ""
}

// walk follows a path into the data. It returns -1 when every step is
// there, and otherwise the step that is not, with the value it was looked
// for in.
func walk(data any, path []segment) (in any, failed int) {
	at := data
	for i, s := range path {
		switch v := at.(type) {
		case map[string]any:
			next, ok := v[s.name]
			if !ok {
				return at, i
			}
			at = next
		case []any:
			// Liquid's own two names for an end of a list.
			if len(v) == 0 || (s.name != "first" && s.name != "last") {
				return at, i
			}
			at = v[0]
			if s.name == "last" {
				at = v[len(v)-1]
			}
		default:
			return at, i
		}
		for _, n := range s.indexes {
			list, ok := at.([]any)
			if !ok || n >= len(list) {
				return at, i
			}
			at = list[n]
		}
	}
	return at, -1
}

// anywhereHint is the hint for a field whose path starts at a name the
// data does not have, as a loop's variable is: the keys near its last
// name, among those of every object in the data.
func anywhereHint(data any, subject, last string) string {
	seen := map[string]bool{}
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 64 {
			return
		}
		switch v := v.(type) {
		case map[string]any:
			for k, inner := range v {
				seen[k] = true
				walk(inner, depth+1)
			}
		case []any:
			for _, inner := range v {
				walk(inner, depth+1)
			}
		}
	}
	walk(data, 0)
	if seen[last] {
		// The name is right somewhere; what is wrong is where it was
		// looked for, which a name cannot tell.
		return ""
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	meant := near.Nearest(last, keys)
	if len(meant) == 0 {
		return ""
	}
	return subject + ": nothing in the data is called " + last + near.DidYouMean(meant)
}

func keysOf(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// noFilter is the server's sentence for a filter it does not have. Its
// words are the server's, so when they change this finds nothing and no
// hint is made.
var noFilter = regexp.MustCompile(`there is no filter called ([A-Za-z_][A-Za-z0-9_]*)`)

// filterHint is the hint for a template that uses a filter the server
// does not have: where its list is, and the near names in it when the
// list has been kept from an earlier `platen capabilities` or example.
func filterHint(inv *Invocation, base string, e *report.Error) string {
	if e == nil || e.Code != "template_invalid" {
		return ""
	}
	m := noFilter.FindStringSubmatch(e.Detail)
	if m == nil {
		return ""
	}
	const where = "`platen capabilities template` lists the filters the server has"
	var c struct {
		Template struct {
			Filters []string `json:"filters"`
		} `json:"template"`
	}
	if raw := inv.kept(base, answerCapabilities); raw == nil || json.Unmarshal(raw, &c) != nil {
		return where
	}
	if meant := near.Nearest(m[1], c.Template.Filters); len(meant) > 0 {
		return m[1] + near.DidYouMean(meant) + " " + where
	}
	return where
}
