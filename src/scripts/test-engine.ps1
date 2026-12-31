#requires -Version 7.0
# Fail if a mandatory integration was filtered out, renamed, or skipped.
[CmdletBinding()]
param([ValidateSet('Release', 'Recovery', 'SmallFiles', 'Continuity')][string]$Suite = 'Release')

$ErrorActionPreference = 'Stop'
$lock = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'syncthing.lock.json') | ConvertFrom-Json
$arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture) {
    'X64' { 'x86_64' }
    'Arm64' { 'aarch64' }
    default { throw 'Unsupported test architecture.' }
}
$target = if ($IsWindows) { "$arch-pc-windows-msvc" } elseif ($IsLinux) { "$arch-unknown-linux-gnu" } elseif ($IsMacOS) { "$arch-apple-darwin" } else { throw 'Unsupported test platform.' }
$upstream = & (Join-Path $PSScriptRoot 'get-syncthing.ps1') -Target $target
$binary = Join-Path $upstream $(if ($IsWindows) { 'syncthing.exe' } else { 'syncthing' })
if (!(Test-Path -LiteralPath $binary -PathType Leaf)) { throw 'Missing verified test engine.' }
if (!$IsWindows) { & chmod +x $binary; if ($LASTEXITCODE -ne 0) { throw 'chmod failed.' } }

$required = @(
    'TestManagedEngine', 'TestMarkerMigration', 'TestNativePeerLifecycle',
    'TestDeviceNamesOnManagedEngines', 'TestDeviceIdentityExchange',
    'TestTransferPauseOnlyResumesOwnedSpaces', 'TestInviteJoinsAnUnpairedDeviceAndSyncs',
    'TestInviteRetriesFailedBinding', 'TestInviteRetryHonorsRemovedGrant',
    'TestInviteBridgeTCP', 'TestInviteBridgeInheritsOnlyAuthorizedNetwork', 'TestInviteBridgeNetworkChange',
    'TestLinkInvitationRules', 'TestServiceLinkInvitation', 'TestInspectProgressOverLoopback', 'TestPeerSessionRoundTrip',
    'TestProbePairedEngines', 'TestDesktopRecoveryPeers', 'TestFocusLifecycle', 'TestScopedScan',
    'TestFocusedScanAndFileEvidence', 'TestSourceWaitAfterRestart', 'TestSharingEnginePeers'
)
if ($IsWindows) { $required += 'TestExplicitProxyExit' }
else { $required += 'TestDirectoryResolverRefusesInternalPathsAndLinks' }
$packages = @('./internal/syncthing', './internal/shareinvite', './internal/connectivity', './internal/webadmin')
$options = @('-tags=synccat_integration')
if ($Suite -ne 'Release') {
    if ($Suite -eq 'Recovery') {
        $required = @('TestLoopbackRecovery', 'TestLoopbackRouteTransfer')
        $packages = @('./internal/syncthing', './internal/tailnet')
    } elseif ($Suite -eq 'Continuity') {
        $required = @(
            'TestDesktopRecoveryPeers', 'TestScopedInviteGrant', 'TestOwnedTargets',
            'TestOwnedTargetRevalidation', 'TestProbeMemoryOnly', 'TestProbeRefusalAndCancel',
            'TestProbeSlowStream', 'TestPriorityLeaseRecovery', 'TestPriorityCompetition',
            'TestProbePairedEngines', 'TestPeerFramesAndLimits', 'TestPeerSessionRoundTrip',
            'TestSessionGrantAndRetry', 'TestSessionInvalidation', 'TestSessionAddressScope',
            'TestSessionLANEvidence', 'TestSessionLANSelectedRoute', 'TestProbeAgreement',
            'TestProbeTimeBoundAndFraming', 'TestProbeInvalidPlan', 'TestProbeBogusReceipt',
            'TestProbeLANBinding', 'TestSessionPauseAndUnbind',
            'TestFocusLifecycle', 'TestScopedScan'
        )
        $packages += './internal/tailnet'
    } else {
        $required = @('TestServiceSmallFiles')
        $packages = @('./internal/syncthing')
        $options += '-timeout=75m'
    }
}
$previousEngine = $env:SYNCCAT_TEST_ENGINE
$previousRclone = $env:SYNCCAT_TEST_RCLONE
$previousVersion = $env:SYNCCAT_TEST_ENGINE_VERSION
$previousSync = $env:SYNCCAT_TEST_SYNC
$previousLoad = $env:SYNCCAT_PRIORITY_LOAD
$previousCandidate = $env:SYNCCAT_PRIORITY_TEST
Push-Location (Join-Path $PSScriptRoot '../agent')
try {
    $env:SYNCCAT_TEST_ENGINE = $binary
    $env:SYNCCAT_TEST_ENGINE_VERSION = $lock.version
    $env:SYNCCAT_TEST_SYNC = '1'
    if ($Suite -eq 'Release' -and $target -eq 'x86_64-pc-windows-msvc') {
        # Only the Windows desktop package includes the independent cloud client.
        # Use its exact pinned executable with an isolated local HTTPS fixture.
        $cloudDir = Join-Path $PSScriptRoot '.cache/release-cloud'
        $null = & (Join-Path $PSScriptRoot 'get-rclone.ps1') -Target $target -Destination $cloudDir
        $env:SYNCCAT_TEST_RCLONE = Join-Path $cloudDir 'rclone.exe'
        $packages += './internal/cloud'
        $required += @('TestCloudAccountStore', 'TestCloudWebDAVTransport', 'TestWebDAVRoundTrip')
    }
    if ($Suite -eq 'Continuity') {
        $env:SYNCCAT_PRIORITY_LOAD = 'long'
        $env:SYNCCAT_PRIORITY_TEST = 'concurrency'
    }
    $passed = @()
    $pattern = '^(' + ($required -join '|') + ')$'
    # Each integration package starts multiple engines. Avoid competing discovery,
    # startup and certificate generation during the invitation handshake.
    & go test -json -p 1 -count=1 @options -run $pattern @packages | ForEach-Object {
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
    $env:SYNCCAT_TEST_RCLONE = $previousRclone
    $env:SYNCCAT_TEST_ENGINE_VERSION = $previousVersion
    $env:SYNCCAT_TEST_SYNC = $previousSync
    $env:SYNCCAT_PRIORITY_LOAD = $previousLoad
    $env:SYNCCAT_PRIORITY_TEST = $previousCandidate
}
