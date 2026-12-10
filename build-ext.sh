#!/bin/bash
# 兼容入口：扩展打包已挪到 scripts/package-extension.sh
# （产物按版本命名、带 zip 结构校验与 sha256），本脚本只做转发。
exec "$(cd "$(dirname "$0")" && pwd)/scripts/package-extension.sh" "$@"
