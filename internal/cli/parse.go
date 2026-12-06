package cli

import (
	"flag"
	"fmt"
	"strings"

	"github.com/kmoneil/platen-cli/internal/near"
)

// parse reads a command's arguments: options are set on fs wherever they
// stand, before or after the other arguments, and the other arguments come
// back in order.
//
// The flag package's own Parse stops at the first argument that is not an
// option, which would make `render invoice/ -o march.pdf` leave -o unread.
// So the walk is done here and the flag package is asked only what an option
// is and whether a value suits it.
//
// An option is written -name or --name, its value as the next argument or
// after an equals sign. A lone - is an argument (stdin or stdout, to the
// commands that take it), and everything after -- is an argument.
//
// help is true when --help was among them, or -h for a command with no
// option of that name.
func parse(fs *flag.FlagSet, args []string) (rest []string, help bool, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return append(rest, args[i+1:]...), help, nil
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			rest = append(rest, arg)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		f := fs.Lookup(name)
		if f == nil {
			if !hasValue && (name == "help" || name == "h") {
				help = true
				continue
			}
			return nil, false, fmt.Errorf("unknown option `%s`%s", dashed(name), near.DidYouMean(near.Nearest(name, optionNames(fs))))
		}
		if isBool(f) {
			if !hasValue {
				value = "true"
			}
		} else if !hasValue {
			if i+1 >= len(args) {
				return nil, false, fmt.Errorf("option `%s` needs a value", dashed(name))
			}
			i++
			value = args[i]
		}
		if err := fs.Set(name, value); err != nil {
			return nil, false, fmt.Errorf("option `%s` does not take %q: %s", dashed(name), value, reason(err))
		}
	}
	return rest, help, nil
}

// isBool reports whether an option stands alone, as --png does, and takes
// no value from the argument after it.
func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// dashed writes an option as the help does: -o for one letter, --locale for
// a word. Either number of dashes is read for both.
func dashed(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}

// optionNames is every option a command has, as written, with --help.
func optionNames(fs *flag.FlagSet) []string {
	var names []string
	fs.VisitAll(func(f *flag.Flag) { names = append(names, dashed(f.Name)) })
	return append(names, "--help")
}

// reason is the flag package's complaint about a value, in fewer words.
func reason(err error) string {
	switch s := err.Error(); s {
	case "parse error":
		return "not a value it reads"
	default:
		return s
	}
}
