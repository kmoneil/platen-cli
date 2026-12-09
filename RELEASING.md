# Releasing

A tag is the release. Pushing `v0.1.0` runs `.github/workflows/release.yml`:

1. the gate again, on the tagged commit: `make ci` on Linux, the tests on
   macOS and Windows; and the check that the binary says the tag, and that
   CHANGELOG.md has a section for it;
2. the six archives, from `scripts/dist.sh`, with `checksums.txt`;
3. build provenance for each archive, and the GitHub release, with the
   tag's section of CHANGELOG.md as its notes.

None of that can be withdrawn once someone has fetched it, which is why
the steps below are in this order.

## Before you tag

1. **`main` is green.** The release checks the tagged commit again rather
   than trusting an earlier run, but a red there is a tag already public.
2. **CHANGELOG.md has a section for the version**, `## [0.1.0] - <the day
   you tag>`, saying what changed for someone deciding whether to take it.
   The release publishes it as the notes and stops without it.
   `sh scripts/notes.sh 0.1.0` prints what it will publish.
3. **The archives build here:** `make dist VERSION=0.1.0` writes them and
   `checksums.txt` to `dist/`, and runs the one for this machine, which must
   say the version. It stops if the README links to a file the archives do
   not carry beside it.
4. **Nothing else names the version.** The README's install lines carry
   none (`--pattern`, `@latest`), so CHANGELOG.md is the only file a release
   changes.
5. **The built-in examples are the server's.** `make examples` rewrites
   them from it; commit any change first, so the fallback a release
   carries for when the server cannot be asked is the server's of that day.
6. **The API still answers as the tests think.** `make live` records the
   API's answers afresh and compares them with the ones the tests use, and
   validates every built-in example. It costs three of the day's twenty
   documents; a difference is a card, and is settled before the tag.

To try a change to the workflow before a tag depends on it,
`gh workflow run release.yml` runs it on `main`, and `--ref BRANCH` on a
branch, as version 0.0.0-dryrun: everything but the provenance and the
release, with the archives kept as the run's artifact for a week. GitHub
runs a workflow by hand only once its file is on `main`. The release
check does not run after a dry run, as there is no release to download.

## Cutting it

```console
$ git switch main && git pull
$ $EDITOR CHANGELOG.md        # Unreleased becomes the new version, dated today
$ git commit -am "CHANGELOG: 0.1.0" && git push
$ git tag v0.1.0
$ git push origin v0.1.0
```

The workflow reads CHANGELOG.md from the tagged commit, so the tag goes on
after the changelog's commit, not before it.

A tag with a pre-release part, as `v0.2.0-rc.1`, is published as a
prerelease, which `releases/latest` and `@latest` pass over.

## After

`.github/workflows/release-check.yml` runs when the release ends well. On
each of the six systems it downloads the archive as a user would, checks
its checksum and `gh attestation verify`, unpacks it, checks that it holds
the licence, the README and its picture, that `platen version` says the
tag, and that a starter validates on the live API: six validations, which
spend none of the day's documents. A second job runs `go install
...@v0.1.0` with the runner's own Go and checks its version too. For any
release, by hand:

```console
$ gh workflow run release-check.yml -f tag=v0.1.0
```

And on this machine:

```console
$ gh release download v0.1.0 --repo kmoneil/platen-cli --pattern 'platen_*_darwin_arm64.tar.gz' --pattern checksums.txt
$ shasum -a 256 -c --ignore-missing checksums.txt
$ gh attestation verify platen_0.1.0_darwin_arm64.tar.gz --repo kmoneil/platen-cli
$ tar -xzf platen_0.1.0_darwin_arm64.tar.gz
$ platen_0.1.0_darwin_arm64/platen version
```

A red release check does not unpublish anything: the release is out, and
the red says what someone on that system meets. Fix it in a patch release.

## Homebrew and Scoop

Once the release is published, its `announce` job (`announce.yml`) sends
`platen-released` to kmoneil/homebrew-tap and kmoneil/scoop-bucket. Each
runs its `bump-platen.yml`: it rewrites `platen.rb` or `bucket/platen.json`,
re-derives every digest from the archive it downloads, checks each
archive's build provenance against this repository's `release.yml`,
installs the result (brew on macOS, Scoop on Windows) and checks that it
says the tag, and only then moves its `main`. A pre-release is not
announced, and a bump never moves either one back to an older tag.

The dispatch needs the `TAP_PLATEN` secret here: a fine-grained token for
the tap and the bucket alone, with Contents: read and write. Without it,
or if it is refused, `announce` goes red with the command that does the
same by hand:

```console
$ gh workflow run announce.yml -f tag=v0.1.0
$ gh workflow run bump-platen.yml --repo kmoneil/homebrew-tap -f tag=v0.1.0
```

A red `announce` does not mean the release is bad. It means `brew install`
or `scoop install` still gets the previous one.

## What ships

| Archive | Holds |
| --- | --- |
| `platen_<version>_linux_amd64.tar.gz`, `..._linux_arm64.tar.gz` | `platen`, LICENSE, NOTICE, README.md, docs/invoice.png |
| `platen_<version>_darwin_amd64.tar.gz`, `..._darwin_arm64.tar.gz` | the same |
| `platen_<version>_windows_amd64.zip`, `..._windows_arm64.zip` | `platen.exe` and the same four |
| `checksums.txt` | the SHA-256 of each archive |

Each archive holds one directory named for itself, so unpacking one
scatters nothing. The picture is there because the README opens with it,
and the README is the one paper an archive has. Each binary is built with
no cgo and `-trimpath`, with the version and the commit linked in (`make
build`).

## Which number

While the version starts with 0: a change that breaks a script that uses
platen moves the minor number, and anything else the patch. A script
reads the exit status, the `--json` report and the flags; a change to the
meaning of an exit status, a field gone from the report or of another
kind, or a flag removed, breaks it. A new command, flag or field does not.
