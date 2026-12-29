#!/bin/sh
# Builds everything into dist/: Mac app, Windows program, relay.
set -eu
cd "$(dirname "$0")"
root=$PWD
mkdir -p dist build
(
  cd gateway
  export CGO_ENABLED=0
  GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o "$root/dist/relay-linux-amd64" ./cmd/relay
)
scripts/build-windows.sh
xcodebuild -quiet -project BridgeDeck.xcodeproj -scheme BridgeDeck -configuration Release \
  -destination "generic/platform=macOS" -derivedDataPath build CODE_SIGN_INJECT_BASE_ENTITLEMENTS=NO build
rm -rf dist/BridgeDeck.app
# Moved, not copied: Spotlight would show two apps.
mv build/Build/Products/Release/BridgeDeck.app dist/BridgeDeck.app
# The same file that is inside the app.
cp dist/BridgeDeck.app/Contents/Helpers/bridgeclient dist/bridgeclient
ls -lh dist
