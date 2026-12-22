#!/bin/sh
# Write the licences of everything that is built into vimsapp to the file $1: they ask to be
# shipped with the program, and some ask to say where the source is.
set -eu

out="$1"
mkdir -p "$(dirname "$out")"
self="$(go list -m)"
list="$(mktemp)"
trap 'rm -f "$list"' EXIT

for os in linux darwin; do
  CGO_ENABLED=0 GOOS=$os go list -deps -f '{{with .Module}}{{.Path}} {{.Version}} {{.Dir}}{{end}}' ./cmd/vimsapp >>"$list"
done

{
  echo "vimsapp contains the work of others, under the licences below."
  echo "The source of vimsapp itself: https://$self"
  printf '\n==== Go %s\n\n' "$(go env GOVERSION)"
  cat "$(go env GOROOT)/LICENSE"
  sort -u "$list" | while read -r path version dir; do
    [ -n "$path" ] && [ "$path" != "$self" ] || continue
    # the module proxy writes a capital letter as ! and the small one
    source="https://proxy.golang.org/$(printf '%s/@v/%s' "$path" "$version" | sed 's/[A-Z]/!&/g' | tr '[:upper:]' '[:lower:]').zip"
    found=
    for f in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING* "$dir"/NOTICE*; do
      [ -f "$f" ] || continue
      found=1
      printf '\n==== %s %s: %s\nSource: %s\n\n' "$path" "$version" "$(basename "$f")" "$source"
      cat "$f"
    done
    if [ -z "$found" ]; then
      echo "licenses: $path has no licence file" >&2
      exit 1
    fi
  done
} >"$out"
