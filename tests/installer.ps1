# Build in isolation. No shortcuts, LHM, live dashboard launch or production AppId.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$dir = Join-Path $root ("dist\smoke\test-" + [guid]::NewGuid().ToString('N'))
$setup = Join-Path $root 'dist\smoke\Dashboardio-Setup.exe'
function Invoke-TestInstaller([string]$File, [string]$Options) {
    $p = Start-Process -FilePath $File -ArgumentList "/VERYSILENT /SUPPRESSMSGBOXES /SP- /NORESTART $Options" -WindowStyle Hidden -Wait -PassThru
    if ($p.ExitCode) { throw "Installer returned $($p.ExitCode)" }
}
foreach ($version in 'v0.0.0', 'v0.0.1') {
    & "$root\scripts\setup.ps1" -Version $version -SmokeTest
    $options = "/DIR=`"$dir`""
    if ($version -eq 'v0.0.1') { $options += ' /UPDATE=1' }
    Invoke-TestInstaller $setup $options
    foreach ($name in 'PcDashboard.exe','server\public\index.html','server\server.js','lhm.ps1') {
        if ((Get-FileHash "$dir\$name").Hash -ne (Get-FileHash "$root\dist\setup-files\$name").Hash) {
            throw "Wrong installed file $name"
        }
    }
    if ($version -eq 'v0.0.0') { Set-Content "$dir\user.txt" 'preserve' }
    if ((Get-Content "$dir\user.txt") -ne 'preserve') { throw 'User file changed' }
}
Invoke-TestInstaller "$dir\unins000.exe" ''
if ((Test-Path "$dir\PcDashboard.exe") -or (Get-Content "$dir\user.txt") -ne 'preserve') { throw 'Uninstall failed' }
Write-Host 'Isolated install, upgrade and uninstall passed.'
