// Package cli is the platen command line: one table of commands, and the
// code that finds a command in it, reads its options and runs it.
//
// The table is the only list of commands there is. The help is printed from
// it and a mistyped name is matched against it, so a command cannot exist
// without being listed. A command does not print: it returns a report, and
// the report is written here, once, as text or as the --json object. So no
// command can be without --json, or say one thing in text and another in
// JSON.
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kmoneil/platen-cli/internal/api"
	"github.com/kmoneil/platen-cli/internal/near"
	"github.com/kmoneil/platen-cli/internal/report"
)

// Env is the world a command may touch. Tests give it buffers, a
// directory and a clock of their own, so none waits on a real clock or
// reads a real home.
type Env struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Getenv func(string) string
	// Dir is the working directory: where a relative path starts. "" is
	// the process's own.
	Dir string
	// Now and Sleep are the clock, nil for the real one. Sleep returns
	// early, with the context's error, when the context ends.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error
	// CacheDir is where the server's answers are kept, nil for
	// os.UserCacheDir. An error, or "", keeps nothing.
	CacheDir func() (string, error)
	// ConfigDir is where the credentials file is looked for, nil for
	// os.UserConfigDir. An error, or "", is no file.
	ConfigDir func() (string, error)
}

// now is the time by Env's clock.
func (e Env) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// sleep waits d by Env's clock, or until ctx ends. Every wait of a run
// goes through it.
func (e Env) sleep(ctx context.Context, d time.Duration) error {
	if e.Sleep != nil {
		return e.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// path is where a path as it was given is on disk: itself when absolute
// or when Dir is unset, else under Dir. What is printed is always the
// path as given.
func (e Env) path(name string) string {
	if e.Dir == "" || filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(e.Dir, name)
}

// Command is one row of the command table.
type Command struct {
	// Name is what is typed after `platen`.
	Name string
	// Summary is its one line in `platen help`: lower case, no full stop.
	Summary string
	// Args is what follows the name in its usage line, "" for nothing.
	Args string
	// Help is the body of `platen help NAME`, in whole sentences.
	Help string
	// Bind declares the command's options on fs and returns what runs the
	// command once they are read. It is called afresh for each run, so a
	// command keeps no state between runs. --json and --help are every
	// command's and are not declared here.
	Bind func(fs *flag.FlagSet) Run
}

// Run does a command's work and returns what it has to say. What a command
// writes for itself is only what is not text: a document's bytes to stdout.
type Run func(ctx context.Context, inv *Invocation) report.Report

// Invocation is one run of one command.
type Invocation struct {
	Env
	// Command is the row that is running.
	Command *Command
	// Args are the arguments that are not options, in the order given.
	Args []string
	// JSON is whether --json was given.
	JSON bool
	// Table is every command, for `help`.
	Table []Command

	// notes is what building each request noted (request.Body's Notes),
	// put on the command's report, whatever report it makes.
	notes []string
	// keyFrom is where the key sent with the last request came from, ""
	// when none went: the name of a place, never the key.
	keyFrom string
	// client is the one the command asked the server through, nil when
	// it made none: the line of what is left asks it for the limits a key
	// no count holds is held to.
	client *api.Client
	// tool is whether an MCP tool's call is being answered (`platen mcp`):
	// what to do next is then said in the tools' arguments, where a
	// command's run names its options.
	tool bool
}

// usagef is the report of a mistake in how the command was called.
func (inv *Invocation) usagef(format string, a ...any) report.Report {
	return usage(inv.Command.Name, fmt.Sprintf(format, a...))
}

// usage is the report of a command called wrongly, pointing at the help
// that says how: the command's, or with no command, the list.
func usage(command, detail string) report.Report {
	if command == "" {
		return report.Usage(detail, "run `platen help` for the commands")
	}
	return report.Usage(detail, "run `platen help "+command+"` for how it is called")
}

// table is every command, in the order `platen help` lists them.
var table = []Command{
	renderCommand,
	validateCommand,
	evalCommand,
	inspectCommand,
	mergeCommand,
	chartCommand,
	examplesCommand,
	packCommand,
	unpackCommand,
	capabilitiesCommand,
	testCommand,
	mcpCommand,
	skillCommand,
	versionCommand,
	helpCommand,
}

// Main runs platen with the arguments after the program's name and
// returns the exit status.
func Main(ctx context.Context, argv []string, env Env) int {
	return run(ctx, argv, env, table)
}

func run(ctx context.Context, argv []string, env Env, table []Command) int {
	rep, asJSON := dispatch(ctx, argv, env, table)
	report.Write(env.Stdout, env.Stderr, asJSON, rep)
	return rep.Exit.Int()
}

// dispatch finds the command, reads its options, runs it, and returns its
// report and whether the report is wanted as JSON.
func dispatch(ctx context.Context, argv []string, env Env, table []Command) (rep report.Report, asJSON bool) {
	// Until the options are read, --json anywhere among the arguments is
	// taken at its word, so a mistake made before then is still reported
	// in the form that was asked for.
	asJSON = scanJSON(argv)
	// `platen --json render ...` is read as `platen render ... --json`.
	leading := false
	for len(argv) > 0 {
		v, ok := jsonOption(argv[0])
		if !ok {
			break
		}
		leading, argv = v, argv[1:]
	}
	if len(argv) == 0 {
		// Nothing was asked for, so nothing goes to stdout as text: the
		// commands are listed on stderr with the failure.
		rep = usage("", "no command given")
		rep.Aside = helpText(table)
		return rep, asJSON
	}
	name, rest := argv[0], argv[1:]
	switch name {
	case "-h", "-help", "--help":
		name = "help"
	case "-version", "--version":
		name = "version"
	}
	if strings.HasPrefix(name, "-") {
		guesses := near.Nearest(name, []string{"--help", "--version", "--json"})
		return usage("", fmt.Sprintf("unknown option `%s`%s", name, near.DidYouMean(guesses))), asJSON
	}
	cmd := find(table, name)
	if cmd == nil {
		return unknownCommand(name, table), asJSON
	}
	b := bind(cmd)
	args, help, err := parse(b.fs, rest)
	switch {
	case err != nil:
		rep = usage(cmd.Name, err.Error())
	case help:
		asJSON = leading || *b.json
		rep = commandHelp(cmd)
	default:
		asJSON = leading || *b.json
		inv := &Invocation{Env: env, Command: cmd, Args: args, JSON: asJSON, Table: table}
		rep = b.run(ctx, inv)
		rep.Notes = append(inv.notes, rep.Notes...)
		rep.Command = cmd.Name
		if !asJSON && inv.client != nil && rep.Uncounted() {
			rep.KeyHeld = keyHeld(ctx, inv, inv.client)
		}
	}
	rep.Command = cmd.Name
	return rep, asJSON
}

// bound is a command with its options declared, ready to read arguments.
type bound struct {
	fs   *flag.FlagSet
	run  Run
	json *bool
}

// bind declares a command's options, and after them the one every command
// has. Both the run and the help go through here, so the help cannot list
// an option the run does not read.
func bind(cmd *Command) bound {
	fs := flag.NewFlagSet(cmd.Name, flag.ContinueOnError)
	// The flag package is used for what an option is and what value it
	// takes. It never prints: every message is written by this package.
	fs.SetOutput(io.Discard)
	run := cmd.Bind(fs)
	asJSON := fs.Bool("json", false, "print one JSON object on stdout, and nothing on stderr")
	return bound{fs, run, asJSON}
}

// jsonOption reports whether an argument is --json in one of its
// spellings, and what it sets.
func jsonOption(arg string) (value, ok bool) {
	name, v, hasValue := strings.Cut(arg, "=")
	if name != "-json" && name != "--json" {
		return false, false
	}
	if !hasValue {
		return true, true
	}
	b, err := strconv.ParseBool(v)
	return b, err == nil
}

// scanJSON is whether --json is among the arguments, as far as can be told
// before a command has said which of them are options' values.
func scanJSON(argv []string) bool {
	asJSON := false
	for _, arg := range argv {
		if arg == "--" {
			break
		}
		if v, ok := jsonOption(arg); ok {
			asJSON = v
		}
	}
	return asJSON
}

func find(table []Command, name string) *Command {
	for i := range table {
		if table[i].Name == name {
			return &table[i]
		}
	}
	return nil
}

func unknownCommand(name string, table []Command) report.Report {
	names := make([]string, len(table))
	for i := range table {
		names[i] = table[i].Name
	}
	return usage("", fmt.Sprintf("unknown command `%s`%s", name, near.DidYouMean(near.Nearest(name, names))))
}
