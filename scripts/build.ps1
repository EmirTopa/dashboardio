<# Builds the Windows x64 dashboard with the Go SDK. #>
param(
    [string]$OutputDirectory,
    [ValidatePattern('^(dev|v[0-9]+\.[0-9]+\.[0-9]+)$')][string]$Version = 'dev'
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $root 'dist\PcDashboard' }
$out = [IO.Path]::GetFullPath($OutputDirectory)
$exe = Join-Path $out 'PcDashboard.exe'
if (Get-Process PcDashboard -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $exe }) {
    throw 'Exit the dashboard running from the build directory first.'
}
New-Item -ItemType Directory -Force -Path $out | Out-Null
& go -C (Join-Path $root 'native') build -trimpath -ldflags "-s -w -H=windowsgui -X main.version=$Version" -o $exe .
if ($LASTEXITCODE -ne 0) { throw "Go build failed ($LASTEXITCODE)" }
$public = Join-Path $out 'server\public'
New-Item -ItemType Directory -Force -Path $public | Out-Null
Copy-Item (Join-Path $root 'server\public\index.html') $public
# Keep the optional explicitly configured Node server available for existing installations.
Copy-Item (Join-Path $root 'server\*.js') (Join-Path $out 'server')
Copy-Item (Join-Path $PSScriptRoot 'install.ps1'), (Join-Path $PSScriptRoot 'uninstall.ps1'), (Join-Path $PSScriptRoot 'lhm.ps1') $out
Write-Host "Built: $exe"
