#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
sdk=${1:?Specify Karabiner-DriverKit-VirtualHIDDevice 9.0.0 source directory}
test "$(plutil -extract package_version raw "$sdk/version.json")" = 9.0.0
mkdir -p dist/TwinHID-driver
obj=$(mktemp)
trap 'unlink "$obj"' EXIT
clang -c -isystem "$sdk/vendor/vendor/include" "$sdk/vendor/vendor/src/pqrs/osx/autorelease_pool/PQRSOSXAutoreleasePoolImpl.m" -o "$obj"
clang++ -std=c++23 -O2 -isystem "$sdk/include" -isystem "$sdk/vendor/vendor/include" macos/bridge.cpp "$obj" -framework Foundation -framework IOKit -o dist/TwinHID-driver/TwinHID-Bridge
dist/TwinHID-driver/TwinHID-Bridge --self-test
