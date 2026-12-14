<#
.SYNOPSIS
    Start the codex-interpose visual observer micro-server and open workbench.html.
.EXAMPLE
    .\scripts\observe.ps1
    .\scripts\observe.ps1 -Port 18765 -Open
    .\scripts\observe.ps1 -File "$env:LOCALAPPDATA\codex-interpose\trace.jsonl"
#>
param(
    [string]$File = "",
    [string]$CacheDir = "",
    [int]$Port = 18765,
    [switch]$Open
)

$ErrorActionPreference = 'Stop'
$serverScript = Join-Path $PSScriptRoot "observe_server.py"

$pyArgs = @($serverScript, "--port", $Port)
if ($File -ne "") { $pyArgs += @("--file", $File) }
if ($CacheDir -ne "") { $pyArgs += @("--cache-dir", $CacheDir) }
if ($Open) { $pyArgs += "--open" }

& python @pyArgs
