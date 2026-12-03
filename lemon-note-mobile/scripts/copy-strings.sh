#!/bin/sh
# Xcode 构建阶段「复制文案」：把核心的文案文件（网页版词条 + 客户端通用 + iOS 专属）放进应用包的 strings/，
# 核心 core.strings 就绪前界面用它兜底（docs/desktop.md §12.2、§19.3）。
set -eu
SRC="${PROJECT_DIR}/../../lemon-note-service/internal/desktop/strings"
DST="${TARGET_BUILD_DIR}/${UNLOCALIZED_RESOURCES_FOLDER_PATH}/strings"
mkdir -p "${DST}"
for f in web.zh-CN.json web.en.json desktop.zh-CN.json desktop.en.json ios.zh-CN.json ios.en.json; do
  if [ -f "${SRC}/${f}" ]; then cp -f "${SRC}/${f}" "${DST}/${f}"; fi
done
