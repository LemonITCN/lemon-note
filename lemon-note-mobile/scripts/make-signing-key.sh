#!/usr/bin/env bash
# 生成安卓发布签名密钥（PKCS12，有效期 30 年）。生成后把 keystore 的 base64 与口令存进仓库 Secrets：
#   LEMON_NOTE_KEYSTORE_B64、LEMON_NOTE_KEYSTORE_PASSWORD、LEMON_NOTE_KEY_ALIAS（默认 lemon-note）
# 构建时（CI）解出到文件并设置 LEMON_NOTE_KEYSTORE=<文件路径>，app/build.gradle.kts 就会用它签名。
# 密钥文件不要提交进仓库。
set -euo pipefail
OUT="${1:-lemon-note-release.p12}"
ALIAS="${LEMON_NOTE_KEY_ALIAS:-lemon-note}"
if [ -e "${OUT}" ]; then
  echo "${OUT} 已存在，不覆盖" >&2
  exit 1
fi
read -r -s -p "设置密钥口令：" PASS; echo
keytool -genkeypair -v -storetype PKCS12 -keystore "${OUT}" -alias "${ALIAS}" -keyalg RSA -keysize 4096 -validity 10950 \
  -storepass "${PASS}" -keypass "${PASS}" -dname "CN=Lemon Note, O=LemonIT, C=CN"
echo "已生成 ${OUT}。存进 Secrets："
echo "  LEMON_NOTE_KEYSTORE_B64=\$(base64 < ${OUT})"
echo "  LEMON_NOTE_KEYSTORE_PASSWORD=<口令>  LEMON_NOTE_KEY_ALIAS=${ALIAS}"
