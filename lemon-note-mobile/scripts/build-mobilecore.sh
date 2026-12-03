#!/usr/bin/env bash
# 用 gomobile bind 把 Go 核心（lemon-note-service/mobile/mobilecore，docs/desktop.md §19.2）编成
#   iOS：    LemonNoteCore.xcframework（真机 arm64 + 模拟器 arm64/x86_64，最低 iOS 16）
#   Android：lemon-note-core.aar（arm64-v8a、armeabi-v7a、x86_64，最低 API 26，Java 包 cn.lemonit.note.core）
#
# 用法：lemon-note-mobile/scripts/build-mobilecore.sh [ios|android|all]   （默认 all）
# 输出目录：环境变量 OUT，默认 lemon-note-mobile/build/core/
# 依赖：Go；gomobile（脚本会自动 go install 并 gomobile init）；iOS 需要 Xcode；Android 需要 SDK 与 NDK
#      （ANDROID_HOME 默认 ~/Library/Android/sdk，NDK 取 $ANDROID_HOME/ndk 下版本号最大的一个）。
set -euo pipefail

TARGET="${1:-all}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
SVC="${ROOT}/lemon-note-service"
OUT="${OUT:-${ROOT}/lemon-note-mobile/build/core}"
GOBIN_DIR="$(go env GOPATH)/bin"
export PATH="${GOBIN_DIR}:${PATH}"

if ! command -v gomobile >/dev/null 2>&1 || ! command -v gobind >/dev/null 2>&1; then
  echo "安装 gomobile 与 gobind"
  (cd "${SVC}" && go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind)
fi

VERSION="$(cd "${ROOT}" && git describe --tags --always 2>/dev/null || echo dev)"
LDFLAGS="-s -w -X github.com/LemonITCN/lemon-note/lemon-note-service/internal/version.Version=${VERSION}"
mkdir -p "${OUT}"
cd "${SVC}"

build_ios() {
  if ! command -v xcodebuild >/dev/null 2>&1; then
    echo "没有 Xcode，跳过 iOS" >&2
    return 1
  fi
  echo "编译 iOS：${OUT}/LemonNoteCore.xcframework"
  rm -rf "${OUT}/LemonNoteCore.xcframework"
  gomobile bind -target=ios,iossimulator -iosversion=16 -trimpath -ldflags="${LDFLAGS}" \
    -o "${OUT}/LemonNoteCore.xcframework" ./mobile/mobilecore
}

build_android() {
  export ANDROID_HOME="${ANDROID_HOME:-${HOME}/Library/Android/sdk}"
  if [ -z "${ANDROID_NDK_HOME:-}" ]; then
    if [ -d "${ANDROID_HOME}/ndk" ]; then
      NDK_VER="$(ls "${ANDROID_HOME}/ndk" | sort -t. -k1,1n -k2,2n -k3,3n | tail -1)"
      export ANDROID_NDK_HOME="${ANDROID_HOME}/ndk/${NDK_VER}"
    fi
  fi
  if [ -z "${ANDROID_NDK_HOME:-}" ] || [ ! -d "${ANDROID_NDK_HOME}" ]; then
    echo "找不到 Android NDK（设置 ANDROID_NDK_HOME），跳过 Android" >&2
    return 1
  fi
  echo "编译 Android：${OUT}/lemon-note-core.aar（NDK ${ANDROID_NDK_HOME}）"
  rm -f "${OUT}/lemon-note-core.aar" "${OUT}/lemon-note-core-sources.jar"
  gomobile bind -target=android/arm64,android/arm,android/amd64 -androidapi=26 -javapkg=cn.lemonit.note.core -trimpath -ldflags="${LDFLAGS}" \
    -o "${OUT}/lemon-note-core.aar" ./mobile/mobilecore
}

gomobile init >/dev/null 2>&1 || true
case "${TARGET}" in
  ios) build_ios ;;
  android) build_android ;;
  all) build_ios; build_android ;;
  *) echo "用法：$0 [ios|android|all]" >&2; exit 2 ;;
esac
ls -la "${OUT}"
