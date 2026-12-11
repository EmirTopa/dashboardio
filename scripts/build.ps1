<#
.SYNOPSIS
  Builds PC Dashboard into dist\PcDashboard.
.DESCRIPTION
  Needs the .NET 10 SDK or newer (winget install Microsoft.DotNet.SDK.10).
  Uses `dotnet` from PATH, or a repo-local SDK in .dotnet\ if present.
.PARAMETER FrameworkDependent
  Smaller output that needs the .NET 10 Desktop Runtime installed. Default is self-contained.
#>
param([switch]$FrameworkDependent)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$out = Join-Path $root 'dist\PcDashboard'
$proj = Join-Path $root 'src\PcDashboard\PcDashboard.csproj'

$dotnet = Join-Path $root '.dotnet\dotnet.exe'
if (-not (Test-Path $dotnet)) {
    $cmd = Get-Command dotnet -ErrorAction SilentlyContinue
    if (-not $cmd) { throw '.NET SDK not found. Install it with: winget install Microsoft.DotNet.SDK.10' }
    $dotnet = $cmd.Source
}
$sdkVersion = & $dotnet --version
if ($LASTEXITCODE -ne 0 -or $sdkVersion -notmatch '^(\d+)\.' -or [int]$Matches[1] -lt 10) {
    throw '.NET SDK 10 or newer is required. Install it with: winget install Microsoft.DotNet.SDK.10'
}

if (Get-Process PcDashboard -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$out*" }) {
    throw 'PC Dashboard is running from dist\. Exit it from the tray icon first.'
}
if (Test-Path $out) { Remove-Item $out -Recurse -Force }

$sc = if ($FrameworkDependent) { 'false' } else { 'true' }
& $dotnet publish $proj -c Release -r win-x64 --self-contained $sc -o $out -p:DebugType=none
if ($LASTEXITCODE -ne 0) { throw "dotnet publish failed ($LASTEXITCODE)" }

Copy-Item (Join-Path $PSScriptRoot 'install.ps1'), (Join-Path $PSScriptRoot 'uninstall.ps1'), (Join-Path $PSScriptRoot 'lhm.ps1') $out
Write-Host "Built: $out"
Write-Host "Install: powershell -ExecutionPolicy Bypass -File `"$out\install.ps1`""
