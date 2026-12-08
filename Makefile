# platen: build, test and the gate every change passes.
#
#   make build   bin/platen, with the version and commit linked in
#   make test    the tests, with the race detector
#   make test-next
#                the tests under the next Go minor (GO_NEXT, below)
#   make ci      the gate: gofmt, go vet, staticcheck, the complexity check,
#                govulncheck, the tests, the build
#   make complexity
#                no function over cognitive complexity 25 but the baseline's
#                (scripts/complexity.sh)
#   make dist VERSION=0.1.0
#                the six release archives and checksums.txt in dist/, as the
#                release workflow makes them (scripts/dist.sh, RELEASING.md)
#   make tools   install the three tools the gate needs, at the versions below
#   make live    the contract test against the live API, or PLATEN_URL's
#                server (internal/live; by hand: three documents of the day's
#                twenty, and the minute spent)
#   make record  rewrite internal/api/testdata from the live API (by hand:
#                it makes three documents of the day's twenty)
#   make examples
#                rewrite internal/examples/data from the server (by hand: it
#                validates each, which spends none of the day)
#   make fuzz [FUZZTIME=30s]
#                each fuzz target in turn for FUZZTIME (their seeds run in
#                make test); a campaign of them runs on puffball (the fuzz
#                doc on the board)

INFO := github.com/kmoneil/platen-cli/internal/buildinfo

# The version is the nearest tag, as `git describe` puts it; the commit is
# HEAD's. Outside a git checkout, or before the first commit, both are empty
# and the binary says what the Go toolchain recorded instead (`platen dev`).
# `make build VERSION=1.2.3` sets one by hand.
VERSION ?= $(shell git describe --tags --match 'v*' --dirty 2>/dev/null)
COMMIT  ?= $(shell git rev-parse --short=7 HEAD 2>/dev/null)

LDFLAGS := -s -w -X '$(INFO).version=$(VERSION)' -X '$(INFO).commit=$(COMMIT)'

# Pinned, so the gate does not change under a commit that changed nothing.
STATICCHECK_VERSION := v0.7.0
GOVULNCHECK_VERSION := v1.6.0
GOCOGNIT_VERSION    := v1.2.1

TOOLS := \
	honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) \
	golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) \
	github.com/uudashr/gocognit/cmd/gocognit@$(GOCOGNIT_VERSION)

.PHONY: build test test-next ci fmt fmt-check vet lint complexity vuln tools clean dist live record examples fuzz

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/platen ./cmd/platen

test:
	go test -race ./...

# The tests under the next Go minor too. go.mod's Go is the floor, and a
# `go install` with a newer one builds with that, so what a newer standard
# library changes is found here and not by whoever installed it.
# GOTOOLCHAIN fetches it once, checksummed, into the module cache. Pinned
# to a release, as the tools are: this line is the one to move when a
# minor ships.
GO_NEXT := go1.27.4

test-next:
	GOTOOLCHAIN=$(GO_NEXT) go test -race ./...

ci: fmt-check vet lint complexity vuln test build

fmt:
	gofmt -w .

# gofmt -l exits 0 whatever it finds, so the list itself is the check.
fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then \
		echo "not gofmt'd (run make fmt):"; echo "$$out"; exit 1; fi

# Windows too: what differs there is compiled and checked here, though it
# runs only on Windows.
vet:
	go vet ./...
	GOOS=windows go vet ./...
	go vet -tags live ./internal/live

lint:
	staticcheck ./...
	GOOS=windows staticcheck ./...
	staticcheck -tags live ./internal/live

# Cognitive complexity (gocognit) over 25, outside the tests, fails it but
# for the functions scripts/complexity.baseline names; the script says how.
complexity:
	sh scripts/complexity.sh

vuln:
	govulncheck ./...

tools:
	@set -e; for t in $(TOOLS); do echo "go install $$t"; go install "$$t"; done

# The release archives, as the release workflow makes them. VERSION is the
# nearest tag unless given; RELEASING.md says what to check in them.
dist:
	@test -n "$(VERSION)" || { echo "usage: make dist VERSION=0.1.0"; exit 2; }
	sh scripts/dist.sh "$(patsubst v%,%,$(VERSION))"

# Named outright, never through a variable: an empty one must not be able to
# widen what this removes.
clean:
	rm -rf bin dist coverage.out coverage.html

# The contract test (internal/live): a fresh set of recordings, written to
# bin/live-recordings, emptied first, compared with the committed set by
# shape, and every built-in example validated. By hand, never in ci, at
# make record's cost. The directory is named outright, as clean's are.
live:
	rm -rf bin/live-recordings
	PLATEN_RECORD_OUT=bin/live-recordings sh scripts/record.sh
	PLATEN_RECORDED=$(CURDIR)/bin/live-recordings go test -tags live -count=1 -v -timeout 15m ./internal/live

# Rewrites internal/api/testdata from the live API, or PLATEN_URL's server,
# for when the server changed on purpose; the diff is the review. By hand,
# never in ci: three documents of the day's twenty, and the minute spent.
record:
	sh scripts/record.sh

# The built-in examples, which stand in when the server cannot be asked,
# are the server's own, fetched and validated (the minute's rate, none of
# the day's documents). By hand, never in CI. Run twice, it writes the
# same bytes.
examples:
	go run ./tools/genexamples

# Each fuzz target in turn, FUZZTIME each. An input that fails is kept in
# the package's testdata/fuzz/FuzzX/, where make test runs it from then on.
FUZZTIME ?= 30s
fuzz:
	@set -e; for pkg in $$(go list ./...); do \
		for target in $$(go test -list '^Fuzz' $$pkg | grep '^Fuzz' || true); do \
			echo "== $$pkg $$target"; \
			go test $$pkg -run '^$$' -fuzz "^$$target\$$" -fuzztime $(FUZZTIME); \
		done; \
	done
