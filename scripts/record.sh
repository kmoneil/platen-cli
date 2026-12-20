#!/bin/sh
# Records the live API's answers into internal/api/testdata, which is what
# the fake server in the tests answers with.
#
#   scripts/record.sh [BASE_URL]
#
# BASE_URL defaults to PLATEN_URL, then to https://pdf.littleguy.dev.
#
# Each answer is kept as its status, the headers the client reads, a blank
# line and the body:
#
#   HTTP 422
#   content-type: application/problem+json
#   ratelimit: "minute";a=4;w=6, "day";a=12;w=28702
#
#   {"type":"https://pdf.littleguy.dev/docs/errors#invalid_request",...}
#
# What depends on when the recording ran is replaced by a fixed value, so
# that recording again shows a difference only where the API's answer
# changed: the request id in a body and in the X-Request-Id header, how
# long the draw took, what is left
# of the limits, and a wait (the Retry-After header, and the "try again in
# N s" of the detail), which becomes 2 s.
#
# What it costs, without an account: five documents of the day's twenty
# (a PDF, a PDF with warnings, a PNG, and a merge of two). The rest are
# validations and refusals, which count toward the minute only. The requests are paced
# under the minute's ten, and the last case then spends the minute on
# purpose, with validations, to record the 429.
#
# PLATEN_RECORD_ONLY="validate_clean validate_warnings" records only the
# ones it names: those made again where the server added a field, with
# none of the day's documents spent when it names no render.
#
# A server that counts nothing, as a dev build does, cannot answer
# unauthorized or rate_limited as pdf.littleguy.dev does; those two are not
# recorded from it, and it says so.
#
# The files named *.byhand.http are not written here: nothing safe makes
# the server answer with them (a spent day, a proxy's error page), so they
# are written by hand, and say so on their first line.
set -eu

base=${1:-${PLATEN_URL:-https://pdf.littleguy.dev}}
# PLATEN_RECORD_OUT writes them elsewhere: a fresh set to compare with these.
out=${PLATEN_RECORD_OUT:-$(dirname "$0")/../internal/api/testdata}
# auth is the Authorization header a request goes with, none but for the
# one case that records a refused key. No real key is ever used here: a
# holder's answers have no RateLimit fields, and would not be a caller's.
auth=
# counted is whether the server counts a request with no key, as
# pdf.littleguy.dev does: yes or no once an answer has said, empty before.
# A dev build counts nothing and reads no keys (platen's README, "Operator
# keys"): it answers a refused key's request as anyone's and never says to
# wait, so unauthorized and rate_limited cannot be recorded from it.
counted=
skipped=
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
mkdir -p "$out"

# keep NAME STATUS: writes the answer in $tmp/head and $tmp/answer to
# $out/NAME.http.
keep() {
    left='"minute";a=4;w=6, "day";a=12;w=28702'
    if [ "$2" = 429 ]; then
        left='"minute";a=0;w=2, "day";a=12;w=28702'
    fi
    {
        printf 'HTTP %s\n' "$2"
        tr -d '\r' < "$tmp/head" | grep -i -E '^(content-type|retry-after|cache-control|ratelimit|ratelimit-policy|x-request-id):' |
            awk -F': ' '{ printf "%s: %s\n", tolower($1), substr($0, length($1) + 3) }' |
            sed -E -e 's/^retry-after: [0-9]+$/retry-after: 2/' -e "s/^ratelimit: .*\$/ratelimit: $left/" \
                -e 's/^x-request-id: .*$/x-request-id: recorded0request/' | sort || true
        printf '\n'
        sed -E -e 's/"request_id":"[^"]*"/"request_id":"recorded0request"/' \
            -e 's/"render_ms":[0-9]+/"render_ms":12/' \
            -e 's/try again in [0-9]+ s/try again in 2 s/' "$tmp/answer"
    } > "$out/$1.http"
    printf '%s %s\n' "$2" "$1"
}

# post NAME PATH: sends $tmp/body and writes $out/NAME.http. A 429 for any
# case but rate_limited means the minute was spent before the case came
# (make examples just before, or another run), so it waits as the answer
# says and sends it again: a refusal is never kept as a case's answer.
post() {
    tries=0
    while :; do
        status=$(curl -sS -m 60 -o "$tmp/answer" -D "$tmp/head" -w '%{http_code}' \
            -X POST "$base$2" -H 'Content-Type: application/json' -H 'Accept: application/json' \
            -H 'User-Agent: platen-cli/record' ${auth:+-H} ${auth:+"$auth"} --data-binary "@$tmp/body")
        if [ "$status" != 429 ] || [ "$1" = rate_limited ] || [ "$tries" -ge 3 ]; then
            break
        fi
        tries=$((tries + 1))
        wait=$(tr -d '\r' < "$tmp/head" | awk -F': ' 'tolower($1) == "retry-after" { print $2 }')
        printf 'the minute is spent; waiting %s s to send %s again\n' "${wait:-10}" "$1" >&2
        sleep $((${wait:-10} + 1))
    done
    if [ -z "$auth" ] && [ "$status" -lt 300 ]; then
        if grep -qi '^ratelimit:' "$tmp/head"; then counted=yes; else counted=no; fi
    fi
    keep "$1" "$status"
}

# counts: whether the server counts a request with no key. When no answer
# has said yet (PLATEN_RECORD_ONLY named none), it asks with a validation,
# which is kept nowhere and spends none of the day.
counts() {
    if [ -z "$counted" ]; then
        curl -sS -m 60 -o /dev/null -D "$tmp/head" -X POST "$base/v1/validate" \
            -H 'Content-Type: application/json' -H 'User-Agent: platen-cli/record' --data-binary "$hello"
        if grep -qi '^ratelimit:' "$tmp/head"; then counted=yes; else counted=no; fi
        sleep 6.5
    fi
    [ "$counted" = yes ]
}

# get NAME PATH: asks with a GET and writes $out/NAME.http.
get() {
    wanted "$1" || return 0
    status=$(curl -sS -m 60 -o "$tmp/answer" -D "$tmp/head" -w '%{http_code}' \
        "$base$2" -H 'Accept: application/json' -H 'User-Agent: platen-cli/record')
    keep "$1" "$status"
}

# wanted NAME: whether NAME is one to record.
wanted() {
    [ -z "${PLATEN_RECORD_ONLY:-}" ] && return 0
    case " $PLATEN_RECORD_ONLY " in *" $1 "*) return 0 ;; esac
    return 1
}

# record NAME PATH BODY, then a pause that keeps the run under 10 a minute.
record() {
    wanted "$1" || return 0
    printf '%s' "$3" > "$tmp/body"
    post "$1" "$2"
    sleep 6.5
}

# The date is set, so the same request gives the same bytes every time and
# a recording made again is the same file.
at='"document":{"created_at":"2026-12-03T09:00:00Z"}'
hello="{\"html\":\"<h1>Invoice 0042</h1>\",$at}"
# A field the data does not have, and an image the request does not carry:
# one warning with a place in the HTML, and one from the draw with none.
flawed_html='"html":"<h1>Invoice {{ invoice.numbr }}</h1>\n<p>Thank you.</p>\n<img src=\"logo.png\">","data":{"invoice":{"number":42}}'
flawed="{$flawed_html,$at}"

# The five documents: three renders, and a merge of two.
record render_clean    /v1/render "$hello"
record render_warnings /v1/render "$flawed"
record render_png      /v1/render "{\"html\":\"<h1>Invoice 0042</h1>\",\"format\":\"png\",\"scale\":0.25,$at}"
# One PDF of two documents; the second's two warnings each say
# `document`: 1.
record merge_warnings  /v1/merge "{\"documents\":[$hello,$flawed]}"

# Verdicts: nothing made, nothing of the day spent.
record validate_clean    /v1/validate "$hello"
record validate_warnings /v1/validate "$flawed"
# A tag never closed, on the template's second line.
record validate_invalid  /v1/validate '{"html":"<h1>Invoice</h1>\n<p>{% if invoice.paid %}Paid</p>","data":{}}'
# Filters called with the wrong count of arguments, and one there is not:
# the hint under the error reads these words (filterHint), so make live
# holds the detail whole, where it compares only the shape of the rest.
record validate_filter_refused /v1/validate '{"html":"{{ 1 | round: 1, 2 }}{{ 1 | upcase: 1 }}{{ 1 | replace }}{{ 1 | plus }}{{ 1 | date: fmt: 1 }}{{ 1 | mony }}","data":{}}'
# Under strict a warning is a verdict of not valid, and still a 200.
record validate_strict   /v1/validate "{$flawed_html,\"strict\":true,$at}"
# A draft: the page as a picture with DRAFT over it, small, for none of
# the day.
record validate_draft    /v1/validate "{\"html\":\"<h1>Invoice 0042</h1>\",\"draft\":true,\"scale\":0.25,$at}"
# A draft of part of the page, drawn larger (platen t264): 40 by 10 mm
# from the page margin's corner (some 12 mm in), over 7 pt type and a
# 0.25 pt rule, at the scale the server chooses, up to 4.
record validate_draft_clip /v1/validate "{\"html\":\"<p style=\\\"font-size:7pt;border-bottom:0.25pt solid\\\">Net 30 days. IBAN DE89 3704 0044 0532 0130 00</p>\",\"draft\":true,\"clip\":{\"x\":10,\"y\":10,\"width\":40,\"height\":10},$at}"
# A clip that misses the page: no draft, and the document valid.
record validate_draft_clip_off /v1/validate "{\"html\":\"<p>x</p>\",\"draft\":true,\"clip\":{\"x\":300,\"y\":10,\"width\":20,\"height\":20},$at}"
# A draft of every page on one sheet: three pages, two to a row.
record validate_draft_all /v1/validate "{\"html\":\"<style>p{break-after:page}</style><p>1</p><p>2</p><p>3</p>\",\"draft\":\"all\",\"scale\":0.25,$at}"
# Seven pages, two more than an address without an account is drawn.
record validate_too_many_pages /v1/validate '{"html":"<style>p{break-after:page}</style><p>1</p><p>2</p><p>3</p><p>4</p><p>5</p><p>6</p><p>7</p>"}'
# The same with a draft, which it has all the same, of the first page
# past the plan's: the one that did not fit (platen t177).
record validate_too_many_pages_draft /v1/validate "{\"html\":\"<style>p{break-after:page}</style><p>1</p><p>2</p><p>3</p><p>4</p><p>5</p><p>6</p><p>7</p>\",\"draft\":true,\"page\":6,\"scale\":0.25,$at}"
# A value from the data printed in CSS that is more than a CSS value:
# css_refused at its place, and the font_not_found the printed
# liquid-refused brings with it.
record validate_css_refused /v1/validate '{"html":"<style>p { color: {{ c }} }</style>\n<p style=\"font-family: {{ font }}\">x</p>","data":{"c":"red } body { display: none","font":"\"Inter\", sans-serif"}}'
# An expression as `platen eval` sends it: in a <pre>, with data, and
# "text": true for each page's text as drawn; money in de-CH has a
# no-break space, and a field the data lacks a warning at its place.
record validate_text /v1/validate '{"html":"<pre>\n{{ 1234.5 | money: \"EUR\" }}\n{{ x.y }}</pre>","data":{},"locale":"de-CH","text":true}'
# What the PDF holds (report), as inspect prints it: a title and a
# language, PDF/A and PDF/UA, a form field, a QR code and what it holds,
# and each page's text.
record validate_report /v1/validate "{\"html\":\"<!doctype html><html lang=\\\"en\\\"><title>Ticket T-1</title><h1>Ticket T-1</h1>{{ \\\"https://example.com/t/T-1\\\" | qr: size: 20 }}<p><label>Seat <input name=\\\"seat\\\" value=\\\"D14\\\"></label></p>\",\"data\":{},\"pdfa\":\"2b\",\"pdfua\":\"1\",\"forms\":true,\"text\":true,$at}"
# A PDF a password opens (platen t229): the report's encryption, and its
# size and sha256 the encrypted file's.
record validate_password /v1/validate "{\"html\":\"<!doctype html><html lang=\\\"en\\\"><title>Payslip</title><p>Net pay 4,210.00</p>\",\"password\":\"open sesame\",$at}"
# One page, and the ninth asked for.
record validate_no_page  /v1/validate '{"html":"<p>x</p>","format":"png","page":9}'

# Refusals.
record strict_failed   /v1/render "{$flawed_html,\"strict\":true,$at}"
record template_invalid /v1/render '{"html":"<h1>Invoice</h1>\n<p>{% if invoice.paid %}Paid</p>","data":{}}'
record invalid_request /v1/render '{"html":"<p>x</p>","tempalte_id":"t_1"}'
record invalid_json    /v1/render '{"html":"<p>x</p>",}'
# A merge refused, none of the day spent: the second document's template
# never closed (`document`: 1, its line and column), its format a PNG,
# which a merge does not take (the detail opens `documents[1]:`), and its
# warning under strict.
record merge_template_invalid /v1/merge '{"documents":[{"html":"<p>a</p>"},{"html":"<h1>Invoice</h1>\n<p>{% if invoice.paid %}Paid</p>","data":{}}]}'
record merge_invalid   /v1/merge '{"documents":[{"html":"<p>a</p>"},{"html":"<p>b</p>","format":"png"}]}'
record merge_strict_failed /v1/merge "{\"documents\":[$hello,{$flawed_html,\"strict\":true,$at}]}"
# A body past the 4 MB an address without an account may send (the
# capabilities' anonymous body_bytes, 4194304 since platen t115). Its
# length says so, and it is refused before it is read: nothing is drawn.
if wanted body_too_large; then
    { printf '{"html":"'; head -c 4300000 /dev/zero | tr '\0' x; printf '"}'; } > "$tmp/body"
    post body_too_large /v1/validate
    sleep 6.5
fi
# A key no holder has: forty zeros. A validation, so nothing of the day
# is spent on it, and a key is refused before the document is read.
if wanted unauthorized; then
    if counts; then
        auth='Authorization: Bearer 0000000000000000000000000000000000000000'
        record unauthorized /v1/validate "$hello"
        auth=
    else
        skipped="$skipped unauthorized"
    fi
fi

# What the server draws and each plan's limits, and a path that is not
# there; neither counts toward a limit.
get capabilities /v1/capabilities
get not_found    /v1/nothing-here

if wanted rate_limited && ! counts; then
    skipped="$skipped rate_limited"
fi
if [ -n "$skipped" ]; then
    printf 'not recorded:%s: %s counts nothing, as a dev build does, so it refuses no key and never says to wait\n' \
        "$skipped" "$base" >&2
fi

# The minute, spent with validations until the server says to wait.
{ wanted rate_limited && [ "$counted" = yes ]; } || exit 0
printf '%s' "$hello" > "$tmp/body"
i=0
while [ "$i" -lt 30 ]; do
    i=$((i + 1))
    post rate_limited /v1/validate > /dev/null
    if head -1 "$out/rate_limited.http" | grep -q '^HTTP 429$'; then
        printf '429 rate_limited (after %d validations)\n' "$i"
        exit 0
    fi
done
echo "no 429 after 30 validations; rate_limited.http holds the last answer and is not a 429" >&2
exit 1
