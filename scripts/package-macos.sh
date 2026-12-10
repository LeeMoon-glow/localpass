#!/usr/bin/env bash
# 构建 macOS 安装包（.app + .dmg）
#
# 用法：
#   ./scripts/package-macos.sh                        # universal(arm64+x86_64) + dmg，adhoc 签名
#   ./scripts/package-macos.sh --arch arm64           # 只出 arm64
#   ./scripts/package-macos.sh --sign "Developer ID Application: Foo (TEAMID)"
#   ./scripts/package-macos.sh --sign "..." --notarize   # 需要 APPLE_ID / APPLE_TEAM_ID / APPLE_APP_PASSWORD
#
# 产物：dist/LocalPass-<version>-<arch>.dmg
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"

ARCH="universal"
MAKE_DMG=1
SIGN_IDENTITY=""
NOTARIZE=0
PRODUCT="LocalPass"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch) ARCH="${2:-}"; shift 2 ;;
    --no-dmg) MAKE_DMG=0; shift ;;
    --sign) SIGN_IDENTITY="${2:-}"; shift 2 ;;
    --notarize) NOTARIZE=1; shift ;;
    -h|--help) sed -n '2,12p' "$0"; exit 0 ;;
    *) echo "未知参数: $1" >&2; exit 2 ;;
  esac
done

case "${ARCH}" in
  universal|arm64|amd64) ;;
  *) echo "--arch 只能是 universal / arm64 / amd64" >&2; exit 2 ;;
esac

# 版本号唯一来源：main.go 的 appVersion。安装包名、Info.plist、DMG 卷标都从它派生，
# 避免「app 里写 2.1.3、安装包叫 1.0.0」这种对不上的情况。
VERSION="$(sed -n 's/^const appVersion = "\(.*\)".*/\1/p' main.go | head -1)"
if [[ -z "${VERSION}" ]]; then
  echo "无法从 main.go 解析 appVersion" >&2
  exit 1
fi
echo "==> 版本 ${VERSION} / 架构 ${ARCH}"

# wails 从 wails.json 的 info.productVersion 取 CFBundleShortVersionString。
# 构建期临时注入，退出时恢复，保证工作区不被弄脏。
WAILS_JSON="wails.json"
BACKUP="$(mktemp)"
cp "${WAILS_JSON}" "${BACKUP}"
restore() { cp "${BACKUP}" "${WAILS_JSON}"; rm -f "${BACKUP}"; }
trap restore EXIT INT TERM

python3 - "${WAILS_JSON}" "${VERSION}" <<'PY'
import json, sys
path, ver = sys.argv[1], sys.argv[2]
with open(path, encoding="utf-8") as f:
    cfg = json.load(f)
info = cfg.get("info") or {}
info["productVersion"] = ver
cfg["info"] = info
with open(path, "w", encoding="utf-8") as f:
    json.dump(cfg, f, ensure_ascii=False, indent=2)
    f.write("\n")
PY

echo "==> 编译（平台 darwin/${ARCH}）"
wails build -platform "darwin/${ARCH}" -clean

APP="$(ls -d build/bin/*.app | head -1)"
if [[ -z "${APP}" ]]; then
  echo "没找到构建产物 .app" >&2
  exit 1
fi

PLIST="${APP}/Contents/Info.plist"
# 兜底：即使 wails 的版本注入失效，这里也把版本写对
/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString ${VERSION}" "${PLIST}"
/usr/libexec/PlistBuddy -c "Set :CFBundleVersion ${VERSION}" "${PLIST}"
# wails 默认把 CFBundleName 设成小写工程名，Dock 与「关于本机」里会显示 localpass
/usr/libexec/PlistBuddy -c "Set :CFBundleName ${PRODUCT}" "${PLIST}" 2>/dev/null || \
  /usr/libexec/PlistBuddy -c "Add :CFBundleName string ${PRODUCT}" "${PLIST}"
/usr/libexec/PlistBuddy -c "Set :CFBundleDisplayName ${PRODUCT}" "${PLIST}" 2>/dev/null || \
  /usr/libexec/PlistBuddy -c "Add :CFBundleDisplayName string ${PRODUCT}" "${PLIST}"
echo "==> Info.plist: $(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "${PLIST}") / $(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "${PLIST}") / $(/usr/libexec/PlistBuddy -c 'Print :CFBundleName' "${PLIST}")"

if [[ -n "${SIGN_IDENTITY}" ]]; then
  echo "==> 代码签名（Developer ID + hardened runtime + timestamp）"
  codesign --force --options runtime --timestamp --sign "${SIGN_IDENTITY}" "${APP}"
else
  # 上面改过 Info.plist，wails 自带的 adhoc 签名已经和 plist 不一致了。
  # 必须重签：否则 arm64 上内核会拒绝执行，用户看到的是「已损坏」而不是「未验证的开发者」，
  # 而且 xattr 去掉隔离属性也救不回来（签名字节本身不成立）。
  echo "==> 未指定 --sign：用 adhoc 重签（改过 Info.plist 后必须重签）"
  codesign --force --sign - "${APP}"
fi
echo "==> 校验签名"
codesign --verify --strict --verbose=2 "${APP}" 2>&1 | tail -2
if ! codesign --verify --strict "${APP}" 2>/dev/null; then
  echo "签名校验失败：包在别的机器上会被判为「已损坏」" >&2
  exit 1
fi

mkdir -p dist

if [[ "${MAKE_DMG}" == "1" ]]; then
  DMG="dist/${PRODUCT}-${VERSION}-${ARCH}.dmg"
  STAGE="$(mktemp -d)"
  # DMG 里用产品名，别让用户看到小写的 localpass.app
  cp -R "${APP}" "${STAGE}/${PRODUCT}.app"
  ln -s /Applications "${STAGE}/Applications"
  # 包里带一份首次打开说明：未公证的包下载后一定被 Gatekeeper 拦，
  # 不写清楚用户会以为是文件坏了（「已损坏，无法打开」）。
  cat > "${STAGE}/首次打开说明.txt" <<'TXT'
LocalPass 是本地自签（未做 Apple 公证）的包。从网络下载后首次打开，macOS 会拦下并提示
「已损坏，无法打开」或「无法验证开发者」——这是 Gatekeeper 对未公证应用的统一处理，
不是文件损坏。

安装：把 LocalPass.app 拖到 Applications 文件夹。

首次打开（二选一）：

1. 终端执行（最稳）
   xattr -dr com.apple.quarantine /Applications/LocalPass.app
   open /Applications/LocalPass.app

2. 访达 -> 应用程序 -> 右键 LocalPass -> 打开 -> 弹窗里再点一次「打开」

之后即可正常双击启动。数据都在 ~/.localpass，覆盖安装不会清空密码库。
TXT
  echo "==> 打包 DMG"
  rm -f "${DMG}"
  hdiutil create -quiet -volname "${PRODUCT} ${VERSION}" -srcfolder "${STAGE}" \
    -fs HFS+ -format UDZO -ov "${DMG}"
  rm -rf "${STAGE}"
  echo "==> 校验 DMG"
  hdiutil verify "${DMG}" | tail -1

  if [[ "${NOTARIZE}" == "1" ]]; then
    : "${APPLE_ID:?--notarize 需要环境变量 APPLE_ID}"
    : "${APPLE_TEAM_ID:?--notarize 需要环境变量 APPLE_TEAM_ID}"
    : "${APPLE_APP_PASSWORD:?--notarize 需要环境变量 APPLE_APP_PASSWORD（App 专用密码）}"
    echo "==> 提交公证（等待结果）"
    xcrun notarytool submit "${DMG}" \
      --apple-id "${APPLE_ID}" --team-id "${APPLE_TEAM_ID}" \
      --password "${APPLE_APP_PASSWORD}" --wait
    echo "==> Staple 公证票据"
    xcrun stapler staple "${APP}" || true
    xcrun stapler staple "${DMG}"
    spctl -a -vv "${APP}" || true
  fi
  echo "==> 完成 ${DMG} ($(du -h "${DMG}" | cut -f1))"
else
  echo "==> 完成 ${APP}"
fi
