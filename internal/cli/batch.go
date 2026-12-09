package cli

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
	"github.com/kmoneil/platen-cli/internal/request"
)

// maxJobs is the most documents asked for at once. The server says how
// many requests a plan lets through, and nothing of how many it draws at
// once, so this is a number chosen here: enough to use a paid plan's
// allowance, and few enough that a small server is not asked for more
// than it draws.
const maxJobs = 4

// several is render's options for more than one input.
type several struct {
	// dir is where the documents go, "" for the working directory.
	dir      string
	jobs     int
	failFast bool
	// partial makes what the day's documents allow when they cannot
	// finish the run; without it such a run makes none.
	partial bool
	// changed skips an input whose document is newer than every file it
	// is made from.
	changed bool
	// data is --data when it names a directory: the one INPUT is drawn
	// once for each data file in it. "" otherwise.
	data string
}

// planned is one document of a render of several before anything is
// sent: what it is made from, where it goes, and whether there is
// anything to ask.
type planned struct {
	// input is what its row, its warnings and its failure name, and what
	// the document is named after: the INPUT, or under --data DIR its data
	// file. from is the INPUT it is drawn from, and data its own data file
	// under --data DIR, "" otherwise.
	input, from, data string
	dest              destination
	// unchanged is --changed's verdict; failed is why the input could not
	// be read, nil when it could.
	unchanged bool
	failed    *report.Report
}

// renderSeveral is render with several inputs, or one under -d, --changed
// or --data DIR. What is wrong with how they were asked for is said
// before anything is sent, and so is what cannot be read.
func renderSeveral(ctx context.Context, inv *Invocation, in *inputOptions, page *pageOptions, net *netOptions, out string, s several) report.Report {
	docs, bad := documentsOf(inv, out, s)
	if bad != nil {
		return *bad
	}
	each := "inputs"
	if s.data != "" {
		each = "documents"
	}
	switch {
	case out != "" && len(docs) > 1:
		return inv.usagef("-o names the file of one input, and %d were given: write several into a directory with -d DIR", len(docs))
	case out != "" && s.dir != "":
		return inv.usagef("-o and -d both say where the document goes: give one")
	case out != "":
		return inv.usagef("--changed compares the document named after its input with the input's files: leave out -o, and give -d DIR for another directory")
	case s.jobs < 1 || s.jobs > maxJobs:
		return inv.usagef("--jobs is how many documents to ask for at once, from 1 to %d", maxJobs)
	case page.page.all:
		return inv.usagef("%s", allIsADrafts)
	case len(docs) > 1 && (in.data == "-" || in.css == "-" || in.cssLast == "-"):
		return inv.usagef("stdin can be read once, and %d %s would each read it: give the file by its name", len(docs), each)
	}
	seen := map[string]string{}
	for _, p := range docs {
		if p.from == "-" {
			return inv.usagef("stdin (-) is an input alone: render it by itself, with -o")
		}
		// In lower case: on macOS and Windows, a.pdf and A.pdf are one file.
		key := strings.ToLower(stem(inv, p.input))
		if first, ok := seen[key]; ok {
			return inv.usagef("%s and %s would both be written as %s: render them in two runs with -d, or rename one", first, p.input, stem(inv, p.input))
		}
		seen[key] = p.input
	}
	c, rep := net.client(inv)
	if rep != nil {
		return *rep
	}
	if s.dir != "" {
		if err := os.MkdirAll(inv.path(s.dir), 0o777); err != nil {
			return unwritable(s.dir, err)
		}
	}
	run := &batchRun{ctx: ctx, inv: inv, c: c, in: in, page: page, s: s, pace: newPacer(inv.Env)}
	run.plans = make([]planned, len(docs))
	for i, doc := range docs {
		p, bad := run.plan(doc)
		if bad != nil {
			return *bad
		}
		run.plans[i] = p
	}
	return run.all()
}

// documentsOf is the documents a render of several makes, named and not
// yet read: one for each INPUT, or under --data DIR one for each data
// file in DIR, each drawn from the one INPUT.
func documentsOf(inv *Invocation, out string, s several) ([]planned, *report.Report) {
	if s.data == "" {
		docs := make([]planned, len(inv.Args))
		for i, input := range inv.Args {
			docs[i] = planned{input: input, from: input}
		}
		return docs, nil
	}
	input, why := inv.Args[0], ""
	switch {
	case len(inv.Args) > 1:
		why = fmt.Sprintf("--data %s draws one INPUT once for each .json file in it, and %d were given: %s", s.data, len(inv.Args), strings.Join(inv.Args, " "))
	case input == "-":
		why = fmt.Sprintf("stdin can be read once, and --data %s draws INPUT once for each .json file in it: give the template by its name", s.data)
	case out != "":
		why = fmt.Sprintf("-o names the file of one document, and --data %s makes one for each .json file in it: write them into a directory with -d DIR", s.data)
	}
	if why != "" {
		bad := inv.usagef("%s", why)
		return nil, &bad
	}
	entries, err := os.ReadDir(inv.path(s.data))
	if err != nil {
		return nil, &report.Report{Exit: exitcode.File, Error: &report.Error{
			Code: report.CodeUnreadableInput, Title: "The input could not be read", Detail: err.Error(), Hint: "nothing was sent to the server",
		}}
	}
	var docs []planned
	for _, e := range entries {
		// A dot file is an editor's or the system's, and a directory may
		// hold last month's: neither is a document of this run.
		if name := e.Name(); !e.IsDir() && !strings.HasPrefix(name, ".") && strings.EqualFold(filepath.Ext(name), ".json") {
			file := filepath.Join(s.data, name)
			docs = append(docs, planned{input: file, from: input, data: file})
		}
	}
	if len(docs) == 0 {
		bad := inv.usagef("--data %s has no .json file in it to draw %s with", s.data, input)
		return nil, &bad
	}
	return docs, nil
}

// batchRun is a render of several as its workers share it.
type batchRun struct {
	ctx  context.Context
	inv  *Invocation
	c    *api.Client
	in   *inputOptions
	page *pageOptions
	s    several
	pace *pacer

	plans []planned
	// rows and made are each input's, each written by the one worker
	// that holds that input.
	rows []report.Input
	made []report.Report
	stop runStop

	mu      sync.Mutex
	keyFrom string
}

// own is an Invocation for one input: the run's, with notes of its own,
// so that two workers never write one list.
func (r *batchRun) own() *Invocation {
	// Under the lock the key's place is written under (heedTheServer).
	r.mu.Lock()
	sub := *r.inv
	r.mu.Unlock()
	sub.notes = nil
	return &sub
}

// plan reads one document's input far enough to say where the document
// goes and whether --changed passes it by. The report is a mistake in how
// the run was asked for, which stops it before anything is sent; an input
// that cannot be read is its own row's failure.
func (r *batchRun) plan(p planned) (planned, *report.Report) {
	sub := r.own()
	body, rep := r.body(sub, p)
	if rep != nil {
		if rep.Exit == exitcode.Usage {
			return p, rep
		}
		p.failed = rep
		return p, nil
	}
	dest, why := destinationOf(sub, p.input, "", r.page, asksForPNG(body))
	if why != "" {
		bad := r.inv.usagef("%s", why)
		return p, &bad
	}
	if r.s.dir != "" {
		dest.path = filepath.Join(r.s.dir, dest.path)
	}
	if overInput(r.inv, p.input, dest.path) || overInput(r.inv, p.from, dest.path) {
		bad := r.inv.usagef("the document would be written over its own input, %s: name another directory with -d", dest.path)
		return p, &bad
	}
	p.dest = dest
	p.unchanged = r.s.changed && r.newer(p, body)
	return p, nil
}

// body is the request of document p: its INPUT read as the options say,
// with its own data file under --data DIR.
func (r *batchRun) body(inv *Invocation, p planned) (*request.Body, *report.Report) {
	in := *r.in
	if p.data != "" {
		in.data = p.data
	}
	return in.body(inv, p.from)
}

// newer is whether document p is there and no older than any file it is
// made from: the input, or every file under it; what platen.json's shared
// names; its own data file under --data DIR; and each file an option
// names.
func (r *batchRun) newer(p planned, body *request.Body) bool {
	doc, err := os.Stat(r.inv.path(p.dest.path))
	if err != nil || doc.IsDir() {
		return false
	}
	from := []string{r.inv.path(p.from)}
	from = append(from, body.Shared...)
	data := r.in.data
	if p.data != "" {
		data = p.data
	}
	for _, name := range []string{data, r.in.css, r.in.cssLast} {
		if name != "" && name != "-" {
			from = append(from, r.inv.path(name))
		}
	}
	for _, spec := range r.in.files {
		if _, path, named := strings.Cut(spec, "="); named {
			spec = path
		}
		from = append(from, r.inv.path(spec))
	}
	docAt, _ := filepath.Abs(r.inv.path(p.dest.path))
	for _, root := range from {
		if !noneNewer(root, docAt, doc.ModTime()) {
			return false
		}
	}
	return true
}

// noneNewer is whether no file at root, or under it, was changed after
// at. The document itself is passed by, for one kept inside its own
// template directory. A file that cannot be read counts as newer: the
// render says what is wrong with it.
func noneNewer(root, document string, at time.Time) bool {
	older := true
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if abs, _ := filepath.Abs(file); abs == document {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		if st.ModTime().After(at) {
			older = false
			return fs.SkipAll
		}
		return nil
	})
	return err == nil && older
}

// all asks for each input that has something to ask, in the order given,
// and reports each.
func (r *batchRun) all() report.Report {
	r.rows = make([]report.Input, len(r.plans))
	r.made = make([]report.Report, len(r.plans))
	var todo, ask []int
	for i, p := range r.plans {
		r.rows[i] = report.Input{Input: p.input, Warnings: []report.Warning{}}
		switch {
		case p.unchanged:
			r.rows[i].Result, r.rows[i].Output = report.ResultUnchanged, p.dest.path
		case p.failed != nil:
			todo = append(todo, i)
		default:
			todo, ask = append(todo, i), append(ask, i)
		}
	}
	r.heedTheServer()
	if len(ask) > 1 {
		short := r.count(ask)
		for _, i := range short {
			todo = without(todo, i)
		}
	}

	work := make(chan int)
	var wg sync.WaitGroup
	for range min(r.s.jobs, len(todo)) {
		wg.Go(func() {
			for i := range work {
				r.one(i)
			}
		})
	}
	for _, i := range todo {
		work <- i
	}
	close(work)
	wg.Wait()
	return r.report()
}

// without is list with i taken out.
func without(list []int, i int) []int {
	out := list[:0:0]
	for _, v := range list {
		if v != i {
			out = append(out, v)
		}
	}
	return out
}

// count learns what is left before the first document is asked for, by
// validating the first input, which spends none of them: the answer names
// the limits. With fewer documents left than there are to make, it writes
// the rows of those that will not be asked for, and returns them: every
// one, since a part of a set is rarely wanted and would spend what is
// left, or under --partial the last ones.
func (r *batchRun) count(ask []int) (short []int) {
	body, rep := r.body(r.own(), r.plans[ask[0]])
	if rep != nil {
		return nil
	}
	if r.pace.wait(r.ctx) != nil {
		return nil
	}
	// What it says of the document is not wanted here, nor why it failed:
	// the render that follows meets the same, and says it of its input.
	_, _ = r.c.Validate(r.ctx, body.JSON())
	r.pace.done()

	span, left, reset, ok := r.pace.documentsLeft()
	if !ok || left >= len(ask) {
		return nil
	}
	detail := fmt.Sprintf("%s of the %s's documents are left, and the run would make %d", none(left), span, len(ask))
	if left == 1 {
		detail = fmt.Sprintf("1 of the %s's documents is left, and the run would make %d", span, len(ask))
	}
	// A part of a set is rarely wanted, and would spend what is left on
	// it: none is made unless the part was asked for.
	short = ask
	hint := "run it again then, or with fewer inputs"
	switch {
	case r.s.partial && left > 0:
		short = ask[left:]
		hint = "run it again then with --changed, which skips each document already made"
	case left > 0:
		detail += ", so none was made"
		hint += fmt.Sprintf("; --partial makes the first %d now", left)
	}
	for _, i := range short {
		r.rows[i] = report.Input{
			Input: r.plans[i].input, Result: report.ResultNotAsked, Exit: exitcode.Limit, Warnings: []report.Warning{},
			Error: &report.Error{
				Code:       report.CodeTooFewLeft,
				Title:      "Fewer documents are left than were asked for",
				Detail:     detail,
				Hint:       hint,
				RetryAfter: int(reset / time.Second),
			},
		}
	}
	return short
}

// none is a count as a sentence opens with it.
func none(n int) string {
	if n == 0 {
		return "none"
	}
	return fmt.Sprint(n)
}

// span2 is a wait as a person reads one: 40 s, 12 min, 10 h 51 min.
func span2(d time.Duration) string {
	seconds := int64(d / time.Second)
	switch {
	case seconds < 60:
		return fmt.Sprintf("%d s", max(seconds, 0))
	case seconds < 3600:
		return fmt.Sprintf("%d min", (seconds+59)/60)
	}
	minutes := (seconds + 59) / 60
	if minutes%60 == 0 {
		return fmt.Sprintf("%d h", minutes/60)
	}
	return fmt.Sprintf("%d h %d min", minutes/60, minutes%60)
}

// heedTheServer has the pace hear what each answer says of the server's
// limits. Two workers may ask at once, so where the key came from is kept
// under a lock, and the client's word of a wait is said one at a time.
func (r *batchRun) heedTheServer() {
	r.c.OnRateLimits = r.pace.heard
	if say := r.c.OnWait; say != nil {
		r.c.OnWait = func(w api.Wait) {
			r.mu.Lock()
			defer r.mu.Unlock()
			say(w)
		}
	}
	if authorize := r.c.Authorize; authorize != nil {
		r.c.Authorize = func(req *http.Request) (string, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			from, err := authorize(req)
			r.keyFrom = from
			return from, err
		}
	}
	if !r.inv.JSON {
		r.pace.waiting = func(d time.Duration) {
			r.mu.Lock()
			defer r.mu.Unlock()
			fmt.Fprintf(r.inv.Stderr, "platen %s: keeping to the server's pace: the next document is asked for in %s, and so on\n",
				r.inv.Command.Name, span2(d.Round(time.Second)))
		}
	}
}

// one is a worker's turn at input i: made, or failed, or not asked when
// the run has stopped at an input before it. That is checked before the
// input is read, and again after the pace's wait, in which another worker
// may have stopped the run.
func (r *batchRun) one(i int) {
	if r.skipped(i) {
		return
	}
	p := r.plans[i]
	var rep report.Report
	if p.failed != nil {
		rep = *p.failed
	} else {
		var asked bool
		if rep, asked = r.ask(p, func() bool { return !r.skipped(i) }); !asked {
			return
		}
	}
	row := report.Input{Input: p.input, Exit: rep.Exit, Warnings: []report.Warning{}}
	for _, w := range rep.Warnings {
		w.Input = p.input
		row.Warnings = append(row.Warnings, w)
	}
	if rep.Exit == exitcode.OK || rep.Exit == exitcode.Warnings {
		row.Result, row.Output = report.ResultMade, p.dest.path
	} else {
		row.Result, row.Error = report.ResultFailed, rep.Error
	}
	r.rows[i], r.made[i] = row, rep
	if row.Result == report.ResultFailed && (r.s.failFast || stopsTheRun(row)) {
		r.stop.set(i, &r.rows[i], p.input)
	}
}

// ask reads one input and asks for its document, as render does of one
// alone; false when send said no once its turn came, and nothing was
// sent.
func (r *batchRun) ask(p planned, send func() bool) (report.Report, bool) {
	sub := r.own()
	body, bad := r.body(sub, p)
	if bad != nil {
		return *bad, true
	}
	r.page.apply(body, p.dest.format)
	if err := r.pace.wait(r.ctx); err != nil {
		return failure(&api.TransportError{Detail: "interrupted while keeping to the server's pace", Err: err}, r.c.BaseURL), true
	}
	if !send() {
		r.pace.done()
		return report.Report{}, false
	}
	rep := render(r.ctx, sub, r.c, p.from, body, p.dest)
	r.pace.done()
	rep.Notes = append(sub.notes, rep.Notes...)
	return rep, true
}

// skipped writes input i's row as not asked when the run has stopped at
// an input before it.
func (r *batchRun) skipped(i int) bool {
	stop, at := r.stop.after(i)
	if stop == nil {
		return false
	}
	why := "the run stopped at " + at
	if stop.Error != nil {
		why += ": " + stop.Error.Title
	}
	if r.s.failFast && !stopsTheRun(*stop) {
		why = "--fail-fast stopped the run at " + at
	}
	r.rows[i] = report.Input{
		Input: r.plans[i].input, Result: report.ResultNotAsked, Exit: stop.Exit, Warnings: []report.Warning{},
		Error: &report.Error{
			Code:   report.CodeNotAsked,
			Title:  "Not asked for",
			Detail: why,
			Hint:   "run it again once that is fixed: --changed skips each document already made",
		},
	}
	return true
}

// runStop is where a run of several stopped: at the input whose failure
// every one after it would meet too, or at --fail-fast's first. Only the
// inputs after it in the order given are not asked, so that an input
// before it reads as it would with one job, whichever worker came to its
// own first.
type runStop struct {
	mu    sync.Mutex
	row   *report.Input
	at    int
	input string
}

// after is the stopping input's row and name when input i comes after
// it, and nil when i may be asked for.
func (s *runStop) after(i int) (*report.Input, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.row == nil || i <= s.at {
		return nil, ""
	}
	return s.row, s.input
}

// set stops the run at input i, whose row is row, unless it stopped at
// an input before i already.
func (s *runStop) set(i int, row *report.Input, input string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.row == nil || i < s.at {
		s.row, s.at, s.input = row, i, input
	}
}

// stopsTheRun is whether a failure is one every input after it would
// meet too, so that asking for them would only spend the time: the limit
// reached, a key refused, the server out of reach or failing. What is
// wrong with one input (malformed, refused, failed to draw) is that
// one's, and the rest are still asked for.
func stopsTheRun(row report.Input) bool {
	switch row.Exit {
	case exitcode.Limit, exitcode.Auth:
		return true
	case exitcode.Unavailable:
		return row.Error == nil || row.Error.Code != "render_failed"
	}
	return false
}

// report is the report of the run: a row for each input; the files
// written; every warning, each naming its input; and the exit and the
// error of the worst.
func (r *batchRun) report() report.Report {
	rep := report.Report{Inputs: r.rows, Limits: limits(r.pace.limits())}
	r.mu.Lock()
	rep.KeyFrom = r.keyFrom
	r.mu.Unlock()
	codes := make([]exitcode.Code, len(r.rows))
	var text, aside strings.Builder
	var unchanged []string
	for i, row := range r.rows {
		codes[i] = row.Exit
		gather(&rep, row, r.made[i])
		switch row.Result {
		case report.ResultMade:
			text.WriteString(row.Output + "\n")
		case report.ResultUnchanged:
			unchanged = append(unchanged, row.Input)
		case report.ResultFailed:
			aside.WriteString(report.ErrorLines(r.inv.Command.Name, of(row)))
		}
	}
	if len(unchanged) > 0 {
		since := "1 input unchanged since its document was written"
		if len(unchanged) > 1 {
			since = fmt.Sprintf("%d inputs unchanged since their documents were written", len(unchanged))
		}
		rep.Notes = append(rep.Notes, since+", and not asked for: "+strings.Join(unchanged, " "))
	}
	rep.Exit = exitcode.Worst(codes...)
	rep.Text = text.String()
	for _, row := range r.rows {
		if row.Result == report.ResultFailed && row.Exit == rep.Exit && row.Error != nil {
			rep.Error = of(row)
			break
		}
	}
	first := r.notAsked(&aside)
	if rep.Error == nil && first != nil {
		rep.Error = of(*first)
	}
	rep.Aside = aside.String()
	return rep
}

// gather adds what one input's own report has to the run's: its warnings,
// notes and hints, and for a document that was made, its file and how
// long it took.
func gather(rep *report.Report, row report.Input, made report.Report) {
	rep.Warnings = append(rep.Warnings, row.Warnings...)
	rep.WarningsDropped += made.WarningsDropped
	rep.Notes = append(rep.Notes, made.Notes...)
	for _, h := range made.Hints {
		// A hint is about one input, and need not name it.
		rep.Hints = append(rep.Hints, row.Input+": "+h)
	}
	if row.Result != report.ResultMade {
		return
	}
	for _, o := range made.Outputs {
		o.Input = row.Input
		rep.Outputs = append(rep.Outputs, o)
	}
	if made.RenderMs != nil {
		if rep.RenderMs == nil {
			rep.RenderMs = new(int64)
		}
		*rep.RenderMs += *made.RenderMs
	}
	if made.Renderer != nil {
		rep.Renderer = made.Renderer
	}
}

// notAsked writes a line for the inputs that were not asked for, one for
// all that have one reason, and returns the first of them, nil when every
// input was asked for.
func (r *batchRun) notAsked(aside *strings.Builder) (first *report.Input) {
	var said []string
	for i, row := range r.rows {
		if row.Result != report.ResultNotAsked || slices.Contains(said, row.Error.Detail) {
			continue
		}
		said = append(said, row.Error.Detail)
		if first == nil {
			first = &r.rows[i]
		}
		var same []string
		for _, later := range r.rows[i:] {
			if later.Result == report.ResultNotAsked && later.Error.Detail == row.Error.Detail {
				same = append(same, later.Input)
			}
		}
		e := *row.Error
		e.Title, e.Detail = "", fmt.Sprintf("%s not asked for (%s): %s", count(len(same), "input"), strings.Join(same, " "), e.Detail)
		aside.WriteString(report.ErrorLines(r.inv.Command.Name, &e))
	}
	return first
}

// of is a row's error as the run's report says it: with its input before
// the detail, since the report is of several, unless the error names it
// already, by its place in a file or in its own first word.
func of(row report.Input) *report.Error {
	e := *row.Error
	if e.File == "" && !strings.HasPrefix(e.Detail, row.Input+": ") {
		e.Detail = row.Input + ": " + e.Detail
	}
	return &e
}
