package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/kmoneil/platen-cli/internal/buildinfo"
)

var versionCommand = Command{
	Name:    "version",
	Summary: "print the version and the build (also --version)",
	Help: "Prints one line: the name, the version, and the commit it was built from\n" +
		"when the build knows it, as `platen 0.1.0 (abc1234)`. A build from a\n" +
		"tree with changes not yet committed says so. Give this line with a bug.",
	Bind: func(*flag.FlagSet) Run { return runVersion },
}

func runVersion(_ context.Context, inv *Invocation) int {
	if len(inv.Args) > 0 {
		return inv.usagef("takes no arguments, and was given: %s", strings.Join(inv.Args, " "))
	}
	fmt.Fprintln(inv.Stdout, buildinfo.Line())
	return exitOK
}
