#requires -Version 7.0
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Target,
    [Parameter(Mandatory)][string]$Destination
)

$ErrorActionPreference = 'Stop'
$lock = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'rclone.lock.json') | ConvertFrom-Json -AsHashtable
$asset = $lock.assets[$Target]
if (!$asset) { throw "No locked rclone asset for $Target." }
$cache = (New-Item -ItemType Directory -Force (Join-Path $PSScriptRoot '.cache')).FullName

function Get-VerifiedRcloneFile([string]$Uri, [string]$Name, [string]$Digest) {
    $path = Join-Path $cache $Name
    if (!(Test-Path -LiteralPath $path -PathType Leaf)) {
        $part = Join-Path $cache ([guid]::NewGuid().ToString() + '.part')
        try {
            Invoke-WebRequest -Uri $Uri -OutFile $part -MaximumRetryCount 3
            if ((Get-FileHash -LiteralPath $part -Algorithm SHA256).Hash -ne $Digest) {
                throw "Downloaded file failed SHA256 verification: $Name"
            }
            [IO.File]::Move($part, $path, $true)
        } finally {
            [IO.File]::Delete($part)
        }
    }
    if ((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ne $Digest) {
        throw "Cached file failed SHA256 verification: $path"
    }
    return $path
}

$url = "https://downloads.rclone.org/$($lock.version)/$($asset.archive)"
$archive = Get-VerifiedRcloneFile $url $asset.archive $asset.sha256
$license = Get-VerifiedRcloneFile $lock.license "rclone-$($lock.version)-COPYING" $lock.licenseSha256
$root = (New-Item -ItemType Directory -Force $Destination).FullName
$exe = Join-Path $root 'rclone.exe'
# Extract only the pinned executable, including on a warm build.
$zip = [IO.Compression.ZipFile]::OpenRead($archive)
try {
    $entry = $zip.GetEntry([IO.Path]::GetFileNameWithoutExtension($asset.archive) + '/rclone.exe')
    if (!$entry) { throw 'The rclone executable is missing from the verified archive.' }
    [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $exe, $true)
} finally {
    $zip.Dispose()
}
if ((Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash -ne $asset.executableSha256) {
    throw 'Extracted rclone.exe failed SHA256 verification.'
}
Copy-Item -LiteralPath $license -Destination (Join-Path $root 'rclone-LICENSE.txt') -Force
Write-Host "Verified rclone $($lock.version) for $Target."
return $asset.executableSha256
