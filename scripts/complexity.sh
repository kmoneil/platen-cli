#!/bin/sh
# complexity.sh: the gate on how hard a function is to follow. No function
# outside the tests may be over cognitive complexity 25 (gocognit), but
# those scripts/complexity.baseline names, each with why. A function new
# over 25 is split, not added there; one there that comes under 25 is taken
# out, so the list only shrinks. make complexity runs it, and make ci.
set -eu

limit=25
baseline=scripts/complexity.baseline
cd "$(dirname "$0")/.."

# gocognit exits 1 when it lists anything, which is the case here to read,
# not to stop on; what it lists is the check.
over=$(gocognit -test=false -over "$limit" -f '{{.Pos.Filename}} {{.FuncName}} {{.Complexity}}' . || true)

printf '%s\n' "$over" | awk -v baseline="$baseline" -v limit="$limit" '
	BEGIN {
		while ((getline line < baseline) > 0) {
			sub(/#.*/, "", line)
			if (split(line, f) >= 2)
				known[f[1] " " f[2]] = 1
		}
	}
	NF == 3 {
		key = $1 " " $2
		if (key in known) {
			seen[key] = 1
			next
		}
		printf "%s: %s is cognitive complexity %d, over %d: split it into named steps\n", $1, $2, $3, limit
		bad = 1
	}
	END {
		for (key in known)
			if (!(key in seen)) {
				printf "%s is %d or under now: take it out of %s\n", key, limit, baseline
				bad = 1
			}
		exit bad
	}'
