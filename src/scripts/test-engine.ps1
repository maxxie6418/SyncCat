#requires -Version 7.0
# Fail if a mandatory integration was filtered out, renamed, or skipped.
[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$lock = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'syncthing.lock.json') | ConvertFrom-Json
$target = if ($IsWindows) { 'x86_64-pc-windows-msvc' } elseif ($IsLinux) { 'x86_64-unknown-linux-gnu' } else { throw 'Unsupported CI platform.' }
$upstream = & (Join-Path $PSScriptRoot 'get-syncthing.ps1') -Target $target
$binary = Join-Path $upstream $(if ($IsWindows) { 'syncthing.exe' } else { 'syncthing' })
if (!(Test-Path -LiteralPath $binary -PathType Leaf)) { throw 'Missing verified test engine.' }

$required = @(
    'TestManagedEngine', 'TestMarkerMigration', 'TestNativePeerLifecycle',
    'TestDeviceNamesOnManagedEngines', 'TestDeviceIdentityExchange',
    'TestTransferPauseOnlyResumesOwnedSpaces', 'TestInviteJoinsAnUnpairedDeviceAndSyncs',
    'TestInviteRetriesFailedBinding', 'TestInviteRetryHonorsRemovedGrant'
)
if ($IsWindows) { $required += 'TestExplicitProxyExit' }
else { $required += 'TestDirectoryResolverRefusesInternalPathsAndLinks' }
$previousEngine = $env:SYNCCAT_TEST_ENGINE
$previousVersion = $env:SYNCCAT_TEST_ENGINE_VERSION
Push-Location (Join-Path $PSScriptRoot '../agent')
try {
    $env:SYNCCAT_TEST_ENGINE = $binary
    $env:SYNCCAT_TEST_ENGINE_VERSION = $lock.version
    $passed = @()
    $pattern = '^(' + ($required -join '|') + ')$'
    # Each integration package starts multiple engines. Avoid competing discovery,
    # startup and certificate generation during the invitation handshake.
    & go test -json -p 1 -count=1 -run $pattern ./internal/syncthing ./internal/shareinvite ./internal/connectivity ./internal/webadmin | ForEach-Object {
        $event = $_ | ConvertFrom-Json
        if ($event.Action -in 'output', 'build-output') { Write-Host $event.Output.TrimEnd() }
        if ($event.Action -eq 'pass' -and $event.Test) { $passed += $event.Test }
    }
    if ($LASTEXITCODE -ne 0) { throw 'Engine integration tests failed.' }
    $missing = $required | Where-Object { $_ -notin $passed }
    if ($missing) { throw "Missing or skipped mandatory tests: $($missing -join ', ')" }
} finally {
    Pop-Location
    $env:SYNCCAT_TEST_ENGINE = $previousEngine
    $env:SYNCCAT_TEST_ENGINE_VERSION = $previousVersion
}
