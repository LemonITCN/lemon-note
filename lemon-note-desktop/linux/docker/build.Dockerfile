# Lemon Note Linux 客户端的构建与自测镜像（镜像名 lemon-note-gtk-build:<架构>）。
#
# 本机（macOS）没有 GTK，Linux 界面一律在这个镜像里编译、打包与离屏自测：
#   Ubuntu 22.04 + GTK 4.6 开发包 + Rust 工具链 + Xvfb + D-Bus + 中文字体，
#   另装 Poppler-GLib（PDF 预览，运行时按需加载）与 GTK 的 GStreamer 媒体后端（音视频预览），只用于自测。
# 用 22.04：GTK 4.6 是客户端要求的最低版本（编译期就能发现用了新接口），glibc 2.35 编出来的程序在
# Ubuntu 22.04+、Debian 12+、Fedora 36+ 上都能运行。
#
# 镜像源：apt 用阿里云，rustup 用清华，crates 用 rsproxy（cargo 配置写在镜像里，源名 mirror）。
#   APT_MIRROR     apt 源前缀，默认 https://mirrors.aliyun.com
#   RUSTUP_MIRROR  rustup 源，默认 https://mirrors.tuna.tsinghua.edu.cn/rustup
#   CARGO_REGISTRY crates 源（sparse 索引地址），默认 rsproxy；设为空串用 crates.io
FROM docker.1panel.live/library/ubuntu:22.04

ARG APT_MIRROR=https://mirrors.aliyun.com
ARG RUSTUP_MIRROR=https://mirrors.tuna.tsinghua.edu.cn/rustup
ENV DEBIAN_FRONTEND=noninteractive \
    LANG=C.UTF-8 \
    LC_ALL=C.UTF-8

RUN set -eux; \
    src=/etc/apt/sources.list; \
    cp "$src" /tmp/orig.sources; \
    use() { sed -e "s@http://ports.ubuntu.com@$1@g" -e "s@http://archive.ubuntu.com@$1@g" -e "s@http://security.ubuntu.com@$1@g" /tmp/orig.sources > "$src"; }; \
    case "$APT_MIRROR" in \
      https://*) \
        boot="$(echo "$APT_MIRROR" | sed 's@^https://@http://@')"; \
        use "$boot"; \
        grep -E '^deb .* jammy main' "$src" | head -n1 > /tmp/main.list; \
        cp /tmp/main.list "$src"; \
        apt-get update; \
        apt-get install -y --no-install-recommends ca-certificates; \
        ;; \
    esac; \
    use "$APT_MIRROR"; \
    apt-get update; \
    apt-get install -y --no-install-recommends \
      ca-certificates build-essential pkg-config curl git file xz-utils \
      libgtk-4-dev \
      libpoppler-glib8 libgtk-4-media-gstreamer gstreamer1.0-plugins-base gstreamer1.0-plugins-good \
      xvfb xauth dbus dbus-x11 at-spi2-core \
      fonts-noto-cjk fonts-dejavu-core fonts-cantarell \
      librsvg2-bin dpkg-dev fakeroot rpm procps; \
    use "https://mirrors.aliyun.com"; \
    rm -f /tmp/orig.sources; \
    rm -rf /var/lib/apt/lists/*

ENV RUSTUP_HOME=/usr/local/rustup \
    CARGO_HOME=/usr/local/cargo \
    PATH=/usr/local/cargo/bin:$PATH

RUN set -eux; \
    export RUSTUP_DIST_SERVER="$RUSTUP_MIRROR" RUSTUP_UPDATE_ROOT="$RUSTUP_MIRROR/rustup"; \
    arch="$(uname -m)"; \
    curl -fsSL -o /tmp/rustup-init "${RUSTUP_UPDATE_ROOT}/dist/${arch}-unknown-linux-gnu/rustup-init"; \
    chmod +x /tmp/rustup-init; \
    /tmp/rustup-init -y --no-modify-path --profile minimal --default-toolchain stable -c clippy; \
    rm /tmp/rustup-init; \
    rustc --version; cargo --version

ENV RUSTUP_DIST_SERVER=https://mirrors.tuna.tsinghua.edu.cn/rustup \
    RUSTUP_UPDATE_ROOT=https://mirrors.tuna.tsinghua.edu.cn/rustup/rustup

ARG CARGO_REGISTRY=sparse+https://rsproxy.cn/index/
RUN mkdir -p "$CARGO_HOME" && \
    if [ -n "$CARGO_REGISTRY" ]; then printf '%s\n' \
      '[source.crates-io]' \
      'replace-with = "mirror"' \
      '[source.mirror]' \
      "registry = \"$CARGO_REGISTRY\"" \
      '[net]' \
      'git-fetch-with-cli = true' \
      > "$CARGO_HOME/config.toml"; fi

WORKDIR /src
