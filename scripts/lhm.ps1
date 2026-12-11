<#
.SYNOPSIS
  Configures LibreHardwareMonitor for PC Dashboard.
.DESCRIPTION
  The ordinary setup can install a per-user Winget copy and configures it without
  elevation. Optional elevated startup requires a trusted machine installation
  and an explicit invocation of this helper from a protected location.
.PARAMETER TrustedExe
  Register elevated startup for this explicitly selected Program Files installation.
  Run this helper from a protected Program Files location in an administrator shell.
.PARAMETER AllowLan
  Explicitly make the LHM web server listen on all interfaces.
.PARAMETER Uninstall
  Remove only the scheduled task created by PC Dashboard.
.PARAMETER RemoveLhm
  With -Uninstall, also uninstall the per-user Winget copy from a normal shell.
.PARAMETER DryRun
  Print what would be done, change nothing.
#>
[CmdletBinding(DefaultParameterSetName = 'Install')]
param(
    [Parameter(Mandatory, ParameterSetName = 'Uninstall')]
    [switch]$Uninstall,
    [Parameter(ParameterSetName = 'Uninstall')]
    [switch]$RemoveLhm,
    [Parameter(Mandatory, ParameterSetName = 'TrustedStartup')]
    [string]$TrustedExe,
    [Parameter(ParameterSetName = 'Install')]
    [Parameter(ParameterSetName = 'TrustedStartup')]
    [switch]$AllowLan,
    [switch]$DryRun
)

$ErrorActionPreference = 'Stop'
$TaskName = 'LibreHardwareMonitor'
$TaskMarker = 'Added by PC Dashboard.'
$TaskDescription = "Starts LibreHardwareMonitor at sign-in from a protected installation. $TaskMarker"
$Port = 8085
$WingetId = 'LibreHardwareMonitor.LibreHardwareMonitor'
$DataUrl = "http://127.0.0.1:$Port/data.json"
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$isAdmin = [Security.Principal.WindowsPrincipal]::new($identity).IsInRole(
    [Security.Principal.WindowsBuiltInRole]::Administrator)
$programFiles = @([Environment]::GetFolderPath('ProgramFiles'), [Environment]::GetFolderPath('ProgramFilesX86'))
$trustedSids = @(
    'S-1-5-18',       # SYSTEM
    'S-1-5-32-544',   # Administrators
    'S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464' # TrustedInstaller
)

function Write-Step([string]$Message) {
    Write-Host "  LHM: $Message"
}

function Assert-ProtectedItem($Item, [switch]$Ancestor) {
    if ([int]$Item.Attributes -band [int][IO.FileAttributes]::ReparsePoint) {
        throw "Reparse points are not supported for elevated startup: $($Item.FullName)"
    }
    $acl = Get-Acl -LiteralPath $Item.FullName
    $sd = [Security.AccessControl.RawSecurityDescriptor]::new($acl.GetSecurityDescriptorBinaryForm(), 0)
    if ($sd.Owner.Value -notin $trustedSids -or $null -eq $sd.DiscretionaryAcl) {
        throw "Owner or discretionary ACL is not trusted: $($Item.FullName)"
    }

    # Write data/attributes, delete/delete child, change ACL or owner, and generic write/all.
    # Ancestors may allow creation of unrelated siblings. Their ability to replace
    # an existing child is checked by DELETE_CHILD here and DELETE on the child.
    $writeMask = if ($Ancestor) { 0x500D0150 } else { 0x500D0156 }
    foreach ($ace in $sd.DiscretionaryAcl) {
        # Ancestors are checked individually. For the package tree, also check
        # inherit-only entries so new configuration files cannot inherit write access.
        $inheritOnly = [int]$ace.AceFlags -band [int][Security.AccessControl.AceFlags]::InheritOnly
        if ($Ancestor -and $inheritOnly) { continue }
        if ($ace -isnot [Security.AccessControl.CommonAce]) {
            throw "Unsupported discretionary ACL entry: $($Item.FullName)"
        }
        # Only trusted principals can create children in the validated tree.
        # CREATOR OWNER is replaced by the child's owner on inheritance.
        if ($inheritOnly -and $ace.SecurityIdentifier.Value -eq 'S-1-3-0') { continue }
        if ($ace.AceQualifier -eq [Security.AccessControl.AceQualifier]::AccessAllowed -and
            ($ace.AccessMask -band $writeMask) -and $ace.SecurityIdentifier.Value -notin $trustedSids) {
            throw "An untrusted principal can modify or replace: $($Item.FullName)"
        }
    }
}

function Get-ProtectedFile([string]$FilePath) {
    if ($FilePath -notmatch '^[A-Za-z]:\\[^:]*$') { throw 'Use an absolute local drive path.' }
    $full = [IO.Path]::GetFullPath($FilePath)
    if ($FilePath -ne $full -or $full -match '(?:[ .]\\|[ .]$|[%"])') {
        throw 'Use a canonical path without trailing dots, trailing spaces, quotes or environment expansions.'
    }
    if (-not ($programFiles | Where-Object { $_ -and $full.StartsWith("$_\", [StringComparison]::OrdinalIgnoreCase) })) {
        throw 'Elevated setup requires files under Program Files.'
    }

    # Walk from the volume root so no junction is traversed ahead of validation.
    $root = [IO.Path]::GetPathRoot($full)
    if ([IO.DriveInfo]::new($root).DriveType -ne [IO.DriveType]::Fixed) { throw 'Use a fixed drive.' }
    $current = $root
    Assert-ProtectedItem (Get-Item -LiteralPath $current -Force) -Ancestor
    foreach ($segment in $full.Substring($root.Length).Split('\')) {
        $current = Join-Path $current $segment
        $item = Get-Item -LiteralPath $current -Force
        Assert-ProtectedItem $item -Ancestor:($current -ne $full)
    }
    if ($item.PSIsContainer) { throw "Expected a file: $full" }
    $item
}

function Assert-ProtectedTree($Directory) {
    Assert-ProtectedItem $Directory
    foreach ($child in (Get-ChildItem -LiteralPath $Directory.FullName -Force)) {
        if ($child.PSIsContainer) { Assert-ProtectedTree $child }
        else { Assert-ProtectedItem $child }
    }
}

function Get-Task {
    Get-ScheduledTask -TaskName $TaskName -TaskPath '\' -ErrorAction SilentlyContinue
}

function Remove-DashboardTask {
    if ($DryRun) { Write-Step "Would remove dashboard-managed startup task '$TaskName'."; return }
    try {
        Unregister-ScheduledTask -TaskName $TaskName -TaskPath '\' -Confirm:$false
        Write-Step "Removed dashboard-managed startup task '$TaskName'."
    } catch {
        throw "Could not remove the dashboard-managed '$TaskName' task. Delete it in Task Scheduler as an administrator, and exit any old LHM instance before retrying."
    }
}

function Register-ProtectedStartup($Executable) {
    $scheduler = New-Object -ComObject 'Schedule.Service'
    $scheduler.Connect()
    $folder = $scheduler.GetFolder('\')
    $definition = $scheduler.NewTask(0)
    $definition.RegistrationInfo.Description = $TaskDescription
    $definition.Principal.UserId = $identity.User.Value
    $definition.Principal.LogonType = 3 # TASK_LOGON_INTERACTIVE_TOKEN
    $definition.Principal.RunLevel = 1 # TASK_RUNLEVEL_HIGHEST
    $definition.Settings.DisallowStartIfOnBatteries = $false
    $definition.Settings.StopIfGoingOnBatteries = $false
    $definition.Settings.StartWhenAvailable = $true
    $definition.Settings.ExecutionTimeLimit = 'PT0S'
    $definition.Settings.MultipleInstances = 2 # TASK_INSTANCES_IGNORE_NEW
    $trigger = $definition.Triggers.Create(9) # TASK_TRIGGER_LOGON
    $trigger.UserId = $identity.User.Value
    $action = $definition.Actions.Create(0) # TASK_ACTION_EXEC
    $action.Path = $Executable.FullName
    $action.WorkingDirectory = $Executable.Directory.FullName

    # Apply permissions as part of registration. The interactive account may
    # read the task, but only administrators and SYSTEM can change it.
    $sddl = "O:BAG:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;GR;;;$($identity.User.Value))"
    $flags = 0x06 -bor 0x10 # TASK_CREATE_OR_UPDATE | TASK_DONT_ADD_PRINCIPAL_ACE
    $folder.RegisterTaskDefinition($TaskName, $definition, $flags, $identity.User.Value, $null, 3, $sddl)
}

function Get-WingetExe {
    $dir = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Microsoft\WinGet\Packages'
    Get-ChildItem -LiteralPath $dir -Filter "$($WingetId)_*" -Directory -ErrorAction SilentlyContinue |
        ForEach-Object { Get-Item -LiteralPath (Join-Path $_.FullName 'LibreHardwareMonitor.exe') -ErrorAction SilentlyContinue } |
        Select-Object -First 1
}

function Get-LhmSettings([string]$Path, [version]$Version) {
    $doc = [Xml.XmlDocument]::new()
    $doc.XmlResolver = $null
    if (Test-Path -LiteralPath $Path) {
        $doc.Load($Path)
    } else {
        $doc.LoadXml('<?xml version="1.0" encoding="utf-8"?><configuration><appSettings /></configuration>')
    }
    $configuration = $doc.SelectSingleNode('/configuration')
    if (-not $configuration) { throw "LHM settings are invalid: $Path" }
    $app = $configuration.SelectSingleNode('appSettings')
    if (-not $app) { $app = $configuration.AppendChild($doc.CreateElement('appSettings')) }

    # The stable releases through 0.9.6 can silently substitute a wildcard for
    # 127.0.0.1. Loopback support landed after that release in upstream PR #2579.
    $enableWeb = $AllowLan -or $Version -ge [version]'0.9.7'
    $settings = [ordered]@{
        runWebServerMenuItem = "$enableWeb".ToLowerInvariant()
        listenerIp = if ($AllowLan) { '+' } else { '127.0.0.1' }
        listenerPort = "$Port"
        startMinMenuItem = 'true'
        minTrayMenuItem = 'true'
    }
    $changed = $false
    foreach ($key in $settings.Keys) {
        $nodes = $app.SelectNodes("add[@key='$key']")
        if ($nodes.Count -gt 0) {
            $node = $nodes[0]
            foreach ($duplicate in ($nodes | Select-Object -Skip 1)) {
                $null = $app.RemoveChild($duplicate)
                $changed = $true
            }
        } else {
            $node = $app.AppendChild($doc.CreateElement('add'))
            $node.SetAttribute('key', $key)
        }
        if ($node.GetAttribute('value') -ne $settings[$key]) {
            $node.SetAttribute('value', $settings[$key])
            $changed = $true
        }
    }
    @{ Document = $doc; Changed = $changed; WebEnabled = $enableWeb }
}

function Set-LhmConfiguration($Executable) {
    $configPath = [IO.Path]::ChangeExtension($Executable.FullName, '.config')
    $v = $Executable.VersionInfo
    $version = [version]::new($v.FileMajorPart, $v.FileMinorPart, $v.FileBuildPart)
    $settings = Get-LhmSettings $configPath $version
    if (-not $settings.WebEnabled) {
        Write-Warning "LHM: $version does not reliably bind to loopback. The web server stays off. See README for setup options."
    }
    $instances = @(Get-Process LibreHardwareMonitor -ErrorAction SilentlyContinue)
    if ($instances | Where-Object { $_.Path -ne $Executable.FullName }) {
        throw 'Another LibreHardwareMonitor instance is running. Exit it before applying settings. Its listener is unchanged.'
    }
    if ($settings.Changed) {
        if ($DryRun) { Write-Step "Would update settings: $configPath"; return $instances.Count -gt 0 }
        foreach ($process in $instances) {
            Stop-Process -InputObject $process -Force
            if (-not $process.WaitForExit(5000)) { throw 'LibreHardwareMonitor did not exit.' }
        }
        $settings.Document.Save($configPath)
        Write-Step "Settings written: $configPath"
        return $false
    }
    return $instances.Count -gt 0
}

if ($isAdmin -and -not ($TrustedExe -or $Uninstall)) {
    throw 'Run ordinary LHM setup from a non-administrator shell.'
}
if ($isAdmin) {
    # Do not call this privileged mode from an extracted download, repository,
    # or the per-user installation. It must be started explicitly by an admin.
    $null = Get-ProtectedFile $PSCommandPath
}

$task = Get-Task
$dashboardTask = $task -and $task.Description -like "*$TaskMarker*"
if ($Uninstall) {
    if ($RemoveLhm -and $isAdmin) { throw 'Run -RemoveLhm from a non-administrator shell.' }
    if ($dashboardTask) { Remove-DashboardTask }
    if ($RemoveLhm -and (Get-WingetExe)) {
        if ($DryRun) { Write-Step "Would uninstall $WingetId"; return }
        $userExe = Get-WingetExe
        Get-Process LibreHardwareMonitor -ErrorAction SilentlyContinue |
            Where-Object { $_.Path -eq $userExe.FullName } | Stop-Process -Force
        & winget.exe uninstall --id $WingetId -e --silent --disable-interactivity | Out-Null
        if ($LASTEXITCODE -ne 0) { Write-Warning "LHM: Winget uninstall failed with exit code $LASTEXITCODE." }
    }
    return
}

if ($TrustedExe) {
    if (-not $isAdmin) { throw 'Trusted startup configuration requires an administrator shell.' }
    $exe = Get-ProtectedFile $TrustedExe
    if ($exe.Name -ne 'LibreHardwareMonitor.exe' -or $exe.Directory.FullName -in $programFiles) {
        throw 'Select LibreHardwareMonitor.exe in a dedicated directory below Program Files.'
    }
    Assert-ProtectedTree $exe.Directory
    if ($task -and -not $dashboardTask) { throw "An unmanaged '$TaskName' task already exists. Review it in Task Scheduler before proceeding." }
    $running = Set-LhmConfiguration $exe
    if ($DryRun) { Write-Step "Would register protected startup for $($exe.FullName)"; return }

    Assert-ProtectedTree $exe.Directory
    $registeredTask = Register-ProtectedStartup $exe
    if (-not $running) { $null = $registeredTask.Run($null) }
    Write-Step 'Registered protected elevated startup.'
    return
}

# Remove legacy dashboard tasks that were created before the protected-path
# requirement. Never start or reuse an automatically discovered task action.
if ($dashboardTask -and $task.Description -ne $TaskDescription) {
    Remove-DashboardTask
    $task = $null
}
if ($task) {
    Write-Step 'Existing LHM startup task detected. See README for configuring its web listener.'
    return
}
$exe = Get-WingetExe
if (-not $exe) {
    if (Get-Process LibreHardwareMonitor -ErrorAction SilentlyContinue) {
        Write-Warning 'A separately installed LHM instance is running. Its listener is unchanged. See README for configuring a machine installation.'
        return
    }
    if ($DryRun) { Write-Step "Would install $WingetId via Winget for the current user."; return }
    $wg = Get-Command winget.exe -CommandType Application -ErrorAction SilentlyContinue
    if (-not $wg) { Write-Warning 'LHM: Winget is unavailable. See README for manual setup.'; return }
    & $wg.Source install --id $WingetId -e --scope user --skip-dependencies --silent --accept-package-agreements --accept-source-agreements --disable-interactivity | Out-Null
    $exe = Get-WingetExe
    if (-not $exe) { Write-Warning "LHM: Winget installation failed with exit code $LASTEXITCODE."; return }
}

$running = Set-LhmConfiguration $exe
if ($DryRun) { if (-not $running) { Write-Step "Would start $($exe.FullName) as the current user." }; return }
if (-not $running) {
    # CreateProcess without ShellExecute refuses elevation-required programs
    # rather than asking the user to elevate a writable Winget installation.
    $launch = [Diagnostics.ProcessStartInfo]::new($exe.FullName)
    $launch.WorkingDirectory = $exe.Directory.FullName
    $launch.UseShellExecute = $false
    $null = [Diagnostics.Process]::Start($launch)
}
if (-not (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\PawnIO' -ErrorAction SilentlyContinue) -and
    -not (Get-ItemProperty 'HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\PawnIO' -ErrorAction SilentlyContinue)) {
    Write-Step 'PawnIO can be installed separately from its official installer. See README.'
}
Write-Step "Dashboard sensor endpoint: $DataUrl"
