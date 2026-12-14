#requires -Version 7.0
# Upgrade an existing default installation. Only -Deploy builds or replaces files.
[CmdletBinding()]
param([switch]$Deploy)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$data = Join-Path $env:LOCALAPPDATA 'codex-interpose'
$live = Join-Path $root 'bin\codex-interpose.exe'
$rules = Join-Path $data 'rules.json'
$next = Join-Path $data 'rules.next.json'
$template = Join-Path $root 'internal\filter\default.json'

if ($env:CODEX_INTERPOSE_RULES) { throw '当前使用 CODEX_INTERPOSE_RULES，请按自定义配置升级。' }
if (Test-Path -LiteralPath (Join-Path $data 'rules.d')) { throw '检测到 rules.d，请保留并手动合并本地策略。' }
$previous = (& $live interpose-rules | Out-String)
if ($LASTEXITCODE -ne 0) { throw '无法读取当前程序的内置规则。' }
$current = Get-Content -LiteralPath $rules -Encoding utf8 -Raw
if ($previous.Trim().Replace("`r",'') -cne $current.Trim().Replace("`r",'')) {
    throw 'rules.json 与当前程序内置规则不同，请手动合并。'
}
if (-not $Deploy) {
    Copy-Item -LiteralPath $template -Destination $next
    Write-Output "已准备 $next"
    return
}

if ((Get-FileHash -LiteralPath $next).Hash -ne (Get-FileHash -LiteralPath $template).Hash) {
    throw '候选规则与源码不同，请重新准备。'
}
if (Get-Process -Name codex-interpose -ErrorAction SilentlyContinue | Where-Object Path -EQ $live) {
    throw '请完全退出 Codex Desktop 后再升级。'
}
$stamp = Get-Date -Format 'yyyyMMdd-HHmmss-fff'
$build = Join-Path $root "bin\codex-interpose-$stamp.exe"
Push-Location $root
try {
    go build -o $build ./cmd/codex-interpose
    if ($LASTEXITCODE -ne 0) { throw '编译失败。' }
    & $build interpose-rules --check $next
    if ($LASTEXITCODE -ne 0) { throw '规则校验失败。' }
    [IO.File]::Replace($build, $live, "$live.$stamp.bak")
    try {
        [IO.File]::Replace($next, $rules, "$rules.$stamp.bak")
    } catch {
        [IO.File]::Replace("$live.$stamp.bak", $live, $build)
        throw
    }
    Write-Output "已升级。旧文件保存在各自目录，后缀为 .$stamp.bak。请重新启动 Codex Desktop。"
} finally {
    Pop-Location
}
