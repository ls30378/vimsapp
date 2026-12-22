#!/bin/sh
# Enforce Conventional Commits on the first line: type(scope)!: description, scope required, max 72 chars.
set -eu

msg_file="$1"
first_line="$(sed -n '1p' "$msg_file")"

case "$first_line" in
  Merge\ *|Revert\ *|fixup!\ *|squash!\ *) exit 0 ;;
esac

types='feat|fix|chore|docs|style|refactor|perf|test|build|ci|revert'
pattern="^($types)\([a-z0-9-]+\)!?: [^ ].*"

if ! printf '%s\n' "$first_line" | grep -Eq "$pattern"; then
  echo "commit-msg: use Conventional Commits, e.g. 'feat(ui): add a scrollbar'" >&2
  echo "  types: $types; scope required, lowercase kebab-case" >&2
  echo "  got:   $first_line" >&2
  exit 1
fi

if [ "${#first_line}" -gt 72 ]; then
  echo "commit-msg: first line is ${#first_line} characters, max 72" >&2
  exit 1
fi
