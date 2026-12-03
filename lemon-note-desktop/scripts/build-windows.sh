#!/usr/bin/env bash
# Git for Windows 默认按 CRLF 检出：下一行让 bash 忽略行尾的 \r（行尾的 # 不能删；其他系统上这行什么也不做）
(set -o igncr) 2>/dev/null && set -o igncr; #
# Lemon Note Windows 客户端构建（docs/desktop.md §16，做法照 Lemi 的 build-windows.sh）。
# 在 Windows 上用 Git Bash 运行（CI 的 windows 运行器同样）；macOS / Linux 上装了 .NET SDK 与 Go 也能跑前三步（编译检查与组装），
# 安装包与界面自测只能在 Windows 上做。
#
# 用法：lemon-note-desktop/scripts/build-windows.sh [选项]
#   --arch x64|arm64|all   只出某个架构（默认 all）
#   --installer            用 Inno Setup 6.3+（ISCC.exe）出安装包 LemonNote-Desktop-<版本>-windows-<架构>-setup.exe
#   --selftest             用本机架构那一份跑 LemonNote.exe --selftest-ui，报告放在 <输出目录>/selftest-<架构>/
#   --vault <目录>          自测用的测试仓库（默认自测自己建一个临时仓库）
#   --test                 另外跑纯逻辑单元测试（lemon-note-desktop/windows.tests，dotnet test）
# 环境变量：
#   LEMON_NOTE_VERSION   版本号（默认见 scripts/version.sh）
#   OUT                  输出目录（默认 lemon-note-desktop/windows/dist，已在 .gitignore）
#   DOTNET               dotnet 命令（默认 PATH 里的 dotnet，没有时用 ~/.dotnet/dotnet）
#   ISCC                 Inno Setup 编译器路径（默认在 PATH 与 Program Files 里找）
#   WINDOWS_CERT_FILE / WINDOWS_CERT_PASSWORD  代码签名证书（.pfx），设置了且有 signtool 时给 exe 与安装包签名
#
# 产物（<输出目录>/）：
#   LemonNote-Desktop-<版本>-windows-<架构>/       组装好的程序目录：LemonNote.exe、LemonNote.exe.config、ICSharpCode.AvalonEdit.dll、
#                                                  lemon-note-core.exe、Resources\（图标、程序自带文案）、LICENSE
#   LemonNote-Desktop-<版本>-windows-<架构>-portable.zip   免安装版（数据目录同安装版：%LOCALAPPDATA%\LemonNoteDesktop）
#   LemonNote-Desktop-<版本>-windows-<架构>-setup.exe      安装包（--installer；按用户安装，不需要管理员）
#   SHA256SUMS-windows
# 架构名用 x64 / arm64；文件名带 Desktop，与服务端的 LemonNote-<版本>-windows-amd64 系列区分，核心在线升级按这个名字找资产（updatePackageName）。
# 界面是 AnyCPU 的 .NET Framework 4.8 程序，同一个 LemonNote.exe 在 x64 与 ARM64 上都原生运行；两个包只是核心的架构不同。
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
WIN="$ROOT/lemon-note-desktop/windows"
SERVICE="$ROOT/lemon-note-service"

ARCH=all
INSTALLER=0
SELFTEST=0
RUN_TESTS=0
VAULT=""
while [ $# -gt 0 ]; do
  case "$1" in
    --arch) ARCH="${2:-}"; shift ;;
    --installer) INSTALLER=1 ;;
    --selftest) SELFTEST=1 ;;
    --vault) VAULT="${2:-}"; shift ;;
    --test) RUN_TESTS=1 ;;
    -h|--help) sed -n '4,/^set -euo pipefail/p' "$0" | sed '$d'; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
  shift
done
case "$ARCH" in
  all) ARCHES=(x64 arm64) ;;
  x64|arm64) ARCHES=("$ARCH") ;;
  *) echo "--arch 只能是 x64、arm64 或 all" >&2; exit 2 ;;
esac

IS_WINDOWS=0
case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) IS_WINDOWS=1 ;; esac
winpath() { if [ $IS_WINDOWS = 1 ]; then cygpath -w "$1"; else printf '%s' "$1"; fi; }

# ---------- 版本 ----------
V="$(bash "$ROOT/scripts/version.sh")"
V="${V#v}"
# 程序集版本只能是数字（最多四段）：去掉预发布与构建后缀
VNUM="${V%%[-+]*}"
case "$VNUM" in *[!0-9.]*|'') echo "版本号格式不对：${V}" >&2; exit 1 ;; esac

OUT="${OUT:-$WIN/dist}"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
echo "Lemon Note Windows 客户端 ${V}（${ARCHES[*]}），输出到 ${OUT}"

# ---------- 1. 核心 lemon-note-core.exe（服务端同一个程序的 desktop 子命令，纯 Go、关闭 CGO） ----------
. "$ROOT/scripts/lib.sh"
LDFLAGS="$(ln_ldflags "$V")"
for a in "${ARCHES[@]}"; do
  goarch=amd64
  [ "$a" = arm64 ] && goarch=arm64
  echo "编译核心（windows/${goarch}）…"
  (cd "$SERVICE" && CGO_ENABLED=0 GOOS=windows GOARCH="$goarch" go build -trimpath -ldflags "$LDFLAGS" -o "$WORK/core-$a/lemon-note-core.exe" ./cmd/lemon-note)
done

# ---------- 2. 界面 LemonNote.exe ----------
DOTNET="${DOTNET:-}"
if [ -z "$DOTNET" ]; then
  if command -v dotnet >/dev/null 2>&1; then DOTNET=dotnet
  elif [ -x "$HOME/.dotnet/dotnet" ]; then DOTNET="$HOME/.dotnet/dotnet"
  else echo "没有找到 dotnet（装 .NET SDK 8 或更新，或用 DOTNET 指定）" >&2; exit 1
  fi
fi
echo "编译界面 …"
"$DOTNET" build "$(winpath "$WIN/LemonNote.csproj")" -c Release -nologo -v minimal \
  -p:Version="$VNUM" -p:InformationalVersion="$V" \
  -o "$(winpath "$WORK/ui")"
size=$(wc -c < "$WORK/ui/LemonNote.exe" | tr -d ' ')
echo "  LemonNote.exe ${size} 字节（目标 ≤ 4 MB，§1）"

if [ $RUN_TESTS = 1 ]; then
  echo "单元测试 …"
  "$DOTNET" test "$(winpath "$ROOT/lemon-note-desktop/windows.tests/LemonNote.Tests.csproj")" -nologo -v minimal
fi

# ---------- 签名（可选） ----------
sign() {
  [ -n "${WINDOWS_CERT_FILE:-}" ] && [ $IS_WINDOWS = 1 ] || return 0
  local tool
  tool="$(command -v signtool.exe || ls /c/Program\ Files\ \(x86\)/Windows\ Kits/10/bin/*/x64/signtool.exe 2>/dev/null | tail -1 || true)"
  [ -n "$tool" ] || { echo "没有 signtool，跳过签名" >&2; return 0; }
  MSYS2_ARG_CONV_EXCL='*' "$tool" sign /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 /f "$(winpath "$WINDOWS_CERT_FILE")" /p "${WINDOWS_CERT_PASSWORD:-}" "$(winpath "$1")"
}

# ---------- 3. 组装与 zip ----------
WIN_TAR=/c/Windows/System32/tar.exe
make_zip() {
  rm -f "$OUT/$2"
  if command -v zip >/dev/null 2>&1; then
    (cd "$OUT" && zip -q -r -X "$2" "$1")
  elif [ -x "$WIN_TAR" ]; then
    (cd "$OUT" && "$WIN_TAR" -a -c -f "$2" "$1")
  else
    echo "没有 zip 也没有 Windows 的 tar.exe，无法打包 $2" >&2; exit 1
  fi
}

for a in "${ARCHES[@]}"; do
  name="LemonNote-Desktop-$V-windows-$a"
  stage="$OUT/$name"
  rm -rf "$stage"
  mkdir -p "$stage/Resources/strings"
  for f in LemonNote.exe LemonNote.exe.config ICSharpCode.AvalonEdit.dll; do
    [ -f "$WORK/ui/$f" ] || { echo "界面编译产物里缺少 ${f}" >&2; exit 1; }
    cp "$WORK/ui/$f" "$stage/"
  done
  cp "$WIN/Resources/LemonNote.ico" "$stage/Resources/"
  # 程序自带的文案（核心起不来时启动页用、核心缺键时兜底）
  for f in "$SERVICE"/internal/desktop/strings/desktop.*.json "$SERVICE"/internal/desktop/strings/windows.*.json; do
    [ -f "$f" ] && cp "$f" "$stage/Resources/strings/"
  done
  cp "$WORK/core-$a/lemon-note-core.exe" "$stage/lemon-note-core.exe"
  cp "$ROOT/LICENSE" "$stage/LICENSE"
  sign "$stage/LemonNote.exe"
  sign "$stage/lemon-note-core.exe"
  make_zip "$name" "$name-portable.zip"
  echo "  组装 ${name}（${name}-portable.zip 已生成）"
done

# ---------- 4. 安装包（Inno Setup） ----------
if [ $INSTALLER = 1 ]; then
  [ $IS_WINDOWS = 1 ] || { echo "安装包只能在 Windows 上生成" >&2; exit 1; }
  ISCC="${ISCC:-}"
  if [ -z "$ISCC" ]; then
    for c in iscc ISCC.exe "/c/Program Files (x86)/Inno Setup 6/ISCC.exe" "/c/Program Files/Inno Setup 6/ISCC.exe"; do
      if command -v "$c" >/dev/null 2>&1; then ISCC="$(command -v "$c")"; break; fi
      if [ -x "$c" ]; then ISCC="$c"; break; fi
    done
  fi
  [ -n "$ISCC" ] || { echo "没有找到 Inno Setup 6（ISCC.exe）；装好后再试，或用 ISCC 指定路径" >&2; exit 1; }
  for a in "${ARCHES[@]}"; do
    name="LemonNote-Desktop-$V-windows-$a"
    echo "  安装包 ${name}-setup.exe"
    MSYS2_ARG_CONV_EXCL='*' "$ISCC" /Q \
      "/DAppVersion=$V" "/DAppVersionNum=$VNUM" "/DArch=$a" \
      "/DSourceDir=$(winpath "$OUT/$name")" "/DOutputDir=$(winpath "$OUT")" \
      "$(winpath "$WIN/installer/LemonNote.iss")"
    sign "$OUT/$name-setup.exe"
  done
fi

# ---------- 校验和 ----------
(
  cd "$OUT"
  shopt -s nullglob
  files=(LemonNote-Desktop-"$V"-windows-*-portable.zip LemonNote-Desktop-"$V"-windows-*-setup.exe)
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "${files[@]}" > SHA256SUMS-windows
  else shasum -a 256 "${files[@]}" > SHA256SUMS-windows
  fi
)

# ---------- 5. 界面自测（§17：遍历页面、打开关闭 50 次、切换工作区 20 次，判定内存与资源计数） ----------
if [ $SELFTEST = 1 ]; then
  [ $IS_WINDOWS = 1 ] || { echo "界面自测只能在 Windows 上跑" >&2; exit 1; }
  native=x64
  case "${PROCESSOR_ARCHITEW6432:-${PROCESSOR_ARCHITECTURE:-}}" in *ARM64*|*arm64*) native=arm64 ;; esac
  name="LemonNote-Desktop-$V-windows-$native"
  [ -d "$OUT/$name" ] || { echo "本机是 ${native}，但这次没有出 ${native} 的包（--arch）" >&2; exit 1; }
  dest="$OUT/selftest-$native"
  rm -rf "$dest"
  echo "界面自测（${native}）…"
  args=(--selftest-ui "$(winpath "$dest")")
  [ -n "$VAULT" ] && args+=(--vault "$(winpath "$VAULT")")
  set +e
  "$OUT/$name/LemonNote.exe" "${args[@]}"
  code=$?
  set -e
  [ -f "$dest/report.json" ] && sed -n '1,40p' "$dest/report.json" || echo "没有生成 report.json（界面日志：${dest}/ui.log）" >&2
  [ $code = 0 ] || { echo "界面自测没有通过（退出码 ${code}），报告在 ${dest}" >&2; exit $code; }
  echo "界面自测通过，报告在 ${dest}"
fi

echo "完成："
ls -l "$OUT"
