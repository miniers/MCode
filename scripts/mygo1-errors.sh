#!/usr/bin/env bash
# Collect Go build and test compilation errors across the repo during mygo 1.0 migration.
# Note: when a dependency package fails to compile, downstream packages (e.g. internal/app, cmd/mcode) are not type-checked.

set -uo pipefail

orig_pwd="$(pwd)"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

tmp="$(mktemp -d)"
cleanup() {
  rm -rf "$tmp"
}
trap cleanup EXIT

raw="$tmp/errors.txt"
: > "$raw"

go build -gcflags=-e ./... >> "$raw" 2>&1 || true

# Compile test binaries per package so same-named packages do not collide and *_test.go of failing packages are checked.
pkgs="$(go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./... 2>>"$raw" || true)"
i=0
for pkg in $pkgs; do
  i=$((i + 1))
  (go test -c -gcflags=-e -o "$tmp/$i.test" "$pkg" > "$tmp/$i.out" 2>&1 || true) &
  if [ $((i % 8)) -eq 0 ]; then
    wait
  fi
done
wait

for out in "$tmp"/*.out; do
  [ -f "$out" ] && cat "$out" >> "$raw"
done

counts="$tmp/counts.txt"
awk -v root="$root" '
BEGIN {
  gsub(/\\/, "/", root)
  sub(/\/$/, "", root)
}
{
  line = $0
  sub(/\r$/, "", line)
  idx = index(line, ": ")
  if (idx == 0) next
  loc = substr(line, 1, idx - 1)
  msg = substr(line, idx + 2)
  if (loc ~ /^[[:space:]]/) next
  if (loc !~ /\.go:[0-9]+(:[0-9]+)?$/) next

  if (match(loc, /:[0-9]+:[0-9]+$/)) {
    file = substr(loc, 1, RSTART - 1)
    pos = substr(loc, RSTART + 1)
  } else if (match(loc, /:[0-9]+$/)) {
    file = substr(loc, 1, RSTART - 1)
    pos = substr(loc, RSTART + 1)
  } else {
    next
  }

  gsub(/\\/, "/", file)
  if (index(file, root "/") == 1) {
    file = substr(file, length(root) + 2)
  }
  sub(/^\.\//, "", file)

  key = file ":" pos ":" msg
  if (seen[key]++) next
  count[file]++
}
END {
  for (f in count) {
    printf "%d %s\n", count[f], f
  }
}
' "$raw" | sort -k1,1nr -k2,2 > "$counts"

if [ "$#" -eq 0 ]; then
  if [ -s "$counts" ]; then
    cat "$counts"
  fi
  awk '{total += $1; files++} END {printf "total: %d errors across %d files\n", total+0, files+0}' "$counts"
  exit 0
fi

normalize_arg() {
  local p="$1"
  p="${p//\\//}"
  if [[ "$p" != /* && "$orig_pwd" != "$root" && -e "$orig_pwd/$p" ]]; then
    p="$orig_pwd/$p"
  fi
  if [[ "$p" == "$root/"* ]]; then
    p="${p#"$root/"}"
  fi
  p="${p#./}"
  printf '%s' "$p"
}

exit_code=0
for arg in "$@"; do
  norm="$(normalize_arg "$arg")"
  n="$(awk -v target="$norm" '$2 == target {c = $1} END {print c+0}' "$counts")"
  printf "%d %s\n" "$n" "$norm"
  if [ "$n" -gt 0 ]; then
    exit_code=1
  fi
done
exit "$exit_code"
