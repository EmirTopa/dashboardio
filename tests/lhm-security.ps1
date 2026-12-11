# Exercise the production policy without running setup, changing ACLs, or registering a task.
$ErrorActionPreference = 'Stop'
$helper = Join-Path $PSScriptRoot '../scripts/lhm.ps1'
$ast = [Management.Automation.Language.Parser]::ParseFile($helper, [ref]$null, [ref]$null)
foreach ($statement in $ast.EndBlock.Statements) {
    if ($statement -is [Management.Automation.Language.FunctionDefinitionAst] -and
        $statement.Name -in @('Assert-ProtectedItem', 'Get-LhmSettings')) {
        . ([scriptblock]::Create($statement.Extent.Text))
    } elseif ($statement -is [Management.Automation.Language.AssignmentStatementAst] -and
        $statement.Left.Extent.Text -in @('$Port', '$trustedSids')) {
        . ([scriptblock]::Create($statement.Extent.Text))
    }
}

$fixture = [IO.Path]::GetTempFileName()
try {
    [IO.File]::WriteAllText($fixture, '<configuration><appSettings><add key="listenerIp" value="+"/></appSettings></configuration>')
    foreach ($case in @(
        @('0.9.6', $false, '127.0.0.1', 'false'),
        @('0.9.7', $false, '127.0.0.1', 'true'),
        @('0.9.6', $true, '+', 'true')
    )) {
        $AllowLan = $case[1]
        $settings = Get-LhmSettings $fixture ([version]$case[0])
        $bind = $settings.Document.SelectSingleNode("//add[@key='listenerIp']").value
        $enabled = $settings.Document.SelectSingleNode("//add[@key='runWebServerMenuItem']").value
        if ($bind -ne $case[2] -or $enabled -ne $case[3]) {
            throw "Unexpected web configuration for version $($case[0]) and AllowLan=$AllowLan"
        }
    }
} finally {
    [IO.File]::Delete($fixture)
}

# Use Windows' security descriptor parser with the same ACL shape as Get-Acl.
function Get-Acl([string]$LiteralPath) {
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetSecurityDescriptorSddlForm($fixtureSddl)
    return $acl
}
$directory = [pscustomobject]@{ FullName = 'fixture'; Attributes = [IO.FileAttributes]::Directory }
$fixtureSddl = 'O:BAG:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FR;;;BU)(A;OICIIO;GA;;;CO)'
Assert-ProtectedItem $directory
foreach ($sddl in @(
    'O:BAG:BAD:P(A;;FW;;;BU)',          # writable installation
    'O:BAG:BAD:P(A;OICIIO;GW;;;BU)',    # writable future dependency
    'O:BAG:BAD:P(A;;DC;;;BU)',          # replaceable child
    'O:BUG:BAD:P(A;;FR;;;BU)'           # owner can change the DACL
)) {
    $fixtureSddl = $sddl
    $rejected = $false
    try { Assert-ProtectedItem $directory } catch { $rejected = $true }
    if (-not $rejected) { throw "Unsafe ACL accepted: $sddl" }
}
Write-Output "Installer policy checks passed on PowerShell $($PSVersionTable.PSVersion)."
