#requires -Version 7.0
# Upgrade an existing default installation. Only -Deploy builds or replaces files.
[CmdletBinding()]
param([switch]$Deploy)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$live = Join-Path $root 'bin\codex-interpose.exe'
if ($env:CODEX_INTERPOSE_RULES -and $env:CODEX_INTERPOSE_RULES -notin 'builtin','off') { throw '请将外部规则迁移到源码并清除旧路径。' }
Push-Location $root
try {
    go test ./...
    if ($LASTEXITCODE -ne 0) { throw '测试失败。' }
} finally { Pop-Location }
if (-not $Deploy) { return }
if (Get-Process -Name codex-interpose -ErrorAction SilentlyContinue | Where-Object Path -EQ $live) {
    throw '请完全退出 Codex Desktop 后再升级。'
}
$stamp = Get-Date -Format 'yyyyMMdd-HHmmss-fff'
$build = Join-Path $root "bin\codex-interpose-$stamp.exe"
Push-Location $root
try {
    go build -o $build ./cmd/codex-interpose
    if ($LASTEXITCODE -ne 0) { throw '编译失败。' }
    [IO.File]::Replace($build, $live, "$live.$stamp.bak")
    Write-Output "已升级。旧程序保存在 $live.$stamp.bak。请重新启动 Codex Desktop。"
} finally { Pop-Location }
