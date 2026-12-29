#!/bin/sh
# Builds everything into dist/: Mac app, Windows gateway, relays.
set -eu
cd "$(dirname "$0")"
root=$PWD
mkdir -p dist build
(
  cd gateway
  export CGO_ENABLED=0
  # Icons and manifest: cmd/bridgedeck/winres, rebuilt with
  # go run github.com/tc-hib/go-winres@latest make --in winres/winres.json --arch amd64
  GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o "$root/dist/bridgedeck.exe" ./cmd/bridgedeck
  GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o "$root/dist/relay-linux-amd64" ./cmd/relay
  GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o "$root/dist/bridgeclient" ./cmd/bridgeclient
)
xcodebuild -quiet -project BridgeDeck.xcodeproj -scheme BridgeDeck -configuration Release \
  -destination "generic/platform=macOS" -derivedDataPath build CODE_SIGN_INJECT_BASE_ENTITLEMENTS=NO build
rm -rf dist/BridgeDeck.app
# Moved, not copied: Spotlight would show two apps.
mv build/Build/Products/Release/BridgeDeck.app dist/BridgeDeck.app
ls -lh dist
