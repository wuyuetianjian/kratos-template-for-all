#!/usr/bin/env bash
set -euo pipefail

if [[ $# -gt 1 || ( $# -eq 1 && ${1:-} != --list ) ]]; then
  printf 'Usage: %s [--list]\n' "$0" >&2
  exit 2
fi

command -v lsof >/dev/null || { printf 'lsof is required.\n' >&2; exit 1; }
repo=$(cd -- "$(dirname -- "$0")/.." && pwd -P)

is_backend() {
  local line cwd= executable=
  while IFS= read -r line; do
    case "$line" in
      "n$repo/bin/temperate"|"n$repo/temperate"|"n$repo/cmd/temperate/temperate"|"n$repo/cmd/temperate/__debug_bin"*) return 0 ;;
      "n$repo"|"n$repo/cmd/temperate") cwd=matched ;;
      n*/go-build*/exe/temperate) executable=matched ;;
    esac
  done < <(lsof -nP -a -p "$1" -d cwd,txt -Fn 2>/dev/null)
  [[ -n $cwd && -n $executable ]]
}

found=false
failed=false
while IFS= read -r pid; do
  if ! is_backend "$pid"; then
    continue
  fi
  found=true
  if [[ ${1:-} == --list ]]; then
    printf '%s\n' "$pid"
  elif kill -KILL "$pid"; then
    printf 'Sent SIGKILL to Temperate PID %s.\n' "$pid"
  else
    failed=true
  fi
done < <(lsof -nP -a -u "$(id -un)" -iTCP -sTCP:LISTEN -t)

if [[ $found == false ]]; then
  printf 'No local Temperate backend is listening.\n' >&2
fi
[[ $failed == false ]]
