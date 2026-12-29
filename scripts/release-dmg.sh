#!/usr/bin/env bash
# Makes a release: the Mac app signed with Developer ID and notarized, in a DMG, and
# bridgedeck.exe for Windows. The app reads its updates from appcast.xml, attached to
# the latest GitHub Release.
#
#   scripts/release-dmg.sh --notes "What changed"             everything in dist/, nothing published
#   scripts/release-dmg.sh --publish                          publishes on GitHub what is in dist/
#   scripts/release-dmg.sh --app APP --notes "What changed"   an app already notarized and exported by Xcode
#
# Before a new version raise MARKETING_VERSION and CURRENT_PROJECT_VERSION in the project.
# --publish needs the commit on GitHub; commit appcast.xml afterwards.
#
# Needs: Go; brew install create-dmg; gh logged in; Xcode signed in to the team, with access
# to Developer ID (Xcode also sends the app to Apple's notary service, with that account);
# Sparkle's private key: Keychain account "bridgedeck", or secrets/sparkle/ed25519-priv.key.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REPO=brokenicedev/bridgedeck
NAME=BridgeDeck
WORK="$ROOT/build/release"
DIST="$ROOT/dist/release"
APPCAST="$ROOT/appcast.xml"
NOTES="" SOURCE="" PUBLISH=0
die() { echo "$*" >&2; exit 1; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --notes) shift; NOTES="${1:?--notes needs a text}" ;;
    --app) shift; SOURCE="${1:?--app needs a path}" ;;
    --publish) PUBLISH=1 ;;
    *) sed -n '2,17p' "$0"; exit 1 ;;
  esac
  shift
done

settings="$(xcodebuild -showBuildSettings -project "$ROOT/$NAME.xcodeproj" -scheme $NAME -configuration Release 2>/dev/null)"
setting() { awk -F' = ' -v key=" $1" '$1 ~ key"$" { print $2; exit }' <<<"$settings"; }
VERSION="$(setting MARKETING_VERSION)" BUILD="$(setting CURRENT_PROJECT_VERSION)" TEAM="$(setting DEVELOPMENT_TEAM)"
[[ -n "$VERSION" && -n "$BUILD" && -n "$TEAM" ]] || die "Could not read the version from the project."
TAG="v$VERSION"
DMG="$DIST/$NAME-$VERSION.dmg"
EXE="$DIST/bridgedeck.exe"

if [[ $PUBLISH -eq 1 ]]; then
  [[ -f "$DMG" && -f "$EXE" ]] || die "Make the release first: scripts/release-dmg.sh --notes \"…\""
  grep -q "<title>$VERSION</title>" "$APPCAST" || die "appcast.xml does not have $VERSION."
  head="$(git -C "$ROOT" rev-parse HEAD)"
  gh api "repos/$REPO/compare/main...$head" -q .status 2>/dev/null | grep -qE '^(identical|behind)$' || die "Push this commit first: the tag is created on it."
  gh release view "$TAG" --repo $REPO >/dev/null 2>&1 && die "$TAG is already published: raise the version."
  notes="$(cat "$WORK/notes.txt")"
  gh release create "$TAG" "$DMG" "$EXE" "$APPCAST" --repo $REPO --target "$head" --title "$NAME $VERSION" --notes "$notes" --latest
  exit
fi

[[ -n "$NOTES" ]] || die "Say what changed: --notes \"…\""
command -v create-dmg >/dev/null || die "create-dmg is missing: brew install create-dmg"
rm -rf "$WORK"
mkdir -p "$WORK/stage" "$DIST"

if [[ -z "$SOURCE" ]]; then
  echo "→ Building $VERSION ($BUILD)"
  xcodebuild archive -quiet -project "$ROOT/$NAME.xcodeproj" -scheme $NAME -configuration Release \
    -destination "generic/platform=macOS" -derivedDataPath "$ROOT/build" -archivePath "$WORK/$NAME.xcarchive"
  plutil -create xml1 "$WORK/export.plist"
  plutil -insert method -string developer-id "$WORK/export.plist"
  plutil -insert teamID -string "$TEAM" "$WORK/export.plist"
  plutil -insert signingStyle -string automatic "$WORK/export.plist"
  plutil -insert destination -string upload "$WORK/export.plist"
  echo "→ Signing with Developer ID and sending to Apple's notary service"
  xcodebuild -exportArchive -archivePath "$WORK/$NAME.xcarchive" -exportPath "$WORK/upload" \
    -exportOptionsPlist "$WORK/export.plist" -allowProvisioningUpdates
  echo "→ Waiting for Apple"
  for try in $(seq 60); do
    xcodebuild -exportNotarizedApp -archivePath "$WORK/$NAME.xcarchive" -exportPath "$WORK/notarized" >"$WORK/notary.log" 2>&1 && break
    [[ $try -lt 60 ]] || { cat "$WORK/notary.log" >&2; die "Apple has not approved it."; }
    sleep 15
  done
  SOURCE="$WORK/notarized/$NAME.app"
fi

echo "→ Checking the app"
xcrun stapler validate -q "$SOURCE" || die "The app has no notarization ticket."
codesign --verify --deep --strict "$SOURCE"
spctl --assess --type execute "$SOURCE"
"$SOURCE/Contents/Helpers/bridgedeck-helper" --check >/dev/null || die "The system helper would refuse the engine."
plist() { /usr/libexec/PlistBuddy -c "Print :$1" "$SOURCE/Contents/Info.plist"; }
[[ "$(plist CFBundleShortVersionString)" == "$VERSION" && "$(plist CFBundleVersion)" == "$BUILD" ]] || die "The app is not $VERSION ($BUILD)."

echo "→ Windows program"
"$ROOT/scripts/build-windows.sh" "$EXE"

echo "→ DMG"
ditto "$SOURCE" "$WORK/stage/$NAME.app"
rm -f "$DMG"
create-dmg --volname $NAME --window-pos 200 120 --window-size 660 420 --icon-size 110 \
  --icon $NAME.app 170 210 --hide-extension $NAME.app --app-drop-link 490 210 "$DMG" "$WORK/stage/" >/dev/null

echo "→ Signing the update"
tools="$ROOT/build/SourcePackages/artifacts/sparkle/Sparkle/bin"
[[ -x "$tools/sign_update" ]] || die "sign_update is missing: run ./build.sh once."
signed="$("$tools/sign_update" --account bridgedeck "$DMG" 2>/dev/null || "$tools/sign_update" --ed-key-file "$ROOT/secrets/sparkle/ed25519-priv.key" "$DMG")"
length="$(sed -n 's/.*length="\([0-9]*\)".*/\1/p' <<<"$signed")"
signature="$(sed -n 's/.*sparkle:edSignature="\([^"]*\)".*/\1/p' <<<"$signed")"
[[ -n "$length" && -n "$signature" ]] || die "Could not sign the update."
printf '%s\n' "$NOTES" >"$WORK/notes.txt"
python3 - "$APPCAST" "$VERSION" "$BUILD" "$length" "$signature" "https://github.com/$REPO/releases/download/$TAG/$NAME-$VERSION.dmg" "$NOTES" <<'PY'
import html, os, re, sys
from email.utils import formatdate
path, version, build, length, signature, url, notes = sys.argv[1:]
text = open(path, encoding="utf-8").read() if os.path.exists(path) else '''<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle" xmlns:dc="http://purl.org/dc/elements/1.1/">
  <channel>
    <title>BridgeDeck</title>
    <link>https://github.com/brokenicedev/bridgedeck/releases</link>
    <description>BridgeDeck updates</description>
    <language>en</language>
  </channel>
</rss>
'''
text = re.sub(rf"    <item>\s*<title>{re.escape(version)}</title>.*?</item>\n", "", text, flags=re.S)
paragraphs = "".join(f"<p>{html.escape(line)}</p>" for line in notes.splitlines() if line.strip())
item = f'''    <item>
      <title>{version}</title>
      <pubDate>{formatdate(usegmt=True)}</pubDate>
      <sparkle:version>{build}</sparkle:version>
      <sparkle:shortVersionString>{version}</sparkle:shortVersionString>
      <sparkle:minimumSystemVersion>14.0</sparkle:minimumSystemVersion>
      <description><![CDATA[{paragraphs}]]></description>
      <enclosure url="{url}" length="{length}" type="application/octet-stream" sparkle:edSignature="{signature}" />
    </item>
'''
at = text.find("    <item>")
if at < 0:
    at = text.index("  </channel>")
open(path, "w", encoding="utf-8").write(text[:at] + item + text[at:])
PY
echo
echo "Ready, not published:"
ls -lh "$DMG" "$EXE"
