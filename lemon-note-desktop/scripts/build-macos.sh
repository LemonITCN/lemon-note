#!/usr/bin/env bash
# 构建 macOS 原生客户端：LemonNote.app（arm64 + x86_64 通用二进制）与 DMG（docs/desktop.md §3、§16）。
#
# 用法：lemon-note-desktop/scripts/build-macos.sh [选项]
# 选项：
#   --core-dir <目录>  用已编好的核心：<目录>/darwin-arm64/lemon-note 与 <目录>/darwin-amd64/lemon-note；不给就现编两个架构
#   --no-dmg           只出 LemonNote.app，不做 DMG
#   --debug            界面用 debug 配置编（默认 release）
# 环境变量：
#   LEMON_NOTE_VERSION   版本号（默认 scripts/version.sh）
#   OUT                  输出目录（默认 <仓库>/dist，已在 .gitignore）
#   MACOS_SIGN_IDENTITY  签名身份（Developer ID Application 证书名）：带安全时间戳与 hardened runtime 签 .app、核心与 DMG，可直接公证；
#                        不设则临时签名（ad-hoc，不带时间戳，只适合本机开发）
#
# 产物：
#   <输出目录>/macos-desktop/LemonNote.app
#     Contents/MacOS/LemonNote               界面（Swift / AppKit）
#     Contents/Helpers/lemon-note-core       公共核心（Go，lipo 合并两个架构；同一个 lemon-note 程序，以 desktop --rpc stdio 拉起）
#     Contents/Resources/AppIcon.icns        图标（make-macos-icon.swift 现画，同网页版 favicon）
#     Contents/Resources/strings/            兜底文案（核心起不来时界面用）
#   <输出目录>/LemonNote-Desktop-<版本>-macos-universal.dmg
#
# 只构建，不安装、不打开程序。验证：LemonNote.app/Contents/MacOS/LemonNote --selftest-ui <目录>（离屏绘制，不显示窗口）。
# 注意：macOS 自带 bash 3.2 会把紧跟在 $变量 后面的中文字节当成变量名的一部分，变量后接中文一律写 ${V}。
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
. "$ROOT/scripts/lib.sh"
MACOS="$ROOT/lemon-note-desktop/macos"
SERVICE="$ROOT/lemon-note-service"
STRINGS="$SERVICE/internal/desktop/strings"

CORE_DIR=""
DMG=1
CONFIG=release
while [ $# -gt 0 ]; do
  case "$1" in
    --core-dir) CORE_DIR="${2:-}"; shift 2 ;;
    --no-dmg) DMG=0; shift ;;
    --debug) CONFIG=debug; shift ;;
    -h|--help) sed -n '2,24p' "$0"; exit 0 ;;
    *) echo "未知参数：${1}" >&2; exit 2 ;;
  esac
done

[ "$(uname -s)" = Darwin ] || { echo "只能在 macOS 上构建" >&2; exit 1; }
for tool in swift go lipo codesign plutil iconutil; do
  command -v "$tool" >/dev/null 2>&1 || { echo "缺少 ${tool}（装 Xcode 或 Command Line Tools、Go）" >&2; exit 1; }
done

# ---------- 版本 ----------
V="${LEMON_NOTE_VERSION:-$(ln_version)}"
V="${V#v}"
SHORT="$(ln_numeric_version "$V" | cut -d. -f1-3)"
# 系统只认数字的构建号：取提交数（单调递增），没有 git 时用 1
BUILD="$(git -C "$ROOT" rev-list --count HEAD 2>/dev/null || echo 1)"

OUT="${OUT:-$ROOT/dist}"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
ID="${MACOS_SIGN_IDENTITY:--}"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/lemon-note-desktop.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
echo "LemonNote ${V}（构建号 ${BUILD}），输出到 ${OUT}，签名身份：${ID}"

# ---------- 核心 ----------
if [ -z "$CORE_DIR" ]; then
  LDFLAGS="$(ln_ldflags "$V")"
  export MACOSX_DEPLOYMENT_TARGET=12.0
  for arch in arm64 amd64; do
    echo "编核心 darwin/${arch}…"
    mkdir -p "$WORK/core/darwin-$arch"
    (cd "$SERVICE" && CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" go build -trimpath -ldflags "$LDFLAGS" -o "$WORK/core/darwin-$arch/lemon-note" ./cmd/lemon-note)
  done
  CORE_DIR="$WORK/core"
fi
for a in arm64 amd64; do
  [ -x "$CORE_DIR/darwin-$a/lemon-note" ] || { echo "找不到核心：${CORE_DIR}/darwin-${a}/lemon-note" >&2; exit 1; }
done

# ---------- 界面 ----------
echo "编界面（swift build -c ${CONFIG}，arm64 与 x86_64）…"
UI_BINS=()
for triple in arm64-apple-macosx12.0 x86_64-apple-macosx12.0; do
  # 每个架构单独的构建目录：新版 SwiftPM 不论目标架构都输出到同一个 Products 目录，共用会互相覆盖
  scratch="$MACOS/.build/${triple%%-*}"
  (cd "$MACOS" && swift build -c "$CONFIG" --triple "$triple" --scratch-path "$scratch" --product LemonNote)
  bin="$(cd "$MACOS" && swift build -c "$CONFIG" --triple "$triple" --scratch-path "$scratch" --show-bin-path)/LemonNote"
  [ -x "$bin" ] || { echo "界面编译产物不存在：${bin}" >&2; exit 1; }
  UI_BINS+=("$bin")
done

# ---------- 组装 LemonNote.app ----------
APP="$OUT/macos-desktop/LemonNote.app"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Helpers" "$APP/Contents/Resources/strings"
lipo -create -output "$APP/Contents/MacOS/LemonNote" "${UI_BINS[@]}"
lipo -create -output "$APP/Contents/Helpers/lemon-note-core" "$CORE_DIR/darwin-arm64/lemon-note" "$CORE_DIR/darwin-amd64/lemon-note"
chmod 755 "$APP/Contents/MacOS/LemonNote" "$APP/Contents/Helpers/lemon-note-core"
sed -e "s/__VERSION__/${SHORT}/" -e "s/__BUILD__/${BUILD}/" "$MACOS/Packaging/Info.plist" > "$APP/Contents/Info.plist"
plutil -lint "$APP/Contents/Info.plist" >/dev/null
printf 'APPL????' > "$APP/Contents/PkgInfo"
cp -R "$MACOS/Packaging/en.lproj" "$MACOS/Packaging/zh-Hans.lproj" "$APP/Contents/Resources/"
swift "$HERE/make-macos-icon.swift" "$APP/Contents/Resources/AppIcon.icns"
for lang in zh-CN en; do
  for f in web desktop macos; do
    src="$STRINGS/$f.$lang.json"
    [ -f "$src" ] && cp "$src" "$APP/Contents/Resources/strings/"
  done
done
lipo -info "$APP/Contents/MacOS/LemonNote" "$APP/Contents/Helpers/lemon-note-core"

# ---------- 签名：先里后外，不用 --deep ----------
# 核心用固定标识符，系统授权（防火墙、文件夹访问）在升级后保留
# 有开发者证书：安全时间戳 + hardened runtime（公证要求，核心子程序同样）；只有临时签名（-）时不要时间戳
if [ "$ID" = "-" ]; then TS="--timestamp=none"; else TS="--timestamp"; fi
codesign --force --options runtime $TS --identifier cn.lemonit.lemonnote.desktop.core --sign "$ID" "$APP/Contents/Helpers/lemon-note-core"
codesign --force --options runtime $TS --sign "$ID" "$APP"
codesign --verify --strict --verbose=2 "$APP"
codesign -d --verbose=2 "$APP" 2>&1 | grep -E '^(Identifier|Authority|Signature|Format)' || true
"$APP/Contents/Helpers/lemon-note-core" version || true

# ---------- DMG ----------
if [ $DMG = 1 ]; then
  command -v hdiutil >/dev/null 2>&1 || { echo "缺少 hdiutil" >&2; exit 1; }
  STAGE="$WORK/dmg"
  mkdir -p "$STAGE"
  cp -R "$APP" "$STAGE/"
  # 拖到「应用程序」安装的快捷方式（只是 DMG 里的一个链接）
  ln -s /Applications "$STAGE/Applications"
  DMG_PATH="$OUT/LemonNote-Desktop-${V}-macos-universal.dmg"
  rm -f "$DMG_PATH"
  hdiutil create -volname "Lemon Note" -srcfolder "$STAGE" -fs HFS+ -format UDZO -imagekey zlib-level=9 -ov -quiet "$DMG_PATH"
  [ "$ID" = "-" ] || codesign --force --timestamp --sign "$ID" "$DMG_PATH"
  hdiutil verify -quiet "$DMG_PATH"
  echo "DMG：${DMG_PATH}（$(du -h "$DMG_PATH" | cut -f1)）"
fi
echo "完成：${APP}"
