#!/bin/sh
# Xcode build phase: builds the Go engine and the system helper (universal) into the app's Helpers folder and signs them.
# bridgedeck.exe, for the Windows PC, goes into Resources.
set -eu
export PATH="$PATH:/opt/homebrew/bin:/usr/local/bin:/usr/local/go/bin"
command -v go >/dev/null || { echo "error: Go is missing. Install it with: brew install go"; exit 1; }
# Xcode's compiler settings must not reach Go.
sdk=$(xcrun --sdk macosx --show-sdk-path)
unset SDKROOT MACOSX_DEPLOYMENT_TARGET CC CXX LD 2>/dev/null || true
export CGO_ENABLED=0 GOOS=darwin
out="$TARGET_BUILD_DIR/$CONTENTS_FOLDER_PATH/Helpers"
mkdir -p "$out" "$DERIVED_FILE_DIR"
cd "$SRCROOT/gateway"
version="-X bridgedeck/gateway/internal/version.exe=$("$SRCROOT/scripts/exe-version.sh")"
resources="$TARGET_BUILD_DIR/$UNLOCALIZED_RESOURCES_FOLDER_PATH"
mkdir -p "$resources"
# Icons and manifest: cmd/bridgedeck/winres, rebuilt with
# go run github.com/tc-hib/go-winres@latest make --in winres/winres.json --arch amd64
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui $version" -o "$resources/bridgedeck.exe" ./cmd/bridgedeck
for arch in arm64 amd64; do
  GOARCH=$arch go build -trimpath -ldflags "-s -w $version" -o "$DERIVED_FILE_DIR/bridgeclient-$arch" ./cmd/bridgeclient
done
lipo -create "$DERIVED_FILE_DIR/bridgeclient-arm64" "$DERIVED_FILE_DIR/bridgeclient-amd64" -output "$out/bridgeclient"
cd "$SRCROOT"
for arch in arm64 x86_64; do
  xcrun swiftc -O -sdk "$sdk" -target $arch-apple-macos14.0 -module-name bridgedeck_helper \
    -o "$DERIVED_FILE_DIR/bridgedeck-helper-$arch" Helper/main.swift BridgeDeck/App/HelperProtocol.swift
done
lipo -create "$DERIVED_FILE_DIR/bridgedeck-helper-arm64" "$DERIVED_FILE_DIR/bridgedeck-helper-x86_64" -output "$out/bridgedeck-helper"
daemons="$TARGET_BUILD_DIR/$CONTENTS_FOLDER_PATH/Library/LaunchDaemons"
mkdir -p "$daemons"
cp Helper/it.brokenice.bridgedeck.helper.plist "$daemons/"
if [ "${CODE_SIGNING_ALLOWED:-YES}" = YES ]; then
  timestamp=--timestamp=none
  [ "$CONFIGURATION" = Release ] && [ "${EXPANDED_CODE_SIGN_IDENTITY:--}" != "-" ] && timestamp=--timestamp
  for name in bridgeclient bridgedeck-helper; do
    codesign --force --options runtime $timestamp --identifier $name --sign "${EXPANDED_CODE_SIGN_IDENTITY:--}" "$out/$name"
  done
fi
