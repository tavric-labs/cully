#!/bin/sh
# Build Cully.app (a native window around the browser UI). Usage: build-app.sh [output-dir]
# Set CULLY_BIN_SRC to a cully binary to bundle it; otherwise the app finds `cully` on this Mac.
set -eu
here=$(cd "$(dirname "$0")/.." && pwd)
out=${1:-"$here/build"}
cd "$here"
swift build -c release
bin=$(swift build -c release --show-bin-path)/Cully
app="$out/Cully.app"
rm -rf "$app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp "$bin" "$app/Contents/MacOS/Cully"
if [ -n "${CULLY_BIN_SRC:-}" ]; then cp "$CULLY_BIN_SRC" "$app/Contents/Resources/cully"; chmod 755 "$app/Contents/Resources/cully"; fi
cp Info.plist "$app/Contents/Info.plist"
cp icon/AppIcon.icns "$app/Contents/Resources/AppIcon.icns"
# Ad-hoc signature so macOS accepts the microphone request; replace with a Developer ID for distribution.
codesign --force --deep --sign - "$app" >/dev/null
echo "$app"
