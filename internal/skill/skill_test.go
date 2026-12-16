package skill

import (
	"slices"
	"strings"
	"testing"
)

func TestTheShortGuideAndEveryTopicInOrderAreTheGuide(t *testing.T) {
	joined := Frontmatter + Text[len(Frontmatter):len(Text)-len(body)] + Short()
	topics := 0
	for _, s := range Sections() {
		if s.start < len(Short()) {
			continue
		}
		// After the short guide, every section is a topic's.
		if s.Topic == "" {
			t.Fatalf("a section after the short guide is no topic's: %q", firstLine(s.Text))
		}
		if got, _ := Topic(s.Topic); got != s.Text {
			t.Errorf("Topic(%q) is not its section", s.Topic)
		}
		joined += s.Text
		topics++
	}
	if joined != Text {
		t.Error("the frontmatter, the short guide and the topics, in order, are not the guide")
	}
	if topics < 9 {
		t.Errorf("%d topics", topics)
	}
}

func TestATopicIsItsHeadingThroughTheLineBeforeTheNext(t *testing.T) {
	render, ok := Topic("render")
	if !ok || !strings.HasPrefix(render, "## Make a document: platen render\n") {
		t.Fatalf("render: %q", firstLine(render))
	}
	if strings.Contains(render, "\n## ") {
		t.Error("render's section runs into the next")
	}
	for _, name := range []string{"", "nope", "platen", "Render"} {
		if _, ok := Topic(name); ok {
			t.Errorf("Topic(%q) found one", name)
		}
	}
	if names := Topics(); !slices.Equal(names[:4], []string{"render", "validate", "inspect", "examples"}) {
		t.Errorf("topics %q", names)
	}
}

func TestAHeadingNamesATopicWhenItEndsWithPlatenAndAWord(t *testing.T) {
	for heading, want := range map[string]string{
		"## Make a document: platen render": "render",
		"## CSS for print: platen print":    "print",
		"## The loop":                       "",
		"## platen":                         "",
		"## Every command":                  "",
	} {
		if got := topicOf(heading); got != want {
			t.Errorf("topicOf(%q) = %q, want %q", heading, got, want)
		}
	}
}

func TestTheShortGuideFitsAndHoldsWhatEveryCommandNeeds(t *testing.T) {
	short := Short()
	if !strings.HasPrefix(short, "# platen: ") {
		t.Errorf("the short guide opens %q", firstLine(short))
	}
	// An agent's harness keeps the start of a long output; the short
	// guide is read whole.
	if len(short) > 12_000 {
		t.Errorf("the short guide is %d bytes", len(short))
	}
	// Past the short guide an agent reads a part at a time (`platen skill
	// render`), so each part is held to what one output shows whole, and
	// the guide as a whole to nothing: only --all prints it.
	for _, name := range Topics() {
		if part, _ := Topic(name); len(part) > 8_000 {
			t.Errorf("the part %s is %d bytes, past 8,000: an agent is shown the start of a long output", name, len(part))
		}
	}
	for _, part := range []string{"## One call", "## The loop", "## Warnings", "## Exit status", "## Limits", "## Every command"} {
		if !strings.Contains(short, "\n"+part+"\n") {
			t.Errorf("the short guide lacks %q", part)
		}
	}
	// One line for each topic, saying how to read it.
	for _, name := range Topics() {
		if !strings.Contains(short, "`platen skill "+name+"`") {
			t.Errorf("the short guide does not point at topic %s", name)
		}
	}
}

func TestTheStubIsNoCopy(t *testing.T) {
	stub := Stub()
	if !strings.HasPrefix(stub, Frontmatter) || !strings.Contains(stub, "Run `platen skill` and follow what it prints") {
		t.Errorf("stub:\n%s", stub)
	}
	if strings.Contains(stub, "## ") || len(stub) > len(Frontmatter)+200 {
		t.Error("the stub holds the guide, which would go stale")
	}
	if !strings.Contains(Frontmatter, "\nname: platen\n") || !strings.Contains(Frontmatter, "\ndescription: ") {
		t.Errorf("frontmatter:\n%s", Frontmatter)
	}
}

func TestTheGuideHasNoEmDash(t *testing.T) {
	if i := strings.IndexRune(Text, '—'); i >= 0 {
		t.Errorf("an em dash at byte %d: %q", i, Text[max(0, i-30):min(len(Text), i+30)])
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
