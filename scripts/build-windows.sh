#!/bin/sh
# Builds bridgedeck.exe, for the Windows PC: build-windows.sh [output file].
# Icons and manifest: gateway/cmd/bridgedeck/winres, rebuilt from gateway/cmd/bridgedeck with
# go run github.com/tc-hib/go-winres@latest make --in winres/winres.json --arch amd64
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
out=${1:-$root/dist/bridgedeck.exe}
mkdir -p "$(dirname "$out")"
cd "$root/gateway"
version="-X bridgedeck/gateway/internal/version.exe=$("$root/scripts/exe-version.sh")"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui $version" -o "$out" ./cmd/bridgedeck
