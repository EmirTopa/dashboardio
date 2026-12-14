<#
.SYNOPSIS
  Removes PC Dashboard for the current user.
.PARAMETER RemoveSettings
  Also delete %LOCALAPPDATA%\PcDashboard (config.json, error.log, WebView2 cache).
.PARAMETER RemoveLhm
  Also stop and uninstall the per-user Winget copy of LibreHardwareMonitor. By default LHM stays installed.
  See README for removing an elevated startup task using the protected helper.
.PARAMETER NoLhm
  Leave everything LibreHardwareMonitor-related alone.
#>
param([switch]$RemoveSettings, [switch]$RemoveLhm, [switch]$NoLhm)

$ErrorActionPreference = 'Stop'
$principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
if ($principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Run the PC Dashboard uninstaller from a non-administrator PowerShell window.'
}
$dest = Join-Path $env:LOCALAPPDATA 'Programs\PcDashboard'
if (Test-Path (Join-Path $dest 'unins*.exe')) {
    throw 'Dashboardio Setup manages this installation. Uninstall Dashboardio from Windows Settings.'
}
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
$lhm = Join-Path $PSScriptRoot 'lhm.ps1'
if (-not $NoLhm -and (Test-Path $lhm)) {
    try { & $lhm -Uninstall -RemoveLhm:$RemoveLhm } catch { Write-Warning "LibreHardwareMonitor cleanup failed: $($_.Exception.Message)" }
}
# Safe even when this script runs from $dest: PowerShell has already loaded it.
if (Test-Path $dest) { Remove-Item $dest -Recurse -Force }
if ($RemoveSettings -and (Test-Path $data)) { Remove-Item $data -Recurse -Force }
Write-Host 'PC Dashboard removed.'
