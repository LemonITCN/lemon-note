#!/usr/bin/env bash
# Lemon Note Linux 客户端构建与打包（docs/desktop.md §16，照 Lemi 的 lemi-desktop/scripts/build-linux.sh）。
#
# 编译核心 lemon-note-core（Go，就是服务端同一个 lemon-note 程序，CGO 关闭的静态程序）与界面 LemonNote
# （Rust + GTK 4，默认在构建容器里编），组装 /opt/lemon-note 布局，打出 .tar.gz、.deb（dpkg-deb）与 .rpm（rpmbuild），
# 可选在 Xvfb 里跑界面自测。在 macOS 或任何装了 Docker 的机器上都能跑；装好依赖的 Linux 上可以加 --no-docker 直接编。
#
# 用法：lemon-note-desktop/scripts/build-linux.sh [选项]
#   --arch x86_64|aarch64|all  目标架构（也认 x64 / amd64 / arm64；默认与 Docker 引擎 / 本机相同；all 两个都出，另一个架构在容器里靠模拟，很慢）
#   --no-docker            不用容器：本机需要 Rust、pkg-config、libgtk-4-dev、librsvg2-bin、dpkg-dev、rpm、curl、file（appimagetool 要用）、Go
#   --only tar|deb|rpm|appimage  只出某一种包（可重复；默认四种都出）
#   --selftest             打包后用组装好的程序跑 LemonNote --selftest-ui（Xvfb），截图与 report.json 放在 <输出目录>/selftest-<架构>/
#   --lang zh-CN|en        自测的界面语言（默认 zh-CN）
# 环境变量：
#   LEMON_NOTE_VERSION  版本号（默认 scripts/version.sh）
#   OUT                 输出目录（默认 lemon-note-desktop/linux/dist，已在 .gitignore）
#   LN_GTK_IMAGE        构建镜像（默认 lemon-note-gtk-build:<x64|arm64>；不存在时用 lemon-note-desktop/linux/docker/build.Dockerfile 构建）
#   APT_MIRROR / RUSTUP_MIRROR / CARGO_REGISTRY  构建镜像用的软件源（见 Dockerfile）
#   LN_GTK_REGISTRY_VOLUME / LN_GTK_TARGET_VOLUME  缓存卷（默认 lemon-note-gtk-cargo-registry、lemon-note-gtk-target-<x64|arm64>）
#   GOPROXY             同 go
#   APPIMAGETOOL        现成的 appimagetool（AppImage 文件或命令）；不给时下载下面固定版本并核对 sha256
#   LN_TOOLS_DIR        下载的工具放哪（默认 <输出目录>/.build/tools，下载一次以后复用）
#
# 产物（<输出目录>/，资产名 LemonNote-Desktop-<版本>-linux-<x86_64|aarch64>.<扩展名>，与服务器带界面版的
# LemonNote-<版本>-linux-* 与 lemon-note_<版本>_<架构>.deb 区分）：
#   LemonNote-Desktop-<版本>-linux-<架构>.tar.gz  解压即用：lemon-note/LemonNote、lemon-note/lemon-note-core、share/（图标、.desktop、AppStream）
#   LemonNote-Desktop-<版本>-linux-<架构>.deb     包名 lemon-note-desktop，装到 /opt/lemon-note，/usr/bin/lemon-note-desktop、菜单项、图标；依赖 libgtk-4-1 (>= 4.6)
#   LemonNote-Desktop-<版本>-linux-<架构>.rpm     同上；依赖 gtk4 >= 4.6
#   LemonNote-Desktop-<版本>-linux-<架构>.AppImage  单文件，界面与核心都在里面；GTK 4 用系统的（不打包），
#                                                  最低要求 GTK 4.6 与构建机的 glibc（CI 在 Ubuntu 24.04 上构建：glibc 2.39）
#   SHA256SUMS-linux-desktop
# 程序目录里的 install-kind 文件（tarball / deb / rpm）告诉在线升级这是哪种安装方式。
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
LINUX="$ROOT/lemon-note-desktop/linux"
SERVICE="$ROOT/lemon-note-service"

ARCH=""
DOCKER=1
ONLY=()
SELFTEST=0
TEST_LANG=zh-CN
INSIDE=0
while [ $# -gt 0 ]; do
  case "$1" in
    --arch) ARCH="${2:-}"; shift ;;
    --no-docker) DOCKER=0 ;;
    --only) ONLY+=("${2:-}"); shift ;;
    --selftest) SELFTEST=1 ;;
    --lang) TEST_LANG="${2:-zh-CN}"; shift ;;
    --inside) INSIDE=1 ;;   # 内部用：在构建容器里执行编译与打包
    -h|--help) sed -n '2,30p' "$0"; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
  shift
done
[ ${#ONLY[@]} -gt 0 ] || ONLY=(tar deb rpm appimage)
for o in "${ONLY[@]}"; do
  case "$o" in tar|deb|rpm|appimage) ;; *) echo "--only 只能是 tar、deb、rpm 或 appimage" >&2; exit 2 ;; esac
done

# AppImage 工具：appimagetool 与 type2 运行时，固定版本（官方 GitHub Release），下载后核对 sha256
APPIMAGETOOL_VERSION=1.9.1
APPIMAGE_RUNTIME_VERSION=20251108
appimagetool_sha256() {
  case "$1" in
    x86_64) echo ed4ce84f0d9caff66f50bcca6ff6f35aae54ce8135408b3fa33abfc3cb384eb0 ;;
    aarch64) echo f0837e7448a0c1e4e650a93bb3e85802546e60654ef287576f46c71c126a9158 ;;
  esac
}
runtime_sha256() {
  case "$1" in
    x86_64) echo 2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d ;;
    aarch64) echo 00cbdfcf917cc6c0ff6d3347d59e0ca1f7f45a6df1a428a0d6d8a78664d87444 ;;
  esac
}
sha256_of() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }
# fetch_verified <地址> <文件> <sha256>：已有且校验对就复用，否则下载到临时文件、校验对了再改名
fetch_verified() {
  local url="$1" dst="$2" want="$3"
  if [ -f "$dst" ] && [ "$(sha256_of "$dst")" = "$want" ]; then return 0; fi
  mkdir -p "$(dirname "$dst")"
  echo "  下载 ${url}"
  curl -fsSL --retry 3 -o "$dst.part" "$url"
  local got
  got="$(sha256_of "$dst.part")"
  if [ "$got" != "$want" ]; then
    rm -f "$dst.part"
    echo "校验失败：${url}（sha256 ${got}，应为 ${want}）" >&2
    exit 1
  fi
  mv "$dst.part" "$dst"
  chmod +x "$dst"
}
want() { local x; for x in "${ONLY[@]}"; do [ "$x" = "$1" ] && return 0; done; return 1; }

# 内部架构名 x64 / arm64（镜像与缓存卷沿用），资产名用 x86_64 / aarch64
goarch_of() { [ "$1" = x64 ] && echo amd64 || echo arm64; }
rpmarch_of() { [ "$1" = x64 ] && echo x86_64 || echo aarch64; }
norm_arch() { case "$1" in x64|x86_64|amd64) echo x64 ;; arm64|aarch64) echo arm64 ;; *) return 1 ;; esac; }
native_arch() {
  local m
  if [ $DOCKER = 1 ] && [ $INSIDE = 0 ] && command -v docker >/dev/null 2>&1; then
    m="$(docker info --format '{{.Architecture}}' 2>/dev/null || true)"
  fi
  [ -n "${m:-}" ] || m="$(uname -m)"
  case "$m" in x86_64|amd64) echo x64 ;; aarch64|arm64) echo arm64 ;; *) echo "不支持的架构：$m" >&2; exit 1 ;; esac
}

# ---------- 版本（与其他平台共用 scripts/version.sh） ----------
. "$ROOT/scripts/lib.sh"
V="${LEMON_NOTE_VERSION:-$(ln_version)}"
V="${V#v}"
[ -n "$V" ] || { echo "无法确定版本号" >&2; exit 1; }
case "$V" in [0-9]*) ;; *) echo "版本号要以数字开头：${V}" >&2; exit 1 ;; esac
# deb 与 rpm 的版本号：预发布后缀用 ~ 排在正式版之前（0.2.0-beta.1 → 0.2.0~beta.1）
TILDE="~"
PKGV="${V//-/$TILDE}"

# build_appimage <临时目录> <组装好的程序目录> <目标架构 x86_64|aarch64> <输出文件> <输出目录>
# AppDir：AppRun → usr/lib/lemon-note/LemonNote（核心 lemon-note-core 在同目录），根目录放 .desktop、图标与 .DirIcon。
# 不打包 GTK：用系统的 GTK 4（与 deb / rpm 相同的最低要求）。在 AppImage 里运行时界面按 APPIMAGE / APPDIR
# 向核心报告 install_kind=appimage（不放 install-kind 文件）。
build_appimage() {
  local work="$1" app="$2" target="$3" dst="$4" out="$5"
  local dir="$work/AppDir" lib="$work/AppDir/usr/lib/lemon-note"
  mkdir -p "$lib" "$dir/usr/share"
  install -m 0755 "$app/LemonNote" "$lib/LemonNote"
  install -m 0755 "$app/lemon-note-core" "$lib/lemon-note-core"
  install -m 0644 "$app/LICENSE" "$lib/LICENSE"
  cp -R "$app/share/icons" "$dir/usr/share/"
  mkdir -p "$dir/usr/share/metainfo"
  cp "$app/share/metainfo/cn.lemonit.LemonNote.metainfo.xml" "$dir/usr/share/metainfo/cn.lemonit.LemonNote.appdata.xml"
  sed 's|@EXEC@|LemonNote|' "$LINUX/packaging/cn.lemonit.LemonNote.desktop" > "$dir/cn.lemonit.LemonNote.desktop"
  mkdir -p "$dir/usr/share/applications"
  cp "$dir/cn.lemonit.LemonNote.desktop" "$dir/usr/share/applications/"
  cp "$app/share/icons/hicolor/256x256/apps/cn.lemonit.LemonNote.png" "$dir/cn.lemonit.LemonNote.png"
  ln -s cn.lemonit.LemonNote.png "$dir/.DirIcon"
  cat > "$dir/AppRun" <<'APPRUN'
#!/bin/sh
# Lemon Note AppImage 入口：界面在 usr/lib/lemon-note，核心与它同目录（界面按自己的路径找核心）
HERE="$(dirname "$(readlink -f "$0")")"
exec "$HERE/usr/lib/lemon-note/LemonNote" "$@"
APPRUN
  chmod 0755 "$dir/AppRun"

  # 工具：appimagetool 按构建机架构，运行时按目标架构
  local host tools tool rt
  host="$(uname -m)"
  case "$host" in arm64) host=aarch64 ;; amd64) host=x86_64 ;; esac
  tools="${LN_TOOLS_DIR:-$out/.build/tools}"
  rt="$tools/runtime-$target-$APPIMAGE_RUNTIME_VERSION"
  fetch_verified "https://github.com/AppImage/type2-runtime/releases/download/$APPIMAGE_RUNTIME_VERSION/runtime-$target" "$rt" "$(runtime_sha256 "$target")"
  tool="${APPIMAGETOOL:-}"
  if [ -z "$tool" ]; then
    [ -n "$(appimagetool_sha256 "$host")" ] || { echo "没有 ${host} 版的 appimagetool，请用 APPIMAGETOOL 指定" >&2; exit 1; }
    tool="$tools/appimagetool-$host-$APPIMAGETOOL_VERSION.AppImage"
    fetch_verified "https://github.com/AppImage/appimagetool/releases/download/$APPIMAGETOOL_VERSION/appimagetool-$host.AppImage" "$tool" "$(appimagetool_sha256 "$host")"
  fi
  command -v file >/dev/null 2>&1 || { echo "appimagetool 需要 file 命令（apt install file）" >&2; exit 1; }
  # 容器与 CI 里通常没有 FUSE：工具自己解开运行；不联网查更新信息，不校验 AppStream（软件中心元数据只随包附带）
  rm -f "$dst"
  APPIMAGE_EXTRACT_AND_RUN=1 ARCH="$target" "$tool" --no-appstream --runtime-file "$rt" "$dir" "$dst" >"$work/appimagetool.log" 2>&1 || {
    cat "$work/appimagetool.log" >&2
    echo "appimagetool 失败" >&2
    exit 1
  }
  chmod 0755 "$dst"
}

# =====================================================================
# 第二段：在构建容器（或 --no-docker 的本机）里编译界面、组装、打包、自测
# =====================================================================
inside() {
  local arch="$1" out="$2" core="$3"
  local goarch rpmarch
  goarch="$(goarch_of "$arch")"
  rpmarch="$(rpmarch_of "$arch")"
  echo "编译界面（${arch}）…"
  (cd "$LINUX" && LEMON_NOTE_VERSION="$V" cargo build --release --locked)
  local bin="$LINUX/target/release/LemonNote"
  [ -x "$bin" ] || { echo "没有编出 ${bin}" >&2; exit 1; }

  local work
  work="$(mktemp -d)"
  local root="$work/root" app="$work/root/opt/lemon-note"
  mkdir -p "$app/share/applications" "$app/share/metainfo" "$root/usr/bin" "$root/usr/share/applications" \
    "$root/usr/share/metainfo" "$root/usr/share/doc/lemon-note-desktop"
  install -m 0755 "$bin" "$app/LemonNote"
  install -m 0755 "$core" "$app/lemon-note-core"
  install -m 0644 "$ROOT/LICENSE" "$app/LICENSE"
  install -m 0644 "$ROOT/LICENSE" "$root/usr/share/doc/lemon-note-desktop/copyright"
  local svg="$LINUX/packaging/cn.lemonit.LemonNote.svg" size
  for size in 16 22 24 32 48 64 128 256 512; do
    mkdir -p "$app/share/icons/hicolor/${size}x${size}/apps"
    rsvg-convert -w "$size" -h "$size" -o "$app/share/icons/hicolor/${size}x${size}/apps/cn.lemonit.LemonNote.png" "$svg"
  done
  mkdir -p "$app/share/icons/hicolor/scalable/apps"
  install -m 0644 "$svg" "$app/share/icons/hicolor/scalable/apps/cn.lemonit.LemonNote.svg"
  mkdir -p "$root/usr/share/icons"
  cp -R "$app/share/icons/hicolor" "$root/usr/share/icons/"
  sed 's|@EXEC@|lemon-note-desktop|' "$LINUX/packaging/cn.lemonit.LemonNote.desktop" > "$root/usr/share/applications/cn.lemonit.LemonNote.desktop"
  sed 's|@EXEC@|/opt/lemon-note/LemonNote|' "$LINUX/packaging/cn.lemonit.LemonNote.desktop" > "$app/share/applications/cn.lemonit.LemonNote.desktop"
  local today
  today="$(date -u +%Y-%m-%d)"
  sed -e "s|@VERSION@|$V|" -e "s|@DATE@|$today|" "$LINUX/packaging/cn.lemonit.LemonNote.metainfo.xml" > "$root/usr/share/metainfo/cn.lemonit.LemonNote.metainfo.xml"
  cp "$root/usr/share/metainfo/cn.lemonit.LemonNote.metainfo.xml" "$app/share/metainfo/"
  ln -s ../../opt/lemon-note/LemonNote "$root/usr/bin/lemon-note-desktop"
  chmod -R u+rwX,go+rX,go-w "$root"

  local base="LemonNote-Desktop-$V-linux-$rpmarch"
  if want tar; then
    echo "  ${base}.tar.gz"
    mkdir -p "$work/tar"
    cp -a "$app" "$work/tar/lemon-note"
    echo tarball > "$work/tar/lemon-note/install-kind"
    tar --owner=0 --group=0 --numeric-owner -C "$work/tar" -czf "$out/$base.tar.gz" lemon-note
  fi
  if want deb; then
    echo "  ${base}.deb"
    echo deb > "$app/install-kind"
    mkdir -p "$root/DEBIAN"
    local kb
    kb="$(du -sk --exclude=DEBIAN "$root" | cut -f1)"
    cat > "$root/DEBIAN/control" <<EOF
Package: lemon-note-desktop
Version: $PKGV
Section: text
Priority: optional
Architecture: $goarch
Installed-Size: $kb
Depends: libgtk-4-1 (>= 4.6)
Recommends: libpoppler-glib8, libgtk-4-media-gstreamer
Maintainer: LemonIT.CN <https://github.com/LemonITCN/lemon-note>
Homepage: https://github.com/LemonITCN/lemon-note
Description: Notes in local Markdown vaults or on a Lemon Note server
 Lemon Note opens any folder as a vault of Markdown notes, or connects to a
 Lemon Note server for real-time collaboration with offline editing.
EOF
    dpkg-deb --root-owner-group -Zxz --build "$root" "$out/$base.deb" >/dev/null
    rm -rf "$root/DEBIAN"
  fi
  if want rpm; then
    echo "  ${base}.rpm"
    echo rpm > "$app/install-kind"
    local top="$work/rpm"
    mkdir -p "$top/BUILD" "$top/RPMS" "$top/SOURCES" "$top/SPECS" "$top/SRPMS" "$top/BUILDROOT"
    sed "s|@VERSION@|$PKGV|" "$LINUX/packaging/lemon-note-desktop.spec" > "$top/SPECS/lemon-note-desktop.spec"
    # install-kind 也要进 rpm 的文件清单（/opt/lemon-note 整个目录已包含）
    rpmbuild -bb --quiet --target "$rpmarch" --define "_topdir $top" --define "ln_root $root" "$top/SPECS/lemon-note-desktop.spec" >/dev/null
    find "$top/RPMS" -name '*.rpm' -exec cp {} "$out/$base.rpm" \;
    [ -f "$out/$base.rpm" ] || { echo "rpmbuild 没有产出 rpm" >&2; exit 1; }
  fi
  rm -f "$app/install-kind"
  if want appimage; then
    echo "  ${base}.AppImage"
    build_appimage "$work" "$app" "$rpmarch" "$out/$base.AppImage" "$out"
  fi

  if [ $SELFTEST = 1 ]; then
    local dest="$out/selftest-$arch"
    rm -rf "$dest"
    echo "自测（${arch}，${TEST_LANG}）…"
    set +e
    timeout 900 xvfb-run -a -s "-screen 0 1600x1000x24" dbus-run-session -- \
      env GSK_RENDERER=cairo NO_AT_BRIDGE=1 GTK_A11Y=none "$app/LemonNote" --selftest-ui "$dest" --lang "$TEST_LANG" > "$work/selftest.log" 2>&1
    local code=$?
    set -e
    grep '^selftest:' "$work/selftest.log" | tail -n 5 || true
    cp "$work/selftest.log" "$dest/ui.log" 2>/dev/null || true
    if [ $code != 0 ]; then
      echo "自测没有全部通过（退出码 ${code}），截图与报告在 ${dest}" >&2
    else
      echo "自测完成，截图与报告在 ${dest}"
    fi
  fi
  rm -rf "$work"
}

if [ $INSIDE = 1 ]; then
  inside "$ARCH" "/out" "/out/.build/$ARCH/lemon-note-core"
  exit 0
fi

# =====================================================================
# 第一段：宿主机上编核心、准备构建镜像、调用第二段
# =====================================================================
case "$ARCH" in
  "") ARCHES=("$(native_arch)") ;;
  all) ARCHES=(x64 arm64) ;;
  *) a="$(norm_arch "$ARCH")" || { echo "--arch 只能是 x86_64、aarch64 或 all" >&2; exit 2; }; ARCHES=("$a") ;;
esac

OUT="${OUT:-$LINUX/dist}"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
echo "Lemon Note Linux 客户端 ${V}（${ARCHES[*]}），输出到 ${OUT}"

# ---------- 1. 核心 lemon-note-core（服务端同一个 lemon-note 程序，桌面模式是它的 desktop 子命令） ----------
for a in "${ARCHES[@]}"; do
  mkdir -p "$OUT/.build/$a"
  echo "编译核心（${a}）…"
  (cd "$SERVICE" && CGO_ENABLED=0 GOOS=linux GOARCH="$(goarch_of "$a")" go build -trimpath \
    -ldflags "$(ln_ldflags "$V")" \
    -o "$OUT/.build/$a/lemon-note-core" ./cmd/lemon-note)
done

# ---------- 2. 界面与打包 ----------
for a in "${ARCHES[@]}"; do
  if [ $DOCKER = 0 ]; then
    inside "$a" "$OUT" "$OUT/.build/$a/lemon-note-core"
    continue
  fi
  goarch="$(goarch_of "$a")"
  image="${LN_GTK_IMAGE:-lemon-note-gtk-build:$a}"
  if ! docker image inspect "$image" >/dev/null 2>&1; then
    echo "构建镜像 ${image} …"
    build_args=()
    [ -n "${APT_MIRROR:-}" ] && build_args+=(--build-arg "APT_MIRROR=$APT_MIRROR")
    [ -n "${RUSTUP_MIRROR:-}" ] && build_args+=(--build-arg "RUSTUP_MIRROR=$RUSTUP_MIRROR")
    [ -n "${CARGO_REGISTRY+x}" ] && build_args+=(--build-arg "CARGO_REGISTRY=$CARGO_REGISTRY")
    docker build --platform "linux/$goarch" ${build_args[@]+"${build_args[@]}"} -t "$image" \
      -f "$LINUX/docker/build.Dockerfile" "$LINUX/docker"
  fi
  inner=(--arch "$a" --lang "$TEST_LANG")
  for o in "${ONLY[@]}"; do inner+=(--only "$o"); done
  [ $SELFTEST = 1 ] && inner+=(--selftest)
  docker run --rm --platform "linux/$goarch" --name "ln-gtk-pkg-$a-$$" \
    -e LEMON_NOTE_VERSION="$V" -e CARGO_TERM_COLOR=never \
    -v "$ROOT":/work \
    -v "${LN_GTK_REGISTRY_VOLUME:-lemon-note-gtk-cargo-registry}":/usr/local/cargo/registry \
    -v "${LN_GTK_TARGET_VOLUME:-lemon-note-gtk-target-$a}":/work/lemon-note-desktop/linux/target \
    -v "$OUT":/out \
    "$image" bash /work/lemon-note-desktop/scripts/build-linux.sh --inside "${inner[@]}"
done

# ---------- 校验和 ----------
(
  cd "$OUT"
  shopt -s nullglob
  files=(LemonNote-Desktop-"$V"-linux-*.tar.gz LemonNote-Desktop-"$V"-linux-*.deb LemonNote-Desktop-"$V"-linux-*.rpm LemonNote-Desktop-"$V"-linux-*.AppImage)
  [ ${#files[@]} -gt 0 ] || exit 0
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "${files[@]}" > SHA256SUMS-linux-desktop
  else shasum -a 256 "${files[@]}" > SHA256SUMS-linux-desktop
  fi
)
echo "完成："
ls -l "$OUT"
