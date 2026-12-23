#!/bin/sh
# No two tracked files whose names differ only in case. macOS and Windows disks
# ignore case: such a pair cannot both be checked out there, and two modules
# like Budget.tsx and budget.ts are one and the same to an import ('./budget'
# finds either), so tsc and the UI build fail on those machines while Linux
# sees nothing wrong.
#   scripts/check-names.sh        exit 1 and the pairs when there are any
set -eu
cd "$(dirname "$0")/.."
bad="$(git ls-files | awk '
  {
    k = tolower($0)
    if (k in path) print "  " path[k] "  <->  " $0; else path[k] = $0
    # a module is imported without its extension
    s = $0
    if (sub(/\.(d\.ts|tsx|ts|jsx|js|mjs|cjs)$/, "", s)) {
      m = tolower(s)
      if (m in stem) { if (stem[m] != s) print "  " file[m] "  <->  " $0 }
      else { stem[m] = s; file[m] = $0 }
    }
  }')"
if [ -n "$bad" ]; then
  echo "names that differ only in case (rename one of each pair):"
  echo "$bad"
  exit 1
fi
echo "none"
