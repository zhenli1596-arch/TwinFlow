#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
outdir=${1:-"$PWD/dist/TwinFlow"}
team_id=${TWINFLOW_DEVELOPER_TEAM_ID:-}
if [ -z "$team_id" ] && [ -f .twinflow-signing/developer-team-id ]; then
    team_id=$(cat .twinflow-signing/developer-team-id)
    if [ -z "$team_id" ]; then
        printf '%s\n' 'TwinFlow 签名设置缺少开发团队 ID。' >&2
        exit 1
    fi
fi
if [ -n "$team_id" ]; then
    if ! printf '%s\n' "$team_id" | LC_ALL=C grep -Eq '^[A-Z0-9]{10}$' ||
       [ "${#team_id}" -ne 10 ]; then
        printf '%s\n' 'TwinFlow 开发团队 ID 应为 10 位大写字母或数字。' >&2
        exit 1
    fi
    identities=$(/usr/bin/security find-identity -v -p codesigning)
    identity=$(printf '%s\n' "$identities" | awk -v suffix="($team_id)\"" '
        /"Developer ID Application: / && substr($0, length($0)-length(suffix)+1) == suffix {
            print $2
            exit
        }')
    if [ -z "$identity" ]; then
        printf '%s\n' '钥匙串中没有该团队可用的 Developer ID Application 签名身份。' >&2
        exit 1
    fi
fi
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
<key>CFBundleShortVersionString</key><string>0.10.0</string>
<key>CFBundleVersion</key><string>19</string>
<key>CFBundleDevelopmentRegion</key><string>zh_CN</string>
<key>LSUIElement</key><true/>
<key>LSMultipleInstancesProhibited</key><true/>
<key>NSHighResolutionCapable</key><true/>
<key>NSLocalNetworkUsageDescription</key><string>发现同一局域网的 Mac 或 Windows 电脑，配对后双向共享键鼠及可选的剪贴板。</string>
<key>NSInputMonitoringUsageDescription</key><string>连接后检测跨屏移动，跨屏时将键鼠操作转发给已配对的电脑，并可选增强本地鼠标。</string>
<key>NSAccessibilityUsageDescription</key><string>向目标应用发送键鼠操作并处理鼠标滚动与手势。</string>
</dict></plist>
PLIST
go build -trimpath -buildvcs=false -tags flow -ldflags="-s -w" -o "$dest/MacOS/TwinFlow" ./cmd/twinflow
mkdir -p "$dest/Resources"
cp macos/flowmark/TwinFlow-Flowmark.icns "$dest/Resources/TwinFlow.icns"
plutil -lint "$dest/Info.plist"
app="$outdir/TwinFlow.app"
if [ -n "$team_id" ]; then
    codesign --force --sign "$identity" --options runtime --timestamp "$app"
    codesign --verify --strict -R "anchor apple generic and identifier \"app.twinhid.flow\" and certificate leaf[subject.OU] = \"$team_id\" and certificate leaf[field.1.2.840.113635.100.6.1.13] exists" "$app"
else
    codesign --force --sign - "$app"
    codesign --verify --strict "$app"
fi
# Build Windows in a separate directory so the icon never affects the legacy TwinHID target.
out="$outdir/TwinFlow.exe"
stage="$(mktemp -d "${TMPDIR:-/tmp}/twinflow-win.XXXXXX")"
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/cmd/twinflow"
cp go.mod "$stage/"
cp cmd/twinflow/*.go "$stage/cmd/twinflow/"
cp -R internal "$stage/"
if [ -f go.sum ]; then cp go.sum "$stage/"; fi
python3 macos/flowmark/build_windows_icon.py macos/flowmark/TwinFlow-Flowmark.ico "$stage/cmd/twinflow/flowicon_windows_amd64.syso"
(cd "$stage"; GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -tags flow -ldflags="-s -w -H=windowsgui" -o "$out" ./cmd/twinflow)
