#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
mkdir -p dist
dest="$PWD/dist/TwinFlow"
work="$(mktemp -d "$PWD/dist/.build.XXXXXXXX")"
trap 'rm -rf "$work"' EXIT
sh macos/build-flow.sh "$work"
cp macos/TwinFlow-使用说明.txt "$work/使用说明.txt"
mkdir "$work/TwinFlow-Windows"
if [ -f .twinflow-signing/seed ]; then
    go run ./cmd/twinrelease "$work" "$work/release"
fi
mv "$work/TwinFlow.exe" "$work/TwinFlow-Windows/"
cp "$work/使用说明.txt" "$work/TwinFlow-Windows/"
(cd "$work"; python3 -m zipfile -c TwinFlow-Windows.zip TwinFlow-Windows)
unzip -tq "$work/TwinFlow-Windows.zip"
codesign --verify --strict "$work/TwinFlow.app"
# Publish only completed builds. Keep unrelated files in the stable directory.
mkdir -p "$dest"
if [ -e "$dest/TwinFlow.app" ]; then
    mv "$dest/TwinFlow.app" "$work/previous.app"
fi
if ! mv "$work/TwinFlow.app" "$dest/"; then
    if [ -e "$work/previous.app" ]; then mv "$work/previous.app" "$dest/TwinFlow.app"; fi
    exit 1
fi
mv "$work/TwinFlow-Windows.zip" "$work/使用说明.txt" "$dest/"
if [ -d "$work/release" ]; then
    mkdir -p dist/.release
    mv "$work/release/"* dist/.release/
fi
printf 'TwinFlow: %s\n' "$dest"
