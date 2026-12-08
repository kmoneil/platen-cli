package request

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/near"
	"github.com/kmoneil/platen-cli/internal/report"
)

// The files of a template directory that are parts of the request and not
// files of it.
const (
	templateFile = "template.html"
	styleFile    = "style.css"
	dataFile     = "data.json"
	configFile   = "platen.json"
	// samplesDir is kept back for a stored template's named samples: it
	// never travels as files, so adding samples later breaks no directory.
	samplesDir = "samples"
)

// PartOfDirectory says what a name at the top of a template directory is
// when it is a part of the request and not a file of it: "the style
// sheet" for style.css. It is "" for a name that travels as a file.
func PartOfDirectory(name string) string {
	switch name {
	case templateFile:
		return "the document"
	case styleFile:
		return "the style sheet"
	case dataFile:
		return "the data"
	case configFile:
		return "the settings"
	}
	return ""
}

// maxDepth is how deep a directory's files may nest: more than any
// template's, and what stops a link that leads back into its own parents.
const maxDepth = 32

// directory reads INPUT as a template directory.
func (b *builder) directory(input string) error {
	root := b.resolve(input)
	shown := strings.TrimRight(filepath.ToSlash(input), "/")
	if shown == "" {
		shown = "/"
	}
	b.base, b.baseShown = root, shown
	d := dir{root: root, shown: shown}

	html, err := d.read(templateFile)
	if errors.Is(err, fs.ErrNotExist) {
		return &Error{
			Exit: exitcode.File, Code: report.CodeUnreadableInput, Title: "The directory has no template.html",
			Detail: shown + " has no template.html, which is the document of a template directory",
			Hint:   "a template directory holds template.html, and beside it may hold style.css, data.json, platen.json and the files the document loads",
		}
	}
	if err != nil {
		return d.unreadable(templateFile, err)
	}
	if err := notUTF8(html, d.name(templateFile), "The document is not UTF-8"); err != nil {
		return err
	}
	b.body.SetString("html", string(html))
	b.body.Places.HTML = d.name(templateFile)

	if css, err := d.read(styleFile); err == nil {
		if err := notUTF8(css, d.name(styleFile), "The style sheet is not UTF-8"); err != nil {
			return err
		}
		b.body.SetString("css", string(css))
		b.body.Places.CSS = d.name(styleFile)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return d.unreadable(styleFile, err)
	}

	if data, err := d.read(dataFile); err == nil {
		raw, err := dataObject(data, d.name(dataFile))
		if err != nil {
			return err
		}
		b.body.fields["data"], b.body.Places.Data = raw, d.name(dataFile)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return d.unreadable(dataFile, err)
	}

	var listed []string
	if raw, err := d.read(configFile); err == nil {
		if listed, err = b.config(raw, d.name(configFile)); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return d.unreadable(configFile, err)
	}

	files, err := walk(root, shown, true)
	if err != nil {
		return err
	}
	if listed != nil {
		if files, err = d.only(files, listed); err != nil {
			return err
		}
	}
	if files, err = b.composed(files, "", shown); err != nil {
		return err
	}
	b.files = map[string]File{}
	for _, f := range files {
		b.files[f.Name] = f
	}
	if len(b.files) == 0 {
		// No files is no `files` field, not an empty list.
		b.files = nil
	}
	return nil
}

// dir is a directory whose files are being read: where it is on disk, and
// how its path was given.
type dir struct {
	root, shown string
}

// name is a file of the directory as it is printed: the directory as
// given, a forward slash, and the file's path in it.
func (d dir) name(rel string) string { return d.shown + "/" + rel }

// read is the bytes of one file of the directory, by its path in it. A
// file that is a link to somewhere outside the directory is not read.
func (d dir) read(rel string) ([]byte, error) {
	full := filepath.Join(d.root, filepath.FromSlash(rel))
	if _, err := os.Lstat(full); err != nil {
		return nil, err
	}
	if err := inside(d.root, full, d.name(rel), d.shown); err != nil {
		return nil, err
	}
	data, err := readFile(full, maxFile)
	if err != nil {
		return nil, err
	}
	return data, tooLarge(d.name(rel), data)
}

func (d dir) unreadable(rel string, err error) error {
	return unreadable(d.name(rel), err)
}

// inside checks that a path, with every link in it followed, is still
// under root. One that is not is refused, and nothing of it is read.
func inside(root, full, shown, rootShown string) error {
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(rootReal, real)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
		return nil
	}
	return outside(shown + " is a link to somewhere outside " + rootShown)
}

// outside is the refusal of a path that leaves the directory it was named
// under.
func outside(detail string) *Error {
	return &Error{
		Exit: exitcode.File, Code: report.CodeFileOutside, Title: "A file is outside the directory it was named under",
		Detail: detail + "; nothing of it was read",
		Hint:   "copy the file into the directory, or name it with --file NAME=PATH; " + nothingSent,
	}
}

// walk is every file under root that travels with a request, each named
// by its path from root with forward slashes, in name order.
//
// Passed over: a name that starts with a dot, and a PDF, which is a
// document an earlier run wrote there and must not travel as a file of
// the next. In a template directory, also the four files that are parts
// of the request, and its samples directory.
func walk(root, shown string, template bool) ([]File, error) {
	w := walker{root: root, shown: shown, template: template}
	if err := w.dir("", 0); err != nil {
		return nil, err
	}
	return w.found, nil
}

type walker struct {
	root, shown string
	template    bool
	found       []File
}

func (w *walker) dir(rel string, depth int) error {
	if depth > maxDepth {
		return &Error{
			Exit: exitcode.File, Code: report.CodeUnreadableInput, Title: "The input could not be read",
			Detail: fmt.Sprintf("%s/%s is more than %d directories deep; a link may lead back into its own parents", w.shown, rel, maxDepth),
			Hint:   nothingSent,
		}
	}
	entries, err := os.ReadDir(filepath.Join(w.root, filepath.FromSlash(rel)))
	if err != nil {
		return unreadable(strings.TrimRight(w.shown+"/"+rel, "/"), err)
	}
	for _, e := range entries {
		name := path.Join(rel, e.Name())
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if err := w.entry(name, e, depth); err != nil {
			return err
		}
	}
	return nil
}

// entry takes one name of a directory: a file to carry, a directory to
// go into, or something passed over.
func (w *walker) entry(name string, e fs.DirEntry, depth int) error {
	full := filepath.Join(w.root, filepath.FromSlash(name))
	shown := w.shown + "/" + name
	if e.Type()&fs.ModeSymlink != 0 {
		if err := inside(w.root, full, shown, w.shown); err != nil {
			return unreadable(shown, err)
		}
	}
	st, err := os.Stat(full)
	if err != nil {
		return unreadable(shown, err)
	}
	top := w.template && !strings.Contains(name, "/")
	switch {
	case st.IsDir():
		if top && name == samplesDir {
			return nil
		}
		return w.dir(name, depth+1)
	case !st.Mode().IsRegular():
		// A pipe, a socket, a device: not a file to send.
		return nil
	case strings.EqualFold(path.Ext(name), ".pdf"):
		return nil
	case top && (name == templateFile || name == styleFile || name == dataFile || name == configFile):
		return nil
	}
	f, err := load(full, shown, name)
	if err != nil {
		return err
	}
	w.found = append(w.found, f)
	return nil
}

// load reads one file as a request carries it.
func load(full, shown, name string) (File, error) {
	data, err := readFile(full, maxFile)
	if err != nil {
		return File{}, unreadable(shown, err)
	}
	if err := tooLarge(shown, data); err != nil {
		return File{}, err
	}
	return File{Name: name, Data: base64.StdEncoding.EncodeToString(data)}, nil
}

// configKeys is what platen.json may hold.
var configKeys = []string{"locale", "time_zone", "document", "strict", "files", "test"}

// config reads a template directory's platen.json: the rest of the
// request, and which files travel. It takes only the keys it knows, and
// refuses another by name, as the server refuses a field. The list of
// files is nil when the file has none, which is every file.
func (b *builder) config(data []byte, shown string) (files []string, err error) {
	fields, err := object(data, shown, "platen.json")
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	bad := func(detail string) error {
		return &Error{
			Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "platen.json is not as it should be",
			Detail: shown + ": " + detail, Hint: nothingSent, File: shown,
		}
	}
	for _, key := range keys {
		raw := fields[key]
		var kind, want byte = raw[0], 0
		switch key {
		case "locale", "time_zone":
			want = '"'
		case "document":
			want = '{'
		case "strict":
			if kind != 't' && kind != 'f' {
				return nil, bad("`strict` is true or false")
			}
		case "files":
			if err := json.Unmarshal(raw, &files); err != nil || files == nil {
				return nil, bad("`files` is a list of names, each a file, a directory or a pattern such as fonts/*.woff2")
			}
			continue
		case "test":
			// What `platen test` holds: read, and never sent.
			if kind != '{' {
				return nil, bad("`test` is an object, what `platen test --update` wrote: its sha256, pages and renderer")
			}
			b.body.Test = raw
			continue
		default:
			return nil, bad(fmt.Sprintf("`%s` is not a key of platen.json%s; its keys are locale, time_zone, document, strict, files and test",
				key, near.DidYouMean(near.Nearest(key, configKeys))))
		}
		if want != 0 && kind != want {
			what := map[byte]string{'"': "a string", '{': "an object"}[want]
			return nil, bad(fmt.Sprintf("`%s` is %s", key, what))
		}
		b.body.fields[key] = raw
	}
	return files, nil
}

// only is the files of a directory that platen.json's list names: each
// entry a file, a directory taken whole, or a pattern. An entry that
// names nothing is a mistake and is said, since a file left out is a
// missing image in the document.
func (d dir) only(all []File, listed []string) ([]File, error) {
	keep := map[string]File{}
	for _, entry := range listed {
		entry = strings.TrimSuffix(entry, "/")
		if err := localPath(entry); err != nil {
			return nil, d.badEntry(entry, "and "+err.Error())
		}
		found, err := d.entry(all, entry)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			return nil, d.badEntry(entry, "which is no file in "+d.shown)
		}
		for _, f := range found {
			keep[f.Name] = f
		}
	}
	out := make([]File, 0, len(keep))
	for _, f := range keep {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// badEntry is the error for an entry of platen.json's `files` that cannot
// be what it should.
func (d dir) badEntry(entry, why string) error {
	return &Error{
		Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "platen.json is not as it should be",
		Detail: fmt.Sprintf("%s: `files` lists %q, %s", d.name(configFile), entry, why),
		Hint:   nothingSent, File: d.name(configFile),
	}
}

// entry is the files one entry of the list names, among all the
// directory's that travel: the file of that name, or every file under the
// directory of that name, or else those it matches as a pattern. A name
// is taken as it is first, so a file named a[1].png is listed by its name.
// Names are matched in NFC, the form they are sent in (nfc), so an entry
// typed in an editor names a file whose name on disk is decomposed.
func (d dir) entry(all []File, entry string) ([]File, error) {
	var found []File
	want := norm.NFC.String(entry)
	for _, f := range all {
		if name := norm.NFC.String(f.Name); name == want || strings.HasPrefix(name, want+"/") {
			found = append(found, f)
		}
	}
	if len(found) > 0 {
		return found, nil
	}
	// Named outright, so it travels even where a file of its kind is
	// passed over.
	if found, err := d.named(entry); err != nil || len(found) > 0 || !strings.ContainsAny(entry, "*?[") {
		return found, err
	}
	for _, f := range all {
		ok, err := path.Match(want, norm.NFC.String(f.Name))
		if err != nil {
			return nil, d.badEntry(entry, "which is no file, and not a pattern: "+err.Error())
		}
		if ok {
			found = append(found, f)
		}
	}
	return found, nil
}

// named is a file or a directory of the template directory that the list
// names outright and the walk passed over: a PDF, a dot file, the samples.
func (d dir) named(entry string) ([]File, error) {
	full := filepath.Join(d.root, filepath.FromSlash(entry))
	st, err := os.Stat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, d.unreadable(entry, err)
	}
	if err := inside(d.root, full, d.name(entry), d.shown); err != nil {
		return nil, d.unreadable(entry, err)
	}
	if !st.IsDir() {
		f, err := load(full, d.name(entry), entry)
		return []File{f}, err
	}
	found, err := walk(full, d.name(entry), false)
	if err != nil {
		return nil, err
	}
	for i := range found {
		found[i].Name = path.Join(entry, found[i].Name)
	}
	return found, nil
}
