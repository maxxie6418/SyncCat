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

# Inspect both Windows artifacts before signing. The portable updater also
# caps the total extracted size, independently of the signed ZIP size.
$desktop = Join-Path $repo ".desktop-release/$prefix-windows-x64"
$portable = "$desktop-portable.zip"
$zip = [IO.Compression.ZipFile]::OpenRead($portable)
try {
    if (($zip.Entries | Measure-Object -Property Length -Sum).Sum -gt 256MB) {
        throw 'The portable build exceeds the updater extraction limit.'
    }
} finally { $zip.Dispose() }

$lock = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'rclone.lock.json') | ConvertFrom-Json -AsHashtable
$hashes = @{
    'rclone.exe' = $lock.assets['x86_64-pc-windows-msvc'].executableSha256
    'rclone-LICENSE.txt' = $lock.licenseSha256
}
foreach ($file in $portable,"$desktop-setup.exe") {
    $stage = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
    try {
        & 7z x -y -bso0 "-o$stage" $file 'rclone.exe' 'rclone-LICENSE.txt' 'synccat-agent.exe'
        if ($LASTEXITCODE -ne 0) { throw "Cannot inspect $file." }
        foreach ($name in 'rclone.exe','rclone-LICENSE.txt','synccat-agent.exe') {
            $actual = (Get-FileHash -LiteralPath (Join-Path $stage $name) -Algorithm SHA256).Hash
            if ($name -eq 'synccat-agent.exe' -and $file -eq $portable) { $hashes[$name] = $actual }
            if ($actual -ne $hashes[$name]) { throw "Invalid $name in $file." }
        }
        Write-Host "Verified rclone $($lock.version), license and matching agent in $file."
    } finally {
        if (Test-Path -LiteralPath $stage) { Remove-Item -LiteralPath $stage -Force -Recurse }
    }
}
