package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/kmoneil/platen-cli/internal/near"
	"github.com/kmoneil/platen-cli/internal/skill"
)

// toolTopic is one of document_reference's topics: a part of the guide,
// and the section of the server's capabilities that goes with it, which
// says what the server draws now where the guide would have aged.
type toolTopic struct {
	name string
	// guide is the guide's topic, or a heading of the short guide's, or "".
	guide string
	// section is the capabilities section that follows it, or "".
	section string
	about   string
	// also is a line after the guide's part, naming a topic that goes
	// with it, or "".
	also string
}

// toolTopics is what an agent with the tools and no shell could not
// reach: the parts of the guide the command line has as `platen skill
// TOPIC`, and `platen capabilities` (cold runs of the MCP kit, t92).
var toolTopics = []toolTopic{
	{"template", "template", "template", "the template language: fields, loops, money and dates, codes, charts and diagrams; and the server's tags, filters and locales", ""},
	{"einvoice", "einvoice", "", "an e-invoice (Factur-X, ZUGFeRD): its XML written from the data's invoice, and that object's fields, or XML of one's own; and an invoice's sums (invoice_sums)", ""},
	{"print", "print", "css", "CSS for print: page numbers, running headers, breaks, footnotes; and the CSS the server draws", ""},
	// Not the server's fonts after it: their families and weights are
	// some 150 lines, which an agent asking how an image travels read
	// through (t94).
	{"files", "files", "", "images and fonts, and why nothing is fetched", "The fonts the server has, each family and its weights: topic fonts.\n"},
	{"directory", "pack", "", "a template directory: its files, and platen.json's keys (locale, files, shared and the rest)", ""},
	{"errors", "errors", "errors", "each error and warning code, and what to change", ""},
	{"limits", "## Limits", "plans", "what a document and a day may be: pages, size, time; and each plan's limits", ""},
}

// topicNames is the topics' names, in order.
func topicNames() []string {
	names := make([]string, len(toolTopics))
	for i, t := range toolTopics {
		names[i] = t.name
	}
	return names
}

// guideLegend opens the first part of the guide a session's tools give:
// the guide is written for the command line, and this is how its words
// read here. Said on each part, it was read five times over (t94), so a
// later part has guideAgain.
const guideLegend = "From platen's guide, written for its command line. In the tools: " +
	"`platen validate`, `render` and `examples` are validate_document, render_document and document_reference " +
	"(`examples NAME -d DIR` is name and directory; `capabilities SECTION` is topic); " +
	"an option is the argument of its name (`--file NAME=PATH` is an entry of files, `--time-zone` is time_zone); " +
	"stderr's lines are in the answer, and an exit status other than 0 or 4 is a failed call. " +
	"`pack`, `unpack` and `test` are the command line's alone.\n\n"

// guideAgain opens each part of the guide after the first.
const guideAgain = "From platen's guide, written for its command line: its words read in the tools as the first topic's opening line said.\n\n"

// topicsText is the reference's part of document_reference's list.
func topicsText() string {
	var b strings.Builder
	b.WriteString("\nThe reference: call document_reference with topic (the first column) for a part of platen's guide, " +
		"with what the server says it draws now.\n\n")
	rows := make([][]string, len(toolTopics))
	for i, t := range toolTopics {
		rows[i] = []string{t.name, t.about}
	}
	writeColumns(&b, rows)
	b.WriteString("\nThe topic capabilities lists the server's own sections, each a topic too (fonts, page, css and the rest), " +
		"and a filter's name (date, money) is a topic that gives that filter whole: what it does, and what each argument takes.\n")
	return b.String()
}

// guidePart is a part of the guide by its topic, or by a short-guide
// section's heading.
func guidePart(name string) (string, bool) {
	if strings.HasPrefix(name, "## ") {
		for _, s := range skill.Sections() {
			if strings.HasPrefix(s.Text, name+"\n") {
				return s.Text, true
			}
		}
		return "", false
	}
	return skill.Topic(name)
}

// topic is document_reference's text of a topic: a part of the guide
// with its section of the capabilities, the capabilities' list of
// sections, one section, or one filter whole. bad is what is wrong with
// the name, when it is none of them.
func (t *toolbox) topic(ctx context.Context, name string) (text, bad string) {
	at := slices.IndexFunc(toolTopics, func(tt toolTopic) bool { return tt.name == name })
	if at >= 0 {
		return t.guideTopic(ctx, toolTopics[at]), ""
	}
	raw, err := capabilitiesOf(ctx, t.inv, t.c, false)
	if err != nil {
		return "", unknownTopic(name, nil, failure(err, t.c.BaseURL).Error.Title)
	}
	sections, err := objectFields(raw)
	if err != nil {
		return "", unknownTopic(name, nil, "the server's capabilities could not be read: "+err.Error())
	}
	if name == "capabilities" {
		var rows [][]string
		for _, s := range sections {
			rows = append(rows, []string{s.name, summary(s.value)})
		}
		var b strings.Builder
		b.WriteString("The server's capabilities, what it says it draws now: each section is a topic of document_reference.\n\n")
		writeColumns(&b, rows)
		return b.String(), ""
	}
	// A field of a section, as the server's words name one (t107).
	if strings.Contains(name, ".") {
		if value, _, _ := fieldAt(sections, name); value != nil {
			if text, err := fieldText(name, value); err == nil {
				return text, ""
			}
		}
	}
	var known []string
	for _, s := range sections {
		known = append(known, s.name)
		if s.name == name {
			if text, err := sectionText(s.name, s.value); err == nil {
				return text, ""
			}
		}
	}
	for _, s := range sections {
		for _, e := range guidesIn(s.value) {
			known = append(known, e.Name)
			if e.Name == name {
				var b strings.Builder
				writeEntry(&b, e)
				return b.String(), ""
			}
		}
	}
	return "", unknownTopic(name, known, "")
}

// guideTopic is a topic's part of the guide, under the legend (or, after
// the first, a line that points back to it), and its
// section of the capabilities after it. A server that cannot be asked
// leaves the guide's part, and a line that says what is missing.
func (t *toolbox) guideTopic(ctx context.Context, tt toolTopic) string {
	part, _ := guidePart(tt.guide)
	opening := guideAgain
	if !t.legendSaid {
		opening, t.legendSaid = guideLegend, true
	}
	text := opening + part
	if !strings.HasSuffix(text, "\n\n") {
		text += "\n"
	}
	text += tt.also
	if tt.section == "" {
		return text
	}
	if tt.also != "" {
		text += "\n"
	}
	raw, err := capabilitiesOf(ctx, t.inv, t.c, false)
	if err != nil {
		return text + fmt.Sprintf("The server's own %s could not be had: %s. Ask again with topic %s.\n",
			tt.section, strings.TrimSuffix(failure(err, t.c.BaseURL).Error.Title, "."), tt.section)
	}
	var sections map[string]json.RawMessage
	if err := json.Unmarshal(raw, &sections); err != nil || sections[tt.section] == nil {
		return text + fmt.Sprintf("The server's capabilities have no section %s.\n", tt.section)
	}
	body, err := sectionText(tt.section, sections[tt.section])
	if err != nil {
		return text + fmt.Sprintf("The server's %s could not be read: %v.\n", tt.section, err)
	}
	return text + fmt.Sprintf("What the server says of %s now (`platen capabilities %s`):\n\n", tt.section, tt.section) + body
}

// topicsInBrief is the topics as a refusal names them: with what an
// agent asks by another name (filters, platen.json) said beside its topic.
const topicsInBrief = "template (the language, its filters and locales), einvoice, print (CSS for print), files (images and fonts), " +
	"directory (a template directory and platen.json), errors, limits"

// unknownTopic is the refusal of a topic that is none: the topics, and
// the name nearest it among them and what the server has.
func unknownTopic(name string, known []string, why string) string {
	s := fmt.Sprintf("document_reference: no topic is called `%s`%s\nthe topics are %s; capabilities and each of its sections; and a filter's name, as date",
		name, near.DidYouMean(near.Nearest(name, append(topicNames(), known...))), topicsInBrief)
	if why != "" {
		s += "\nthe server's sections and filters could not be looked in: " + why
	}
	return s
}
