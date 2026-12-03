#!/usr/bin/env bash
# Lemon Note Linux 客户端构建与打包（docs/desktop.md §16，照 Lemi 的 lemi-desktop/scripts/build-linux.sh）。
#
# 编译核心 lemon-note-core（Go，就是服务端同一个 lemon-note 程序，CGO 关闭的静态程序）与界面 LemonNote
# （Rust + GTK 4，默认在构建容器里编），组装 /opt/lemon-note 布局，打出 .tar.gz、.deb（dpkg-deb）与 .rpm（rpmbuild），
# 可选在 Xvfb 里跑界面自测。在 macOS 或任何装了 Docker 的机器上都能跑；装好依赖的 Linux 上可以加 --no-docker 直接编。
#
# 用法：lemon-note-desktop/scripts/build-linux.sh [选项]
#   --arch x86_64|aarch64|all  目标架构（也认 x64 / amd64 / arm64；默认与 Docker 引擎 / 本机相同；all 两个都出，另一个架构在容器里靠模拟，很慢）
#   --no-docker            不用容器：本机需要 Rust、pkg-config、libgtk-4-dev、librsvg2-bin、dpkg-dev、rpm、Go
#   --only tar|deb|rpm     只出某一种包（可重复；默认三种都出）
#   --selftest             打包后用组装好的程序跑 LemonNote --selftest-ui（Xvfb），截图与 report.json 放在 <输出目录>/selftest-<架构>/
#   --lang zh-CN|en        自测的界面语言（默认 zh-CN）
# 环境变量：
#   LEMON_NOTE_VERSION  版本号（默认 scripts/version.sh）
#   OUT                 输出目录（默认 lemon-note-desktop/linux/dist，已在 .gitignore）
#   LN_GTK_IMAGE        构建镜像（默认 lemon-note-gtk-build:<x64|arm64>；不存在时用 lemon-note-desktop/linux/docker/build.Dockerfile 构建）
#   APT_MIRROR / RUSTUP_MIRROR / CARGO_REGISTRY  构建镜像用的软件源（见 Dockerfile）
#   LN_GTK_REGISTRY_VOLUME / LN_GTK_TARGET_VOLUME  缓存卷（默认 lemon-note-gtk-cargo-registry、lemon-note-gtk-target-<x64|arm64>）
#   GOPROXY             同 go
#
# 产物（<输出目录>/，资产名 LemonNote-Desktop-<版本>-linux-<x86_64|aarch64>.<扩展名>，与服务器带界面版的
# LemonNote-<版本>-linux-* 与 lemon-note_<版本>_<架构>.deb 区分）：
#   LemonNote-Desktop-<版本>-linux-<架构>.tar.gz  解压即用：lemon-note/LemonNote、lemon-note/lemon-note-core、share/（图标、.desktop、AppStream）
#   LemonNote-Desktop-<版本>-linux-<架构>.deb     包名 lemon-note-desktop，装到 /opt/lemon-note，/usr/bin/lemon-note-desktop、菜单项、图标；依赖 libgtk-4-1 (>= 4.6)
#   LemonNote-Desktop-<版本>-linux-<架构>.rpm     同上；依赖 gtk4 >= 4.6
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
[ ${#ONLY[@]} -gt 0 ] || ONLY=(tar deb rpm)
for o in "${ONLY[@]}"; do
  case "$o" in tar|deb|rpm) ;; *) echo "--only 只能是 tar、deb 或 rpm" >&2; exit 2 ;; esac
done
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
  files=(LemonNote-Desktop-"$V"-linux-*.tar.gz LemonNote-Desktop-"$V"-linux-*.deb LemonNote-Desktop-"$V"-linux-*.rpm)
  [ ${#files[@]} -gt 0 ] || exit 0
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "${files[@]}" > SHA256SUMS-linux-desktop
  else shasum -a 256 "${files[@]}" > SHA256SUMS-linux-desktop
  fi
)
echo "完成："
ls -l "$OUT"
