package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
)

var helpCommand = Command{
	Name:    "help",
	Summary: "list the commands, or say what one does",
	Args:    "[command]",
	Help: "With no command, lists every command in a line each. With one, prints\n" +
		"how that command is called, what it does and its options, which is also\n" +
		"what `platen <command> --help` prints.",
	Bind: func(*flag.FlagSet) Run { return runHelp },
}

func runHelp(_ context.Context, inv *Invocation) int {
	switch len(inv.Args) {
	case 0:
		writeHelp(inv.Stdout, inv.Table)
		return exitOK
	case 1:
		cmd := find(inv.Table, inv.Args[0])
		if cmd == nil {
			return unknownCommand(inv.Stderr, inv.Args[0], inv.Table)
		}
		writeCommandHelp(inv.Stdout, cmd)
		return exitOK
	default:
		return inv.usagef("takes one command, and was given %d: %s", len(inv.Args), strings.Join(inv.Args, " "))
	}
}

// writeHelp prints what platen is and every command in the table.
func writeHelp(w io.Writer, table []Command) {
	fmt.Fprint(w, "platen: HTML and CSS in, or a template and the data that fills it, and a PDF out, drawn by pdf.littleguy.dev\n\n"+
		"usage: platen <command> [options] [arguments]\n"+
		"       platen help <command>\n\n")
	rows := make([][2]string, len(table))
	for i := range table {
		rows[i] = [2]string{table[i].Name, table[i].Summary}
	}
	writeColumns(w, rows)
	fmt.Fprint(w, "\nAn option may come before or after a command's arguments.\n")
}

// writeCommandHelp prints one command: its usage line, its help and its
// options, read from the same declarations the command runs with.
func writeCommandHelp(w io.Writer, cmd *Command) {
	usage := "usage: platen " + cmd.Name
	if cmd.Args != "" {
		usage += " " + cmd.Args
	}
	fmt.Fprintf(w, "%s\n\n%s\n\noptions:\n", usage, cmd.Help)

	fs := newFlagSet(cmd.Name)
	cmd.Bind(fs)
	var rows [][2]string
	fs.VisitAll(func(f *flag.Flag) {
		value, text := flag.UnquoteUsage(f)
		name := dashed(f.Name)
		if value != "" && !isBool(f) {
			name += " " + strings.ToUpper(value)
		}
		rows = append(rows, [2]string{name, text})
	})
	rows = append(rows, [2]string{"--help", "print this"})
	writeColumns(w, rows)
}

// writeColumns prints rows of a name and what it is, the second column
// starting at one place whatever the names' lengths.
func writeColumns(w io.Writer, rows [][2]string) {
	width := 0
	for _, r := range rows {
		width = max(width, len(r[0]))
	}
	for _, r := range rows {
		fmt.Fprintf(w, "  %-*s  %s\n", width, r[0], r[1])
	}
}
