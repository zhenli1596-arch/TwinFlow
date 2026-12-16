"""Package the TwinHID CLI as a provisioned macOS development app."""
import argparse
import datetime
import hashlib
import plistlib
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
DIST = ROOT / "dist" / "TwinHID-driver"
HID = "com.apple.developer.hid.virtual.device"
APP = "com.apple.application-identifier"
TEAM = "com.apple.developer.team-identifier"
DEFAULT_ID = "app.twinhid.receiver"


def output(*args):
    return subprocess.check_output(args)


def identities():
    data = output("/usr/bin/security", "find-identity", "-v", "-p", "codesigning")
    return set(re.findall(r"^\s*\d+\) ([0-9A-F]{40}) ", data.decode(), re.M))


def validate(profile, bundle, available):
    if "OSX" not in profile.get("Platform", []):
        raise ValueError("需要 macOS 的描述文件。")
    if profile["ExpirationDate"] <= datetime.datetime.utcnow():
        raise ValueError("描述文件已过期。")
    ent = profile["Entitlements"]
    if ent.get(HID) is not True:
        raise ValueError(f"描述文件未授权 {HID}，请确认 Apple 批准、启用后重新生成。")
    if not re.fullmatch(r"[a-zA-Z0-9-]+(?:[.][a-zA-Z0-9-]+)+", bundle):
        raise ValueError("需要明确的 Bundle ID。")
    prefixes = profile["ApplicationIdentifierPrefix"]
    if ent.get(APP) not in {f"{p}.{bundle}" for p in prefixes}:
        raise ValueError("App ID 不匹配，请核对 --bundle-id。")
    if not ent.get(TEAM) or ent[TEAM] not in profile["TeamIdentifier"]:
        raise ValueError("描述文件中开发者团队标识不匹配。")
    matches = {hashlib.sha1(cert).hexdigest().upper()
               for cert in profile["DeveloperCertificates"]} & available
    if len(matches) != 1:
        raise ValueError("需要一个与描述文件匹配的有效签名身份（证书及本机私钥）。若有多个请用 --identity 指定 SHA-1。")
    return matches.pop(), {key: ent[key] for key in [APP, TEAM, HID]}


def package(directory, profile_bytes, bundle, signer, ent):
    app = directory / "TwinHID.app"
    contents = app / "Contents"
    (contents / "MacOS").mkdir(parents=True)
    shutil.copy2(DIST / "TwinHID", contents / "MacOS" / "TwinHID")
    info = dict(CFBundleName="TwinHID", CFBundleExecutable="TwinHID",
                CFBundleIdentifier=bundle, CFBundlePackageType="APPL",
                CFBundleVersion="1", CFBundleShortVersionString="0.1.0",
                NSLocalNetworkUsageDescription="TwinHID 仅与指定的局域网电脑建立加密键鼠连接。")
    (contents / "Info.plist").write_bytes(plistlib.dumps(info))
    (contents / "embedded.provisionprofile").write_bytes(profile_bytes)
    claims = directory / "TwinHID.entitlements"
    claims.write_bytes(plistlib.dumps(ent))
    output("/usr/bin/codesign", "--force", "--sign", signer, "--timestamp=none",
           "--entitlements", claims, app)
    output("/usr/bin/codesign", "--verify", "--strict", app)
    actual = plistlib.loads(output("/usr/bin/codesign", "-d", "--xml", "--entitlements", "-", app))
    if any(actual.get(k) != v for k, v in ent.items()):
        raise ValueError("签名中的权限与预期不符。")
    return app


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("profile", nargs="?", type=Path, help="本机开发用 .provisionprofile 文件")
    parser.add_argument("--bundle-id", default=DEFAULT_ID)
    parser.add_argument("--identity", help="可选，指定签名证书 SHA-1")
    parser.add_argument("--sign", action="store_true", help="校验通过后构建本地开发包")
    args = parser.parse_args()
    available = identities()
    print(f"本机有效代码签名身份数量 {len(available)}")
    if not args.profile:
        raise ValueError("请指定已获 HID Virtual Device 授权的 macOS 开发描述文件。")
    if args.identity:
        available &= {args.identity.upper()}
    data = args.profile.read_bytes()
    decoded = subprocess.check_output(["/usr/bin/security", "cms", "-D"], input=data)
    signer, ent = validate(plistlib.loads(decoded), args.bundle_id, available)
    print("描述文件的权限、App ID 与本地签名身份匹配。")
    if not args.sign:
        return
    dest = DIST / "TwinHID.app"
    if dest.exists() or dest.is_symlink():
        raise ValueError("dist/TwinHID-driver/TwinHID.app 已存在，请移走旧版后重试。")
    with tempfile.TemporaryDirectory(dir=DIST) as temp:
        app = package(Path(temp), data, args.bundle_id, signer, ent)
        app.rename(dest)
    print("签名已验证。请在本机执行设备探测：")
    print("./dist/TwinHID-driver/TwinHID.app/Contents/MacOS/TwinHID --apple-hid --probe")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, KeyError, subprocess.CalledProcessError,
            plistlib.InvalidFileException) as exc:
        print(f"未完成：{exc}", file=sys.stderr)
        sys.exit(1)
