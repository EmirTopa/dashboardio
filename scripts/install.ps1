<#
.SYNOPSIS
  Installs PC Dashboard for the current user (no admin needed) and starts it.
.DESCRIPTION
  Copies the app to %LOCALAPPDATA%\Programs\PcDashboard, adds a Startup shortcut,
  and launches it. Run it from an extracted release zip, or after scripts\build.ps1.
  Settings live in %LOCALAPPDATA%\PcDashboard\config.json and survive reinstalls.
  Also installs and configures LibreHardwareMonitor (temperatures, power, clocks) via scripts\lhm.ps1:
  winget install if missing, web server on 127.0.0.1:8085, start minimized, and, with one UAC prompt
  when something is missing, the PawnIO driver, an elevated startup task and a firewall rule.
.PARAMETER NoAutostart
  Skip the Startup shortcut.
.PARAMETER NoLhm
  Skip installing and configuring LibreHardwareMonitor.
#>
param([string]$Source, [switch]$NoAutostart, [switch]$NoLhm)

$ErrorActionPreference = 'Stop'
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

if (-not (Get-Command node -ErrorAction SilentlyContinue) -and -not (Test-Path "$env:ProgramFiles\nodejs\node.exe")) {
    Write-Warning 'Node.js not found. Install it with: winget install OpenJS.NodeJS.LTS'
}
$busy = Get-NetTCPConnection -LocalPort 8787 -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1
if ($busy) {
    $owner = Get-CimInstance Win32_Process -Filter "ProcessId=$($busy.OwningProcess)"
    Write-Warning "Port 8787 is already used by PID $($busy.OwningProcess): $($owner.CommandLine)"
    Write-Warning "The app will show that server instead of its own. Stop it with: Stop-Process -Id $($busy.OwningProcess)"
}
if ($NoLhm) {
    try { $null = Invoke-WebRequest 'http://127.0.0.1:8085/data.json' -UseBasicParsing -TimeoutSec 2 }
    catch { Write-Host 'Tip: LibreHardwareMonitor web server not reachable on :8085. Temperatures/power need it (see README).' }
} else {
    $lhm = Join-Path $PSScriptRoot 'lhm.ps1'
    if (Test-Path $lhm) {
        Write-Host 'LibreHardwareMonitor:'
        try { & $lhm } catch { Write-Warning "LibreHardwareMonitor setup failed: $($_.Exception.Message)" }
    } else { Write-Warning "lhm.ps1 not found next to install.ps1; skipping LibreHardwareMonitor setup." }
}

Start-Process $exe -WorkingDirectory $dest
Write-Host "Installed to $dest and started."
