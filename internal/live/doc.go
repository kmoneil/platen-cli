// Package live is the contract test against the real API: `make live`,
// never part of `make ci` and never run on every push. Its tests are
// behind the build tag live, so `go test ./...` sends no request.
//
// It says whether the recordings the fake server answers with still
// hold: it compares the shape of each answer scripts/record.sh just
// recorded with the committed one, and checks that the examples built
// into the binary are still the server's and each still validates with
// nothing to warn about. PLATEN_URL points it at a dev server.
//
// A difference it finds is a card: on this board when the CLI should
// follow the server, on platen's when the server broke its /v1 promise.
package live
