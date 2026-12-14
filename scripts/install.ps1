<#
.SYNOPSIS
  Installs PC Dashboard for the current user (no admin needed) and starts it.
.DESCRIPTION
  Copies the app to %LOCALAPPDATA%\Programs\PcDashboard, adds a Startup shortcut,
  and launches it. Run it from an extracted release zip, or after scripts\build.ps1.
  Settings live in %LOCALAPPDATA%\PcDashboard\config.json and survive reinstalls.
  Also installs and configures LibreHardwareMonitor (temperatures, power, clocks) via scripts\lhm.ps1:
  per-user Winget install if missing, web server on loopback when supported, and start minimized.
.PARAMETER NoAutostart
  Skip the Startup shortcut.
.PARAMETER NoLhm
  Skip installing and configuring LibreHardwareMonitor.
.PARAMETER AllowLhmLan
  Explicitly make LibreHardwareMonitor listen on all network interfaces.
#>
param([string]$Source, [switch]$NoAutostart, [switch]$NoLhm, [switch]$AllowLhmLan)

$ErrorActionPreference = 'Stop'
$principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
if ($principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Run the PC Dashboard installer from a non-administrator PowerShell window.'
}
$dest = Join-Path $env:LOCALAPPDATA 'Programs\PcDashboard'
$startup = Join-Path ([Environment]::GetFolderPath('Startup')) 'PC Dashboard.lnk'

if (-not $Source) {
    $Source = if (Test-Path (Join-Path $PSScriptRoot 'PcDashboard.exe')) { $PSScriptRoot }
              else { Join-Path (Split-Path -Parent $PSScriptRoot) 'dist\PcDashboard' }
}
if (-not (Test-Path (Join-Path $Source 'PcDashboard.exe'))) {
    throw "PcDashboard.exe not found in $Source. Download a release zip, or run scripts\build.ps1 first."
}
$Source = (Resolve-Path $Source).Path
if (Test-Path (Join-Path $dest 'unins*.exe')) {
    throw 'Dashboardio Setup manages this installation. Use Dashboardio-Setup.exe to upgrade it.'
}

# Stop a running copy gracefully, so it gives its reserved screen space back.
function Stop-Dashboard {
    if (Get-Process PcDashboard -ErrorAction SilentlyContinue) {
        & taskkill.exe /IM PcDashboard.exe | Out-Null
        for ($i = 0; $i -lt 20 -and (Get-Process PcDashboard -ErrorAction SilentlyContinue); $i++) { Start-Sleep -Milliseconds 250 }
        Get-Process PcDashboard -ErrorAction SilentlyContinue | Stop-Process -Force
    }
    Get-CimInstance Win32_Process -Filter "Name='node.exe'" |
        Where-Object { $_.CommandLine -like "*$dest\server\server.js*" } |
        ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
}

if ($Source -ne $dest) {
    Stop-Dashboard
    if (Test-Path $dest) { Remove-Item $dest -Recurse -Force }
    New-Item -ItemType Directory -Force $dest | Out-Null
    Copy-Item (Join-Path $Source '*') $dest -Recurse -Force
}
# Files from a downloaded zip carry the "from the internet" mark, which triggers SmartScreen on every start.
Get-ChildItem $dest -Recurse -File | Unblock-File

$exe = Join-Path $dest 'PcDashboard.exe'
if (-not $NoAutostart) {
    $sh = (New-Object -ComObject WScript.Shell).CreateShortcut($startup)
    $sh.TargetPath = $exe
    $sh.WorkingDirectory = $dest
    $sh.Description = 'PC Dashboard'
    $sh.Save()
    Write-Host "Autostart: $startup"
}

$busy = Get-NetTCPConnection -LocalPort 8787 -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1
if ($busy) {
    Write-Host "Port 8787 has a listener. PC Dashboard will check for a dashboard API before starting its own server."
}
if ($NoLhm) {
    try { $null = Invoke-WebRequest 'http://127.0.0.1:8085/data.json' -UseBasicParsing -TimeoutSec 2 }
    catch { Write-Host 'Tip: LibreHardwareMonitor web server not reachable on :8085. Temperatures/power need it (see README).' }
} else {
    $lhm = Join-Path $PSScriptRoot 'lhm.ps1'
    if (Test-Path $lhm) {
        Write-Host 'LibreHardwareMonitor:'
        try { & $lhm -AllowLan:$AllowLhmLan } catch { Write-Warning "LibreHardwareMonitor setup failed: $($_.Exception.Message)" }
    } else { Write-Warning "lhm.ps1 not found next to install.ps1; skipping LibreHardwareMonitor setup." }
}

Start-Process $exe -WorkingDirectory $dest
Write-Host "Installed to $dest and started."
