#!/bin/sh
set -eu
version=$1 keychain=$2 out=$3 key=$MAGI_UPDATE_KEY
unset MAGI_UPDATE_KEY
cd "$(dirname "$0")"
requirement=$(cat ../remote/app.requirement)
mkdir -p "$out"
../ci/notes.sh "$version" > "$out/magi_$version.md"
xcodegen generate
xcodebuild -project magi.xcodeproj -scheme magi -configuration Release -derivedDataPath build/release -packageAuthorizationProvider netrc MARKETING_VERSION="$version" CURRENT_PROJECT_VERSION="$version" build
app=build/release/Build/Products/Release/magi.app
plutil -extract SUPublicEDKey raw "$app/Contents/Info.plist" >/dev/null
sign() { codesign --force --sign "magi Code Signing" --keychain "$keychain" --options runtime --timestamp=none "$@"; }
sparkle=$app/Contents/Frameworks/Sparkle.framework
for part in Versions/B/XPCServices/Installer.xpc Versions/B/XPCServices/Downloader.xpc Versions/B/Autoupdate Versions/B/Updater.app ""; do
  sign --preserve-metadata=entitlements "$sparkle/$part"
done
sign --entitlements magi.entitlements "$app"
codesign --verify --strict --deep -R "=$requirement" "$app"
uvx --quiet --from dmgbuild==2.0.0 --with ds_store==1.3.4 --with mac_alias==2.2.4 dmgbuild -s dmg/settings.py -D app="$app" magi "$out/magi_$version.dmg"
printf %s "$key" | build/release/SourcePackages/artifacts/sparkle/Sparkle/bin/generate_appcast --ed-key-file - --embed-release-notes --maximum-deltas 0 --download-url-prefix "https://github.com/felitrejos/magi/releases/download/downloads/" "$out"
grep -q sparkle:edSignature "$out/appcast.xml" || { echo "the update feed isn't signed" >&2; exit 1; }
