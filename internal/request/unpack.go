package request

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

// Part is one file of a template directory, to be written.
type Part struct {
	// Name is its path from the directory, with forward slashes.
	Name string
	Data []byte
}

// Unpacked is a request as the files of a template directory.
type Unpacked struct {
	// Parts is each file, template.html first, then style.css, data.json
	// and platen.json where there is one, then the request's files by
	// name.
	Parts []Part
	// LeftOut names what the request said that a template directory has
	// no place for: how a document is asked for (format, page, scale),
	// a field the server does not have, a file's content_type.
	LeftOut []string
	// Moved says what the directory sends otherwise than the request did,
	// to the same end: the css of a document that links style.css, which
	// a directory sends as the file the link loads (linksStyle).
	Moved []string
}

// nothingWritten ends every hint of a request that cannot be unpacked.
const nothingWritten = "nothing was written"

// Unpack turns a whole request into the files of a template directory,
// such that Build of that directory makes the same request. Nothing is
// written here; a request that cannot be a directory is an *Error.
//
// The request may be a stranger's, so a file's name is checked as one
// that stays under the directory: a name with `..`, a leading slash, a
// drive letter or a backslash is refused, with the code file_outside.
func Unpack(raw []byte, shown string) (*Unpacked, error) {
	fields, err := object(raw, shown, "The request")
	if err != nil {
		if e, ok := err.(*Error); ok {
			e.Hint = nothingWritten
		}
		return nil, err
	}
	u := &unpacker{shown: shown, fields: fields, out: &Unpacked{}}
	if err := u.texts(); err != nil {
		return nil, err
	}
	files, listed, err := u.files()
	if err != nil {
		return nil, err
	}
	if err := u.config(listed, files); err != nil {
		return nil, err
	}
	u.out.Parts = append(u.out.Parts, files...)
	u.leftOut()
	return u.out, nil
}

type unpacker struct {
	shown  string
	fields map[string]json.RawMessage
	out    *Unpacked
	// linked is whether the request has no css and its document links
	// to style.css (linksStyle): a file of that name is then the
	// directory's style sheet, sent as the file its link loads.
	linked bool
}

// bad is the error for a request that is JSON and cannot be a directory.
func (u *unpacker) bad(format string, a ...any) *Error {
	return &Error{
		Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "The request cannot be unpacked",
		Detail: u.shown + ": " + fmt.Sprintf(format, a...), Hint: nothingWritten, File: u.shown,
	}
}

// texts is template.html, style.css and data.json.
func (u *unpacker) texts() error {
	raw, ok := u.fields["html"]
	if !ok {
		return u.bad("it has no `html`, and a template directory is a document and what goes with it")
	}
	var html string
	if json.Unmarshal(raw, &html) != nil {
		return u.bad("`html` is %s, and must be a string", kindOf(raw))
	}
	u.out.Parts = append(u.out.Parts, Part{templateFile, []byte(html)})

	_, hasCSS := u.fields["css"]
	u.linked = !hasCSS && linksStyle(html)
	if raw, ok := u.fields["css"]; ok {
		var css string
		if json.Unmarshal(raw, &css) != nil {
			return u.bad("`css` is %s, and must be a string", kindOf(raw))
		}
		u.out.Parts = append(u.out.Parts, Part{styleFile, []byte(css)})
		if linksStyle(html) {
			u.out.Moved = append(u.out.Moved, "the request's css is style.css, which the document links to, so the directory sends it as the file the link loads")
		}
	}
	if raw, ok := u.fields["data"]; ok {
		if bytes.TrimSpace(raw)[0] != '{' {
			return u.bad("`data` is %s, and must be an object", kindOf(raw))
		}
		u.out.Parts = append(u.out.Parts, Part{dataFile, indented(raw)})
	}
	return nil
}

// indented is JSON laid out for a person to edit, ending in a newline.
// Its numbers and strings are the bytes they were.
func indented(raw []byte) []byte {
	var out bytes.Buffer
	if err := json.Indent(&out, bytes.TrimSpace(raw), "", "  "); err != nil {
		return append(bytes.TrimSpace(raw), '\n')
	}
	out.WriteByte('\n')
	return out.Bytes()
}

// files is the request's files, decoded, by name; and whether the
// directory's platen.json must list them, which it must when one has a
// name the directory would pass over (a PDF, a dot file, samples/).
func (u *unpacker) files() (parts []Part, listed bool, err error) {
	raw, ok := u.fields["files"]
	if !ok {
		return nil, false, nil
	}
	files, err := readFiles(raw)
	if err != nil {
		return nil, false, u.bad("%s", err)
	}
	seen := map[string]bool{}
	for _, f := range files {
		name := f.Name
		if u.linked && name == styleFile && !seen[name] {
			// The style sheet a directory sends as a file, since its
			// document links to it: style.css again, after template.html.
			seen[name] = true
			data, err := base64.StdEncoding.DecodeString(f.Data)
			if err != nil {
				return nil, false, u.bad("the `data` of %s is not base64", name)
			}
			if f.typed {
				u.out.LeftOut = append(u.out.LeftOut, "the content_type of "+name)
			}
			u.out.Parts = slices.Insert(u.out.Parts, 1, Part{styleFile, data})
			continue
		}
		if err := u.fileName(name); err != nil {
			return nil, false, err
		}
		if seen[name] {
			return nil, false, u.bad("it has two files named %s", name)
		}
		seen[name] = true
		data, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			return nil, false, u.bad("the `data` of %s is not base64", name)
		}
		if f.typed {
			u.out.LeftOut = append(u.out.LeftOut, "the content_type of "+name)
		}
		listed = listed || passedOver(name)
		parts = append(parts, Part{name, data})
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].Name < parts[j].Name })
	if err := u.clash(parts); err != nil {
		return nil, false, err
	}
	return parts, listed, nil
}

// fileName checks one file's name: that it stays in the directory, and
// is not, or is not under, a part of the request, as a disk that ignores
// case reads it too.
func (u *unpacker) fileName(name string) error {
	if err := localPath(name); err != nil {
		return &Error{
			Exit: exitcode.File, Code: report.CodeFileOutside, Title: "A file's name leaves the directory",
			Detail: fmt.Sprintf("%s: `files` has %q, and %s", u.shown, name, err),
			Hint:   nothingWritten, File: u.shown,
		}
	}
	if err := validName(name); err != nil {
		return u.bad("`files` has %q, and %s", name, err)
	}
	top, _, _ := strings.Cut(name, "/")
	for _, part := range []string{templateFile, styleFile, dataFile, configFile} {
		switch {
		case name == part:
			return u.bad("it has a file named %s, which in a template directory is a part of the request and not a file of it", name)
		case oneOnDisk(name, part):
			return u.bad("it has a file named %s, which a disk that ignores case, as macOS's and Windows's do, takes for %s, a part of the request", name, part)
		case oneOnDisk(top, part):
			return u.bad("it has a file named %s, under %s, which in a template directory is a part of the request and not a directory", name, top)
		}
	}
	return nil
}

// clash is the error for two of the files, sorted by name, that cannot
// both be written: one under the other, or one file to a disk that ignores
// case, or Unicode normalisation as macOS's does. Sorted, a directory's
// name comes before what is under it, though not always right before (a.b
// sorts between a and a/c), and with case ignored, anywhere.
func (u *unpacker) clash(parts []Part) error {
	for i := 1; i < len(parts); i++ {
		for j := 0; j < i; j++ {
			a, b := parts[j].Name, parts[i].Name
			switch same, under := onDisk(a, b); {
			case same && strings.EqualFold(a, b):
				return u.bad("it has files named %s and %s, which a disk that ignores case, as macOS's and Windows's do, holds as one", a, b)
			case same:
				// The two names may look the same on the screen: escaped,
				// they do not.
				return u.bad("it has files named %s and %s, which a disk that ignores case and Unicode normalisation (é as one character or as e and an accent), as macOS's does, holds as one",
					strconv.QuoteToASCII(a), strconv.QuoteToASCII(b))
			case under:
				return u.bad("%s is a file, and %s is under it", a, b)
			}
			if _, under := onDisk(b, a); under {
				return u.bad("%s is a file, and %s is under it", b, a)
			}
		}
	}
	return nil
}

// onDisk is how two names of files meet on a disk that ignores case and
// Unicode normalisation: the same file, or b under a file a, which cannot
// both be written.
func onDisk(a, b string) (same, under bool) {
	as, bs := strings.Split(a, "/"), strings.Split(b, "/")
	if len(as) > len(bs) {
		return false, false
	}
	for i := range as {
		if !oneOnDisk(as[i], bs[i]) {
			return false, false
		}
	}
	return len(as) == len(bs), len(as) < len(bs)
}

// oneOnDisk is whether two names are one file to a disk that ignores case
// and Unicode normalisation, as APFS and HFS+ do: é as one character and
// as e and a combining accent are one name there, as a.png and A.png are.
// Each name is decomposed (NFD) first, so a letter's case is compared
// apart from its accents.
func oneOnDisk(a, b string) bool {
	return strings.EqualFold(norm.NFD.String(a), norm.NFD.String(b))
}

// passedOver is whether a template directory's walk leaves a file of this
// name behind, so that only platen.json's `files` makes it travel.
func passedOver(name string) bool {
	parts := strings.Split(name, "/")
	for _, p := range parts {
		if strings.HasPrefix(p, ".") {
			return true
		}
	}
	return strings.EqualFold(path.Ext(name), ".pdf") || (len(parts) > 1 && parts[0] == samplesDir)
}

// config is platen.json: what the request says of locale, time_zone,
// document, strict, pdfa, pdfua and forms, and its files by name when
// they must be listed.
func (u *unpacker) config(listed bool, files []Part) error {
	var out bytes.Buffer
	n := 0
	put := func(key string, raw []byte) {
		if n > 0 {
			out.WriteByte(',')
		}
		n++
		out.Write(quote(key))
		out.WriteByte(':')
		out.Write(raw)
	}
	out.WriteByte('{')
	for _, key := range []string{"locale", "time_zone", "document", "strict", "pdfa", "pdfua", "forms"} {
		raw, ok := u.fields[key]
		if !ok {
			continue
		}
		c := bytes.TrimSpace(raw)[0]
		switch {
		case (key == "locale" || key == "time_zone" || key == "pdfa" || key == "pdfua") && c != '"':
			return u.bad("`%s` is %s, and must be a string", key, kindOf(raw))
		case key == "document" && c != '{':
			return u.bad("`document` is %s, and must be an object", kindOf(raw))
		case (key == "strict" || key == "forms") && c != 't' && c != 'f':
			return u.bad("`%s` is %s, and must be true or false", key, kindOf(raw))
		}
		put(key, raw)
	}
	if listed {
		// The parts are in name order already.
		var list bytes.Buffer
		list.WriteByte('[')
		for i, p := range files {
			if i > 0 {
				list.WriteByte(',')
			}
			list.Write(quote(p.Name))
		}
		list.WriteByte(']')
		put("files", list.Bytes())
	}
	out.WriteByte('}')
	if n > 0 {
		u.out.Parts = append(u.out.Parts, Part{configFile, indented(out.Bytes())})
	}
	return nil
}

// asks is the fields of a request that say how its document is asked
// for and are no part of the template, in the body's order: a password
// too, which is the call's and is never written to a file (t152).
var asks = []string{"format", "password", "page", "scale"}

// leftOut names the fields a template directory has no place for, in the
// body's order, before what the files left out.
func (u *unpacker) leftOut() {
	kept := map[string]bool{"html": true, "css": true, "data": true, "locale": true, "time_zone": true, "files": true, "strict": true, "document": true,
		"pdfa": true, "pdfua": true, "forms": true}
	var asked, unknown []string
	for _, key := range asks {
		if _, ok := u.fields[key]; ok {
			asked = append(asked, key)
		}
	}
	for key := range u.fields {
		if !kept[key] && !slices.Contains(asks, key) {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	u.out.LeftOut = append(append(asked, unknown...), u.out.LeftOut...)
}

// Indented is the body laid out to read, two spaces a level, ending in a
// newline: the same fields in the same order as JSON, and the same bytes
// in every string and number.
func (b *Body) Indented() []byte { return indented(b.JSON()) }

// ValidName reports why a name cannot be a file's in a request, nil when
// it can: it is a path with forward slashes that stays where it starts.
func ValidName(name string) error { return validName(name) }
