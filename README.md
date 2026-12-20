# platen

HTML and CSS in, or a template and the data that fills it; a PDF out, or
one page as a PNG. platen is the command line for
[pdf.littleguy.dev](https://pdf.littleguy.dev), which draws the documents.

<img src="docs/invoice.png" width="595" alt="The first page of the invoice starter: a design studio's invoice to a coffee roaster, twelve lines of work with their quantities, unit prices and amounts">

That is the first page of the invoice starter, a Liquid template and its
data, drawn by the server. These made it:

```console
$ platen examples invoice -d invoice
invoice
$ platen render invoice --png --scale 1.5 -o invoice.png
invoice.png
```

## Install

With Homebrew, on macOS or Linux:

```sh
brew install kmoneil/tap/platen
```

With Scoop, on Windows:

```powershell
scoop bucket add kmoneil https://github.com/kmoneil/scoop-bucket
scoop install kmoneil/platen
```

Each installs the agent skill too. Scoop writes it into
`~\.agents\skills\platen` and `~\.claude\skills\platen`. Homebrew keeps
it with the formula, since it writes nothing in your home directory, and
`brew info platen` prints the lines that link it there once; every upgrade
then brings the skill with the binary.

Or download the archive for your system from the
[latest release](https://github.com/kmoneil/platen-cli/releases/latest):
Linux, macOS and Windows, each on amd64 and arm64. Each holds `platen`
(`platen.exe` on Windows), the licence and this README. With the GitHub
CLI, on a Mac with Apple silicon:

```sh
gh release download --repo kmoneil/platen-cli --pattern 'platen_*_darwin_arm64.tar.gz'
tar -xzf platen_*_darwin_arm64.tar.gz
```

That leaves `platen` in a directory named for the archive: move it to one
on your `PATH`. A Mac will not run a binary that a browser downloaded
until it is cleared, with `xattr -d com.apple.quarantine platen`; `gh`
and `curl` do not mark what they download, so the lines above need
nothing more.

`checksums.txt` in each release has the SHA-256 of every archive, and
`gh attestation verify ARCHIVE --repo kmoneil/platen-cli` shows that
the archive was built by this repository's release workflow.

Or with Go 1.26.11 or newer (an older Go fetches the one it needs):

```sh
go install github.com/kmoneil/platen-cli/cmd/platen@latest
```

## The loop

Start from an example that draws, change its files, check them, then make
the document once:

```console
$ platen examples receipt -d receipt
receipt
$ platen validate receipt
valid, 1 page, 80 x 178 mm
$ platen render receipt
receipt.pdf
```

Between the first command and the second, edit the files in `receipt/`:
`template.html` is the document and `data.json` the data that fills it.
A validate makes nothing and counts toward no limit, so run it until it
says `valid` with no warnings, then render once. To see a page before
a document is spent, `platen validate receipt --draft look.png` writes
one as a picture with DRAFT across it, and `--page all` every page,
side by side on one sheet. Each warning is a line on stderr that says
where, as a compiler's does, and one met on each pass of a loop is one
line that ends `(5 times)`:

    warning field_missing receipt/template.html:26:69: the data has no receipt.cashir; nothing was printed for it

A warning never stops a document: it is made, with a gap where the
warning points, and the exit status is 4. `--strict` makes any warning a
failure, with nothing made and nothing counted.

The sheet is letter unless the document's CSS says another: for A4, write
`@page { size: A4 }`. validate's line says which it is.

An invoice or a statement that is to be archived can be a PDF/A-2b:
`--pdfa 2b` on render, merge and validate, or `"pdfa": "2b"` in
`platen.json`; `3b` is a PDF/A-3b, which may carry other files. It is a
PDF only, never a PNG.

An invoice for a buyer whose accounts read it as data (ZUGFeRD in
Germany, Factur-X in France) is an e-invoice, a PDF/A-3b with the
invoice's XML (UN/CEFACT CII) inside: `platen render invoice --profile
"EN 16931"` has the server write the XML from the data's `invoice`, the
object the template draws from, with every amount worked out and a field
the standard needs refused by name when it is missing. The `invoice`
starter's data has that shape, and `platen skill einvoice` says its
fields. With `--einvoice invoice.xml` too, the XML is one of your own,
checked for being well-formed and nothing more: what it says is yours to
make right.

A PDF a screen reader can follow is tagged: `--pdfua 1`, or `"pdfua":
"1"` in `platen.json`, claims PDF/UA-1, with the headings, paragraphs,
lists, tables and links as a structure in the HTML's order. The document
needs a `<title>`, and should have `lang` on `<html>` and `alt` on its
images. With `--pdfa` the file is both.

A form someone fills in on screen and saves, an application or a
registration, is `--forms`, or `"forms": true` in `platen.json`: each
`<input>`, `<textarea>`, checkbox, radio group and `<select>` becomes a
field of the PDF, named by its `name` and holding its `value`.
`platen examples form` is one.

A payslip or a statement that only its reader should open has a
password: `platen render payslip --password-file pw.txt` locks the PDF
with the line in `pw.txt` (`-` reads it from stdin), and
`--password-env NAME` with the one the environment variable `NAME`
holds, which is how a CI job's secret comes. The file is encrypted with
AES-256, and a reader asks for the password before it shows a page. No
option takes the password itself, which a shell would keep in its
history, and `platen.json` does not hold one, since it goes wherever the
template goes. Not with `--pdfa` or `--einvoice` (PDF/A forbids
encryption), nor a PNG or a draft. In a merge it opens the whole file.

A page made for the screen prints with print rules laid over it, and no
edit to it: `platen render page.html --css-last print.css`. That sheet
goes after the page's own styles, so it wins where they tie; `--css` goes
before them, as a template's own style sheet does.

| Command | What it does |
|---|---|
| `platen render` | a template directory, an HTML file or a request in; a PDF out, or one page as a PNG with `--png`; several inputs into `-d DIR` |
| `platen validate` | what a render would be, warnings and all, with nothing made and nothing counted; `--draft FILE.png` for a look at a page, with `--page all` at every page on one sheet, or with `--clip X,Y,W,H` at part of a page drawn larger; several inputs, `--data DIR` or `--rows FILE`, a verdict each |
| `platen eval` | what a piece of template comes to, as text, with nothing drawn and nothing counted: `platen eval '{{ 1234.5 \| money: "EUR" }}' --locale de-CH` |
| `platen inspect` | what the PDF an input makes holds, nothing counted: each page's boxes, title, author and language, the PDF/A and PDF/UA claims and tags, fonts and whether each is embedded, form fields, links, images at their resolution, and what each QR code or barcode holds; `--text` adds each page's text |
| `platen merge` | several inputs as one PDF, in order, each keeping its own sheet and page count; `--data DIR` for one template over many data files, `--rows FILE` over the rows of a JSON array or a sheet |
| `platen chart` | a sheet's rows as one chart, a PDF or PNG the chart's own size, for a slide or a report: `platen chart sales.csv --type line --title Revenue -o sales.png`; `-d DIR` keeps it as a template to change |
| `platen examples` | the server's starters and smaller examples, to start from; `-d DIR` writes one as files |
| `platen pack` | the one JSON request an input makes, as render would send it, for curl or a test |
| `platen unpack` | a JSON request written as a template directory, to edit as files |
| `platen capabilities` | what the server draws, and each plan's limits, a section at a time; `--find WORD` for every place a word is in it |
| `platen test` | each template directory against the document it holds, for CI; `--update` holds it |
| `platen mcp` | the same as three tools over MCP, for an agent with no shell |
| `platen skill` | the guide for AI agents, built in |
| `platen version` | the version and the build |
| `platen help` | the commands, a command's options, and the exit statuses |

A file of `-` is stdin. `platen help render` gives render's options.

## A template directory

A template is kept as a directory of files, to edit with any editor and
to keep in version control beside what it makes:

    invoice/
      template.html        the document; a Liquid template when there is data
      style.css            a style sheet, optional
      data.json            the data, a JSON object, optional
      platen.json          locale, time_zone, document, strict, pdfa, pdfua,
                           forms, files, shared
      logo.png             any other file is sent, and loaded by this name
      fonts/brand.woff2    and by its path: url("fonts/brand.woff2")

Every file in it travels with the request but dot files, PDFs and a
top-level `samples/`. `style.css` goes as the request's `css`, applied
before the document's own styles; a `<link rel="stylesheet"
href="style.css">` in `template.html` may stay, so the template opens
styled in a browser, and then `style.css` goes as the file the link
loads, in the link's place. Directories that share a file, as an invoice and its
German do a style sheet and a logo, name it in `platen.json` and keep one
copy: `"shared": {"style.css": "../shared/style.css", "logo.png":
"../shared/logo.png"}`, each the name the document uses and the path from
the directory. `--data march.json` draws the same template with
other data. A sheet is data too: `--data sales.csv` (or `.tsv`) is the
data's `rows`, each an object of the header's names, a column of plain
numbers as numbers, and `--data sales=q4.csv --data company=acme.json`
puts each file under a name. Then `--set customer.name=Ada`, `--unset customer.name` and
`--repeat items=60` change the data for one call, to see the document
with a field gone or a long list without writing a second file. With
`document.created_at` set in `platen.json`, or `--created-at`, the same
directory makes the same bytes every time.

A Markdown file is a document with no HTML written: `platen render
notes.md` draws it in a built-in style sheet, `--theme report` (the
default), `letter` or `brief`, with its tables, footnotes, task lists
and pictures. Lines of `key: value` between two lines of three dashes
at its start give the `title`, `author`, `lang`, `size` (`A4`, `letter`) and
`theme`; `--css FILE` is a sheet of your own in a theme's place, and
`--css-last FILE` goes over one. `platen pack notes.md | platen unpack -
-d notes` writes it as a template directory, to take further by hand.

A single HTML file sends only what is named with it: `--file logo.png`,
or `--file fonts` for a directory. `--find-files` sends instead each file
under the document's own directory that it asks for, found by asking the
server (a validate a round, none of the day's documents) and each named
on stderr before it goes; nothing above the directory or through a link
out of it is sent.

`platen pack DIR` prints the one JSON request a directory makes, and
`platen unpack REQUEST -d DIR` writes a request as a directory.

## Several documents

A month's statements, or the pages of a docs build, are several inputs
to one render, a document each, named after its input:

```sh
platen render invoices/*/ -d out
```

The run keeps to the pace the server's answers give, so none of it is
refused for coming too fast: on the plan without an account, five go at
once and one more every six seconds. Before the first document it asks
what is left of the day, and with fewer left than inputs it makes none,
so the day is not spent on part of a set; `--partial` makes the first
ones and names the rest.

An input that fails does not stop the rest. The exit is the worst of
them, so 0 and 4 still mean every document was written, and `--json` has
a row for each input in `inputs`. `--fail-fast` stops at the first
failure, `--changed` passes by an input whose document is newer than
every file it is made from, and `--jobs` asks for up to four at once.

One template over many data files is one command too: each `.json` file
in the directory `--data` names is the data of one document, named after
it.

```sh
platen render statement/ --data customers/ -d out   # out/acme.pdf, out/globex.pdf, ...
```

Each row, warning and failure names its data file. Keep the data out of
the template directory, or in its `samples/`, since every other file in
a template directory is sent with each document. `platen validate` takes
the same inputs, several or `--data DIR`, and checks each for none of the
day: a set's dry run before render spends it.

Several inputs can be one PDF too, in the order given:

```sh
platen merge cover/ report/ appendix/ -o book.pdf
```

Each document keeps its own sheet and its own page count, so
`counter(pages)` is the document's, and a warning or a refusal names its
input when its place does not. Each is one of the day's: a merge is made
only when that many are left, and otherwise nothing is spent. The file
is held to one request's limits whole, its pages too. `--data DIR`
merges one template over each data file, in the order of their names,
and `--rows FILE` over each row of a JSON array of objects or of a
sheet (`.csv`, `.tsv`), each row a document's data:

```sh
platen merge certificate/ --rows people.csv -o certificates.pdf
```

The template, its style sheet and its files are sent once, not once a
row. A merge is for rows that are each a document of their own, with
its own page count. Rows that make one document, a sheet of labels or
a run of badges, are one template that loops over them, `platen render
badge/ --data rows=people.csv`: one of the day's documents, with no
limit of documents to a merge. `platen validate certificate/ --rows
people.csv` checks each row first, a verdict each, for none of the day.

## In CI

`platen test` checks that each template directory still makes the
document it made before, so a change to a template, its data or its
fonts shows in CI before anyone receives it. It compares the SHA-256 of
the PDF a directory would make, as a validate gives it, so it spends
none of the day's documents:

```console
$ platen test --update invoice receipt
...
$ platen test invoice receipt
invoice: same
receipt: same
```

`--update` writes each document's `sha256`, pages and renderer into its
`platen.json`, to commit with the template when a change is meant. In CI,
`platen test` exits 10 when a document changed or nothing is held, and
`--png DIR` draws page 1 of each that changed, to see what moved. A hash
holds only when `document.created_at` is set, as the starters set it.

## For AI agents

platen carries its guide for agents in the binary, so the guide is always
the one for the platen installed. `platen skill` prints the short guide,
`platen skill render` one part, and `platen skill --all` the whole. To
install it as a skill:

```sh
platen skill --install ~/.agents/skills
platen skill --install ~/.claude/skills
```

This writes `platen/SKILL.md` there: when to use platen, and to run
`platen skill`. It holds no copy of the guide, so an upgrade leaves
nothing stale. Where `platen` there is a link, it refuses rather than
write into what the link points to.

An agent with no shell uses platen as tools. `platen mcp` serves three of
them over the Model Context Protocol, on stdin and stdout, to a client
that starts it:

```sh
claude mcp add platen -- platen mcp
```

or, for a client configured in JSON:

```json
{"mcpServers": {"platen": {"command": "platen", "args": ["mcp"]}}}
```

- `validate_document` says what a render would be, each warning with its
  line and column, and makes nothing. With `draft` it returns a picture
  of a page, or of every page, for the agent to look at, and with `clip`
  part of a page drawn larger. It spends none of the day's documents.
- `render_document` writes the PDF, or one page as a PNG, to the file
  `output` names, and answers with where it is, its pages, size and hash,
  and the warnings.
- `document_reference` lists the examples, and gives one as a request to
  start from or writes it as a template directory. With `topic` it gives
  a part of the reference, what `platen skill` and `platen capabilities`
  hold for a shell: the template language and its filters, CSS for
  print, images and fonts, a template directory and `platen.json`, the
  errors and the limits, each with what the server says of it now; a
  section of the capabilities; or one filter whole.

A tool takes the document as the API's request does (`html`, `css`,
`data`, `locale`, `time_zone`, `files`, `strict`, `document`), or as
`path`: a template directory, a document or a request on that machine,
which the other arguments go over. An entry of `files` is a name and its
bytes in base64, or a `path` to read. A key goes in the server's
environment as `PLATEN_KEY`; `platen help mcp` shows where.

The server serves the same three tools itself, over HTTP, with nothing
to install and no key:

```sh
claude mcp add --transport http platen https://pdf.littleguy.dev/mcp
```

Its tools have the same names, arguments and answers, but no `path`,
`output` or `directory`, since it sees no files of the agent's machine:
a document goes whole, as `html` and `files` with their bytes, and
`render_document` answers with the PDF itself. Its `topic` gives the
same parts of the reference, from the site's guide, all but
`directory`. Add that one for an agent with no files of its own, or
nothing it may install; add `platen mcp` where the template is files on
the agent's machine.

## Exit status

Each status has one meaning that never changes. 0 and 4 mean the work was
done.

| Exit | Name | When |
|---|---|---|
| 0 | ok | done, and nothing to report |
| 1 | usage | a command, option or argument platen does not have |
| 2 | file | a file could not be read, or the output could not be written |
| 3 | malformed_input | the input is not what it should be: JSON that does not parse, text that is not UTF-8, a template that is not valid Liquid |
| 4 | warnings | done, with warnings; a document asked for was written |
| 5 | strict_refusal | warnings under --strict; nothing was made, and nothing counted |
| 6 | refused | the server will not draw this as asked: a wrong field, past a limit of size, or a template that stopped |
| 7 | limit | too many requests too fast, or no documents left for now; the error says how long to wait |
| 8 | auth | a key is needed and missing, or the server refused it |
| 9 | unavailable | the server could not be reached, or failed; the same call may work later |
| 10 | changed | `platen test` drew a document that is not the one it holds, or it holds none |

## The JSON report

With `--json`, every command prints one JSON object on stdout and nothing
on stderr, whether it worked or not, and exits as it would without it.
Ten fields are always there:

- `platen`: the object's version, 1. A field may be added under it; none is renamed or removed.
- `command` and `exit`.
- `outputs`: each file written, with `path`, `format`, `bytes`, `pages` and `sha256`, and for a PNG its `page`, `width` and `height`.
- `warnings`: each with `code`, `message` and `subject`, and `file`, `line` and `column` for where it is. One in a partial (`{% render %}`, `{% include %}`) is in the partial's own file, and has `included_at` (`file`, `line`, `column`), where the template includes it; so has an `error` in one.
- `warnings_dropped`: how many more warnings there were than the server listed.
- `render_ms` and `renderer`: how long the server took, and the build that drew it; null when it was not asked.
- `limits`: what is `left` of each limit and the seconds until it `resets_in`; null when the server said nothing.
- `error`: null, or `code`, `title`, `detail`, `hint`, `status`, `retry_after`, `docs` and `request_id`, and `file`, `line` and `column` when it has a place. `status` is 0, with no `request_id`, only for what never reached the server; a validate's verdict of not valid has 200 and its request.

`validate` adds the `bytes` and `sha256` of the file a render would
write, the same from run to run when the document's date is set, so a
template can be compared before and after a change with no document
spent, and `page_map`, each page as it was laid out: what begins on it
(`starts`), what it goes on with from the page before (`continues`), and
`filled_percent`; of more than one page, stderr has a line each. The
output `--draft` wrote has `draft`, true, and `shown` and
`columns`: how many pages the picture shows, and how many of them to a
row; with `--clip`, `clip` is the part of the page drawn, in mm. `render` and `validate` add `sheet`, the paper the document is on
(`name`, `landscape`, `width_mm`, `height_mm`, and `default` when the
document set no size), `stand_ins` when a font it names is drawn by
another (`named`, `family`), and `fallbacks` when some of its characters
are in none of the fonts its CSS names (`family`, the server's font that
drew them, and `characters`, the first of each run of text it drew, up
to 16). Neither is a warning; `validate` says each in a note. A
`font-family` list is read only as far as the first family the server
has, and past that one only for a character it does not draw:
`font-family: Inter, Georgia, Nowhere` draws in Inter, so Georgia is no
stand-in and Nowhere no `font_not_found` warning, where `font-family:
Nowhere, Georgia` gives both.

Branch on `exit` and on `error.code`: `platen skill errors` lists each
code and what to change, and `platen skill json` what each command adds.

## Limits

Without an account, an address has a limit of requests a minute and of
documents a day. The plans and their numbers are on the
[pricing page](https://pdf.littleguy.dev/pricing), and
`platen capabilities plans` prints them as the server has them now. Only
a document made counts toward the day: a validate, a refusal and a
failure count nothing. After a document is made, and after a validate
that finds one valid, so before anything is spent, a line on stderr says
what is left (`19 of the day's documents are left`, and whose key it is a
count of when one was sent): the count is the
address's, so whoever else draws from it spends it too. A key the server
counts no documents for has no count, and the line says that instead,
with the pages and body size each document is held to all the same, the
paid plan's, from the server's capabilities. `platen mcp` says
it once a session. When a
limit is reached, the error says how long to wait.

Drawing counts too: without an account, an address may keep the
renderers busy 20 seconds a minute, its validations among them. No
header says that time before it is spent, so a run of several waits out
the wait the server then names, up to 2 minutes, and goes on; one
command stops and says how long.

A document has limits of its own too: its pages (5 without an account),
the size of the request (4 MB without one), and the time it takes to
draw. One past them is refused, exit 6, and `platen validate` finds that
out without spending a document. Pages are counted in sheets: a page of
US Letter's size or larger is one, and a smaller one the share of an A4
sheet it covers, never less than a tenth, so fifty labels of 50 by 30
mm count as five.

platen never draws a document itself, and never draws offline. Every
document is drawn by the server, so it is the same document from the
command line, from a program that calls the API, or from the site, and
the limits and the plans live in one place.

Nothing of a document is kept: the server keeps neither the request nor
the document it made. platen keeps only the examples and the
capabilities the server sends, in your cache directory, for as long as
the server says. Nothing outside the request is fetched: an image or a
font at a URL is not loaded, so send it as a file.

## Accounts and keys

Coming, as the site says: accounts, with keys and templates kept on the
server. No key is needed to make a document. Whoever has one gives it in
`PLATEN_KEY`: it goes with every request as a Bearer token, over https
alone (plain http only to this machine), and platen never prints it. A
key the server refuses is exit 8, and the error says where the key came
from.

## Build

Needs Go 1.26.11 or newer; an older Go fetches it by itself.

```sh
make build      # bin/platen
make test       # the tests, with the race detector
make test-next  # the tests under the next Go minor, fetched by itself
make tools      # staticcheck, govulncheck and gocognit at the pinned versions
make complexity # no function over cognitive complexity 25 (scripts/complexity.sh)
make ci         # gofmt, go vet, staticcheck, complexity, govulncheck, the tests, the build
make examples   # rewrite the built-in examples, the fallback, from the server's
make record     # rewrite the tests' recordings from the live API (makes five documents)
make live       # say whether the recordings and examples still hold (makes five documents)
```

`make examples`, `make record` and `make live` talk to the server, so they
are run by hand and never in `make ci`. The first two rewrite what is
committed, and the diff is the review; `make live` writes nothing kept and
fails when a field the client reads is gone or changed, or an example no
longer validates clean. `PLATEN_URL=http://127.0.0.1:4000` points them,
and platen itself, at a dev server. A dev build counts nothing, so there
`make live` leaves out the key refused and the minute spent.

## Licence

Apache-2.0. See LICENSE and NOTICE.
