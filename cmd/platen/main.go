// Command platen is the command line for pdf.littleguy.dev: HTML and CSS
// in, or a template and the data that fills it, and a PDF out, or one page
// as a PNG.
//
// This file only joins the process to internal/cli, which holds every command.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/kmoneil/platen-cli/internal/cli"
)

func main() {
	// An interrupt cancels the request in flight, so a command stops between
	// steps and never part way through writing a file.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Main(ctx, os.Args[1:], cli.Env{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Getenv: os.Getenv,
	})
	stop()
	os.Exit(code)
}
