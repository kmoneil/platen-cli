// Package skill is the guide for AI agents, compiled into the binary so
// that it is always the guide to the platen installed.
//
// An agent reads the guide as a command's output, and a long output is
// cut short. So `platen skill` prints the short guide, what holds for
// every command; `platen skill render` one topic, whole; and
// `platen skill --all` the guide as one, as a person reads it.
//
// skill.md stays one file. A section is a `## ` heading and what follows
// it, up to the next (a line of a fenced block is no heading); one whose
// heading ends `platen X` is topic X. The short guide is what comes
// after the frontmatter and before the first topic's section.
package skill

import (
	_ "embed"
	"strings"
)

// Text is the whole guide, frontmatter first: `platen skill --all`
// prints it.
//
//go:embed skill.md
var Text string

// Frontmatter is the guide's frontmatter, from its first `---` line
// through its last, with the line end.
var Frontmatter = frontmatter(Text)

// body is the guide after its frontmatter and the blank lines under it.
var body = strings.TrimLeft(Text[len(Frontmatter):], "\n")

func frontmatter(text string) string {
	if !strings.HasPrefix(text, "---\n") {
		panic("skill.md does not open with its frontmatter")
	}
	end := strings.Index(text[4:], "\n---\n")
	if end < 0 {
		panic("skill.md's frontmatter does not close")
	}
	return text[:4+end+len("\n---\n")]
}

// Stub is what `platen skill --install` writes: the frontmatter, so
// an agent knows when to reach for the skill, and a line that hands over
// to `platen skill`, so that it never needs updating.
func Stub() string {
	return Frontmatter + "\n" +
		"Run `platen skill` and follow what it prints: it is the guide to the platen installed on this machine, current for its version.\n"
}

// Section is one `## ` heading and what follows it.
type Section struct {
	// Text is the heading's line through the line before the next one.
	Text string
	// Topic is X when the heading ends `platen X`, and "" otherwise.
	Topic string
	// start is where it starts in the body.
	start int
}

// Sections is every section of the guide, in order.
func Sections() []Section {
	var out []Section
	for at := headingFrom(body, 0); at < len(body); {
		lineEnd := strings.IndexByte(body[at:], '\n')
		if lineEnd < 0 {
			lineEnd = len(body) - at
		}
		next := headingFrom(body, at+lineEnd)
		out = append(out, Section{Text: body[at:next], Topic: topicOf(body[at : at+lineEnd]), start: at})
		at = next
	}
	return out
}

// Short is what `platen skill` prints: the guide after its
// frontmatter, up to the first topic's section.
func Short() string {
	for _, s := range Sections() {
		if s.Topic != "" {
			return body[:s.start]
		}
	}
	return body
}

// Topic is the section of a topic, and whether there is one.
func Topic(name string) (string, bool) {
	for _, s := range Sections() {
		if s.Topic != "" && s.Topic == name {
			return s.Text, true
		}
	}
	return "", false
}

// Topics is every topic's name, in the guide's order.
func Topics() []string {
	var names []string
	for _, s := range Sections() {
		if s.Topic != "" {
			names = append(names, s.Topic)
		}
	}
	return names
}

// headingFrom is where the first `## ` heading at or after the line that
// starts at from starts, or len(s). A line of a fenced block is no
// heading.
func headingFrom(s string, from int) int {
	fenced := false
	for i := from; i < len(s); {
		end := strings.IndexByte(s[i:], '\n')
		if end < 0 {
			end = len(s) - i
		}
		line := s[i : i+end]
		switch {
		case strings.HasPrefix(line, "```"):
			fenced = !fenced
		case !fenced && strings.HasPrefix(line, "## "):
			return i
		}
		i += end + 1
	}
	return len(s)
}

// topicOf is X when a heading ends `platen X`, and "" otherwise.
func topicOf(heading string) string {
	space := strings.LastIndexByte(heading, ' ')
	if space < 0 || !strings.HasSuffix(heading[:space], " platen") {
		return ""
	}
	return heading[space+1:]
}
