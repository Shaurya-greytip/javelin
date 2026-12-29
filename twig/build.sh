#!/bin/sh
# Builds ./twig, and on macOS also dist/Twig.app.
set -e
cd "$(dirname "$0")"
go build -buildvcs=false -trimpath -ldflags "-s -w" -o twig .
echo "Built ./twig"
[ "$(uname)" = Darwin ] || exit 0
app=dist/Twig.app
rm -rf "$app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp mac/Info.plist "$app/Contents/"
cp twig "$app/Contents/Resources/twig"
swiftc -O mac/Twig.swift -o "$app/Contents/MacOS/Twig" &
swift_pid=$!
[ -f dist/Twig.icns ] || { swift mac/icon.swift dist/Twig.iconset && iconutil -c icns dist/Twig.iconset -o dist/Twig.icns; }
cp dist/Twig.icns "$app/Contents/Resources/"
wait $swift_pid
codesign --force --deep --sign - "$app" 2>/dev/null
echo "Built $app"
