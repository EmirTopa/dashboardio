<#
.SYNOPSIS
  Removes PC Dashboard for the current user.
.PARAMETER RemoveSettings
  Also delete %LOCALAPPDATA%\PcDashboard (config.json, error.log, WebView2 cache).
#>
param([switch]$RemoveSettings)

$ErrorActionPreference = 'Stop'
$dest = Join-Path $env:LOCALAPPDATA 'Programs\PcDashboard'
$data = Join-Path $env:LOCALAPPDATA 'PcDashboard'
$startup = Join-Path ([Environment]::GetFolderPath('Startup')) 'PC Dashboard.lnk'

# Graceful close first: a force-kill skips releasing the reserved screen strip.
if (Get-Process PcDashboard -ErrorAction SilentlyContinue) {
    & taskkill.exe /IM PcDashboard.exe | Out-Null
    for ($i = 0; $i -lt 20 -and (Get-Process PcDashboard -ErrorAction SilentlyContinue); $i++) { Start-Sleep -Milliseconds 250 }
    Get-Process PcDashboard -ErrorAction SilentlyContinue | Stop-Process -Force
}
Get-CimInstance Win32_Process -Filter "Name='node.exe'" |
    Where-Object { $_.CommandLine -like "*$dest\server\server.js*" } |
    ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }

if (Test-Path $startup) { Remove-Item $startup -Force }
# Safe even when this script runs from $dest: PowerShell has already loaded it.
if (Test-Path $dest) { Remove-Item $dest -Recurse -Force }
if ($RemoveSettings -and (Test-Path $data)) { Remove-Item $data -Recurse -Force }
Write-Host 'PC Dashboard removed.'
