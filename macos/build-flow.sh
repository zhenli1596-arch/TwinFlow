#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
outdir=${1:-"$PWD/dist/TwinFlow"}
dest="$outdir/TwinFlow.app/Contents"
mkdir -p "$dest/MacOS"
cat > "$dest/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>TwinFlow</string>
<key>CFBundleIdentifier</key><string>app.twinhid.flow</string>
<key>CFBundleName</key><string>TwinFlow</string>
<key>CFBundleIconFile</key><string>TwinFlow.icns</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>0.6.0</string>
<key>CFBundleVersion</key><string>10</string>
<key>CFBundleDevelopmentRegion</key><string>zh_CN</string>
<key>LSUIElement</key><true/>
<key>LSMultipleInstancesProhibited</key><true/>
<key>NSHighResolutionCapable</key><true/>
<key>NSLocalNetworkUsageDescription</key><string>发现并连接配对的 Windows 电脑，接收键盘、鼠标及可选的剪贴板内容。</string>
<key>NSInputMonitoringUsageDescription</key><string>为本地鼠标的离散滚轮、中键和侧键提供增强功能。</string>
<key>NSAccessibilityUsageDescription</key><string>向目标应用发送键鼠操作并处理鼠标滚动与手势。</string>
</dict></plist>
PLIST
go build -trimpath -buildvcs=false -tags flow -ldflags="-s -w" -o "$dest/MacOS/TwinFlow" .
mkdir -p "$dest/Resources"
cp macos/flowmark/TwinFlow-Flowmark.icns "$dest/Resources/TwinFlow.icns"
plutil -lint "$dest/Info.plist"
codesign --force --sign - "$outdir/TwinFlow.app"
codesign --verify --strict "$outdir/TwinFlow.app"
# Build Windows in a separate directory so the icon never affects the legacy TwinHID target.
out="$outdir/TwinFlow.exe"
stage="$(mktemp -d "${TMPDIR:-/tmp}/twinflow-win.XXXXXX")"
trap 'rm -rf "$stage"' EXIT
cp ./*.go ./*.h ./*.m go.mod "$stage/"
cp -R internal "$stage/"
if [ -f go.sum ]; then cp go.sum "$stage/"; fi
python3 macos/flowmark/build_windows_icon.py macos/flowmark/TwinFlow-Flowmark.ico "$stage/flowicon_windows_amd64.syso"
(cd "$stage"; GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -tags flow -ldflags="-s -w -H=windowsgui" -o "$out" .)
