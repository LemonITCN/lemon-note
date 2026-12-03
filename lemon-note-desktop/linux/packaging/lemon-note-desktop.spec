# Lemon Note Linux 客户端的 RPM 描述。只打包 lemon-note-desktop/scripts/build-linux.sh 组装好的文件，不在这里编译：
# rpmbuild -bb --target <架构> --define "_topdir <目录>" --define "ln_root <组装目录>" lemon-note-desktop.spec
# @VERSION@ 由构建脚本替换（预发布后缀写成 ~，例如 0.2.0~beta.1）。

Name:           lemon-note-desktop
Version:        @VERSION@
Release:        1
Summary:        Notes in local Markdown vaults or on a Lemon Note server
License:        MIT
URL:            https://github.com/LemonITCN/lemon-note
# 界面只链接 GTK 4 及其依赖；核心 lemon-note-core 是静态链接的 Go 程序。
# Poppler-GLib（PDF 预览）与 GTK 的 GStreamer 媒体后端（音视频预览）运行时按需加载，没有时只给「用默认程序打开」。
AutoReqProv:    no
Requires:       gtk4 >= 4.6
Recommends:     poppler-glib

%global debug_package %{nil}
%global _build_id_links none
%global __os_install_post %{nil}

%description
Lemon Note opens any folder as a vault of Markdown notes, or connects to a
Lemon Note server for real-time collaboration with offline editing.

%install
mkdir -p %{buildroot}
cp -a %{ln_root}/. %{buildroot}/

%files
/opt/lemon-note
/usr/bin/lemon-note-desktop
/usr/share/applications/cn.lemonit.LemonNote.desktop
/usr/share/metainfo/cn.lemonit.LemonNote.metainfo.xml
/usr/share/icons/hicolor/*/apps/cn.lemonit.LemonNote.*
%license /usr/share/doc/lemon-note-desktop/copyright
