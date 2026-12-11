package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// found is one place in the capabilities a word was found: where it is,
// as a path `platen capabilities` takes with the name of the entry of a
// list it is in after it, and the text there.
type found struct {
	where, text string
}

// findText is what `platen capabilities --find WORD` prints: a line for
// each name or text that holds the word, whatever its letters' case, and
// when none does a line that says so, which is an answer too: what the
// server does not list, it does not say it draws.
func findText(sections []field, word string) string {
	var hits []found
	for _, s := range sections {
		findIn(s.value, s.name, strings.ToLower(word), &hits)
	}
	if len(hits) == 0 {
		said := "nothing in the server's capabilities holds `" + word + "`: it is not among what the server says it draws"
		var others []string
		for _, name := range []string{"lacks", "never"} {
			if slices.ContainsFunc(sections, func(f field) bool { return f.name == name }) {
				others = append(others, "`platen capabilities "+name+"`")
			}
		}
		if len(others) > 0 {
			list := " list"
			if len(others) == 1 {
				list = " lists"
			}
			said += "; " + strings.Join(others, " and ") + list + " what it leaves out"
		}
		return said + "\n"
	}
	var rows [][]string
	for _, h := range hits {
		rows = append(rows, []string{h.where, h.text})
	}
	var b strings.Builder
	writeColumns(&b, rows)
	// A row with no text ends at its place.
	lines := strings.Split(b.String(), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " ")
	}
	return strings.Join(lines, "\n")
}

// findIn looks through one value of the capabilities, which is at where.
func findIn(raw json.RawMessage, where, word string, hits *[]found) {
	switch kindOf(raw) {
	case "an object":
		fields, _ := objectFields(raw)
		called := nameOf(raw)
		for _, f := range fields {
			at := where + "." + f.name
			// An entry's own name is where it is, and said once.
			if called != "" && string(f.value) == string(mustQuote(called)) && strings.HasSuffix(where, " "+called) {
				if strings.Contains(strings.ToLower(called), word) {
					*hits = append(*hits, found{where, ""})
				}
				continue
			}
			if strings.Contains(strings.ToLower(f.name), word) && kindOf(f.value) != "a string" {
				*hits = append(*hits, found{at, summary(f.value)})
			}
			findIn(f.value, at, word, hits)
		}
	case "a list":
		var items []json.RawMessage
		_ = json.Unmarshal(raw, &items)
		for _, item := range items {
			at := where
			if name := nameOf(item); name != "" {
				at += " " + name
			}
			findIn(item, at, word, hits)
		}
	case "a string":
		var s string
		if json.Unmarshal(raw, &s) == nil && strings.Contains(strings.ToLower(s), word) {
			*hits = append(*hits, found{where, excerpt(s, word)})
		}
	}
}

// mustQuote is a text as JSON.
func mustQuote(s string) []byte {
	out, _ := json.Marshal(s)
	return out
}

// nameOf is what an entry of a list is called: its name, code or kind.
func nameOf(item json.RawMessage) string {
	if kindOf(item) != "an object" {
		return ""
	}
	var named map[string]json.RawMessage
	_ = json.Unmarshal(item, &named)
	for _, key := range []string{"name", "code", "kind"} {
		var s string
		if json.Unmarshal(named[key], &s) == nil && s != "" {
			return s
		}
	}
	return ""
}

// excerpt is a text that holds a word, whole when it is short and
// otherwise the part around the word, cut at characters.
func excerpt(s, word string) string {
	const most = 110
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= most {
		return s
	}
	at := utf8.RuneCountInString(s[:max(strings.Index(strings.ToLower(s), word), 0)])
	from := max(at-most/3, 0)
	to := min(from+most, len(r))
	out := strings.TrimSpace(string(r[from:to]))
	if from > 0 {
		out = "..." + out
	}
	if to < len(r) {
		out += "..."
	}
	return out
}

// findUsage is why --find cannot be asked as it was; "" when it can.
func findUsage(word string, args []string, open bool) string {
	switch {
	case strings.TrimSpace(word) == "":
		return "--find takes a word to look for, as `platen capabilities --find bleed`"
	case open:
		return "--find looks through every section, and --open lists one: ask for one of the two"
	case len(args) > 0:
		return fmt.Sprintf("--find looks through every section: leave out %s", strings.Join(args, " "))
	}
	return ""
}
