# 构建 Windows 安装包（NSIS .exe）——在 Windows 主机上运行
#
# 前置：Go 1.25+、Node 22+、NSIS（choco install nsis）、wails
#   go install github.com/wailsapp/wails/v2/cmd/wails@v2.13.0
#
# 用法： .\scripts\package-windows.ps1 [-Arch amd64|arm64]
# 产物： dist\LocalPass-<version>-windows-<arch>-setup.exe
param(
    [string]$Arch = "amd64"
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent (Split-Path -Parent $PSCommandPath)
Set-Location $Root

# 版本号唯一来源：main.go 的 appVersion
$m = Select-String -Path "main.go" -Pattern '^const appVersion = "(.*)"'
if (-not $m) { throw "无法从 main.go 解析 appVersion" }
$Version = $m.Matches[0].Groups[1].Value
Write-Host "==> 版本 $Version / 目标 windows/$Arch"

# 临时注入 wails.json 的 info.productVersion，构建结束恢复
$wailsJson = "wails.json"
$backup = "$wailsJson.bak"
Copy-Item $wailsJson $backup -Force
try {
    $cfg = Get-Content $wailsJson -Raw | ConvertFrom-Json
    if (-not $cfg.info) {
        $cfg | Add-Member -NotePropertyName info -NotePropertyValue ([pscustomobject]@{}) -Force
    }
    $cfg.info | Add-Member -NotePropertyName productVersion -NotePropertyValue $Version -Force
    # 用 WriteAllText + 无 BOM 的 UTF8：Windows PowerShell 5.1 的 Set-Content -Encoding utf8
    # 会写 BOM，wails 用 Go 的 encoding/json 读这个文件，BOM 会直接让它解析失败。
    $json = $cfg | ConvertTo-Json -Depth 10
    [System.IO.File]::WriteAllText((Join-Path $PWD $wailsJson), $json, (New-Object System.Text.UTF8Encoding($false)))
    Write-Host "==> 编译 + NSIS 打包"
    wails build -platform "windows/$Arch" -nsis -clean
}
finally {
    Move-Item $backup $wailsJson -Force
}

$exe = Get-ChildItem "build/bin/*installer*.exe" -ErrorAction SilentlyContinue | Select-Object -First 1
if (-not $exe) {
    $exe = Get-ChildItem "build/bin/*.exe" -ErrorAction SilentlyContinue | Select-Object -First 1
}
if (-not $exe) { throw "没找到 Windows 产物" }

New-Item -ItemType Directory -Force -Path dist | Out-Null
$out = "dist/LocalPass-$Version-windows-$Arch-setup.exe"
Copy-Item $exe.FullName $out -Force
$size = [math]::Round((Get-Item $out).Length / 1MB, 1)
Write-Host "==> 完成 $out ($size MB)"
Write-Host "    提示：未做 Authenticode 签名，SmartScreen 会告警；正式分发需代码签名证书 + signtool"
