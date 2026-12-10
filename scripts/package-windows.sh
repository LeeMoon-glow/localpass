#!/usr/bin/env bash
# 构建 Windows 安装包（NSIS .exe）
#
# 前置（macOS 交叉编译）：
#   brew install mingw-w64 makensis
# 前置（Windows 本机构建）：安装 Go、Node、NSIS，并把 makensis 加入 PATH
#
# 用法：
#   ./scripts/package-windows.sh                # windows/amd64 + NSIS 安装包
#   ./scripts/package-windows.sh --arch arm64   # windows/arm64
#
# 产物：dist/LocalPass-<version>-windows-<arch>-setup.exe
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

ARCH="amd64"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch) ARCH="${2:-}"; shift 2 ;;
    -h|--help) sed -n '2,14p' "$0"; exit 0 ;;
    *) echo "未知参数: $1" >&2; exit 2 ;;
  esac
done

case "$ARCH" in
  amd64|arm64) ;;
  *) echo "--arch 只能是 amd64 / arm64" >&2; exit 2 ;;
esac

# 前置检查：Wails 在 Windows 目标上仍然需要 CGO（webview2loader），
# 缺 mingw 会以一堆 C 链接错误的形式失败，这里提前拦下来。
if ! command -v makensis >/dev/null 2>&1; then
  echo "缺少 makensis：brew install makensis  （否则只能出 .exe，出不了安装包）" >&2
  exit 1
fi
if ! command -v x86_64-w64-mingw32-gcc >/dev/null 2>&1 && [[ "$(uname -s)" == "Darwin" ]]; then
  echo "缺少 mingw-w64：brew install mingw-w64" >&2
  exit 1
fi

VERSION="$(sed -n 's/^const appVersion = "\(.*\)".*/\1/p' main.go | head -1)"
echo "==> 版本 ${VERSION}，目标 windows/${ARCH}"

# 版本注入：wails 把 info.productVersion 写进 exe 资源与 NSIS 脚本
WAILS_JSON="wails.json"
BACKUP="$(mktemp)"
cp "$WAILS_JSON" "$BACKUP"
restore() { cp "$BACKUP" "$WAILS_JSON"; rm -f "$BACKUP"; }
trap restore EXIT INT TERM

python3 - "$WAILS_JSON" "$VERSION" <<'PY'
import json, sys
path, ver = sys.argv[1], sys.argv[2]
with open(path, encoding="utf-8") as f:
    cfg = json.load(f)
info = cfg.get("info") or {}
info["productVersion"] = ver
info.setdefault("companyName", "LocalPass")
info.setdefault("productName", "LocalPass")
cfg["info"] = info
with open(path, "w", encoding="utf-8") as f:
    json.dump(cfg, f, ensure_ascii=False, indent=2)
    f.write("\n")
PY

echo "==> 编译 + NSIS 打包"
CGO_ENABLED=1 wails build -platform "windows/$ARCH" -nsis -clean

EXE="$(ls build/bin/*installer*.exe 2>/dev/null | head -1)"
if [[ -z "$EXE" ]]; then
  # 没出安装包时退化成裸 exe，至少能交付
  EXE="$(ls build/bin/*.exe 2>/dev/null | head -1)"
fi
if [[ -z "$EXE" ]]; then
  echo "没找到 Windows 产物" >&2
  exit 1
fi

mkdir -p dist
OUT="dist/LocalPass-${VERSION}-windows-${ARCH}-setup.exe"
cp "$EXE" "$OUT"
echo "==> 完成: $OUT ($(du -h "$OUT" | cut -f1))"
echo "    提示：未做 Authenticode 签名，SmartScreen 会告警；正式分发需 EV/OV 代码签名证书并 signtool 签名"
