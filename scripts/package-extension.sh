#!/usr/bin/env bash
# 打包浏览器扩展为可分发 zip。
#
# 用法： ./scripts/package-extension.sh
# 产物： dist/LocalPass-Extension-<version>.zip
#
# 装法两种：解压后「加载已解压的扩展程序」；或拖 zip 进 chrome://extensions（企业策略分发用 zip）。
# 注意：zip 内必须是扩展根目录（manifest.json 在顶层），不能多包一层文件夹。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"

SRC="browser-extension"
[[ -f "${SRC}/manifest.json" ]] || { echo "缺少 ${SRC}/manifest.json" >&2; exit 1; }

# 版本号先对齐（扩展 manifest 的 version 必须等于 main.go 的 appVersion）
./scripts/check-version.sh >/dev/null

VERSION="$(sed -n 's/^const appVersion = "\([^"]*\)".*/\1/p' main.go | head -1)"
OUT="dist/LocalPass-Extension-${VERSION}.zip"

command -v zip >/dev/null 2>&1 || { echo "缺少 zip 命令" >&2; exit 1; }

mkdir -p dist
rm -f "${OUT}"

# -x 掉 macOS 的垃圾文件与隐藏目录，避免审核/加载时报「无法加载扩展」
(
  cd "${SRC}"
  zip -rq "${ROOT}/${OUT}" . \
    -x '*.DS_Store' \
    -x '__MACOSX/*' \
    -x '.git/*' \
    -x 'test/*'
)

# 结构校验：manifest 必须在顶层，图标与三个脚本缺一不可
LIST="$(unzip -Z1 "${OUT}")"
for f in manifest.json background.js chan.js content_script.js popup.html popup.js icons/128.png; do
  grep -qx "${f}" <<<"${LIST}" || { echo "zip 里缺少 ${f}（检查是否多套了一层目录）" >&2; exit 1; }
done

SIZE="$(du -h "${OUT}" | cut -f1)"
echo "==> 完成 ${OUT} (${SIZE})"
echo "    版本 ${VERSION} / $(grep -c . <<<"${LIST}") 个文件"
if command -v shasum >/dev/null 2>&1; then
  echo "    sha256 $(shasum -a 256 "${OUT}" | cut -d' ' -f1)"
else
  echo "    sha256 $(sha256sum "${OUT}" | cut -d' ' -f1)"
fi
