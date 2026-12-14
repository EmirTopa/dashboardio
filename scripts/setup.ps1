param(
    [Parameter(Mandatory)][ValidatePattern('^v(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})$')][string]$Version,
    [string]$Compiler,
    [switch]$SmokeTest
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
if (!$Compiler) {
    $Compiler = @("$root\dist\iscc\ISCC.exe", "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe", "$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe") |
        Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
    if (!$Compiler) { $Compiler = (Get-Command ISCC.exe).Source }
}
$number = $Version.Substring(1)
foreach ($part in $number.Split('.')) { if ([int]$part -gt 65535) { throw 'Version component exceeds 65535' } }
$stage = Join-Path $root 'dist\setup-files'
$out = Join-Path $root 'dist'
$defines = @()
if ($SmokeTest) {
    $out = Join-Path $out 'smoke'
    $defines += '/DSmokeTest'
}
& "$PSScriptRoot\build.ps1" -OutputDirectory $stage -Version $Version
& $Compiler /Qp "/DVersion=$number" "/DBuildDir=$stage" "/O$out" @defines "$PSScriptRoot\dashboardio.iss"
if ($LASTEXITCODE -ne 0) { throw "Installer build failed ($LASTEXITCODE)" }
