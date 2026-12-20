# Changelog

What changed in each release, for someone deciding whether to take it.
The release workflow publishes a version's section as that release's
notes, and will not publish a version without one (RELEASING.md).

## [Unreleased]

## [0.1.5] - 2026-12-20

### Added

- `platen inspect INPUT`: what the PDF an input makes holds, as the
  server wrote it. Each run of pages and its boxes in millimetres, the
  title, author, language and date, the PDF/A and PDF/UA claims, tags,
  outline, links, form fields, files inside it, colour spaces, each font
  and whether it is embedded, and each image with its resolution, its
  smallest text and what a QR code or a barcode says to a reader;
  `--text` adds each page's text. It spends none of the day. `--json` of
  render, merge and validate has it as `report`, and
  `validate_document` takes `report` and `text`. In trials, six of eight
  agents took the PDF apart with a script to learn this, 10 to 20
  minutes each.
- `platen eval EXPR`: the text a piece of template comes to, with its
  warnings, nothing drawn and none of the day spent: `platen eval
  '{{ 1234.5 | money: "EUR" }}' --locale de-CH`. It takes `--data`,
  `--set` and `--file` as validate does.
- `platen chart FILE`: a sheet's rows, or a JSON list's, as one chart on
  a page its own size, a PDF or with `-o NAME.png` a picture: `--type`
  bar, line, area, pie or scatter, `-x` and `-y` the columns. `-d DIR`
  keeps it as a template. `platen skill charts` has an option for each
  other shape (stacked, two scales, donut, radar, sankey).
- `--profile "EN 16931"` with no `--einvoice`, on render, validate,
  inspect and pack, and `einvoice` with a `profile` alone on the tools
  `render_document` and `validate_document`: an e-invoice whose XML the
  server writes from the data's `invoice`, the object the template draws
  from, with every amount worked out. It takes several inputs and
  `--data DIR`, an e-invoice each. A field EN 16931 needs and the data
  lacks is `einvoice_invalid` (exit 6), named by its path, and a field it
  does not know the warning `einvoice_field_unknown`. Over a request that
  has XML, `--profile` alone changes its profile. `platen skill
  einvoice`, and the tools' topic `einvoice`, say the data's fields.
- `--clip X,Y,W,H` on `platen validate --draft`, and `clip` on the tool
  `validate_document`: part of one page drawn larger, W by H millimetres
  from X across and Y down from the paper's top left corner, at
  `--scale` or the most up to 4 (384 dpi) at which it has no more
  pixels than the whole page at 1, with DRAFT across it. It is for 7 pt
  type, a hairline or a rule a pixel off, which a draft of the page at
  96 dpi blurs; it spends none of the day. The line under the verdict
  says the part drawn (`draft of 40 by 10 mm of page 1 of 1, from 10 mm
  across and 10 mm down, at scale 4: close.png`), `--json` has it as
  the output's `clip`, and a clip that misses the page is a note with
  the page's size.
- `--password-file FILE` and `--password-env NAME` on render, validate,
  merge, inspect and pack, and `password` on the tools
  `render_document` and `validate_document`: a PDF that opens only with
  the password, encrypted with AES-256, read from a file (`-` for stdin)
  or an environment variable, once for every document of a run. No
  option takes the password itself, which a shell keeps in its history
  and `ps` shows; `platen.json` refuses one, and `platen unpack` leaves
  one out. Not with `--pdfa`, `--einvoice`, a PNG or a draft. `platen
  inspect` says whether a password opens the PDF (`password  yes,
  AES-256, revision 6`), from the report's new `encryption`.
- `--forms` on render, validate and merge, `"forms": true` in
  `platen.json`, and `forms` on the tools `render_document` and
  `validate_document`: a PDF whose form controls are fields a reader
  fills in and saves, each `<input>`, `<textarea>`, checkbox, radio
  group and `<select>` named by its `name` and holding its value. Not
  with a PNG or a draft. `platen examples form` is one, in a new group
  of examples, `pdf`.
- The examples built into platen, for use with no network, are the
  server's 24 of today: `form`, `diagram`, and the `proposal`,
  `plain-letter`, `price-list` and `membership-form` starters are new.
  The `invoice`,
  `receipt`, `certificate` and `letter` starters keep their look in
  their data, `look`: a colour, a font, a logo, a language, each fixed
  word they print, and the invoice's columns, changed with no CSS
  written (`--set look.words.title=Rechnung`). A request without `look`
  draws as before.
- `platen merge INPUT --rows FILE`: one template drawn once for each
  row of a JSON array of objects or of a sheet (`.csv`, `.tsv`, typed
  as `--data` types one), each row the document's data, as one PDF.
  `--data NAME=FILE` and `--set` go over each row, and a warning names
  its row (`in people.csv row 3`). Without a key, rows past the merge
  size of the plan without an account are refused before anything is
  sent, with the other way: a loop over the rows in one template, one
  of the day's documents. In trials, an agent made 180 badges by
  sending the badge's template 180 times.
- `platen validate` says each page of a document of more than one, a line
  on stderr each: what it goes on with from the page before, what begins
  on it, and how full it is (`page 2 (7% full): goes on with
  table.entries; begins table.entries tr`, `page 4: blank`). Past the
  plan's pages (`too_many_pages`) every page is listed, past the plan's
  too, so the part that ran over is found in one call. `--json` has the
  server's `page_map` as it came, and so does each row of a validate of
  several; the tool `validate_document` says the lines as the server's
  own does. A job of 2026-12-11 split its template a section a file to
  find which one spilled.
- `platen validate INPUT --rows FILE`: the rows of a merge checked one
  by one before the merge is spent, as `--data DIR` checks a directory
  of data files: each row read as merge reads it, `--data NAME=FILE`
  and `--set` over it, and a verdict line each after its row
  (`people.csv row 3: valid, 1 page, A4`). None of the day is spent.
- A merge sends what every document has the same once, beside its
  documents: the template, style sheet and files of `--data DIR` and
  `--rows` go once, not once a document, so the body is smaller by
  every copy.
- `--einvoice FILE --profile P` on render, validate and pack, and
  `einvoice` on the tools `render_document` and `validate_document`
  (the XML as `xml`, or read from `path`): an e-invoice (Factur-X,
  ZUGFeRD), the invoice's PDF as a PDF/A-3b with its XML (UN/CEFACT CII)
  inside as `factur-x.xml`, for a buyer whose accounts read an invoice
  as data. The XML is sent as the file holds it, and the server checks
  only that it is well-formed. One invoice a call: not with several
  inputs or `--data DIR`, and merge has no `--einvoice`, since the
  server refuses one in a merge. `--pdfa` takes `3b` too, a PDF/A-3b
  alone.
- `--pdfua 1` on render, validate and merge, `"pdfua": "1"` in
  `platen.json`, and `pdfua` on the tools `render_document` and
  `validate_document`: a tagged PDF that claims PDF/UA-1, which a screen
  reader follows by its headings, paragraphs, lists, tables and links in
  the HTML's order. The document needs a `<title>`, without which the
  server refuses it. With `--pdfa` the file is both. In trials, an agent
  with an archive's accessibility rules to meet found no way to ask for
  tags.
- `--data` takes a sheet: `--data sales.csv` (or `.tsv`) is the data's
  `rows`, each row an object of the header's names in their order. A
  column is numbers when every cell in it that is not empty is a plain
  number (`3`, `-1.50`; not `007` or `+44`), with an empty cell
  null, and text otherwise, so a template's comparisons and `sort` work
  on it. Commas between thousands are read, as an accounts export
  quotes them (`"1,200.00"` is 1200.00), and in a sheet split at
  semicolons or tabs a decimal comma (`1,5`, `1.234,50`) when its cells
  show which the comma means; `1,200` alone there stays text. A `.csv` whose header has semicolons and no comma is split at
  those. `--data NAME=FILE` puts a sheet or a JSON file under a name in
  the data, over the data whole or a directory's own, and may be given
  again. In trials, agents handed a spreadsheet's export wrote a script
  to make `data.json` of it.
- `platen capabilities --find WORD` lists every name and text in the
  server's capabilities that holds a word, each with where it is, as a
  path `platen capabilities` takes and the entry's name; when nothing
  does, it says so, and points at the sections that list what the
  server leaves out. In trials, agents with a rule to meet (bleed,
  bookmarks, form fields) piped the JSON into a script to search it.
- A Markdown file is an input: `platen render notes.md` (validate, pack
  and merge too, and `--as markdown` for stdin or another name) draws
  it as written, with its tables, footnotes, task lists and pictures,
  in a built-in style sheet: `--theme report` (the default), `letter`
  or `brief`. Front matter, lines of `key: value` between two lines of
  `---` at the start, gives the title, author, language, sheet (`size:
  A4`) and theme; other keys are passed by. `--css` is a sheet of one's
  own in the theme's place. In trials, half the agents handed their
  words as Markdown rewrote them as HTML first, one with a script of
  223 lines.
- `--set PATH=VALUE`, `--unset PATH` and `--repeat PATH=N` on render,
  validate, pack and merge change the data for that call alone, in the
  order typed: a value put at a path (JSON when it reads as JSON, text
  otherwise), a field or a row taken out, a list made N rows long by
  repeating its rows. `platen validate invoice --unset customer.name` is
  the document without that field, and `--repeat items=60` with a long
  order. A path the data does not have is refused with the nearest name.
  Every value the path does not reach is sent as it was written. In
  trials, 12 of 27 agents wrote a script to make a second data file for
  such a check.
- `platen capabilities template.charts` prints one field of a section, as
  the server's own words name one (the filter guide's row for `chart`
  points at `template.charts`); `template charts` gives it too, and
  `template.money` the filter, as `template money` does. A path that is
  not there says where it stopped and what was there. `document_reference`
  takes the same as its `topic`. In a trial, an agent could not follow
  the pointer and counted it a broken lead.

### Changed

- `render_document` names the file it wrote as the site's own tool
  does: `a PDF/A-2b of 3 pages, tagged as PDF/UA-1, with fields to fill
  in, on A4`, where it said `a PDF/A-2b and PDF/UA-1 of 3 pages`.
- `validate --draft` writes the draft of a document past the plan's
  pages, which is not valid (`too_many_pages`) and has its draft all
  the same, up to the first page past them: `--page 6` under a plan of
  5 shows what did not fit. `validate_document` puts the picture before
  the refusal's lines, as the server's /mcp does. In trials, an agent
  fitting a handbook to 5 pages tried type sizes blind, a validation
  each.
- `validate` says which characters the fonts the CSS names do not have,
  and which of the server's fonts drew them: `note: drawn in the
  server's fonts, as no font the CSS names has them: "⁻" in Inter`.
  render, merge and validate's `--json` have them as `fallbacks`
  (`family`, `characters`). In trials, agents saw a superscript minus drawn in
  another font than the page's and could not tell why.
- `platen capabilities --find` looks for the server's own words beside
  a word a person uses (`rtl` finds `direction` and `unicode-bidi`,
  `footer` the running elements, `tagged` the `pdfua` option, `zugferd`
  and `factur-x` the `einvoice` field, `fillable` the `forms` one), prints
  the sentence a word is in whole, and takes sections to look in
  (`platen capabilities css --find break`). Finding nothing now says
  the word is not there, not that the thing is not drawn.
- The line for a key the server counts no documents for names the paid
  plan's pages and body size, which is what the server now holds such a
  key to: it said "5 pages ... as without an account" while documents of
  30 pages were drawn, and six of ten trial runs spent time finding the
  real limit.
- `platen skill` opens with the one-call forms, before the loop of a
  kept template: a Markdown file, a page of HTML (from stdin too), a
  sheet as data, and the options that change the data for a check.
- `platen skill render` says where a PDF's properties come from: its
  title from `<title>`, its author from `<meta name="author">`, its
  subject and keywords from `<meta name="description">` and
  `<meta name="keywords">`, and its language, which a screen reader goes
  by, from `<html lang>`, which `--locale` does not set. In a trial,
  agents with a conference's or an archive's rules to meet had to guess
  them. It also sends an agent with someone else's rules to meet (a form
  to fill in, a printer's CMYK, a signed PDF) to `platen capabilities
  lacks`, the server's own list of what a PDF from platen does not have
  yet, where in trials each found out by building on a guess and taking
  the PDF apart.
- `platen skill template` says what a partial is: another file sent with
  the template, named by its path, whole or without `.liquid`, and what
  `render` and `include` each see. `platen skill pack` says `document`
  in `platen.json` has one key, `created_at`. In a trial, agents found
  both by sending what failed.
- With a key the server counts no documents for, the line after a
  render or a validate is shorter and says what each document is held
  to, read from the server's capabilities: `the key from PLATEN_KEY: no
  documents counted; each held to 500 pages, counted in sheets, and a
  body of 32 MB, as the paid plan`. `platen mcp` says it on a session's
  first answer only. In a trial, every agent found the old line long
  and empty, and guessed its limits from refusals.
- `platen skill template` says that what `capture` holds prints as
  markup, and through a filter as text, its tags shown as letters,
  until `| raw` after the filter makes it markup again. In a trial, a
  lease printed `<bdi dir="ltr">` as letters on a page validate called
  clean, and the agent found why only from a draft.

### Fixed

- A filter called with the wrong count of arguments has its hint again
  (`platen capabilities template round` says what round takes) when the
  server says `at most 1 argument`, `1 or 2 arguments` or `no
  arguments`.
- A warning in a partial (`{% render %}`, `{% include %}`) is placed in
  the partial's own file, with where the template includes it:
  `warning field_missing invoice/row.liquid:2:7 (included at
  invoice/template.html:14:3): ...`, and `included_at` in `--json`; so
  is a template that stops in one. It was the partial's place counted in
  the template, so an agent in a trial was sent to `template.html` for a
  mistake in another file. The server says which file now (Fly v34).
- A run of several that holds one document sends what stdin held: `platen
  render page.html --css - -d out/`, `--data DIR` with one data file and
  `validate --rows` with one row sent `--css -` and `--css-last -` empty,
  with no word of it, and `--data -` under `-d` was refused as empty
  JSON. The request was built twice, to plan the document and to ask for
  it, and the second build found stdin spent; stdin is read once now.
- A template directory's `template.html` may keep a `<link
  rel="stylesheet" href="style.css">`, so it opens styled in a browser:
  `style.css` then goes as the file the link loads, in the link's place,
  and not as the request's `css` as well. It was a `resource_not_found`
  warning, exit 4, and a refusal under strict, with a hint to take the
  link out, which two agents in a trial did not want to do. `platen
  unpack` writes such a file back as `style.css`, and says when a
  request's `css` will go as that file.
- A validate's verdict of not valid carries its request id, on stderr
  and in `--json`'s `error.request_id`, and its `status` is the
  answer's, 200, where it was 0, which elsewhere means nothing reached
  the server. An agent read a `too_many_pages` verdict as the CLI
  refusing on its own.
- A draft asked for at a scale past 1, a draft's most, says it was drawn
  at 1, and names the `render --png` that draws more; `validate_document`
  says it in the tools' words. A draft of one page lowered to fit the
  plan's pixels says that too, as a sheet's did. Before, `--draft
  look.png --scale 2` wrote a picture at 1 without a word, and agents in
  a trial who asked for 2 or 4 to read small print took it for what they
  had asked.

### Changed on the server

- `date`, `number`, `money`, `plural` and `country_name` take `locale:`,
  for one value in another language than the document's: `{{ rent |
  money: "EUR", locale: "de" }}`. One the server does not have is
  written in the nearest it has (`en-DK` in `en`), or the document's when
  none is near, with a `filter_note` naming the one used.
- Three warnings: `markup_escaped` (a `capture` printed through a filter
  that gives text, so its tags show as letters), `template_warning` (the
  template's own `{% warn "..." %}`) and `content_clipped` (a box that
  cuts off what it holds). `platen skill errors` has a row for each.
- A filter, `invoice_sums`: `{% assign sums = invoice | invoice_sums %}`
  gives a template an invoice's amounts as the server works them out for
  an e-invoice's XML: each line's, the net, the VAT of each rate, the
  total and what is due. `platen skill einvoice` says it, and the
  `invoice` example draws every amount from it.
- The `invoice` example's data is an e-invoice's: `invoice` holds
  `seller`, `buyer` (it was `customer`, at the top), `payment.iban`,
  `vat.rate` and `order`, with addresses in parts, and `pay_url` is at
  the top. Its PDF is the same.
- `platen capabilities lacks` no longer lists a password, and
  `einvoice_written` lists the profiles the server writes itself.
- `divided_by` right after `times`, of whole numbers whose division
  drops a fraction, is a `filter_note`: `1140 | times: 19 | divided_by:
  100` is 216, and `divided_by: 100.0` keeps the `.6`. `--strict` stops
  on it.
- A Mermaid diagram with no `accTitle:` has a sentence of what it shows
  as its alternative text, so a tagged PDF with one passes PDF/UA.
- `template_failed` says how many charts, codes and diagrams were made
  before the plan's steps ran out.
- Six warnings. Five are of the layout: `content_off_page` (content
  past the page's side even drawn at 67%, so not printed, named by its
  element, `p#url`), `break_not_avoided` (a break across an element that
  asked for none), `table_stub_page` (a table's last row or two alone on
  a page under its header), `image_text_small` (an image's text under 6
  pt) and `image_low_resolution` (a raster under 96 dpi). One is of the
  template: `field_shadowed`, a field of the data named as one of
  Liquid's words (`blank`, `empty`, `nil`, `null`, `true`, `false`) that
  the word hides; `["blank"]` reads it. `platen skill errors` has a row
  for each.
- `filter_note` comes from arithmetic too: `plus`, `times`, `sum` and
  the rest given a value that is not a number, which counts as the
  digits it starts with, or 0.
- Form fields are drawn now (`--forms`), and `platen capabilities
  lacks` no longer lists them.
- A filter, `mermaid`: `{{ text | mermaid }}` draws a diagram from its
  Mermaid text (a flowchart, a sequence, a Gantt chart, any of
  Mermaid's kinds) as vector, with no script. `platen skill template`
  says it, and `platen examples diagram` has it working. In trials, an
  agent drew a diagram elsewhere and copied the SVG in.
- A draft has DRAFT written once across the page in thin strokes, where
  it had rows of large stamps, so small type, rules and page numbers
  read under it. In trials, agents rendered a page, and spent a
  document, to see what the stamps hid.
- A filter, `country_name`: `{{ address.country | country_name }}`
  writes a country's name from its two-letter code in the request's
  locale (`DE` is Germany in `en`, Deutschland in `de`). In trials,
  agents making an invoice in several languages put the name in the
  data once for each. `platen skill template` says it.
- A merge of more documents than the plan puts in one file is
  `too_many_documents`, exit 6 as its `invalid_request` was, and the
  detail says how many to merge at once.
- Four warnings: `locale_substituted` (a locale the server does not
  have, written as the nearest one, `en-DK` as `en`), `css_not_written`
  (`device-cmyk()`, drawn as its RGB colour), `target_not_found` (a link
  to a place nothing drawn is at, and a `target-counter()` of it prints
  0) and `content_shrunk` (something wider than the page area, so each
  page is drawn smaller to fit). `platen skill errors` has a row for
  each.
- `platen capabilities css` counts a third list beside `verified` and
  `open`: `no_reference`, drawn as the server decided, with no browser
  to compare. Before, those were counted as verified, and agents in
  trials read that as drawn the way a browser draws them.
- The paid plan takes a body of 32 MB, where it was 8, and a key no
  count holds says so.
- Pages are counted in sheets: a page of US Letter's size or larger is
  one, and a smaller one the share of an A4 sheet it covers, never less
  than a tenth, so fifty labels of 50 by 30 mm are five of the plan's
  pages, where they were fifty. A document may have ten times the plan's
  pages if they are small enough. `platen skill` says so, and the line
  for a key no count holds says "pages, counted in sheets". In trials,
  agents with a run of labels or badges laid them out on A4 to fit the
  count.
- Without an account a body may be 4 MB (it was 1), and a template may
  write 4 MB of HTML (it was 2). In a trial, an agent re-encoded a photo
  at a quality of 0.42 to fit.
- `overloaded` (503) may also mean the server had no room for the body
  among those it was reading; it is waited out as a busy renderer is.
- Every PDF has an outline, the bookmarks a reader shows beside the
  pages, of the document's headings, each under the nearest higher one;
  `bookmark-level`, `bookmark-label` and `bookmark-state` change it.
  `platen skill render` says so, and `platen capabilities --find
  outline` (or `bookmarks`) finds the `bookmark-` properties beside CSS's
  own `outline`. In trials, an agent asked for bookmarks wrote them into
  the PDF by hand.
- An `@page` rule's `bleed` and `marks: crop cross` are drawn: the sheet
  is the page and its bleed, with crop marks and registration crosses
  outside, and the PDF has a TrimBox and a BleedBox for a press.
  `platen skill print` shows the rule. In trials, an agent making a
  flyer for a printer built on a guess and read the PDF's bytes to
  learn whether they were drawn.

## [0.1.4] - 2026-12-10

### Added

- `platen mcp`'s `document_reference` takes `topic`, for a part of the
  reference an agent with the tools and no shell could not reach:
  `template` (the language, and the server's filters and locales),
  `print`, `files`, `directory` (a template directory and
  `platen.json`'s keys), `errors` and `limits` (and each plan's), each
  the guide's part with what the server says of it now, the first under
  a line that says how the guide's command-line words read in the
  tools; `capabilities` or one of its sections, `fonts` among them; or a
  filter's name, for that filter whole. Its list of examples names the
  topics after them. In a trial of the tools alone, an agent spent a
  third of its run learning `platen.json` from refusals.

### Changed

- `files` in the tools says that an entry outside the directory of
  `path` needs its `name`, as a refusal said and the description did
  not.

### Fixed

- `platen mcp`'s `validate_document` says what is left of the day's
  documents, and the key it is a count of, as `platen validate` has
  since 0.1.3: the line was the command's alone, so an agent working
  through the tools learned a key was in use only from its first
  render.

### Security

- Built with Go 1.26.12, which fixes three advisories in its `net/http`
  (GO-2026-7052, GO-2026-7051, GO-2026-7049). Every release until now
  was built with Go 1.26.11.

## [0.1.3] - 2026-12-10

### Added

- `--find-files` on render and validate, for one document: platen asks
  the server what the document loads (a validate, none of the day's
  documents) and sends each file it names that is under the document's
  own directory, saying each on stderr before it goes; a style sheet
  found is asked about again, for its fonts. Nothing above the directory
  is sent, and a file that is a link out of it is refused. Off unless
  given: a file goes only when it is named, and every validate is a
  draw.

### Changed

- A validate that finds the document valid says what is left of the
  day's documents, as a render does after making one, so the count is
  known before anything is spent; validate of several says it once.
  With a key, the line names where the key came from (`19 of the day's
  documents are left, for the key from PLATEN_KEY`), after a render too,
  and a key with no count says so. Under `--json` it was there already,
  as `limits`.
- A warning the server sends more than once, the same at the same place,
  as a field missing inside a loop, is one line on stderr that ends
  `(5 times)`, where it was a line each time and buried the others.
  `--json` keeps each, as the server sent it.
- validate of several has a line of stdout for each input: one that
  could not be sent (a data file that is not JSON, a file that is not
  there) says `not checked (CODE)`, and each after the input the run
  stopped at `not asked`, where before they had no line.
- validate's verdict for a document that is not valid is `not valid
  (CODE)`, and of several `INPUT: not valid (CODE)`: the title it also
  had was said again on stderr with its detail, the line under it.
- A refusal for too many pages says to make the document in parts, each
  a file of its own: a merge is held to the plan's pages as one document
  is, which the hint did not say.
- After a render with a key the server counts no documents for, the line
  says so and that the document's own limits, its pages among them, hold
  all the same; it said the server named no limit, which read as none
  of pages either.

### Changed on the server

- A starter, `letter`: an A4 letter for a window envelope (DIN 5008
  form B), with a letterhead on page 1, and the recipient, date and page
  number on the rest. The examples built into platen, for when the
  server cannot be asked, have it too.

## [0.1.2] - 2026-12-10

### Added

- `platen mcp` serves platen to an AI agent with no shell, as three
  tools over the Model Context Protocol on stdin and stdout:
  `validate_document`, `render_document` and `document_reference`. A
  tool takes the document as the API's request does (`html`, `css`,
  `data`, `files` and the rest), or as `path`, a template directory or a
  file on the machine. `validate_document` with `draft` returns a
  picture of a page, or of every page, for the agent to look at, and
  spends none of the day's documents. `render_document` writes the PDF,
  or one page as a PNG, to the file `output` names. What a tool says to
  do next is in its own arguments, not the command line's options.
  `platen help mcp` has the lines that add it to Claude Code and to a
  client configured in JSON; a key goes in the server's environment as
  `PLATEN_KEY`.
- `platen render` takes several inputs and makes a document each, named
  after its input, into the working directory or `-d DIR`:
  `platen render invoices/*/ -d out`. The run keeps to the pace the
  server's answers give, so no request is refused for coming too fast,
  and before the first document it asks what is left of the day: with
  fewer left than inputs none is made, so the day is not spent on part
  of a set, and `--partial` makes the first ones and names the rest.
  One input's failure does not stop the rest, and the exit is the
  worst of them, so 0 and 4 still mean every document was written.
  `--fail-fast` stops at the first failure, `--changed` passes by an
  input whose document is newer than every file it is made from, and
  `--jobs N` asks for up to four at once. With `--json`, `inputs` has a
  row for each input, and each of `outputs` and `warnings` says which
  input it is of.
- `platen render TEMPLATE --data DIR` draws one template once for each
  `.json` file in DIR, a document each named after its data file:
  `platen render statement/ --data customers/ -d out` writes
  `out/acme.pdf` from `customers/acme.json`. It is a run of several,
  paced and counted as above, and each row, warning and failure names
  its data file. Elsewhere `--data` still takes one file, and says so
  when given a directory.
- `platen validate` takes several inputs, or `--data DIR`, as render
  does, and says each one's verdict on a line of its own after its
  name: the set's dry run, for none of the day's documents, before a
  render spends them. It keeps to the server's pace, the exit is the
  worst, and it takes `--fail-fast` and `--jobs`. With `--json`,
  `inputs` has a row for each, whose `result` is `valid` (with `pages`
  and `sheet`), `failed` or `not_asked`.
- `platen merge INPUT... -o FILE` makes one PDF of several documents,
  in the order given, with the server's `/v1/merge`: `platen merge
  cover/ report/ appendix/ -o book.pdf`. Each INPUT is what render
  takes, and `--data DIR` merges one template over each data file. Each
  document keeps its own sheet and page count. A warning, and a refusal
  of one document, name the input it is of where its place does not
  (`in report/`); in `--json` they carry `input`. Each document is one
  of the day's, and a merge the day has no room for is refused whole,
  nothing spent.
- `--pdfa 2b` on render, merge, validate and pack, and `"pdfa"` in
  `platen.json`, ask for the PDF as PDF/A-2b, for a file to be
  archived; `platen mcp`'s `render_document` and `validate_document`
  take `pdfa`, and `render_document` says `a PDF/A-2b of N pages`. The
  server has written PDF/A-2b since 2026-12-10 (Fly v26).

### Changed

- A run of several (render or validate) waits out a `rate_limited` wait
  the server names past the 10 seconds platen sits through by itself,
  up to 2 minutes, holding every document until then, says so once,
  and goes on, where it stopped. One command still stops and says how
  long; `--no-retry` waits for nothing.
- Of several inputs, a warning whose place is in a file that is not
  its input's own (a template drawn over another input's data, a
  request's `html`) says whose it is: `warning field_missing
  statement/template.html:4:9 in customers/globex.json: ...`.

### Fixed

- A refusal with a wait said it twice: the server's detail ends
  `try again in 7 h 59 min`, and a line under it said `try again in
  28702 s`. The line is now printed only when the detail names no time,
  as `overloaded`'s `try again in a moment` does, and a wait past a
  minute there is spelled as the server spells one, `7 h 59 min`.
  `retry_after` in `--json` is as it was.

### Changed on the server

Since 2026-12-09, whatever version of platen asks:

- A value printed at the start of an `href` or `src` whose scheme is
  not http, https, mailto or tel (or `data:`, for an image) is printed
  as `#`, with a new warning, `url_refused`, at its line and column. The
  `#` brings the warning it always did with it: `link_refused` for a
  link, `resource_not_found` for an image. `platen skill errors` has
  the row.
- Two locales, `th` and `lo`. In `th` a date in the locale's way
  (`date: format: "long"`) has the Buddhist era's year; a strftime
  format is Gregorian in every locale.
- Drawing is counted: without an account an address may keep the
  renderers busy 20 seconds a minute (10 at once), its validations
  among them, and past that a request is refused `rate_limited` with
  the wait. `platen capabilities plans` lists `render_ms_per_minute` and
  `render_ms_burst` for each plan.
- A value from the data printed in CSS outside a string, in a `<style>`
  or a `style` attribute, that holds more than a CSS value is made of
  prints `liquid-refused` and is a warning, `css_refused`, at its line
  and column; under `--strict` it stops the document. platen says, as
  a hint, that CSS meant to come from the data prints as it is with
  `raw`. `platen skill errors` has the row.
- Two filters, `add_days` and `add_months`, for a due date: `{{
  invoice.date | add_days: 30 | date: format: "long" }}`, counted on
  the calendar of the request's time zone, so 30 days after 2026-10-20
  in Europe/Berlin is November 19 across the end of summer time, where
  seconds added to `date: "%s"` gave November 18. A month after 31
  January is the last of February. `platen skill template` says it.

## [0.1.1] - 2026-12-09

### Added

- `platen validate INPUT --draft FILE.png --page all` writes every page,
  up to 20, side by side on one sheet with DRAFT across each: the
  headers, footers and page numbers of a whole document in one look,
  for none of the day's documents. The second line of stdout says which
  pages and how many to a row, and with `--json` the draft's output has
  `shown` and `columns`.

### Changed on the server

Both since 2026-12-09, whatever version of platen asks:

- A PNG is written in the least form that holds its pixels, so the file
  `render --png` writes is smaller, and its `sha256` and size moved
  once; the pixels are the same. A PDF is byte for byte as before, so
  what `platen test` holds still matches.
- A `font-family` list is read only as far as its first family the
  server has, and past that one only for a character it does not draw.
  A name after it is no longer told as a stand-in or as a
  `font_not_found` warning, so some documents have fewer of each.

## [0.1.0] - 2026-12-08

The first release: a command line for pdf.littleguy.dev, which draws
HTML and CSS, or a Liquid template and the data that fills it, as a PDF.

### Added

- `platen render` makes a document from a template directory, an HTML
  file or a whole request: a PDF, or one page as a PNG with `--png`.
- `platen validate` says what a render would be, warnings and all, with
  nothing made and none of the day's documents spent. `--draft FILE.png`
  writes a page as a picture with DRAFT across it.
- `platen examples` lists the server's starters and smaller examples,
  and `-d DIR` writes one as a template directory. A copy of them is
  built in, for when the server cannot be asked.
- `platen test` checks, for CI, that each template directory still makes
  the document its `platen.json` holds; `--update` holds it as drawn now.
- `platen pack` prints the one JSON request an input makes, as render
  would send it, and `platen unpack` writes a request as a directory.
- `platen capabilities` says what the server draws and each plan's
  limits, a section at a time.
- `platen skill` prints the guide for AI agents, or a part of it, and
  `--install DIR` writes it as a skill.
- A template directory is `template.html`, `style.css`, `data.json`,
  `platen.json` (locale, time zone, the document's date, `strict`, which
  `files` travel, and `shared` files from a sibling directory) and every
  other file the document loads.
- `--css-last FILE` lays print rules over a page without editing it.
- Each warning is a line on stderr that says where, as a compiler's
  does. Every command takes `--json`, for one object on stdout, and
  ends with one of eleven exit statuses, each with one meaning.
- After a render, a line says how many of the day's documents are left.
  A key in `PLATEN_KEY` is sent with every request.
