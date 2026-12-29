#!/bin/sh
# Builds dist/Javelin.app from ./javelin. Run it through `make app`.
set -e
cd "$(dirname "$0")/.."
out=dist/Javelin.app.new
rm -rf "$out"
mkdir -p "$out/Contents/MacOS" "$out/Contents/Resources"
cp mac/Info.plist "$out/Contents/"
cp javelin "$out/Contents/Resources/javelin"
# The Git view. Without it the app still works, minus that view.
if [ -x ../twig/twig ]; then cp ../twig/twig "$out/Contents/Resources/twig"; fi
swiftc -O mac/Javelin.swift -o "$out/Contents/MacOS/Javelin"
[ -f dist/Javelin.icns ] || { swift mac/icon.swift dist/Javelin.iconset && iconutil -c icns dist/Javelin.iconset -o dist/Javelin.icns; }
cp dist/Javelin.icns "$out/Contents/Resources/"
# macOS ties folder permissions to the signature. A plain local signature changes
# with every build, so it would ask again each time; a fixed identity does not.
for f in "$out"/Contents/Resources/javelin "$out"/Contents/Resources/twig; do
  if [ -x "$f" ]; then codesign --force --sign - "$f"; fi
done
codesign --force --sign - -r='designated => identifier "local.javelin"' "$out"
rm -rf dist/Javelin.app
mv "$out" dist/Javelin.app
echo "Built dist/Javelin.app"
