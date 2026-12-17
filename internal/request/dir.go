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
	"runtime"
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

	// platen.json first: a file it names from elsewhere may be a part.
	var cfg dirConfig
	if raw, err := d.read(configFile); err == nil {
		if cfg, err = b.config(raw, d.name(configFile)); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return d.unreadable(configFile, err)
	}

	for _, s := range cfg.shared {
		full, _ := d.sharedPath(s)
		b.body.Shared = append(b.body.Shared, full)
	}
	style, err := b.parts(d, cfg)
	if err != nil {
		return err
	}

	files, err := walk(root, shown, true)
	if err != nil {
		return err
	}
	if cfg.files != nil {
		if files, err = d.only(files, cfg.notShared(cfg.files)); err != nil {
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
	if err := b.sharedFiles(d, cfg); err != nil {
		return err
	}
	if style != nil {
		// Whatever platen.json's `files` says: it is a part, which the
		// document's own link loads.
		b.files[styleFile] = *style
	}
	if len(b.files) == 0 {
		// No files is no `files` field, not an empty list.
		b.files = nil
	}
	return nil
}

// parts reads the parts of a template directory into the body: its
// document, and its style sheet and data when it has them. The style
// sheet of a document that links to it (linksStyle) is not put in the
// body: it is returned, to be sent as the file the link loads.
func (b *builder) parts(d dir, cfg dirConfig) (style *File, err error) {
	html, from, err := d.part(templateFile, cfg)
	if errors.Is(err, fs.ErrNotExist) && from == d.name(templateFile) {
		return nil, &Error{
			Exit: exitcode.File, Code: report.CodeUnreadableInput, Title: "The directory has no template.html",
			Detail: d.shown + " has no template.html, which is the document of a template directory",
			Hint:   "a template directory holds template.html, and beside it may hold style.css, data.json, platen.json and the files the document loads",
		}
	}
	if err != nil {
		return nil, unreadable(from, err)
	}
	if err := notUTF8(html, from, "The document is not UTF-8"); err != nil {
		return nil, err
	}
	b.body.SetString("html", string(html))
	b.body.Places.HTML = from

	if css, from, err := d.part(styleFile, cfg); err == nil {
		if err := notUTF8(css, from, "The style sheet is not UTF-8"); err != nil {
			return nil, err
		}
		if linksStyle(string(html)) {
			style = &File{Name: styleFile, Data: base64.StdEncoding.EncodeToString(css)}
		} else {
			b.body.SetString("css", string(css))
			b.body.Places.CSS = from
		}
	} else if !errors.Is(err, fs.ErrNotExist) || from != d.name(styleFile) {
		return nil, unreadable(from, err)
	}

	if data, from, err := d.part(dataFile, cfg); err == nil {
		raw, err := dataObject(data, from)
		if err != nil {
			return nil, err
		}
		b.body.fields["data"], b.body.Places.Data = raw, from
	} else if !errors.Is(err, fs.ErrNotExist) || from != d.name(dataFile) {
		return nil, unreadable(from, err)
	}
	return style, nil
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

// Inside is inside, for a command that finds a file by a name a document
// asked for (render --find-files): the same refusal of a link out.
func Inside(root, full, shown, rootShown string) error {
	return inside(root, full, shown, rootShown)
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
		Hint:   "copy the file in, or send it by name: platen.json's `shared` or --file NAME=PATH; " + nothingSent,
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
	return File{Name: name, Data: base64.StdEncoding.EncodeToString(data), From: shown}, nil
}

// configKeys is what platen.json may hold.
var configKeys = []string{"locale", "time_zone", "document", "strict", "pdfa", "pdfua", "forms", "files", "shared", "test"}

// dirConfig is what a template directory's platen.json says of its files.
type dirConfig struct {
	// shown is platen.json as it is printed.
	shown string
	// files is its `files`: which of the directory's own files travel;
	// nil when it has none, which is every one.
	files []string
	// shared is its `shared`, in name order: each file the document
	// loads from outside the directory, by the name it loads it by.
	shared []sharedFile
}

// sharedFile is one entry of platen.json's `shared`: a file or directory
// outside the template directory, sent as --file NAME=PATH sends one, so
// that sibling directories need no copy of it.
type sharedFile struct {
	// name is the name the document loads it by. One that is a part of
	// a directory (style.css) is that part.
	name string
	// path is where it is, from the template directory, as written.
	path string
}

// sharedAs is the entry of `shared` that names name, and whether one does.
func (c dirConfig) sharedAs(name string) (sharedFile, bool) {
	for _, s := range c.shared {
		if s.name == name {
			return s, true
		}
	}
	return sharedFile{}, false
}

// notShared is the entries of `files` less those that name what `shared`
// names, a file or the directory it is in: that travels whatever `files`
// says, and listing it there too is no mistake.
func (c dirConfig) notShared(listed []string) []string {
	out := make([]string, 0, len(listed))
	for _, entry := range listed {
		entry = strings.TrimSuffix(entry, "/")
		named := false
		for _, s := range c.shared {
			if s.name == entry || strings.HasPrefix(s.name, entry+"/") || strings.HasPrefix(entry, s.name+"/") {
				named = true
			}
		}
		if !named {
			out = append(out, entry)
		}
	}
	return out
}

// config reads a template directory's platen.json: the rest of the
// request, and which files travel. It takes only the keys it knows, and
// refuses another by name, as the server refuses a field.
func (b *builder) config(data []byte, shown string) (cfg dirConfig, err error) {
	cfg.shown = shown
	fields, err := object(data, shown, "platen.json")
	if err != nil {
		return cfg, err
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
		case "locale", "time_zone", "pdfa", "pdfua":
			want = '"'
		case "document":
			want = '{'
		case "strict", "forms":
			if kind != 't' && kind != 'f' {
				return cfg, bad("`" + key + "` is true or false")
			}
		case "files":
			if err := json.Unmarshal(raw, &cfg.files); err != nil || cfg.files == nil {
				return cfg, bad("`files` is a list of names, each a file, a directory or a pattern such as fonts/*.woff2")
			}
			continue
		case "shared":
			if cfg.shared, err = sharedEntries(raw); err != nil {
				return cfg, bad(err.Error())
			}
			continue
		case "test":
			// What `platen test` holds: read, and never sent.
			if kind != '{' {
				return cfg, bad("`test` is an object, what `platen test --update` wrote: its sha256, pages and renderer")
			}
			b.body.Test = raw
			continue
		case "password":
			// Not kept beside the template, which is shared and committed
			// (t152): it is the call's, and never said back.
			return cfg, bad("`password` is not kept in platen.json, which goes wherever the template goes: give it with --password-file FILE, or --password-env NAME")
		default:
			return cfg, bad(fmt.Sprintf("`%s` is not a key of platen.json%s; its keys are locale, time_zone, document, strict, pdfa, pdfua, forms, files, shared and test",
				key, near.DidYouMean(near.Nearest(key, configKeys))))
		}
		if want != 0 && kind != want {
			what := map[byte]string{'"': "a string", '{': "an object"}[want]
			return cfg, bad(fmt.Sprintf("`%s` is %s", key, what))
		}
		b.body.fields[key] = raw
	}
	return cfg, nil
}

// sharedShape is what `shared` must be, said when it is not.
const sharedShape = "`shared` is an object of the names the document loads files by, each with the path to the file from this directory: " +
	`{"logo.png": "../shared/logo.png"}`

// sharedEntries reads platen.json's `shared`, in name order. A name is
// held to what --file NAME= is, and a path must be one from the template
// directory, so that the directory draws the same on another machine.
func sharedEntries(raw json.RawMessage) ([]sharedFile, error) {
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, errors.New(sharedShape)
	}
	out := make([]sharedFile, 0, len(m))
	for name, p := range m {
		name = strings.TrimSuffix(name, "/")
		if err := validName(name); err != nil {
			return nil, fmt.Errorf("`shared` names %q, and %s", name, err)
		}
		switch first, _, _ := strings.Cut(name, "/"); {
		case name == configFile:
			return nil, errors.New("`shared` cannot name platen.json: it is the settings, which name the rest")
		case first == samplesDir:
			return nil, fmt.Errorf("`shared` names %q, and samples/ is kept for a stored template's samples, which never travel", name)
		}
		switch {
		case p == "":
			return nil, fmt.Errorf("`shared` gives %q no path", name)
		case strings.Contains(p, `\`):
			return nil, fmt.Errorf("`shared` gives %q the path %q; write it with forward slashes, as %s", name, p, strings.ReplaceAll(p, `\`, "/"))
		case strings.HasPrefix(p, "/"), driveLetter(p):
			return nil, fmt.Errorf("`shared` gives %q the path %q, from the disk's root; give it from this directory, as ../shared/%s, so that it holds on another machine",
				name, p, path.Base(name))
		}
		out = append(out, sharedFile{name: name, path: p})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// part reads one part of a template directory (template.html, style.css,
// data.json): from where platen.json's `shared` says, when it names it,
// and from the directory when not. from is where it is, as it is printed.
// A part in both places is refused: one of them would be left unread.
func (d dir) part(rel string, cfg dirConfig) (data []byte, from string, err error) {
	s, ok := cfg.sharedAs(rel)
	if !ok {
		data, err := d.read(rel)
		return data, d.name(rel), err
	}
	full, from := d.sharedPath(s)
	if _, err := os.Lstat(filepath.Join(d.root, rel)); err == nil {
		return nil, from, twice(cfg, s, d.name(rel))
	}
	data, err = readFile(full, maxFile)
	if err != nil {
		return nil, from, missing(cfg, s, from, err)
	}
	return data, from, tooLarge(from, data)
}

// missing is the refusal of an entry of `shared` that cannot be read,
// which says where it was named.
func missing(cfg dirConfig, s sharedFile, shown string, err error) error {
	return &Error{
		Exit: exitcode.File, Code: report.CodeUnreadableInput, Title: "The input could not be read",
		Detail: fmt.Sprintf("%s: %s; %s's `shared` sends it as %q", shown, PathReason(err), cfg.shown, s.name),
		Hint:   nothingSent, File: cfg.shown,
	}
}

// sharedPath is where an entry of `shared` is: on disk, and as it is
// printed, from the working directory as the directory's path is.
func (d dir) sharedPath(s sharedFile) (full, shown string) {
	return filepath.Join(d.root, filepath.FromSlash(s.path)), path.Join(d.shown, s.path)
}

// sharedFiles adds what platen.json's `shared` names, but the parts
// (part reads those), to the files: a file by its name, a directory taken
// whole under it. A name the directory's own files have too is refused,
// as is one two entries give: the request carries one file of a name.
func (b *builder) sharedFiles(d dir, cfg dirConfig) error {
	from := make(map[string]string, len(b.files))
	for name := range b.files {
		from[name] = d.name(name)
	}
	for _, s := range cfg.shared {
		if PartOfDirectory(s.name) != "" {
			continue
		}
		full, shown := d.sharedPath(s)
		st, err := os.Stat(full)
		if err != nil {
			return missing(cfg, s, shown, err)
		}
		var found []File
		if st.IsDir() {
			if found, err = walk(full, shown, false); err != nil {
				return err
			}
			if found, err = b.composed(found, s.name, shown); err != nil {
				return err
			}
		} else {
			f, err := load(full, shown, s.name)
			if err != nil {
				return err
			}
			f.Name = b.nfc(f.Name, shown)
			if err := travels(f.Name, shown); err != nil {
				return err
			}
			found = []File{f}
		}
		for _, f := range found {
			if other, ok := from[f.Name]; ok {
				return twice(cfg, s, other)
			}
			from[f.Name] = shown
			b.files[f.Name] = f
		}
	}
	return nil
}

// twice is the refusal of a name that platen.json's `shared` gives a file
// and something else gives one too: other, as it is printed.
func twice(cfg dirConfig, s sharedFile, other string) error {
	return &Error{
		Exit: exitcode.MalformedInput, Code: report.CodeMalformedInput, Title: "A file is named twice",
		Detail: fmt.Sprintf("%s: `shared` sends %s as %q, and %s goes by that name too", cfg.shown, s.path, s.name, other),
		Hint:   "keep one of them: take it out of the directory, or out of `shared`; " + nothingSent,
		File:   cfg.shown,
	}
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
	// Windows gives no file a name with these in it, so there such an
	// entry names none, and is a pattern or a mistake. Asked for, Windows
	// says the name is not valid, where another system says it is not there.
	if runtime.GOOS == "windows" && strings.ContainsAny(entry, `*?"<>|:`) {
		return nil, nil
	}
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
