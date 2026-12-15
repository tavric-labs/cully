#!/bin/sh
# Rebuild icon/AppIcon.icns from icon/AppIcon.svg. Needs Google Chrome (to draw the SVG) and macOS's sips and
# iconutil. The .icns is committed, so building the app does not need any of these.
set -eu
cd "$(dirname "$0")/.."
chrome="${CHROME:-/Applications/Google Chrome.app/Contents/MacOS/Google Chrome}"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
cat > "$work/page.html" <<HTML
<!doctype html><meta charset="utf-8"><style>html,body{margin:0;background:transparent}img{display:block;width:1024px;height:1024px}</style>
<img src="file://$PWD/icon/AppIcon.svg">
HTML
"$chrome" --headless=new --disable-gpu --hide-scrollbars --default-background-color=00000000 \
  --window-size=1024,1024 --screenshot="$work/1024.png" "file://$work/page.html" >/dev/null 2>&1
set="$work/AppIcon.iconset"; mkdir "$set"
for s in 16 32 128 256 512; do
  sips -z $s $s "$work/1024.png" --out "$set/icon_${s}x${s}.png" >/dev/null
  sips -z $((s*2)) $((s*2)) "$work/1024.png" --out "$set/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns "$set" -o icon/AppIcon.icns
echo "wrote icon/AppIcon.icns"
