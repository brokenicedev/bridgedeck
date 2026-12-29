#!/bin/sh
# Xcode build phase: builds the Go engine (universal) into the app's Helpers folder and signs it.
set -eu
export PATH="$PATH:/opt/homebrew/bin:/usr/local/bin:/usr/local/go/bin"
command -v go >/dev/null || { echo "error: Go is missing. Install it with: brew install go"; exit 1; }
# Xcode's compiler settings must not reach Go.
unset SDKROOT MACOSX_DEPLOYMENT_TARGET CC CXX LD 2>/dev/null || true
export CGO_ENABLED=0 GOOS=darwin
out="$TARGET_BUILD_DIR/$CONTENTS_FOLDER_PATH/Helpers"
mkdir -p "$out" "$DERIVED_FILE_DIR"
cd "$SRCROOT/gateway"
for arch in arm64 amd64; do
  GOARCH=$arch go build -trimpath -ldflags "-s -w" -o "$DERIVED_FILE_DIR/bridgeclient-$arch" ./cmd/bridgeclient
done
lipo -create "$DERIVED_FILE_DIR/bridgeclient-arm64" "$DERIVED_FILE_DIR/bridgeclient-amd64" -output "$out/bridgeclient"
if [ "${CODE_SIGNING_ALLOWED:-YES}" = YES ]; then
  timestamp=--timestamp=none
  [ "$CONFIGURATION" = Release ] && [ "${EXPANDED_CODE_SIGN_IDENTITY:--}" != "-" ] && timestamp=--timestamp
  codesign --force --options runtime $timestamp --sign "${EXPANDED_CODE_SIGN_IDENTITY:--}" "$out/bridgeclient"
fi
