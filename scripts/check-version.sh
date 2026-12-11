#!/usr/bin/env bash
# 校验版本号一致性。
#
# 唯一真源是 main.go 的 appVersion：桌面端版本、扩展版本、安装包文件名、DMG 卷标都从它派生。
# 这个脚本把「真源」和「需要跟着改的地方」对一遍，CI 在打包前跑它，避免出现
# 「tag 是 v2.1.16、app 里还写 2.1.15、扩展还是 2.1.14」这种三处打架的发布。
#
# 用法：
#   ./scripts/check-version.sh              # 只校验仓库内部一致性
#   ./scripts/check-version.sh v2.1.15      # 额外校验期望版本（CI 传 tag；不像版本号则忽略）
#
# 退出码：0 一致 / 1 不一致
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"

fail() {
  echo "❌ $*" >&2
  exit 1
}

# 1. main.go:const appVersion = "x.y.z"
APP_VERSION="$(sed -n 's/^const appVersion = "\([^"]*\)".*/\1/p' main.go | head -1)"
[[ -n "${APP_VERSION}" ]] || fail "无法从 main.go 解析 appVersion"

# 2. 浏览器扩展 manifest.json 的 version（Chrome 要求纯数字点分，不能带 v）
EXT_VERSION="$(python3 - <<'PY'
import json, sys
try:
    with open("browser-extension/manifest.json", encoding="utf-8") as f:
        print(json.load(f).get("version", ""))
except Exception as e:  # noqa: BLE001
    print("", end="")
    sys.stderr.write(f"manifest.json 解析失败: {e}\n")
PY
)"
[[ -n "${EXT_VERSION}" ]] || fail "无法从 browser-extension/manifest.json 解析 version"

echo "==> main.go appVersion      : ${APP_VERSION}"
echo "==> extension manifest      : ${EXT_VERSION}"

[[ "${APP_VERSION}" == "${EXT_VERSION}" ]] || fail "扩展版本号与 appVersion 不一致（${EXT_VERSION} ≠ ${APP_VERSION}），改 browser-extension/manifest.json"

# 3. 期望版本（一般来自 git tag）
EXPECTED="${1:-}"
EXPECTED="${EXPECTED#v}"   # v2.1.15 -> 2.1.15
if [[ -n "${EXPECTED}" && "${EXPECTED}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "==> 期望版本（tag/dispatch） : ${EXPECTED}"
  [[ "${EXPECTED}" == "${APP_VERSION}" ]] || fail "tag 是 ${EXPECTED}，但 main.go 的 appVersion 是 ${APP_VERSION}；先把版本号改对再发版"
fi

# 4. README 里写的版本号只做提示，不阻断（文档滞后不该挡住发布）
#    英文版是默认入口（Version: **x.y.z**），中文版是 当前版本：**x.y.z**
for f in README.md README.zh-CN.md; do
  [[ -f "${f}" ]] || continue
  v="$(sed -n -e 's/.*当前版本：\*\*\([0-9][^*]*\)\*\*.*/\1/p' \
                -e 's/^Version: \*\*\([0-9][^*]*\)\*\*.*/\1/p' "${f}" | head -1)"
  if [[ -n "${v}" && "${v}" != "${APP_VERSION}" ]]; then
    echo "::warning::${f} 写着 ${v}，与 appVersion ${APP_VERSION} 不一致（不阻断，记得改）"
  fi
done

echo "✅ 版本一致：${APP_VERSION}"
