#!/bin/sh
# Writes the shell completions the Linux packages install: completions.sh <dir>
set -eu
out=$1
mkdir -p "$out"
HB_HOME=$(mktemp -d)
export HB_HOME
trap 'rm -rf "$HB_HOME"' EXIT
for shell in bash zsh fish; do
  go run ./cmd/hb completion "$shell" > "$out/hb.$shell"
  [ -s "$out/hb.$shell" ]
done
