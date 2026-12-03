#!/usr/bin/env bash
# iOS / iPadOS 客户端构建（docs/desktop.md §19.4）：
#   1. 没有 LemonNoteCore.xcframework 时先用 build-mobilecore.sh 编出来（SKIP_CORE=1 跳过，按无核心构建）；
#   2. 生成 Xcode 工程；
#   3. 共享逻辑包在 macOS 上跑单元测试（SKIP_TESTS=1 跳过）；
#   4. xcodebuild 针对 generic iOS 真机与 iOS 模拟器 SDK 构建（未签名：没有证书时 CODE_SIGNING_ALLOWED=NO）。
# 用法：lemon-note-mobile/scripts/build-ios.sh [Debug|Release]
set -euo pipefail
CONFIG="${1:-Debug}"
HERE="$(cd "$(dirname "$0")" && pwd)"
MOBILE="$(cd "${HERE}/.." && pwd)"
IOS="${MOBILE}/ios"
DERIVED="${DERIVED:-${MOBILE}/build/DerivedData}"

if [ "${SKIP_CORE:-0}" != "1" ] && [ ! -d "${MOBILE}/build/core/LemonNoteCore.xcframework" ]; then
  "${HERE}/build-mobilecore.sh" ios
fi
python3 "${HERE}/gen-xcodeproj.py"

if [ "${SKIP_TESTS:-0}" != "1" ]; then
  echo "== 共享逻辑包单元测试（macOS）"
  (cd "${IOS}/Packages/LemonNoteShared" && swift test)
fi

SIGN=(CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY="")
if [ -n "${DEVELOPMENT_TEAM:-}" ]; then SIGN=(DEVELOPMENT_TEAM="${DEVELOPMENT_TEAM}"); fi

for DEST in "generic/platform=iOS" "generic/platform=iOS Simulator"; do
  echo "== xcodebuild ${CONFIG} ${DEST}"
  xcodebuild -project "${IOS}/LemonNote.xcodeproj" -scheme LemonNote -configuration "${CONFIG}" \
    -destination "${DEST}" -derivedDataPath "${DERIVED}" "${SIGN[@]}" build | grep -E "error|warning: |BUILD (SUCCEEDED|FAILED)|\*\* " || true
done
ls -d "${DERIVED}/Build/Products/${CONFIG}-iphoneos/LemonNote.app" "${DERIVED}/Build/Products/${CONFIG}-iphonesimulator/LemonNote.app" 2>/dev/null
