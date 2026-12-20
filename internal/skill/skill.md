---
name: platen
description: Make a PDF from HTML and CSS, or from a Liquid template and the JSON data that fills it, with the platen command. Use it whenever a PDF is wanted from HTML or from data (an invoice, a receipt, a statement, a report, a certificate, a ticket, a label, a contract, a letter); to check a template for mistakes before a document is made; or when a PDF needs page numbers, running headers, footnotes or other CSS for print that browsers do not draw. No account is needed.
---

# platen: HTML and CSS in, or a template and its data, and a PDF out

platen is the command line for pdf.littleguy.dev. It sends a document,
or a Liquid template and the JSON that fills it, to the server, which
draws the PDF. It never draws offline, so it needs the network.

## One call

A document made once needs no directory and no script:

- Words, lists and tables: write Markdown. `platen render notes.md`
  (`--theme report`, `letter` or `brief`; `platen skill render`).
- A page of HTML: `platen render page.html`, or from stdin,
  `platen render - --as html -o out.pdf`.
- A spreadsheet's rows in a table or a chart: `platen render
  report.html --data sales.csv` (`platen skill template`).
- With other data, to check it: `--set`, `--unset`, `--repeat`
  (`platen skill validate`).

`platen validate` first, with the same arguments, costs nothing.

## The loop

For a document that is kept and made again, start from an example that
draws, change its files, check it, then make the document once:

```console
$ platen examples invoice -d invoice
invoice
$ platen validate invoice
valid, 2 pages, A4
$ platen render invoice
invoice.pdf
```

1. `platen examples` lists the examples, one a line. `platen examples
   NAME -d DIR` writes one as a template directory: `template.html`,
   `data.json` and what goes with them. Start from the nearest one
   rather than from memory: print CSS has parts no browser draws, and
   the examples show each.
2. Edit the files in the directory with your file-writing tool.
   `template.html` is the document, `data.json` the data that fills it,
   `style.css` a style sheet, and any other file (a logo, a font) is
   sent with it and loaded by its path from the directory. Keep the
   directory beside the PDF it makes, so the document can be made again
   when the data changes. Do not work in `/tmp`.
3. `platen validate DIR` until it prints `valid` with no warnings. A
   validate makes nothing and spends none of the day's documents.
4. `platen validate DIR --draft look.png` writes page 1 as a picture
   with DRAFT over it (`--page 2` for another, `--page all` for every
   page on one sheet): open it and read it. It spends none of the day
   either, so look whenever the layout moved.
5. `platen render DIR` once. It writes `DIR.pdf` in the working
   directory, or the file `-o` names, and prints the path.

A single HTML file works without a directory:
`platen render letter.html --data letter.json --file logo.png`.

## Warnings

The server draws the whole document and says what it found, one warning
a line on stderr:

    warning CODE FILE:LINE:COLUMN: MESSAGE
    warning CODE SUBJECT: MESSAGE

The first form is a place in a file: open it at that line and column.
One in a partial (`{% render %}`, `{% include %}`) is the partial's own
file and place, then where the template includes it:
`warning field_missing invoice/row.liquid:2:7 (included at
invoice/template.html:14:3): ...`. The second names what the trouble
is with: a file the document asked for, a font, a URL. One the server
sent more than once, as in a loop, ends `(5 times)`.

```console
$ platen validate docs/invoice.html --data docs/order.json
valid, 1 page, letter (default), 2 warnings
warning field_missing docs/invoice.html:1:16: the data has no invoice.numbr; nothing was printed for it
warning resource_not_found logo.png: logo.png is not one of the request's files, so nothing was drawn for it
hint: invoice.numbr; did you mean `invoice.number`?
hint: docs/logo.png is beside docs/invoice.html and was not sent; add `--file docs/logo.png`
$ echo $?
4
```

A warning never stops a document: it is made, with a gap where the
warning points. Fix each one, since a missing field is a blank on an
invoice. A `hint:` line says what to do when the message does not:
the field of the data that was likely meant, or the file on disk that
was not sent.
`--strict` makes any warning a failure: nothing is made, nothing is
counted, exit 5.

## Exit status

Each status has one meaning, and none changes. 0 and 4 mean a document
was written (or, for validate, that one would be).

| Exit | Name | When |
|---|---|---|
| 0 | ok | done, nothing to report |
| 1 | usage | a command, option or argument platen does not have; the near misses are named |
| 2 | file | a file could not be read, or the output could not be written |
| 3 | malformed_input | JSON that does not parse, text that is not UTF-8, a template that is not valid Liquid; the file, line and column are given |
| 4 | warnings | done, with warnings on stderr; the document was written |
| 5 | strict_refusal | `--strict` and there were warnings; nothing made, nothing counted |
| 6 | refused | the server will not draw it as asked: a wrong field, too large, too many pages |
| 7 | limit | too many requests too fast, or no documents left today; the error says how long to wait |
| 8 | auth | a key is needed and missing, or was refused |
| 9 | unavailable | the server could not be reached, or failed; the same call may work later |
| 10 | changed | `platen test` drew a document that is not the one held, or none is held |

An error is a line on stderr, `platen COMMAND: what: detail (code)`,
then a line each for where it is (`at FILE:LINE:COLUMN`), the wait,
what to do next, the page that explains the code, and the request's
id. `platen skill errors` says what each code means and what to change.

## Limits

Without an account an address makes 20 documents a day and 10 requests
a minute, each from a body of up to 4 MB, of up to 5 pages, drawn
within 3 seconds, and 20 seconds of drawing a minute, a validate's too.
Pages are counted in sheets: a page of US Letter's size or larger is
one, and a smaller one the share of an A4 sheet it covers, never less
than a tenth. Ten A5 pages are five, and fifty labels of 50 by 30 mm
are five, so a run of labels, tickets or cards can be set on a page
of their own size (`@page { size: 50mm 30mm }`), one to a page, and
need not be laid out on A4 to fit the count. A document may have ten
times the plan's pages if they are small enough.
Only a document made counts toward the day: a
validate, a refusal and a failure count nothing. So validate freely;
render once. After a render, and a validate that finds it valid, a
line on stderr says what is left: `19 of the day's documents are left`,
with `for the key from PLATEN_KEY` when a key went. The count is the address's:
others there spend it too, so it may fall by more than was made here.
When a limit is reached the error says how long to wait (exit 7); a
wait of up to 10 seconds platen sits through itself, twice at most,
and a run of several waits out one of up to 2 minutes.
`platen capabilities plans` gives every plan's limits as the server
has them now. A key goes in `PLATEN_KEY`. One the server refuses is
exit 8; one it counts no documents for has no count, and the line says
so, and the pages and body size each document is held to all the same.

Nothing outside the request is fetched: an image or a font at an
`https:` URL is not loaded. Download it and send it as a file.

## Every command

Every command takes `--json`, for one JSON object on stdout and nothing
on stderr (`platen skill json`). Options may stand before or after the
input. `platen help COMMAND` lists a command's options.

- `platen render INPUT...`: make the PDF; `--png` for one page as a
  picture; several inputs with `-d DIR`, paced; one template over a
  directory of data files with `--data DIR`.
- `platen validate INPUT...`: what a render would be, nothing made;
  several inputs, `--data DIR` or `--rows FILE`, a verdict each.
- `platen eval EXPR`: the text a piece of template comes to, with its
  warnings, nothing drawn: a filter's answer in a locale, over `--data`.
- `platen inspect INPUT`: what the PDF holds (boxes, fonts, tags, fields,
  images, what each code holds; `--text` each page's text), nothing made.
- `platen merge INPUT... -o FILE`: several documents as one PDF;
  `--rows FILE` for one template over the rows of a JSON array or a
  sheet, a document a row.
- `platen chart FILE`: a sheet's rows as one chart, a PDF or PNG its own
  size; `-d DIR` keeps it as a template.
- `platen examples [NAME]`: the examples; `-d DIR` writes one as files.
- `platen pack INPUT`: the JSON request an input makes, for curl.
- `platen unpack REQUEST -d DIR`: a JSON request as files to edit.
- `platen capabilities [SECTION]`: what the server draws, and its limits;
  `--find WORD` searches it all, or the sections named with it.
- `platen test DIR...`: each template against the document it holds, for CI.
- `platen mcp`: the same as tools over MCP, for an agent with no shell.
- `platen skill [TOPIC]`: this guide; `--install DIR` makes it a skill.
- `platen version`, `platen help [COMMAND]`.

Each has a part of this guide, to read before going beyond the calls
above:

- `platen skill render`: outputs, pictures, the PDF's title, language
  and outline and what it lacks, the same bytes twice.
- `platen skill validate`: the verdict, and what its exit means.
- `platen skill inspect`: what the PDF holds, to check it against rules.
- `platen skill examples`: the starters and the print-CSS examples.
- `platen skill pack`: the template directory's layout, pack and unpack.
- `platen skill test`: holding a template's document in CI, and --update.
- `platen skill template`: fields, loops, money and dates, codes, charts,
  diagrams, partials.
- `platen skill charts`: a chart from rows in one call, and an option for
  each other shape: stacked, across, two scales, donut, radar, sankey.
- `platen skill einvoice`: an invoice with its XML inside (ZUGFeRD,
  Factur-X), written from the data or your own; and an invoice's sums.
- `platen skill print`: page numbers, running headers, breaks, footnotes.
- `platen skill files`: images and fonts, and why nothing is fetched.
- `platen skill errors`: each error and warning code, and what to change.
- `platen skill json`: the `--json` object, field by field.
- `platen skill skill`: this guide, and installing it.

`platen skill --all` prints the whole guide.

## Make a document: platen render

`platen render INPUT` sends the input and writes the document.

INPUT is one of three things:

- a directory: a template directory (`platen skill pack` has its layout);
- a `.json` file: a whole request, as the API takes it;
- any other file: the document, as HTML.

`-` reads a request from stdin; with `--as html` it is the document.

Where it goes:

```console
$ platen render invoice -o march.pdf
march.pdf
$ platen render invoice --png --page 2 --scale 0.5 -o page-2.png
page-2.png
```

- With no `-o` the file is named after the input, in the working
  directory: `invoice/`, `invoice.html` and `invoice.json` each write
  `invoice.pdf`, or `invoice.png` with `--png`.
- `-o`'s extension is the format, `.pdf` or `.png`. Its directory must
  exist.
- `-o -` writes the bytes to stdout, for a pipe. Input from stdin needs
  `-o`.
- The file is written whole or not at all: a refusal leaves a file
  that was there untouched, and an output that cannot be written costs
  no document.

One page as a picture: `--png`, with `--page N` (from 1; the first
without it) and `--scale S` (the picture's pixels to a CSS pixel, 0.1
to 4; 1 is 96 dpi, 0.25 a thumbnail).

The options that go over any input and replace that part of it:

- `--data FILE`: the template's data, a JSON object. `--data march.json`
  draws the same template with other data. `--data DIR`, for render and
  validate: a document for each data file in DIR (below).
- `--css FILE`: a style sheet, read before the document's own styles,
  which win a tie. `--css-last FILE` goes after them and wins: print
  rules over a page not to be edited.
- `--file PATH`: a file the document loads, named by its path from the
  document; `--file NAME=PATH` says the name; a directory is sent
  whole. May be given again.
- `--find-files`: of one document, send each file under its directory
  that it asks for, found by asking the server; each is said.
- `--locale TAG`, `--time-zone ZONE`: how numbers, money and dates are
  written (`platen skill template`).
- `--created-at TIME`: the date the PDF says it was made, as
  `2026-12-03T09:00:00Z`. Set it (an example's `platen.json` does),
  and the same input gives the same bytes every time. Without it the
  date is now: take it out of a document of your own.
- `--strict`: a warning makes nothing (exit 5).
- `--pdfa 2b`: a PDF/A-2b, for a file to be kept: an invoice or a
  statement that is archived; `3b`, a PDF/A-3b, may carry other files.
  Not with a PNG; or `"pdfa": "2b"` in `platen.json`.
- `--pdfua 1`: a tagged PDF, claiming PDF/UA-1, that a screen reader
  follows: its headings, paragraphs, lists, tables and links in the
  HTML's order. The document needs a `<title>` (without one it is
  refused), and should have `lang` on `<html>`, `alt` on each image and
  its headings in order, and `alt:` on each `chart`. With `--pdfa` the
  file is both. Not with a PNG; or `"pdfua": "1"` in `platen.json`.
- `--forms`: each `<input>`, `<textarea>`, checkbox, radio group and
  `<select>` is a field a reader fills in and saves, named by its
  `name`, holding its value; give each a `<label>`. Not with a PNG or a
  draft; or `"forms": true` in `platen.json` (`platen examples form`).
- `--profile "EN 16931"`: an e-invoice, for a buyer whose accounts read
  an invoice as data (ZUGFeRD in Germany, Factur-X in France): a
  PDF/A-3b with the invoice's XML inside, which the server writes from
  the data's `invoice`; `--einvoice invoice.xml` with it sends XML of
  your own (`platen skill einvoice`).
- `--password-file FILE` (`-` for stdin) or `--password-env NAME`: a
  PDF only that password opens, AES-256; `platen.json` holds none. Not
  with `--pdfa`, `--einvoice`, a PNG or a draft.

The PDF's properties come from the document: its title from `<title>`,
its author from `<meta name="author">`, its subject and keywords from
`<meta name="description">` and `<meta name="keywords">`, and its
language, which a screen reader goes by, from `<html lang>`
(`--locale` does not set it).

Its outline, the bookmarks beside the pages, is its headings: write
headings for one (`platen skill print` has the CSS that changes it).

What a PDF lacks yet, `platen capabilities lacks` lists, a line each;
a line goes when the server makes it. Read it before promising a file
someone else's rules are for (a printer's CMYK, a signed PDF): no
option or CSS adds what it lists.

Several inputs make a document each, named after its input, in the
working directory or in `-d DIR`: `platen render invoices/*/ -d out`.
Use this, not a loop of your own: the run keeps to the server's pace,
so none is refused for coming too fast, and waits where it must.

- The options go over every input. stdout is each path written.
- One that fails does not stop the rest, and the exit is the worst, so
  0 and 4 still say every document was written. `--fail-fast` stops at
  the first. The limit, the key or the server out of reach stops the
  run, and the rest are `not asked for`.
- All or none: before the first it asks what is left of the day, and
  with fewer left than inputs it makes none (exit 7), so the day is not
  spent on a part of a set. `--partial` makes the first ones.
- `--changed` passes by an input whose document is newer than every
  file it is made from: run again and only what changed is made.
- `--jobs N` asks for up to 4 at once.

One template over many data files, a month's statements, is one
command, with no loop and no packing of your own:

```console
$ platen render statement/ --data customers/ -d out
out/acme.pdf
out/globex.pdf
```

Each `.json` file in `customers/` is the data of one document, named
after it; a dot file and a directory there are passed by. It is a run
of several as above, and each row, warning and failure names its data
file (`warning field_missing statement/template.html:4:9 in
customers/globex.json: ...`). Keep the data out of the template
directory, or in its `samples/`, since every other file in it is sent
with each document. `platen validate statement/ --data customers/`
checks each first, for none of the day.

Several documents as one PDF, in order: `platen merge cover/ report/
-o book.pdf`. It takes what render takes, `--data DIR` too. Each keeps
its own sheet and `counter(pages)`, and is one of the day's: with fewer
left, none is made (exit 7). The file is held to the plan's pages whole,
and to the plan's merge size (5 documents without an account).
`--rows FILE` draws one template once for each row of a JSON array of
objects or of a sheet (`.csv`, `.tsv`, its header the keys), each row
the document's data whole: `platen merge certificate/ --rows
people.csv -o all.pdf`. `--data NAME=FILE` and `--set` go over each
row. The template, its style sheet and files are sent once.
`platen validate` takes `--rows` too, a verdict a row.

Rows: a merge, or one template that loops? A merge of rows when each
row is a document of its own: its own page count and "Page 1 of 2",
its warnings by row (`in people.csv row 3`), and each one of the
day's documents. A loop in one template when the rows are one
document: a sheet of labels, a run of badges or tickets, a table.
`platen render badge/ --data rows=people.csv` gives the template the
rows as `rows` (`{% for p in rows %}`); it is one of the day's
documents and held only to the plan's pages, which count small pages
as less (see Limits).

A Markdown file (`.md`, or `--as markdown`) is drawn as written, in a
built-in sheet: `--theme report` (the default), `letter` or `brief`;
`--css FILE` is one of your own. Tables, footnotes, task lists and
pictures by path (`--file`, `--find-files`) are drawn; HTML in it is
not. `key: value` lines between two `---` lines at its start give
`title`, `author`, `lang`, `size` (`A4`) and `theme`.

## Check a template: platen validate

`platen validate INPUT` takes what render takes, `--png`, `--page` and
`--scale` too, and says what a render would be. The server draws the
document to know, returns nothing, and spends none of the day: only
the minute's rate.

`--draft FILE.png` also writes a page as a picture with DRAFT over it,
to look at: `--page N` chooses it and `--scale S` its size, up to 1.
DRAFT is written once across the page in thin strokes, and small type,
rules and page numbers read under it: there is no need to render to
see a page clearly.
`--page all` is every page, up to 20, on one sheet: a document's
headers and page numbers in one look. A document past the plan's pages
is not valid (`too_many_pages`) and has its draft all the same, of the
pages up to the first past the plan's, so under a plan of 5 `--page 6`
of a Letter or A4 document shows what did not fit: fit a long document
to its pages by looking, not by trying type sizes blind.
`--clip X,Y,W,H` draws part of one page larger: W by H millimetres, X
across and Y down from the paper's top left corner, at `--scale` or the
most up to 4 (384 dpi) at which it has no more pixels than the whole
page at 1. Read 7 pt type, a hairline or a rule a pixel off with it,
rather than cropping a draft or spending a render. The corner is the
paper's edge, not the margin, so the text starts some way in: find the
part on a draft of the page at scale 1 first, where 3.78 pixels are a
millimetre. A clip that misses the page draws nothing, and a note says
how large the page is.

    platen validate invoice --draft close.png --page 2 --clip 20,40,80,60

stdout is one line:

    valid, 2 pages, A4
    valid, 2 pages, letter (default), 3 warnings
    not valid (template_invalid)

After the pages is the first page's sheet: a name (`A4 landscape`) or
a size (`80 x 178 mm`). `letter (default)` means no `@page` rule set a
size: for A4, write `@page { size: A4 }`. A `note:` on stderr names a
font the server draws in its own (`Georgia in Gelasio`).

The exit is the one render would give: 0, 4 with warnings, and
otherwise that of what is wrong. The reason is on stderr with its
place:

```console
$ platen validate broken
not valid (template_invalid)
platen validate: The template is not valid Liquid: if is never closed: endif is missing (template_invalid)
at broken/template.html:2:10
see https://pdf.littleguy.dev/docs/errors#template_invalid
$ echo $?
3
```

The page count is worth reading: a plan has a limit of pages, and
`--page N` past the last is refused. With `--strict`, a document with
a warning is `not valid` (exit 5).

Of more than one page, stderr has a line a page: what it goes on with
from the page before, what begins on it, and how full it is, each
element named as a warning names one.

    page 1 (97% full): begins section#s1
    page 2 (7% full): goes on with table.entries; begins table.entries tr
    page 3: blank

Past the plan's pages (`too_many_pages`) every page is listed, so the
part that ran over is found in one call, with no template split up to
find it. `--json` has them as `page_map`.

To check it with other data, change the data in the call, no second
file written: `--unset customer.name` (a field or a row gone), `--set
items.0.price=null` (JSON when it reads as JSON, else text; makes the
field if need be), `--repeat items=60` (a list that long, its rows
repeated). A path the data lacks is refused, exit 1.

Several inputs, `--data DIR` as render takes it, or `--rows FILE` as
merge does, are checked each: a set before render or merge spends the
day on it. stdout is a verdict line each after its input's name
(`customers/acme.json: valid, 1 page, letter (default)`, `people.csv
row 3: ...`), the run keeps to the server's pace, and the exit is the
worst. `--fail-fast` and `--jobs N` are render's; `--draft` is
for one document.

## What the PDF holds: platen inspect

To check a PDF against someone's rules (fonts embedded, a title and a
language, PDF/A, tags, a page's trim box, an image's resolution, what
a QR code or barcode says), ask platen; do not take the file apart.
`platen inspect INPUT` takes what validate takes and prints the report
of the PDF a render with the same options makes, byte for byte, for
none of the day: each run of pages and its boxes in mm, title, author,
subject, keywords, `lang`, date, whether a password opens it, `pdfa`
and its output intent, `pdfua`,
how many structure elements, outline entries and links, colour spaces,
each font and whether it is embedded, each form field, each file inside
it, and each image with its size drawn, pixels, dpi, smallest text and
what a code holds as a reader decodes it. `--text` adds each page's
text as drawn, headers and page numbers with it. The Helvetica a form's
fields are typed in is `not embedded: the fields' typing font, which
PDF/A allows`; in `--json` its `used_for` is `fields`, and every other
font's `text`, so hold "every font embedded" to those. `--json` has it
as `report`, as render, merge and validate's `--json` do; `platen mcp`'s
validate_document gives it with `report: true` (and `text: true`).

## Start from an example: platen examples

`platen examples` lists them: the name, the group, the pages it draws,
and what it shows. The list is the server's, so an example it adds is
there with no new platen. There are four groups, and each name is one
example's, whatever its group.

- A starter is a whole document of a kind, a template and its data:
  `invoice`, `receipt`, `statement`, `certificate`, `ticket`, `label`,
  `contract`, `report`, `letter` (A4, for a window envelope),
  `plain-letter` (one page of US Letter, to print or email, with no
  window), `proposal` (a cover, a contents page that finds each
  section's page, a page to sign), `price-list` (dotted leaders to
  each price, a barcode a line, an index by page at the back) and
  `membership-form` (two pages of A4 to fill in on screen or by pen,
  the one starter that asks for `"forms": true`). The invoice, receipt,
  certificate and letter keep their look in the data's `look`, so it
  changes with no CSS written: `accent` (a `#rrggbb` colour), `font`
  (one the server carries, `platen capabilities fonts`), `logo` (the
  name of a file sent with it), `language` (a locale tag; set `locale`
  to the same) and `words`, each fixed word it prints, for another
  language; the invoice's `columns` hide quantity or unit price.
- A template example is a small document that shows the template
  language at work: `invoice-de`, amounts written for a German reader
  because the request says `de`; `codes`, a QR code, a barcode and a
  chart, each drawn by a filter; and `diagram`, a diagram from Mermaid
  text, `{{ text | mermaid }}`.
- A pdf example shows what a PDF holds besides its pages: `form`, a
  form whose inputs are fields a reader fills in and saves (`--forms`).
- A print example is a small document that shows one thing CSS for
  print does: `page-numbers`, `running-header`, `first-page`,
  `page-breaks`, `table-header`, `footnotes`, `named-page`.

```console
$ platen examples page-numbers -d page-numbers
page-numbers
$ platen validate page-numbers
valid, 3 pages, 105 x 148 mm
$ platen examples invoice > invoice.json
$ platen examples invoice | platen render - -o piped.pdf
piped.pdf
```

`platen examples NAME` prints the request as JSON; `-d DIR` writes it
as files to edit, which is the form to work in. A directory that is not
empty is refused unless `--force`. Each example validates with nothing
to warn about. The list and each request come from the server, kept for
an hour, and count toward no limit; with no network the copy built into
platen stands in, and stderr says so.

## A template as files: platen pack

A template directory is how a template is kept and edited:

    invoice/
      template.html    the document; a Liquid template when there is data
      style.css        a style sheet, optional, linked or not
      data.json        the data, a JSON object, optional
      platen.json      locale, time_zone, document, strict, pdfa, pdfua, forms,
                       files, shared
      logo.png         any other file is sent, and loaded by this name
      fonts/brand.woff2    and by its path: url("fonts/brand.woff2")

Every other file in the directory travels with the request, except dot
files, PDFs and a top-level `samples/`. `platen.json` holds what is not
a file:

    {"locale": "de-CH", "time_zone": "Europe/Zurich",
     "document": {"created_at": "2026-12-03T09:00:00Z"}}

`document` has one key, `created_at` (`--created-at`); the PDF's title
and language are the HTML's (`platen skill render`).

Its `files`, when given, lists which files travel: names, directories,
or patterns such as `fonts/*.woff2`. An entry is a name first: one that
names a file is that file, and a pattern only when it names none. A key it does not have is refused by name. A link that leads
out of the directory is refused. For a file sibling directories share,
`shared` gives the name the document uses and the path from the
directory: `{"logo.png": "../shared/logo.png"}`; `style.css` or
`data.json` there is that part.

A file's name is sent in NFC, as an editor types it, and a `note:` line
says when that changed one.

`platen pack INPUT` prints the one JSON request an input makes, what
render would send, for curl or another language's tests. It asks no
server. `platen unpack REQUEST -d DIR` is the other way: a request
written as a template directory.

```console
$ platen unpack invoice.json -d from-json
from-json
$ platen pack from-json --compact > request.json
```

`format`, `page` and `scale` are how a document is asked for, not part
of a template: unpack leaves them out and says so. A file name in a
request that would leave the directory writes nothing at all, and so do
two names a disk that ignores case takes for one (`a.png`, `A.png`), or
that macOS's disk takes for one because they write the same letter two
ways (`é` as one character, or as `e` and a combining accent), and so
does a name the disk refuses (macOS's refuses a character Unicode has
not assigned).

## Hold a document in CI: platen test

`platen test` checks that each template directory still makes the
document it made before, so a change to a template, its data or its
fonts shows in a repository's CI before anyone receives it. Each is
checked as validate checks it, which spends none of the day's
documents, and the SHA-256 of the PDF it would make is compared with
the one its `platen.json` holds.

```console
$ platen examples receipt -d receipt
receipt
$ platen test --update receipt
...
$ platen test receipt
receipt: same
```

- A line each on stdout: `same`; `changed`, with both hashes and the
  pages when they differ; `new` when nothing is held; or `failed`, with
  the error's title and code, and its lines on stderr.
- `--update` writes the document's `sha256`, `pages` and `renderer`
  into `platen.json` under `test`, the rest of the file as it was. Run
  it when a change is meant, and commit it with the template.
- A hash holds only when `document.created_at` is set in `platen.json`,
  as the starters set it: a directory without it is refused, exit 3.
- A new renderer may move bytes with no change to the template, so the
  line says when another renderer drew the held document.
- The exit is 10 when a document changed or nothing is held, 4 when all
  are the same and one has warnings, and 0 when all are the same. A
  directory that fails gives its own exit and the rest are still
  tested; a limit reached, a key refused or no server stops the run.
- `--png DIR` writes page 1 of each changed template as `DIR/NAME.png`,
  to look at what moved. Each is a document made, as a render is.
- Each directory is one validation, of the minute's ten without an
  account; platen sits through a short wait itself.

## Write the template: platen template

When the input has data, the document is a Liquid template. With no
data it is not: `{{ invoice.number }}` is drawn as those letters, with
no warning and exit 0, and a `hint:` line on stderr says so. A
`data.json` of `{}` is data.

Data is a JSON object, or a sheet: `--data sales.csv` (or `.tsv`) is
`rows`, a list of objects with the header's names as keys, with no
script to convert it. A column is numbers when every cell in it is a
number (`3`, `-1.50`, and an export's `"1,200.00"`, read as 1200.00),
so `{% if r.revenue > 1000 %}`, `sort` and `sum` work on it; one cell
such as `0042` or `n/a` makes the column text. A semicolon sheet's
`1,5` and `1.234,50` are read too, when its cells show which a comma
means. `--data NAME=FILE` puts a sheet or a JSON file under a name, as
often as wanted: `--data sales=q4.csv --data company=acme.json`.
`where`, `sum`, `sort` and `money` do a sheet's sums in the template.

- `{{ invoice.number }}` prints a field, escaped for HTML.
  `{{ body_html | raw }}` prints HTML as it is. A `capture` prints as
  markup; through a filter its tags are text, so add `| raw`:
  `{{ cell | strip | raw }}`.
- `{% for line in invoice.lines %} ... {% endfor %}` repeats;
  `{% if invoice.paid %} ... {% endif %}` chooses.
- A filter after a bar changes a value: `{{ name | upcase }}`.
- `{{ line.price | money: "EUR" }}` writes an amount as the locale
  does, and `number` the same without a currency.
  `{{ invoice.date | date: format: "long" }}` writes a date the
  locale's way, in the time zone. `--locale de-CH` and
  `--time-zone Europe/Zurich` (or `platen.json`) set them. Without a
  locale it is `en`, which writes dates the US way (`December 1,
  2026`); `en-GB` writes `1 December 2026`. The zone moves a time
  written with an offset or `Z`; a bare date stays as written.
  A due date is `{{ invoice.date | add_days: 30 | date: format: "long" }}`
  (`add_months` for months): seconds added to `date: "%s"` are a day
  off across a change of the clock. `{{ address.country | country_name }}`
  writes a country's name from its two-letter code in the locale (`DE`
  is Germany in `en`, Deutschland in `de`): keep the code in the data,
  not a name for each language. `date`, `number`, `money`, `plural` and
  `country_name` take `locale:` for one value in another language:
  `{{ rent | money: "EUR", locale: "de" }}` is `1.250,50 €` in a
  document in `en`. A tag the server lacks is a `filter_note` naming
  the locale used: the nearest (`en-DK` is `en`, with US dates), or the
  document's when none is near. `date: "long"` prints the word long (a
  `filter_note` says so): the long date is `date: format: "long"`.
- A percentage divides by `100.0`: `{{ net | times: 19 | divided_by:
  100.0 }}`. Two whole numbers divide to a whole one, so by `100` a net
  of 1140 gives 216, not 216.6 (a `filter_note` says what was dropped).
- An invoice's amounts, VAT and total need no arithmetic of yours:
  `{% assign sums = invoice | invoice_sums %}` has them, to the cent
  (`platen skill einvoice`).
- `{{ invoice.pay_url | qr: size: 30 }}` draws a QR code, its side in
  millimetres. `{{ item.ean | barcode: "ean13" }}` draws a barcode.
  `{{ sales | chart: "bar", x: "month", y: "revenue" }}` draws a chart
  from rows, and `{{ report.sales | chart }}` from an option in the data
  (`platen skill charts`). `alt: "..."` is what a screen reader says
  the chart is (`alt: ""` for one that is decoration). Each is vector in
  the PDF. `platen examples codes -d codes` has the codes working.
- `{{ text | mermaid }}` draws a diagram from its Mermaid text, as
  vector with no script: a flowchart, a sequence, a Gantt chart, a mind
  map, any of Mermaid's kinds. Draw one here, not elsewhere to copy in
  as a picture. Write the text in `{% capture text %}` (a quoted string
  has no line breaks) or send it in the data. `width:` and `height:` in
  CSS pixels, or neither for its column's width; `shape: "16:9"` wraps
  a diagram whose ranks run in a long chain into rows to fit a page (one
  that is no chain is drawn whole, and a `filter_note` says why). A
  Gantt chart's today is the document's date: set `--created-at` for the
  same bytes each time. `accTitle:` in it is what a screen reader says
  of it, and without one a sentence of what it shows is (`Flowchart: 3
  nodes (Checkout, Paid? and Ship), 2 edges.`): enough for `--pdfua`,
  though a title of your own says what it is for.
  `platen examples diagram -d diagram`.
- A field the data does not have prints nothing: a `field_missing`
  warning.
- A partial is another file sent with the template, named by its path,
  whole or without `.liquid`: `{% render 'row', line: line %}` draws
  `row.liquid`. `render` sees the data and what it is given; `include`
  sees the caller's variables too.
- Start the document with `<!doctype html>`, or it is laid out in
  quirks mode. No script runs: what a page would compute, the template
  computes from the data.

The lists age, so ask the server for them:
`platen capabilities template` prints the tags, the locales, the kinds
of barcode and the filters it has today, each with its arguments.
`platen capabilities template money date` says a filter whole: what it
does, with examples, and what each argument takes. Read that, which
costs nothing, before drawing a page to learn a filter; then try it:
`platen eval '{{ 1234.5 | money: "EUR" }}' --locale de-CH` prints the
text exactly (here a no-break space), with any warning at its line and
column in the expression, and spends none of the day. `--data`, `--set`
and `--file` for a partial work as they do on validate. Right-to-left
text comes back in drawn order, an Arabic phrase backwards by word.

## Draw a chart: platen charts

The `chart` filter draws a chart as vector in the PDF, with no script
and no picture made elsewhere. From rows in the data, in one call:

```liquid
{{ sales | chart: "bar", x: "month", y: "revenue, cost" }}
```

`sales` is a list of objects; `--data sales=q4.csv` puts a sheet's rows
there. For a chart alone, a PDF or PNG its own size, `platen chart
q4.csv --type line -o q4.png` writes this page and draws it, and `-d DIR`
keeps the page as a template. The kind is `bar`, `line`, `area`, `pie` or `scatter`. `x:`
names each row's category (a pie's slice, a scatter's x), `y:` its
value, or up to 16 keys apart by commas, a series each with a legend.
A cell that is not a number is a gap, and a `filter_note` names its row.

For any other shape, write the option, an object in the data:
`series`, `xAxis`, `yAxis`, `legend`, `title`, each
series' `type` one of 26 kinds (`platen capabilities template.charts`).
`{{ stacked | chart }}` with this in the data:

```json
"stacked": {"legend": {},
  "xAxis": {"type": "category", "data": ["Q1", "Q2", "Q3"]},
  "yAxis": {"type": "value"},
  "series": [{"type": "bar", "name": "EU", "stack": "all", "data": [5, 7, 9]},
             {"type": "bar", "name": "US", "stack": "all", "data": [4, 6, 5]}]}
```

Each of these was drawn without a warning:

- Bars across: `"yAxis": {"type": "category", "data": ["Rent", "Staff"]}`,
  `"xAxis": {"type": "value"}`, and on the series `"label": {"show":
  true, "position": "right"}` for the values.
- An area: `{"type": "line", "smooth": true, "areaStyle": {}, "data": [820, 932]}`.
- Two scales: `"yAxis": [{"type": "value", "name": "units"}, {"type":
  "value", "name": "%"}]`, and `"yAxisIndex": 1` on the second's series.
- A donut: `{"type": "pie", "radius": ["40%", "70%"], "data": [{"name": "Email", "value": 310}]}`.
- Radar: `"radar": {"indicator": [{"name": "Speed", "max": 10}]}` and
  `{"type": "radar", "data": [{"name": "A", "value": [7]}]}`.
- A gauge: `{"type": "gauge", "min": 0, "max": 100, "data": [{"value": 72}]}`;
  a `name` beside the value overlaps it (a `filter_note`).
- A funnel: `{"type": "funnel", "data": [{"name": "Visits", "value": 100}]}`.
- A heatmap: both axes `category`, `"visualMap": {"min": 0, "max": 10}`,
  and `{"type": "heatmap", "data": [[0, 0, 5], [1, 0, 7]]}` (x, y, value).
- Sankey: `{"type": "sankey", "data": [{"name": "Sales"}, {"name":
  "Costs"}], "links": [{"source": "Sales", "target": "Costs", "value": 70}]}`.
- A treemap: `{"type": "treemap", "data": [{"name": "Web", "value": 40}]}`.

From rows to an option, write each column through `map`, `json` and
`raw` in a capture; without `raw` the option is refused as not one:

```liquid
{% capture o %}{"xAxis": {"type": "category", "data": {{ sales | map: "month" | json | raw }}},
 "yAxis": {}, "series": [{"type": "bar", "data": {{ sales | map: "revenue" | json | raw }}}]}{% endcapture %}
{{ o | chart }}
```

`width:` and `height:` are the size the chart is laid out at, in CSS
pixels, 640 by 360 without them. It is an SVG with a viewBox, so CSS
may scale it, its text with it: one laid out at 640 and drawn at 320
has text half the size (`image_text_small` under 6 pt). Give `width:`
about the width it is drawn at. `alt: "..."` is what a screen reader
says it is.

A key of the option the filter does not know is a `filter_note`
(`seriess`). A key it knows is not always drawn, and nothing says so (a
line's markers take no `itemStyle.borderColor`): look at a draft
(`platen validate --draft look.png`) before trusting a style.

Each chart spends the plan's template steps by the memory it takes to
make: without an account a template holds some 14 small charts (a bar of
three rows), and past that it stops with `template_failed`, whose line
says how many were made by then. That is the charts' cost, not a loop
gone wrong: make a report of many charts in parts.

## An invoice software reads too: platen einvoice

An e-invoice is an invoice's PDF with the same invoice inside as XML
(Factur-X in France, ZUGFeRD in Germany; UN/CEFACT CII), for a buyer
whose accounts read it as data. The PDF is a PDF/A-3b, the XML its
`factur-x.xml`. `--profile` is the Factur-X profile. On render,
validate, inspect and pack; not with a merge, a PNG, a draft, `--pdfa
2b` or a password.

Two ways to make one:

- `--profile "EN 16931"` alone: the server writes the XML from the
  data's `invoice`, the object the template draws from too, so the
  invoice is given once. It takes `--data DIR` and several inputs, an
  e-invoice each. EN 16931 is the one profile it writes
  (`platen capabilities einvoice_written`).
- `--einvoice invoice.xml --profile P`: the XML is yours, sent as it is
  and checked only for being well-formed: what it says is yours to make
  right. P is the profile its guideline names (`platen capabilities
  einvoice` lists them). One invoice, so one input.

    platen validate invoice --profile "EN 16931"
    platen render invoices/ --data march/ -d out --profile "EN 16931"

The `invoice` starter's data has the shape (`platen examples invoice -d
invoice`), and this is about the least there is:

```json
{"invoice": {
  "number": "2026-118", "issued": "2026-12-03", "due": "2027-01-02",
  "currency": "EUR",
  "seller": {"name": "Hartmann GmbH", "vat": "DE123456789",
    "address": {"lines": ["Lindenstr. 4"], "postcode": "10969", "city": "Berlin", "country": "DE"}},
  "buyer": {"name": "Brandt GmbH",
    "address": {"lines": ["Am Sandtorkai 12"], "postcode": "20457", "city": "Hamburg", "country": "DE"}},
  "payment": {"iban": "DE89370400440532013000"},
  "vat": {"rate": 19},
  "lines": [{"name": "Consulting", "qty": 12, "unit": "HUR", "price": 95}]}}
```

- Quantities and prices only, never totals: the server works out every
  amount. A number may be text, `"89.50"`.
- `invoice` also takes `type` (`credit_note`, with `corrects`), `terms`
  (words, in place of `due`), `delivered` or `period`, `deliver_to`,
  `order`, `buyer_reference`, `notes`, `discounts` and `charges` (lists
  of `reason` and `amount`) and `paid`. A line also takes `detail` and a
  `vat` of its own. A country is two letters, a unit a UN/ECE code
  (`C62`, one, without it; `HUR` an hour, `KGM` a kilogram).
- `vat` is a `rate` in percent. With none or 0 it needs a `category`
  (`Z` zero rated, `E` exempt, `AE` reverse charge, `K` within the EU,
  `G` an export, `O` outside VAT), and all but `Z` an `exemption`, why in
  words.
- Every field, and when each is needed:
  <https://pdf.littleguy.dev/docs#einvoices>.

Draw the amounts with `invoice_sums`, which works them out as the XML
does, so the page and the XML agree. Sums of your own, with `times` and
`plus`, round differently and do not group several VAT rates. It is for
any invoice in this shape, an e-invoice or not:

```liquid
{% assign sums = invoice | invoice_sums %}
<table>{% for line in invoice.lines %}<tr><td>{{ line.name }}</td>
  <td>{{ sums.lines[forloop.index0].amount | money: invoice.currency }}</td></tr>{% endfor %}</table>
<p>Net {{ sums.net | money: invoice.currency }}</p>
{% for v in sums.vat %}<p>VAT {{ v.rate }}% of {{ v.basis | money: invoice.currency }}:
  {{ v.amount | money: invoice.currency }}</p>{% endfor %}
<p>To pay {{ sums.due | money: invoice.currency }}</p>
```

`sums` has `lines`, `net`, `discounts`, `charges`, `before_vat`, `vat`
(one for each category and rate: `category`, `rate`, `basis`, `amount`,
`exemption`, `exemption_code`), `vat_total`, `total`, `paid` and `due`,
each amount a number for `money`. A field it cannot read is a
`filter_failed` that names it, and the amounts print nothing.

A field it needs and the data lacks, or a value wrong for its field, is
`einvoice_invalid` (exit 6), nothing drawn or counted, and the detail
names it: `invoice.buyer.address.country is missing: ...`. They come one
at a time, so validate until there are none. A field it does not know is
an `einvoice_field_unknown` warning: the XML leaves it out, though the
template may draw it. `platen inspect` lists `factur-x.xml` among the
attachments.

## CSS for print: platen print

Read this first: browsers never had it, and memory of web CSS does
not cover it. Each item has an example:
`platen examples NAME -d DIR`.

- The sheet: `@page { size: A4; margin: 20mm }`. A size is a name (`A5`,
  `A4`, `A3`, `B5`, `B4`, `letter`, `legal`, `ledger`), a name and
  `landscape`, or two lengths. With no `@page` rule the sheet is
  letter. `platen capabilities page` lists the names.
- Page numbers (`page-numbers`): a margin box inside `@page` holds
  them. `@bottom-center { content: "Page " counter(page) " of "
  counter(pages) }`. `@page :first { counter-set: page 5 }` starts
  them at 5. Sixteen boxes sit around a page: `@top-left`,
  `@left-middle`, `@bottom-right` and the rest.
- Running headers (`running-header`), two ways. `h2 { string-set:
  section content() }` copies a heading's text, and `@top-right {
  content: string(section) }` prints the first one set on the page,
  or the last before it. `string(section, start)` prints the one the
  page opens under, and nothing before the first.
  `.brand { position: running(brand) }` lifts a whole element out of
  the page, and `@top-left { content: element(brand) }` puts it in
  every header.
- A different first page (`first-page`): `@page :first { margin-top:
  50mm }` is the first sheet alone, with its own margin boxes
  (`@top-left { content: none }`). `:left`, `:right` and `:blank` pick
  pages the same way.
- Breaks (`page-breaks`): `break-inside: avoid` keeps a block whole,
  `break-before: page` starts a page, `break-after: avoid` keeps a
  heading with what follows. `orphans` and `widows` say how few lines
  of a paragraph may stand alone. A break that could not be avoided is
  `break_not_avoided`, and a table's last rows alone on a page
  `table_stub_page`: validate says both.
- A table across pages (`table-header`): its `thead` is drawn again at
  the top of every page it reaches, and its `tfoot` at the foot. Rows
  are not cut in two.
- Footnotes (`footnotes`): `.note { float: footnote }` moves a note to
  the foot of the page its citation is on and numbers both.
  `@footnote` styles the area they share.
- One page turned (`named-page`): `@page wide { size: A4 landscape }`
  and `.wide { page: wide }` give some content a sheet of its own, on
  its side, between upright ones.
- The outline, the bookmarks beside the pages: the headings, each under
  the nearest higher one. `bookmark-level: none` leaves an element out,
  `bookmark-level: 2` puts any in, `bookmark-label: "Notes"` gives an
  entry its words, and `bookmark-state: closed` folds the entries under
  one.
- A form made with `--forms`: a checkbox or radio that is itself a flex or grid
  item may not be drawn, so wrap it in a `<span>`. Its fields are in the
  order they are painted.

For a printer: `@page { size: A5; bleed: 3mm; marks: crop cross }`
makes the sheet larger than the page by the bleed on every side, so a
background on `@page` or on a fixed box runs past the edge to be cut
back, and draws crop marks at the corners and registration crosses at
the sides, outside the bleed. The PDF says where the page is and where
the bleed ends (its TrimBox and BleedBox), as a press reads them, and
validate still names the page (`A5`).

A field in a margin box works: `@top-center { content:
"{{ customer.name }}" }` inside a `<style>` element is escaped for a
CSS string. `platen capabilities css` says how much of CSS the server
is held to, section by section, and `--open` what is not yet. What it
lists as `no_reference` is drawn as the server decided, with no browser
that draws it to compare: check the page.

## Images and fonts: platen files

Images (PNG, JPEG, GIF, WebP, SVG), fonts (TrueType, OpenType, WOFF,
WOFF2) and style sheets travel with the request, and the document asks
for each by its name: `<img src="logo.png">`,
`src: url("fonts/brand.woff2")`. A `data:` URL works too.

- In a template directory, put the file in the directory.
- With a single HTML file, name each: `--file logo.png`, or
  `--file fonts` for a whole directory. The name it is sent under is
  its path from the document; `--file NAME=PATH` says another.
- Nothing outside the request is fetched or read. An `https:` URL, a
  `file:` URL and an absolute path are each a `resource_refused`
  warning and draw nothing: download the file and send it.
- A file the document asks for that was not sent is a
  `resource_not_found` warning, and the hint names the `--file` to add
  when the file is there on disk.

The server has a few font families of its own (Inter, and metric
matches for Arial, Times and Courier among them), so `font-family:
sans-serif` or `Arial` draws with nothing sent and no `@font-face`.
`platen capabilities fonts` lists them, with the names each answers
to. A script none of them covers (Hindi, say) needs a font sent with
the request, in a `@font-face` rule; a letter no font has is a
`glyph_not_found` warning. A `font-family` list is read only as far as
the first family the server has, or the next for a character that one
lacks: a name past it is no stand-in and no `font_not_found`. A
character none of the named fonts has is drawn in one of the server's
that has it, as a browser falls back, and validate says which in a
note: `drawn in the server's fonts, as no font the CSS names has them:
"⁻" in Inter`. Name a font that has it, or send one, when its look
matters.

## When it fails: platen errors

An error has a `code`, which is what to branch on. The server's:

| Code | Exit | What it means, and what to change |
|---|---|---|
| invalid_json | 3 | the request is not JSON; the line and column are given |
| not_utf8 | 3 | the document is not UTF-8; save it as UTF-8 |
| template_invalid | 3 | the template is not valid Liquid (a tag never closed, a filter that is not one); fix it at the line and column |
| template_failed | 6 | the template stopped before it finished; the detail says where and why |
| invalid_request | 6 | a field is wrong or not one the server has; the detail names it |
| body_too_large | 6 | past the plan's size; the hint names its largest parts. Send smaller images |
| too_many_files | 6 | more files than the plan takes |
| too_many_documents | 6 | a merge of more documents than the plan puts in one file; the detail says how many: merge in parts of that many, a file each |
| too_many_pages | 6 | more pages than the plan makes; shorten it. validate's `--draft` still draws the pages up to the first past the plan's, to see what did not fit |
| render_too_large | 6 | the document needs too much memory to draw; fewer or smaller images |
| render_timeout | 6 | the document took too long to draw; make it shorter or simpler |
| document_refused | 6 | the server could not draw this document |
| einvoice_invalid | 6 | the data's `invoice` lacks a field an e-invoice needs, or has a wrong one; the detail names it (`platen skill einvoice`) |
| page_not_found | 6 | `--page` is past the last page; it counts from 1 |
| png_too_large | 6 | the picture has too many pixels; a lower `--scale` |
| strict_failed | 5 | `--strict` and the document has warnings; they are listed |
| rate_limited | 7 | too many requests too fast; wait the seconds the error says |
| quota_exhausted | 7 | no documents left for now; the error says when. `validate` still works |
| unauthorized | 8 | the server refused the key sent; send the right one, or none |
| overloaded | 9 | the server is busy, or has no room for the body; try again soon (platen sits through a short wait itself, twice at most) |
| render_failed | 9 | the server failed to draw; try again later |

platen's own, for what it finds before or without the server:

| Code | Exit | What it means |
|---|---|---|
| usage | 1 | the command was called wrongly; the near misses are named |
| unreadable_input | 2 | a file could not be read, or a directory has no `template.html` |
| unwritable_output | 2 | the output could not be written; nothing was asked of the server |
| file_outside | 2 | a path leaves the directory it was named under, by `..` or a link |
| malformed_input | 3 | text that is not the shape it must be: data that is a list, a key `platen.json` does not have |
| network | 9 | the server could not be reached |
| bad_answer | 9 | what came back was not the server's answer (a proxy's page) |
| key_over_http | 8 | a key would go over plain http: use https, or unset it |
| credentials_unsafe | 8 | the credentials file is open to other users; the error gives the fix |
| credentials_unreadable | 8 | the credentials file is not platen's JSON; fix it, or remove it |

A warning never stops a document. Each code, and what to change:

| Warning | What to change |
|---|---|
| field_missing | the template prints a field the data does not have; fix the name, or the data |
| field_shadowed | the data has a field named as one of Liquid's words (`blank`, `empty`, `nil`, `null`, `true`, `false`) and the template used the word, which is Liquid's whatever the data holds; read the field as `["blank"]`, or rename it |
| filter_failed | a filter could not work on its value (`money` of a word); nothing was printed |
| filter_note | a filter did not do all of its work as written; the message says what. Arithmetic (`plus`, `times`, `sum` and the rest) of a value that is not a number counts the digits it starts with, or 0, so a total with it is wrong: fix the data. Whole numbers divided after `times` drop the fraction: divide by `100.0` |
| markup_escaped | a `{% capture %}` printed through a filter that gives text (`strip`, `append`, `upcase`...), so its tags are drawn as letters; the subject is the filter. End the chain with the filter `raw` |
| template_warning | the template's own `{% warn "..." %}`, its text the message (256 bytes at most): a check the template makes of its data |
| css_refused | a value printed in CSS, outside a string, that is more than a CSS value; `liquid-refused` was printed (a `font_not_found` of it is the same one). Print CSS of your own with `raw` |
| url_refused | a value printed at the start of an `href` or `src` has a scheme other than http, https, mailto or tel (or an image's `data:`), so `#` was printed; fix the value |
| locale_substituted | the locale is not one the server has, so all is written as the nearest one's (`en-DK` as `en`, with US dates); name one `platen capabilities template` lists |
| einvoice_field_unknown | a field of the data's `invoice` an e-invoice does not have, so the XML leaves it out; fix the name, or keep it for the template |
| resource_not_found | the document asks for a file that was not sent; add it. A subject of `#` names no file: a `src` that is `#`, or a refused value (url_refused) |
| resource_refused | a URL outside the request, never fetched; send the file |
| font_not_found | a `font-family` the server does not have and no file gives; send the font, or name one it has |
| font_unusable | a font file that could not be read as a font |
| glyph_not_found | a letter no font in use has; send a font that covers the script |
| image_not_decoded | a file that is not an image the server reads |
| image_too_large | an image past the plan's size; send it smaller |
| stylesheet_not_utf8 | a style sheet that is not UTF-8 |
| import_too_deep | style sheets that import each other too many levels down; put them in one |
| link_refused | a link in the document that was not kept; the message says why |
| page_size_unknown | an `@page` `size` the server has no sheet for; the message lists those it has |
| css_not_written | CSS that asks for what the PDF is not written with: `device-cmyk()` is drawn as its RGB colour. `platen capabilities lacks` lists what a PDF does not have |
| target_not_found | a place no drawn element is at (no such `id`, or `display: none`), named by a link or by `target-counter()` or `target-text()`: the link goes nowhere, the counter prints 0. An `<a name>` is found by a link only: give the place an `id` |
| content_shrunk | something is wider than the page area (a table of many columns, `nowrap`, a fixed width), so each page is drawn smaller to fit, at the subject's size (`80%`; 67% at least, then cut off); narrow it |
| content_off_page | content reaches past the page's side even drawn at 67%, so that much is not printed: a word or URL too long to break, a box past the edge. `overflow-wrap: anywhere`, or narrow the subject |
| content_clipped | a box cuts off what it holds (its `overflow` is not `visible`, or it is a form control): a name on a badge, a value longer than its input. The subject is the box; make it larger or what is in it smaller, or show the cut with `text-overflow: ellipsis` or `line-clamp` |
| break_not_avoided | a page break cuts across an element that asked for none (`break-inside: avoid`, or `break-before`/`break-after: avoid`): it is taller than a page, or every place to break was avoided; give it room on one page, or ask fewer places |
| table_stub_page | a page holds only a table's last row or two under its repeated header; give it room before, or put its last rows in a `<tbody>` with `break-inside: avoid` |
| image_text_small | an SVG's text (a chart, a diagram) prints under 6 pt, too small to read on paper; draw it larger, or lay it out narrower |
| image_low_resolution | a raster image prints under 96 dpi; send it with more pixels, or draw it smaller |

## The JSON report: platen json

With `--json`, stdout is one JSON object and stderr is empty, whether
the command worked or not. The exit status is the same as without it.

```json
{"platen": 1, "command": "render", "exit": 4,
 "outputs": [{"path": "invoice.pdf", "format": "pdf", "bytes": 12108,
              "pages": 2, "sha256": "f8bc...", "page": null,
              "width": null, "height": null}],
 "warnings": [{"code": "field_missing", "message": "the data has no invoice.numbr; nothing was printed for it",
               "subject": "invoice.numbr", "file": "invoice/template.html",
               "line": 1, "column": 16}],
 "warnings_dropped": 0, "render_ms": 25, "renderer": "...",
 "limits": {"day": {"left": 7, "resets_in": 25735},
            "minute": {"left": 4, "resets_in": 6}},
 "error": null,
 "hints": ["..."]}
```

- `platen` is the object's version, 1. `exit` is the exit status.
- `outputs`: each file written. `page`, `width` and `height` are set
  for a PNG. `sha256` is the hash of the bytes. A draft adds `draft`,
  `shown` (the pages it shows) and `columns`, and a draft of a clip
  `clip`, the part drawn (`x`, `y`, `width`, `height` in mm).
- `warnings`: `file`, `line` and `column` say where; `line` is null
  for one with no place, and `subject` says what it is about. One in a
  partial has `included_at` too (`file`, `line`, `column`), where the
  template includes it; so has an `error` in one.
  `warnings_dropped` is how many more there were than the server
  listed.
- `limits`: what is left of each limit, and the seconds until it
  resets; null when the server said nothing.
- `error`: null, or `code`, `title`, `detail`, `hint`, `status`,
  `retry_after`, `docs`, `request_id`, and `file`, `line`, `column`
  when it has a place. `status` 0 and no `request_id`: it never
  reached the server.
- `hints`: present only when there is one.
- render and validate add `sheet`, the first page's paper (`name` or
  null, `landscape`, `width_mm`, `height_mm`, and `default`, true when
  no `@page` rule set a size), `stand_ins` when a font the document
  names is drawn by another (`named`, `family`), and `fallbacks` when
  characters are in no font the CSS names (`family` that drew them, and
  `characters`: the first of each run, up to 16, so it may have drawn
  more). Neither is a warning.
- validate adds `valid`, `pages`, the `bytes` and `sha256` a render
  would write, and `page_map`, a page each: `page`, `starts` and
  `continues` (an element, or null), `filled_percent` and `blank`.
  eval adds `text`, what the expression came to. render, merge,
  validate and inspect add `report`, what the PDF holds, as the server
  gave it (none for a PNG).
  examples adds `examples` and, for one, `request`. pack adds
  `request`. capabilities adds `capabilities`, the server's whole
  answer. test adds `tests`, a
  directory each: its `input`, its `result`, the `drawn` and the `held`
  document (`sha256`, `pages`, `renderer`, or null), its `picture`, and
  its `error`.
- render of several adds `inputs`, a row each: its `input`, its
  `result` (`made`, `unchanged`, `failed`, `not_asked`), the `exit` it
  would have alone, its `output`, its `warnings` and its `error`. Each
  of `outputs` and `warnings` then has `input` too. validate of several
  has the same rows, with `result` `valid` (with `pages`, `sheet` and
  `page_map`),
  `failed` for one that is not, or `not_asked`.

Branch on `exit` and on `error.code`; show `error.detail`.

## This guide: platen skill

`platen skill` prints the short guide, `platen skill TOPIC...` each
topic whole, and `platen skill --all` everything. It is built into
platen, so it is the guide to the version installed.

`platen skill --install DIR` writes `DIR/platen/SKILL.md`, for an
agent's skills directory (`~/.claude/skills`). The file has the agent
run `platen skill`, and is never a copy of the guide, so an upgrade
leaves nothing stale. It refuses `DIR/platen` when that is a link,
rather than write into what the link points to.
