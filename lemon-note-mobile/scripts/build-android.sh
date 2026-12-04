#!/usr/bin/env bash
# 打包安卓应用（docs/desktop.md §19.4）：先用 gomobile 编核心 aar，放进 app/libs/，再用 Gradle Wrapper 编 APK / AAB。
#
# 用法：lemon-note-mobile/scripts/build-android.sh [debug|release|bundle|test] [--skip-core]
#   debug    app-debug.apk（默认）
#   release  app-release.apk（只用正式签名：环境变量 LEMON_NOTE_KEYSTORE 或仓库根目录 .secrets/android-release，没有就失败）
#   bundle   app-release.aab
#   test     只跑 JVM 单元测试
# 产物复制到 lemon-note-mobile/build/android/。
# 依赖：Go、JDK 17+、Android SDK（ANDROID_HOME 默认 ~/Library/Android/sdk）与 NDK（编核心用）。
set -euo pipefail

TARGET="${1:-debug}"
SKIP_CORE="${2:-}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
APP="${ROOT}/lemon-note-mobile/android"
OUT="${ROOT}/lemon-note-mobile/build/android"
CORE_OUT="${ROOT}/lemon-note-mobile/build/core"
export ANDROID_HOME="${ANDROID_HOME:-${HOME}/Library/Android/sdk}"

if [ ! -f "${APP}/local.properties" ]; then
  echo "sdk.dir=${ANDROID_HOME}" > "${APP}/local.properties"
fi

if [ "${TARGET}" != "test" ] && [ "${SKIP_CORE}" != "--skip-core" ]; then
  OUT="${CORE_OUT}" bash "${ROOT}/lemon-note-mobile/scripts/build-mobilecore.sh" android
fi
mkdir -p "${APP}/app/libs"
if [ -f "${CORE_OUT}/lemon-note-core.aar" ]; then
  cp "${CORE_OUT}/lemon-note-core.aar" "${APP}/app/libs/lemon-note-core.aar"
else
  echo "警告：没有核心 aar，打出来的应用启动后会提示「核心未打包」" >&2
fi

cd "${APP}"
case "${TARGET}" in
  debug) ./gradlew --no-daemon assembleDebug ;;
  release) ./gradlew --no-daemon assembleRelease ;;
  bundle) ./gradlew --no-daemon bundleRelease ;;
  test) ./gradlew --no-daemon testDebugUnitTest ;;
  *) echo "用法：$0 [debug|release|bundle|test] [--skip-core]" >&2; exit 2 ;;
esac

mkdir -p "${OUT}"
# 资产名 LemonNote-Android-<版本>.<apk|aab>（§16）；版本取 LEMON_NOTE_VERSION_NAME（CI 用 scripts/version.sh），本机按提交数
VERSION="${LEMON_NOTE_VERSION_NAME:-0.1.$(cd "${ROOT}" && git rev-list --count HEAD 2>/dev/null || echo 0)}"
case "${TARGET}" in
  debug) cp app/build/outputs/apk/debug/app-debug.apk "${OUT}/LemonNote-Android-${VERSION}-debug.apk" ;;
  release) cp app/build/outputs/apk/release/app-release.apk "${OUT}/LemonNote-Android-${VERSION}.apk" ;;
  bundle) cp app/build/outputs/bundle/release/app-release.aab "${OUT}/LemonNote-Android-${VERSION}.aab" ;;
esac
ls -la "${OUT}" 2>/dev/null || true
