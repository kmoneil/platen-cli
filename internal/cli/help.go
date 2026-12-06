package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/kmoneil/platen-cli/internal/exitcode"
	"github.com/kmoneil/platen-cli/internal/report"
)

var helpCommand = Command{
	Name:    "help",
	Summary: "list the commands, or say what one does",
	Args:    "[command]",
	Help: "With no command, lists every command in a line each, and the exit\n" +
		"statuses. With one, prints how that command is called, what it does and\n" +
		"its options, which is also what `platen <command> --help` prints.\n" +
		"With --json the same comes as data: each command with its options.",
	Bind: func(*flag.FlagSet) Run { return runHelp },
}

func runHelp(_ context.Context, inv *Invocation) report.Report {
	switch len(inv.Args) {
	case 0:
		rep := report.Report{Text: helpText(inv.Table)}
		for i := range inv.Table {
			rep.Commands = append(rep.Commands, describe(&inv.Table[i]))
		}
		for _, c := range exitcode.All() {
			rep.Exits = append(rep.Exits, report.Exit{Exit: c.Int(), Name: c.Name(), Description: c.Description()})
		}
		return rep
	case 1:
		cmd := find(inv.Table, inv.Args[0])
		if cmd == nil {
			return unknownCommand(inv.Args[0], inv.Table)
		}
		return commandHelp(cmd)
	default:
		return inv.usagef("takes one command, and was given %d: %s", len(inv.Args), strings.Join(inv.Args, " "))
	}
}

// helpText is what platen is, every command in the table and every exit
// status.
func helpText(table []Command) string {
	var b strings.Builder
	b.WriteString("platen: HTML and CSS in, or a template and the data that fills it, and a PDF out, drawn by pdf.littleguy.dev\n\n" +
		"usage: platen <command> [options] [arguments]\n" +
		"       platen help <command>\n\n")
	rows := make([][]string, len(table))
	for i := range table {
		rows[i] = []string{table[i].Name, table[i].Summary}
	}
	writeColumns(&b, rows)
	b.WriteString("\nAn option may come before or after a command's arguments. Every command\n" +
		"takes --json, for one JSON object on stdout in place of text.\n\n" +
		"exit status, each with one meaning that never changes:\n")
	rows = rows[:0]
	for _, c := range exitcode.All() {
		rows = append(rows, []string{fmt.Sprint(c.Int()), c.Name(), c.Description()})
	}
	writeColumns(&b, rows)
	return b.String()
}

// commandHelp is the report of one command's help.
func commandHelp(cmd *Command) report.Report {
	d := describe(cmd)
	var b strings.Builder
	fmt.Fprintf(&b, "usage: %s\n\n%s\n\noptions:\n", d.Usage, d.Help)
	rows := make([][]string, len(d.Options))
	for i, o := range d.Options {
		name := o.Name
		if o.Value != "" {
			name += " " + o.Value
		}
		rows[i] = []string{name, o.Help}
	}
	writeColumns(&b, rows)
	return report.Report{Text: b.String(), Commands: []report.Command{d}}
}

// describe is a command as the help gives it, its options read from the
// same declarations the command runs with: the command's own in name
// order, then the two every command has.
func describe(cmd *Command) report.Command {
	d := report.Command{
		Name:    cmd.Name,
		Summary: cmd.Summary,
		Usage:   "platen " + cmd.Name,
		Help:    cmd.Help,
	}
	if cmd.Args != "" {
		d.Usage += " " + cmd.Args
	}
	var common []report.Option
	bind(cmd).fs.VisitAll(func(f *flag.Flag) {
		value, text := flag.UnquoteUsage(f)
		o := report.Option{Name: dashed(f.Name), Help: text}
		if !isBool(f) {
			o.Value = strings.ToUpper(value)
		}
		if f.Name == "json" {
			common = append(common, o)
			return
		}
		d.Options = append(d.Options, o)
	})
	d.Options = append(d.Options, common...)
	d.Options = append(d.Options, report.Option{Name: "--help", Help: "print this"})
	return d
}

// writeColumns prints rows of cells, each column starting at one place
// whatever the lengths of the cells above and below. The last cell of a
// row runs free.
func writeColumns(b *strings.Builder, rows [][]string) {
	var widths []int
	for _, r := range rows {
		for i, cell := range r[:len(r)-1] {
			if i == len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], len(cell))
		}
	}
	for _, r := range rows {
		b.WriteString(" ")
		for i, cell := range r[:len(r)-1] {
			fmt.Fprintf(b, " %-*s ", widths[i], cell)
		}
		b.WriteString(" " + r[len(r)-1] + "\n")
	}
}
