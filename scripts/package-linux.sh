#!/usr/bin/env bash
# 构建 Linux 包（.deb），在 Ubuntu 22.04 容器里交叉编译（WebKitGTK 版本敏感，不建议 macOS 上直接编）
#
# 前置：Docker（macOS 上装 Docker Desktop 即可）
#
# 用法：
#   ./scripts/package-linux.sh                  # amd64 deb
#   ./scripts/package-linux.sh --no-docker      # 在 Linux 本机直接构建（需已装依赖）
#
# 产物：dist/localpass_<version>_amd64.deb
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

USE_DOCKER=1
while [[ $# -gt 0 ]]; do
  case "$1" in
    --no-docker) USE_DOCKER=0; shift ;;
    -h|--help) sed -n '2,12p' "$0"; exit 0 ;;
    *) echo "未知参数: $1" >&2; exit 2 ;;
  esac
done

VERSION="$(sed -n 's/^const appVersion = "\(.*\)".*/\1/p' main.go | head -1)"
echo "==> 版本 ${VERSION}"
mkdir -p dist

if [[ "$USE_DOCKER" == "1" ]]; then
  if ! command -v docker >/dev/null 2>&1; then
    echo "缺少 docker" >&2
    exit 1
  fi
  echo "==> 在 ubuntu:22.04 容器内构建（webkit2gtk-4.0 + Go 1.25 + Node 22）"
  docker run --rm \
    -v "$ROOT:/src" -v "$ROOT/dist:/out" \
    -e VERSION="$VERSION" \
    -e DEBIAN_FRONTEND=noninteractive \
    ubuntu:22.04 bash -lc '
      set -euo pipefail
      apt-get update -qq
      apt-get install -y -qq --no-install-recommends \
        build-essential pkg-config ca-certificates curl xz-utils git \
        libgtk-3-dev libwebkit2gtk-4.0-dev dpkg-dev >/dev/null
      curl -fsSL https://go.dev/dl/go1.25.0.linux-amd64.tar.gz | tar -C /usr/local -xz
      export PATH=/usr/local/go/bin:$PATH GOPATH=/root/go
      curl -fsSL https://deb.nodesource.com/setup_22.x | bash - >/dev/null
      apt-get install -y -qq nodejs >/dev/null
      export PATH=/root/go/bin:$PATH
      go install github.com/wailsapp/wails/v2/cmd/wails@v2.13.0
      cd /src
      wails build -platform linux/amd64 -tags webkit2_40 -clean
      BIN=$(find build/bin -maxdepth 1 -type f -name 'localPass*' | head -1)
      test -n "$BIN"
      PKG=/tmp/pkg
      rm -rf $PKG
      mkdir -p $PKG/DEBIAN $PKG/usr/bin $PKG/usr/share/applications \
               $PKG/usr/share/icons/hicolor/256x256/apps
      cp "$BIN" $PKG/usr/bin/localpass
      chmod 755 $PKG/usr/bin/localpass
      cp /src/build/appicon.png $PKG/usr/share/icons/hicolor/256x256/apps/localpass.png
      cat > $PKG/usr/share/applications/localpass.desktop <<DESK
[Desktop Entry]
Name=LocalPass
Comment=本地加密密码库
Exec=localpass
Icon=localpass
Terminal=false
Type=Application
Categories=Utility;Security;
DESK
      cat > $PKG/DEBIAN/control <<CTRL
Package: localpass
Version: $VERSION
Section: utils
Priority: optional
Architecture: amd64
Depends: libgtk-3-0, libwebkit2gtk-4.0-37
Maintainer: LeeMoon <sizhang215@gmail.com>
Description: LocalPass - encrypted local password vault
 A local-first encrypted password manager with browser extension support.
CTRL
      dpkg-deb --build $PKG /out/localpass_${VERSION}_amd64.deb >/dev/null
      echo "==> 容器内打包完成"
    '
  echo "==> 完成: dist/localpass_${VERSION}_amd64.deb ($(du -h "dist/localpass_${VERSION}_amd64.deb" | cut -f1))"
  dpkg-deb -I "dist/localpass_${VERSION}_amd64.deb" | sed -n "1,12p" || true
else
  echo "==> 本机构建（需要 libgtk-3-dev libwebkit2gtk-4.0-dev nodejs go wails dpkg-deb）"
  wails build -platform linux/amd64 -tags webkit2_40 -clean
  # 用 find 而不是 ls：ls 找不到匹配时返回非 0，配合 set -e 会让脚本「无声退出」，
  # 只剩一句 exit code 1，很难查。
  BIN="$(find build/bin -maxdepth 1 -type f -name 'localPass*' | head -1)"
  if [[ -z "${BIN}" ]]; then
    echo "没找到 Linux 产物" >&2
    exit 1
  fi
  PKG="$(mktemp -d)"
  mkdir -p "${PKG}/DEBIAN" "${PKG}/usr/bin" "${PKG}/usr/share/applications" \
           "${PKG}/usr/share/icons/hicolor/256x256/apps"
  cp "${BIN}" "${PKG}/usr/bin/localpass"
  chmod 755 "${PKG}/usr/bin/localpass"
  cp build/appicon.png "${PKG}/usr/share/icons/hicolor/256x256/apps/localpass.png"
  cat > "${PKG}/usr/share/applications/localpass.desktop" <<DESK
[Desktop Entry]
Name=LocalPass
Comment=本地加密密码库
Exec=localpass
Icon=localpass
Terminal=false
Type=Application
Categories=Utility;Security;
DESK
  cat > "${PKG}/DEBIAN/control" <<CTRL
Package: localpass
Version: ${VERSION}
Section: utils
Priority: optional
Architecture: amd64
Depends: libgtk-3-0, libwebkit2gtk-4.0-37
Maintainer: LeeMoon <sizhang215@gmail.com>
Description: LocalPass - encrypted local password vault
 A local-first encrypted password manager with browser extension support.
CTRL
  dpkg-deb --build "${PKG}" "dist/localpass_${VERSION}_amd64.deb" >/dev/null
  rm -rf "${PKG}"
  echo "==> 完成 dist/localpass_${VERSION}_amd64.deb ($(du -h "dist/localpass_${VERSION}_amd64.deb" | cut -f1))"
fi
