# platen

The command line for [pdf.littleguy.dev](https://pdf.littleguy.dev): HTML and
CSS in, or a template and the data that fills it, and a PDF out, or one page
as a PNG. It is a client of that API and never draws a document itself, so
the limits and the plans live in one place.

It is being built. Today it has two commands:

    platen version    the version and the build
    platen help       the commands and the exit statuses, or what one does

Every command takes `--json`, for one JSON object on stdout in place of text.

Coming: `render`, `validate`, `examples`, `pack`, `unpack`, `capabilities`,
and `skill`, the guide for AI agents that is compiled into the binary.

## Build

Needs Go 1.26.11 or newer; an older Go fetches it by itself.

    make build    bin/platen
    make test     the tests, with the race detector
    make tools    install staticcheck, govulncheck and gocognit at the pinned versions
    make ci       gofmt, go vet, staticcheck, the complexity check, govulncheck,
                  the tests, the build

## Licence

Apache-2.0. See LICENSE and NOTICE.
