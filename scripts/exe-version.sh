#!/bin/sh
# Prints when the sources of bridgedeck.exe last changed (seconds since 1970).
set -eu
cd "$(dirname "$0")/../gateway"
dirs=$(CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go list -deps -f '{{if not .Standard}}{{.Dir}}{{end}}' ./cmd/bridgedeck | grep "^$(pwd -P)/")
{ echo "$PWD/go.mod"; echo "$dirs" | while read -r d; do find "$d" -maxdepth 1 -type f ! -name "*_test.go" ! -name "*_darwin.go" ! -name '.*'; done; } |
  while read -r f; do stat -f %m "$f"; done | sort -n | tail -1
