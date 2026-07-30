#!/bin/bash
# 简单的打包脚本，将插件打包为 ZIP 文件以便分发或拖拽安装

cd browser-extension
zip -r ../LocalPass-Extension.zip * -x "*.DS_Store"
echo "✅ 打包完成: LocalPass-Extension.zip"
