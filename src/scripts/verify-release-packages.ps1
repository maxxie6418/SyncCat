#requires -Version 7.0
$ErrorActionPreference = 'Stop'
$source = Split-Path -Parent $PSScriptRoot
$repo = Split-Path -Parent $source
$version = (Get-Content -Raw -LiteralPath (Join-Path $source 'VERSION')).Trim()
$prefix = "SyncCat-v$version"
$expected = @{
    ".desktop-release/$prefix-windows-x64-setup.exe" = $env:INSTALLER_SHA256
    ".desktop-release/$prefix-windows-x64-portable.zip" = $env:PORTABLE_SHA256
    ".docker-release/$prefix-linux-amd64-docker.tar.gz" = $env:DOCKER_SHA256
}
foreach ($entry in $expected.GetEnumerator()) {
    $path = Join-Path $repo $entry.Key
    if ($entry.Value -notmatch '^[0-9A-Fa-f]{64}$' -or
        (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ne $entry.Value) {
        throw "Invalid build package or SHA-256: $($entry.Key)"
    }
    Write-Host "Verified $($entry.Key)"
}
