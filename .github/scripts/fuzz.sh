#!/usr/bin/env bash
# Run one Go fuzz target for a fixed time.
#
# Go's fuzzer sometimes reports its own -fuzztime limit as a failure
# ("context deadline exceeded") when a worker is still busy at the
# moment time runs out. No crashing input is found or saved in that
# case, so treat it as a pass with a warning. A real crash still
# fails: Go writes the input under testdata/fuzz/ and prints a panic.
#
# Usage: fuzz.sh <FuzzTarget> <package dir> [fuzztime]
set -uo pipefail

target="$1"
pkg="$2"
fuzztime="${3:-60s}"
log="$(mktemp)"

go test -run='^$' -fuzz="^${target}\$" -fuzztime="${fuzztime}" "./${pkg}/" 2>&1 | tee "${log}"
status=${PIPESTATUS[0]}

if [ "${status}" -ne 0 ] \
  && grep -q 'context deadline exceeded' "${log}" \
  && ! grep -qE 'Failing input written|panic:' "${log}" \
  && [ -z "$(git status --porcelain --untracked-files=all -- "${pkg}/testdata/fuzz" 2>/dev/null)" ]; then
  echo "::warning::${target} stopped at Go's fuzz time limit without finding a crash; treating as a pass."
  exit 0
fi

exit "${status}"
