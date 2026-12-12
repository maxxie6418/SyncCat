#requires -Version 7.0
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Target)

$ErrorActionPreference = 'Stop'
$lock = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'syncthing.lock.json') | ConvertFrom-Json -AsHashtable
$asset = $lock.assets[$Target]
if (!$asset) { throw "No locked Syncthing asset for host $Target." }
$cache = (New-Item -ItemType Directory -Force (Join-Path $PSScriptRoot '.cache')).FullName

# The archive is the verified input even on a warm build. Extract each time so
# edits to a cached executable cannot bypass the digest check.
$archive = Join-Path $cache $asset.archive
if (!(Test-Path -LiteralPath $archive -PathType Leaf)) {
    $download = Join-Path $cache ([guid]::NewGuid().ToString() + '.part')
    try {
        $url = "https://github.com/syncthing/syncthing/releases/download/$($lock.version)/$($asset.archive)"
        $curl = Get-Command curl -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($curl) {
            & $curl.Source --fail --location --silent --show-error --retry 3 --retry-all-errors --connect-timeout 20 --speed-time 60 --speed-limit 512 --output $download $url
            if ($LASTEXITCODE -ne 0) { throw "Could not download $($asset.archive)." }
        } else {
            Invoke-WebRequest -Uri $url -OutFile $download -MaximumRetryCount 3
        }
        if ((Get-FileHash -LiteralPath $download -Algorithm SHA256).Hash -ne $asset.sha256) {
            throw "Downloaded archive failed SHA256 verification: $($asset.archive)"
        }
        [IO.File]::Move($download, $archive, $true)
    } finally {
        if (Test-Path -LiteralPath $download) { Remove-Item -LiteralPath $download }
    }
}
if ((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ne $asset.sha256) {
    throw "Cached archive failed SHA256 verification: $archive"
}
& tar -xf $archive -C $cache
if ($LASTEXITCODE -ne 0) { throw 'Could not extract the verified engine archive.' }
$upstream = Join-Path $cache ($asset.archive -replace '\.(tar\.gz|zip)$','')
return $upstream
