package cli

import (
	"encoding/json"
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

// otherWords are the server's words for what a person calls something
// else: the capabilities name CSS and filters as they are written, and a
// search for `rtl` found nothing and read as "not drawn" (cold round of
// 2026-12-11). Each is looked for beside the word asked.
var otherWords = map[string][]string{
	"rtl":               {"direction", "unicode-bidi"},
	"right-to-left":     {"direction", "unicode-bidi"},
	"bidi":              {"direction"},
	"arabic":            {"direction", "unicode-bidi"},
	"hebrew":            {"direction", "unicode-bidi"},
	"header":            {"running(", "string-set", "@page"},
	"footer":            {"running(", "string-set", "@page"},
	"page number":       {"counter("},
	"page numbers":      {"counter("},
	"outline":           {"bookmark-"},
	"bookmarks":         {"bookmark-"},
	"toc":               {"target-counter", "leader("},
	"table of contents": {"target-counter", "leader("},
	"landscape":         {"orientation", "@page size"},
	"portrait":          {"orientation", "@page size"},
	"tagged":            {"pdfua"},
	"tags":              {"pdfua"},
	"accessible":        {"pdfua"},
	"accessibility":     {"pdfua"},
	"pdf/ua":            {"pdfua"},
	"pdf/a":             {"pdfa"},
	"archive":           {"pdfa"},
	"archival":          {"pdfa"},
	// An e-invoice is the field einvoice and its profiles (t135); not
	// XRechnung, which is XML alone, and no PDF platen makes.
	"zugferd":     {"einvoice"},
	"factur-x":    {"einvoice"},
	"facturx":     {"einvoice"},
	"e-invoice":   {"einvoice"},
	"e-invoicing": {"einvoice"},
	"fillable":    {"forms"},
	"acroform":    {"forms"},
	"form field":  {"forms"},
	"form fields": {"forms"},
	// A password is the request's field password, and how the file is
	// encrypted the report's encryption (t152).
	"encrypt":            {"password", "encryption"},
	"encrypted":          {"password", "encryption"},
	"protect":            {"password"},
	"protected":          {"password"},
	"password-protected": {"password"},
	"lock":               {"password"},
	"locked":             {"password"},
}

// findText is what `platen capabilities --find WORD` prints: a line for
// each name or text that holds the word, whatever its letters' case, in
// every section or in those named, and the server's own words for it
// when it has others. When none holds it a line says so: the word was
// not found, which is less than the thing not being drawn.
func findText(sections []field, word string, within []string) string {
	words := append([]string{strings.ToLower(word)}, otherWords[strings.ToLower(word)]...)
	var hits []found
	for _, s := range sections {
		for _, w := range words {
			findIn(s.value, s.name, w, &hits)
		}
	}
	hits = slices.DeleteFunc(hits, func(h found) bool {
		return len(within) > 0 && !slices.ContainsFunc(within, func(in string) bool {
			return h.where == in || strings.HasPrefix(h.where, in+".") || strings.HasPrefix(h.where, in+" ")
		})
	})
	hits = unique(hits)
	in := "the server's capabilities"
	if len(within) > 0 {
		in = "`" + strings.Join(within, "`, `") + "` of the server's capabilities"
	}
	if len(hits) == 0 {
		said := "nothing in " + in + " holds `" + word + "`: the word is not there, which does not say the thing is not drawn. They name CSS, filters and options as they are written, so try that word for it"
		if len(within) > 0 {
			said += ", or leave out the section"
		}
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
			said += "; " + strings.Join(others, " and ") + list + " what the server leaves out"
		}
		return said + "\n"
	}
	var rows [][]string
	for _, h := range hits {
		rows = append(rows, []string{h.where, h.text})
	}
	var b strings.Builder
	if also := words[1:]; len(also) > 0 {
		b.WriteString("the server's words for `" + word + "` are `" + strings.Join(also, "`, `") + "`, looked for too:\n")
	}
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

// excerpt is a text that holds a word: whole when it is short, otherwise
// the sentence the word is in, and only when that runs on too the part
// around the word, cut between words.
func excerpt(s, word string) string {
	const most = 200
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	at := max(strings.Index(strings.ToLower(s), word), 0)
	from := strings.LastIndex(s[:at], ". ") + 1
	to := len(s)
	if end := strings.Index(s[at:], ". "); end >= 0 {
		to = at + end + 1
	}
	if sentence := strings.TrimSpace(s[from:to]); utf8.RuneCountInString(sentence) <= most {
		return sentence
	}
	r := []rune(s)
	start := max(utf8.RuneCountInString(s[:at])-most/3, 0)
	end := min(start+most, len(r))
	// Back to a space, so no word is cut.
	for start > 0 && start < end && r[start-1] != ' ' {
		start++
	}
	for end < len(r) && end > start && r[end] != ' ' {
		end--
	}
	out := strings.TrimSpace(string(r[start:end]))
	if start > 0 {
		out = "..." + out
	}
	if end < len(r) {
		out += "..."
	}
	return out
}

// findUsage is why --find cannot be asked as it was; "" when it can.
// Sections named with it are where to look, each one the server has.
func findUsage(word string, args []string, open bool) string {
	switch {
	case strings.TrimSpace(word) == "":
		return "--find takes a word to look for, as `platen capabilities --find bleed`"
	case open:
		return "--find looks for a word, and --open lists one section: ask for one of the two"
	}
	return ""
}

// findWithin is the sections a --find was asked to look in, or the one
// named that the server does not have.
func findWithin(sections []field, args []string) (unknown string) {
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, ".")
		if !slices.ContainsFunc(sections, func(f field) bool { return f.name == name }) {
			return arg
		}
	}
	return ""
}

// unique is the places found with none said twice, in their order.
func unique(hits []found) []found {
	seen := map[found]bool{}
	return slices.DeleteFunc(hits, func(h found) bool {
		twice := seen[h]
		seen[h] = true
		return twice
	})
}
