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

function Get-VerifiedRcloneFile([string]$Uri, [string]$Name, [string]$Digest, [string]$Fallback) {
    $path = Join-Path $cache $Name
    if (!(Test-Path -LiteralPath $path -PathType Leaf)) {
        $part = Join-Path $cache ([guid]::NewGuid().ToString() + '.part')
        try {
            try {
                Invoke-WebRequest -Uri $Uri -OutFile $part -MaximumRetryCount 3
            } catch {
                if (!$Fallback) { throw }
                [IO.File]::Delete($part)
                Write-Warning "Download failed for $Name. Trying the second official source."
                Invoke-WebRequest -Uri $Fallback -OutFile $part -MaximumRetryCount 3
            }
            # A mismatched digest is fatal, even if another source is available.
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

$url = "https://github.com/rclone/rclone/releases/download/$($lock.version)/$($asset.archive)"
$mirror = "https://downloads.rclone.org/$($lock.version)/$($asset.archive)"
$archive = Get-VerifiedRcloneFile $url $asset.archive $asset.sha256 $mirror
$license = Join-Path $PSScriptRoot "licenses/rclone-$($lock.version).txt"
if ((Get-FileHash -LiteralPath $license -Algorithm SHA256).Hash -ne $lock.licenseSha256) {
    throw "The license must match the pinned rclone release: $($lock.license)"
}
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
