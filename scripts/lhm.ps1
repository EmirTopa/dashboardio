<#
.SYNOPSIS
  Installs and configures LibreHardwareMonitor (LHM) for PC Dashboard. Called by install.ps1 and uninstall.ps1.
.DESCRIPTION
  Install mode:
  - Uses an existing LHM if one is found (running, in the LibreHardwareMonitor startup task, or from winget).
    Otherwise installs it with winget (portable, per user, no admin).
  - Turns on the web server on port 8085 and starts it minimized to the tray.
  - With one UAC prompt, and only when something is missing: installs the PawnIO driver, registers the
    LibreHardwareMonitor startup task (runs elevated at sign-in, like LHM's own "Run On Windows Startup"),
    and adds a firewall rule that blocks inbound TCP 8085, because LHM 0.9.6 listens on all interfaces.
  - Starts LHM through the task, so it runs elevated without another prompt.
  Uninstall mode removes the firewall rule and the startup task this script created. -RemoveLhm also stops
  LHM and uninstalls the winget package.
.PARAMETER Uninstall
  Undo the setup instead.
.PARAMETER RemoveLhm
  With -Uninstall: also stop and uninstall LHM (only a copy installed by winget).
.PARAMETER DryRun
  Print what would be done, change nothing.
#>
param(
    [switch]$Uninstall,
    [switch]$RemoveLhm,
    [switch]$DryRun,
    # Internal: used when the script re-launches itself elevated.
    [switch]$Elevated,
    [string]$Steps,
    [string]$Exe,
    [string]$UserId,
    [string]$Log
)

$ErrorActionPreference = 'Stop'
$TaskName = 'LibreHardwareMonitor'          # same name LHM uses, so its "Run On Windows Startup" shows checked
$TaskMarker = 'Added by PC Dashboard.'
$RuleName = 'PcDashboard-Block-LHM-8085'
$Port = 8085
$WingetId = 'LibreHardwareMonitor.LibreHardwareMonitor'
$DataUrl = "http://127.0.0.1:$Port/data.json"

# Keys LHM reads from LibreHardwareMonitor.config. Required ones are always enforced.
$RequiredSettings = [ordered]@{
    runWebServerMenuItem = 'true'
    listenerPort         = "$Port"
    startMinMenuItem     = 'true'
    minTrayMenuItem      = 'true'
}
# Written only when the file is written anyway (they never trigger a UAC prompt on their own).
# listenerIp: LHM 0.9.6 can't bind to 127.0.0.1 and falls back to '+' (all interfaces), then saves '+'.
# Newer builds accept 127.0.0.1, so set it for when they ship.
$SoftSettings = [ordered]@{
    listenerIp       = '127.0.0.1'
    minCloseMenuItem = 'true'
}

function Write-Step([string]$msg) {
    if ($Log) { Add-Content -Path $Log -Value $msg -Encoding UTF8 } else { Write-Host "  LHM: $msg" }
}

function Get-ConfigPath([string]$exePath) { [IO.Path]::ChangeExtension($exePath, '.config') }

function Read-LhmSettings([string]$path) {
    $map = @{}
    if (Test-Path $path) {
        try {
            $doc = New-Object Xml.XmlDocument
            $doc.Load($path)
            foreach ($n in $doc.SelectNodes('/configuration/appSettings/add')) { $map[$n.GetAttribute('key')] = $n.GetAttribute('value') }
        } catch { }   # LHM deletes an unreadable file too; treat it as empty
    }
    $map
}

# Returns the keys to write, or an empty hashtable when the config is fine.
function Get-SettingChanges([string]$path) {
    $cur = Read-LhmSettings $path
    $changes = [ordered]@{}
    foreach ($k in $RequiredSettings.Keys) { if ($cur[$k] -ne $RequiredSettings[$k]) { $changes[$k] = $RequiredSettings[$k] } }
    # A specific LAN address would make LHM unreachable on 127.0.0.1.
    $ip = $cur['listenerIp']
    if ($ip -and $ip -notin @('+', '?', '127.0.0.1')) { $changes['listenerIp'] = '127.0.0.1' }
    if ($changes.Count -gt 0) {
        foreach ($k in $SoftSettings.Keys) { if (-not $changes.Contains($k) -and $cur[$k] -ne $SoftSettings[$k] -and -not ($k -eq 'minCloseMenuItem' -and $cur.ContainsKey($k))) { $changes[$k] = $SoftSettings[$k] } }
    }
    $changes
}

function Write-LhmSettings([string]$path, $changes) {
    $doc = New-Object Xml.XmlDocument
    $loaded = $false
    if (Test-Path $path) { try { $doc.Load($path); $loaded = $null -ne $doc.SelectSingleNode('/configuration') } catch { } }
    if (-not $loaded) {
        $doc = New-Object Xml.XmlDocument
        $doc.LoadXml('<?xml version="1.0" encoding="utf-8"?><configuration><appSettings /></configuration>')
    }
    $app = $doc.SelectSingleNode('/configuration/appSettings')
    if (-not $app) { $app = $doc.DocumentElement.AppendChild($doc.CreateElement('appSettings')) }
    foreach ($k in $changes.Keys) {
        $node = $null
        foreach ($n in $app.SelectNodes('add')) { if ($n.GetAttribute('key') -eq $k) { $node = $n; break } }
        if (-not $node) { $node = $app.AppendChild($doc.CreateElement('add')); $node.SetAttribute('key', $k) }
        $node.SetAttribute('value', $changes[$k])
    }
    $doc.Save($path)
}

function Test-Writable([string]$path) {
    try {
        if (Test-Path $path) { $fs = [IO.File]::Open($path, 'Open', 'ReadWrite'); $fs.Close() }
        else { $p = Join-Path (Split-Path $path) ([IO.Path]::GetRandomFileName()); [IO.File]::WriteAllText($p, ''); Remove-Item $p }
        $true
    } catch { $false }
}

function Get-PawnIoVersion {
    foreach ($k in 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\PawnIO',
                   'HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\PawnIO') {
        $v = (Get-ItemProperty $k -ErrorAction SilentlyContinue).DisplayVersion
        $parsed = $null
        if ($v -and [Version]::TryParse($v, [ref]$parsed)) { return $parsed }
    }
    $null
}

function Get-LhmTask { Get-ScheduledTask -TaskName $TaskName -TaskPath '\' -ErrorAction SilentlyContinue }

function Get-TaskExe($task) {
    if (-not $task) { return $null }
    $a = @($task.Actions | Where-Object { $_.Execute }) | Select-Object -First 1
    if ($a) { [Environment]::ExpandEnvironmentVariables($a.Execute.Trim('"')) }
}

function Get-WingetExe {
    $dirs = @("$env:LOCALAPPDATA\Microsoft\WinGet\Packages", "$env:ProgramFiles\WinGet\Packages")
    foreach ($d in $dirs) {
        $hit = Get-ChildItem -Path $d -Filter "$WingetId*" -Directory -ErrorAction SilentlyContinue |
            ForEach-Object { Join-Path $_.FullName 'LibreHardwareMonitor.exe' } | Where-Object { Test-Path $_ } | Select-Object -First 1
        if ($hit) { return $hit }
    }
    $null
}

function Find-Lhm {
    $running = Get-Process LibreHardwareMonitor -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($running -and $running.Path) { return @{ Exe = $running.Path; From = 'running process' } }
    $t = Get-TaskExe (Get-LhmTask)
    if ($t -and (Test-Path $t)) { return @{ Exe = $t; From = 'startup task' } }
    $w = Get-WingetExe
    if ($w) { return @{ Exe = $w; From = 'winget' } }
    if ($running) { return @{ Exe = $null; From = 'running process (path hidden: it runs elevated)' } }
    $null
}

function Test-TaskOk($task, [string]$exePath) {
    if (-not $task -or $task.State -eq 'Disabled') { return $false }
    if ((Get-TaskExe $task) -ne $exePath) { return $false }
    if ($task.Principal.RunLevel -ne 'Highest') { return $false }
    [bool](@($task.Triggers) | Where-Object { $_.CimClass.CimClassName -eq 'MSFT_TaskLogonTrigger' -and $_.Enabled -ne $false })
}

function Test-RuleOk {
    $r = Get-NetFirewallRule -Name $RuleName -ErrorAction SilentlyContinue
    [bool]($r -and $r.Enabled -eq 'True' -and $r.Action -eq 'Block')
}

function Test-LhmWeb([int]$seconds) {
    $end = (Get-Date).AddSeconds($seconds)
    do {
        try { $null = Invoke-WebRequest $DataUrl -UseBasicParsing -TimeoutSec 3; return $true } catch { }
        if ((Get-Date) -lt $end) { Start-Sleep -Seconds 1 }
    } while ((Get-Date) -lt $end)
    $false
}

function Stop-Lhm {
    # Force: a normal close may only minimize to the tray, and would save the old settings over ours.
    Get-Process LibreHardwareMonitor -ErrorAction SilentlyContinue | Stop-Process -Force
    for ($i = 0; $i -lt 20 -and (Get-Process LibreHardwareMonitor -ErrorAction SilentlyContinue); $i++) { Start-Sleep -Milliseconds 250 }
}

# Runs $stepList elevated with one UAC prompt. Returns $true when the elevated part succeeded.
function Invoke-Elevated([string[]]$stepList, [string]$exePath) {
    $logFile = Join-Path $env:TEMP "pcdashboard-lhm-$PID.log"
    Remove-Item $logFile -ErrorAction SilentlyContinue
    $user = [Security.Principal.WindowsIdentity]::GetCurrent().Name
    $argList = @('-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', "`"$PSCommandPath`"", '-Elevated',
                 '-Steps', ($stepList -join ','), '-UserId', "`"$user`"", '-Log', "`"$logFile`"")
    if ($exePath) { $argList += @('-Exe', "`"$exePath`"") }
    if ($Uninstall) { $argList += '-Uninstall' }
    $shell = (Get-Process -Id $PID).Path
    Write-Host "  LHM: asking for admin rights once (UAC) to: $($stepList -join ', ')"
    try {
        $p = Start-Process -FilePath $shell -ArgumentList $argList -Verb RunAs -WindowStyle Hidden -Wait -PassThru
    } catch {
        Write-Warning "LHM: the admin step was cancelled or failed ($($_.Exception.Message)). Re-run the script to try again."
        return $false
    }
    if (Test-Path $logFile) { Get-Content $logFile | ForEach-Object { Write-Host "  LHM: $_" }; Remove-Item $logFile -ErrorAction SilentlyContinue }
    if ($p.ExitCode -ne 0) { Write-Warning "LHM: the admin step failed (exit code $($p.ExitCode))."; return $false }
    $true
}

# ---------------------------------------------------------------- elevated part
if ($Elevated) {
    $failed = $false
    foreach ($s in ($Steps -split ',' | Where-Object { $_ })) {
        try {
            switch ($s) {
                'pawnio' {
                    $wg = Get-Command winget -ErrorAction SilentlyContinue
                    if (-not $wg) { throw 'winget not found in the admin session' }
                    & $wg.Source install --id namazso.PawnIO -e --silent --accept-package-agreements --accept-source-agreements --disable-interactivity | Out-Null
                    if (-not (Get-PawnIoVersion)) { throw "winget exited with $LASTEXITCODE and PawnIO is still missing" }
                    Write-Step "PawnIO driver installed ($(Get-PawnIoVersion))."
                }
                'config' {
                    Stop-Lhm
                    $cfg = Get-ConfigPath $Exe
                    Write-LhmSettings $cfg (Get-SettingChanges $cfg)
                    Write-Step "Settings written: $cfg"
                }
                'task' {
                    $action = New-ScheduledTaskAction -Execute $Exe -WorkingDirectory (Split-Path $Exe)
                    $trigger = New-ScheduledTaskTrigger -AtLogOn -User $UserId
                    $principal = New-ScheduledTaskPrincipal -UserId $UserId -LogonType Interactive -RunLevel Highest
                    $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable `
                        -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew
                    Register-ScheduledTask -TaskName $TaskName -TaskPath '\' -Action $action -Trigger $trigger -Principal $principal `
                        -Settings $settings -Description "Starts LibreHardwareMonitor at sign-in. $TaskMarker" -Force | Out-Null
                    Write-Step "Startup task '$TaskName' registered (runs elevated at sign-in)."
                }
                'firewall' {
                    Remove-NetFirewallRule -Name $RuleName -ErrorAction SilentlyContinue
                    New-NetFirewallRule -Name $RuleName -DisplayName 'PC Dashboard: block LibreHardwareMonitor web server (TCP 8085) from the network' `
                        -Description 'LibreHardwareMonitor listens on all interfaces. PC Dashboard only needs 127.0.0.1, which the firewall does not filter.' `
                        -Direction Inbound -Protocol TCP -LocalPort $Port -Action Block -Profile Any | Out-Null
                    Write-Step "Firewall rule '$RuleName' added (blocks inbound TCP $Port from other devices)."
                }
                'stop' { Stop-Lhm; Write-Step 'LibreHardwareMonitor stopped.' }
                'untask' { Unregister-ScheduledTask -TaskName $TaskName -TaskPath '\' -Confirm:$false; Write-Step "Startup task '$TaskName' removed." }
                'unfirewall' { Remove-NetFirewallRule -Name $RuleName; Write-Step "Firewall rule '$RuleName' removed." }
                default { throw "unknown step '$s'" }
            }
        } catch {
            Write-Step "FAILED $s : $($_.Exception.Message)"
            $failed = $true
        }
    }
    if ($failed) { exit 1 } else { exit 0 }
}

# ---------------------------------------------------------------- uninstall
if ($Uninstall) {
    $task = Get-LhmTask
    $steps = @()
    if ($RemoveLhm -and (Get-WingetExe) -and (Get-Process LibreHardwareMonitor -ErrorAction SilentlyContinue)) { $steps += 'stop' }
    if ($task -and $task.Description -like "*$TaskMarker*") { $steps += 'untask' }
    elseif ($task) { Write-Step "Leaving the '$TaskName' task alone: PC Dashboard didn't create it." }
    if (Get-NetFirewallRule -Name $RuleName -ErrorAction SilentlyContinue) { $steps += 'unfirewall' }
    if ($DryRun) { Write-Step "Dry run. Admin steps: $(if ($steps) { $steps -join ', ' } else { 'none' })"; if ($RemoveLhm) { Write-Step $(if (Get-WingetExe) { "Would run: winget uninstall --id $WingetId" } else { 'LHM was not installed by winget; would leave it in place.' }) }; return }
    if ($steps) { $null = Invoke-Elevated $steps $null }
    if ($RemoveLhm) {
        if (Get-WingetExe) {
            & winget uninstall --id $WingetId -e --silent --disable-interactivity | Out-Null
            if (Get-WingetExe) { Write-Warning "LHM: winget uninstall failed. Remove it with: winget uninstall --id $WingetId" }
            else { Write-Step 'LibreHardwareMonitor uninstalled. The PawnIO driver stays (other tools use it); remove it with: winget uninstall namazso.PawnIO' }
        } else {
            Write-Step 'LibreHardwareMonitor was not installed by winget; leaving it in place.'
        }
    }
    return
}

# ---------------------------------------------------------------- install
$found = Find-Lhm
if ($found) {
    Write-Step "Using the existing install ($($found.From)): $(if ($found.Exe) { $found.Exe } else { 'unknown path' })"
} elseif ($DryRun) {
    Write-Step "Would install with: winget install --id $WingetId --scope user --skip-dependencies"
} else {
    $wg = Get-Command winget -ErrorAction SilentlyContinue
    if (-not $wg) { Write-Warning "LHM: winget not found. Install App Installer from the Microsoft Store, or LHM by hand (see README)."; return }
    Write-Step 'Installing LibreHardwareMonitor with winget...'
    # PawnIO (its dependency) needs admin; it's installed below in the single elevated step.
    & $wg.Source install --id $WingetId -e --scope user --skip-dependencies --silent --accept-package-agreements --accept-source-agreements --disable-interactivity | Out-Null
    $found = Find-Lhm
    if (-not $found) { Write-Warning "LHM: winget install failed (exit code $LASTEXITCODE). Try: winget install --id $WingetId"; return }
    Write-Step "Installed: $($found.Exe)"
}

$exe = if ($found) { $found.Exe } else { $null }
$running = [bool](Get-Process LibreHardwareMonitor -ErrorAction SilentlyContinue)
$steps = @()

$pv = Get-PawnIoVersion
if (-not $pv -or $pv -lt [Version]'2.0') { $steps += 'pawnio' }

if ($exe) {
    $cfg = Get-ConfigPath $exe
    $changes = Get-SettingChanges $cfg
    if ($changes.Count -gt 0) {
        $why = "settings to change: $(($changes.Keys | ForEach-Object { "$_=$($changes[$_])" }) -join ', ')"
        if ($running -or -not (Test-Writable $cfg)) {
            $steps += 'config'
            Write-Step "$why (needs admin: $(if ($running) { 'LHM must be stopped first' } else { 'file not writable' }))"
        } elseif ($DryRun) {
            Write-Step "Would write $why"
        } else {
            Write-LhmSettings $cfg $changes
            Write-Step "Settings written: $cfg"
        }
    }
    if (-not (Test-TaskOk (Get-LhmTask) $exe)) { $steps += 'task' }
} elseif (-not (Test-LhmWeb 2)) {
    Write-Warning "LHM: it's running but its location is hidden and its web server is off. Turn on Options > Remote Web Server > Run in LHM."
}
if (-not (Test-RuleOk)) { $steps += 'firewall' }

if ($DryRun) {
    Write-Step "Dry run. Admin steps: $(if ($steps) { $steps -join ', ' } else { 'none (no UAC prompt)' })"
    return
}
if ($steps) { $null = Invoke-Elevated $steps $exe }

if (-not (Get-Process LibreHardwareMonitor -ErrorAction SilentlyContinue)) {
    if ($exe -and (Test-TaskOk (Get-LhmTask) $exe)) {
        Start-ScheduledTask -TaskName $TaskName -TaskPath '\'
        Write-Step 'Started LibreHardwareMonitor (minimized to the tray).'
    } else {
        Write-Warning 'LHM: not started, because the startup task is missing. Re-run the installer and accept the UAC prompt.'
        return
    }
}
if (Test-LhmWeb 30) { Write-Step "Web server OK: $DataUrl" }
else { Write-Warning "LHM: $DataUrl is not responding yet. Check that LHM is running (tray icon) with Options > Remote Web Server > Run on." }
