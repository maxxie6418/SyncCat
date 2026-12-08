#requires -Version 7.0
[CmdletBinding()]
param(
    [switch]$DebugBuild,
    [switch]$SidecarsOnly,
    [switch]$PortableFolder,
    [switch]$WindowsBundles
)

$ErrorActionPreference = 'Stop'
$sourceDir = Split-Path -Parent $PSScriptRoot
$releaseRoot = Join-Path (Split-Path -Parent $sourceDir) 'releases'
$frontend = Join-Path $sourceDir 'frontend'
$agent = Join-Path $sourceDir 'agent'
$desktop = Join-Path $sourceDir 'desktop/src-tauri'
$binaries = Join-Path $desktop 'binaries'
$cache = (New-Item -ItemType Directory -Force (Join-Path $PSScriptRoot '.cache')).FullName
$version = (Get-Content -Raw -LiteralPath (Join-Path $sourceDir 'VERSION')).Trim()
$lock = Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'syncthing.lock.json') | ConvertFrom-Json -AsHashtable
$target = ((& rustc -vV | Select-String '^host: (.+)$').Matches.Groups[1].Value).Trim()
if ($WindowsBundles -and $PortableFolder) {
    throw 'Choose -PortableFolder for a local folder or -WindowsBundles for release artifacts.'
}
if (($WindowsBundles -or $PortableFolder) -and (!$IsWindows -or $target -ne 'x86_64-pc-windows-msvc' -or $DebugBuild -or $SidecarsOnly)) {
    throw 'Windows bundles require a Windows x64 release build.'
}
$asset = $lock.assets[$target]
if (!$asset) { throw "No locked Syncthing asset for host $target." }
$extension = if ($IsWindows) { '.exe' } else { '' }
$null = New-Item -ItemType Directory -Force $binaries
$go = (Get-Command go -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
if (!$go) { $go = Join-Path $cache "go/bin/go$extension" }
if (!(Test-Path -LiteralPath $go -PathType Leaf)) { throw 'Go was not found. Install Go or extract the official toolchain under src/scripts/.cache/go.' }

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
$engine = Join-Path $binaries "syncthing-$target$extension"
Copy-Item -LiteralPath (Join-Path $upstream "syncthing$extension") -Destination $engine -Force
if (!$IsWindows) { & chmod +x $engine; if ($LASTEXITCODE -ne 0) { throw 'chmod failed.' } }
$notices = (New-Item -ItemType Directory -Force (Join-Path $binaries 'syncthing-notices')).FullName
foreach ($name in 'LICENSE.txt','AUTHORS.txt','README.txt') {
    Copy-Item -LiteralPath (Join-Path $upstream $name) -Destination $notices -Force
}
@(
    "Syncthing $($lock.version), unmodified official binary from the Syncthing project."
    "Corresponding source: https://github.com/syncthing/syncthing/tree/$($lock.version)"
    "Official release: https://github.com/syncthing/syncthing/releases/tag/$($lock.version)"
    "Archive SHA256: $($asset.sha256)"
) | Set-Content -LiteralPath (Join-Path $notices 'SOURCE.txt') -Encoding utf8NoBOM

$agentBinary = Join-Path $binaries "synccat-agent-$target$extension"
$updaterBinary = Join-Path $binaries "synccat-updater-$target$extension"
$updatePublicKey = (Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'desktop-update-public-key.txt')).Trim()
if ($updatePublicKey -notmatch '^[A-Za-z0-9+/]{43}=$') { throw 'Invalid desktop update public key.' }
Push-Location -LiteralPath $agent
try {
    & $go build -trimpath -buildvcs=false -ldflags "-s -w -X main.appVersion=$version -X main.engineVersion=$($lock.version)" -o $agentBinary ./cmd/synccat-agent
    if ($LASTEXITCODE -ne 0) { throw 'Go build failed.' }
    & $go build -trimpath -buildvcs=false -ldflags "-s -w -X main.appVersion=$version -X main.publicKey=$updatePublicKey" -o $updaterBinary ./cmd/synccat-updater
    if ($LASTEXITCODE -ne 0) { throw 'Updater build failed.' }
} finally { Pop-Location }
if ($SidecarsOnly) { Write-Host "Prepared sidecars for $target."; return }

Push-Location -LiteralPath $frontend
try {
    $npm = if ($IsWindows) { 'npm.cmd' } else { 'npm' }
    & $npm ci --no-audit --no-fund
    if ($LASTEXITCODE -ne 0) { throw 'npm ci failed.' }
    & $npm run build
    if ($LASTEXITCODE -ne 0) { throw 'Frontend build failed.' }
} finally { Pop-Location }
$profile = if ($DebugBuild) { 'debug' } else { 'release' }
Push-Location -LiteralPath $desktop
try {
    $cargoArgs = @('build','--locked','--features','custom-protocol')
    if (!$DebugBuild) { $cargoArgs += '--release' }
    & cargo @cargoArgs
    if ($LASTEXITCODE -ne 0) { throw 'Desktop build failed.' }
    $metadata = & cargo metadata --locked --no-deps --format-version 1 | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0) { throw 'Unable to locate the Cargo output.' }
    $shell = Join-Path $metadata.target_directory "$profile/synccat$extension"
} finally { Pop-Location }

if ($IsWindows -and (Get-Item -LiteralPath $shell).VersionInfo.ProductVersion -ne $version) {
    throw 'The desktop executable version does not match src/VERSION.'
}

if ($PortableFolder) {
    # Keep existing portable copies intact, including any currently in use.
    $parent = (New-Item -ItemType Directory -Force (Join-Path $releaseRoot "v$version")).FullName
    $folder = Join-Path $parent "SyncCat-v$version-windows-x64-portable"
    if (Test-Path -LiteralPath $folder) {
        $folder += '-' + (Get-Date -Format 'yyyyMMdd-HHmmss')
    }
    $out = (New-Item -ItemType Directory -Path $folder).FullName
} else {
    $out = (New-Item -ItemType Directory -Force (Join-Path $releaseRoot "v$version/$target/$profile")).FullName
}
Copy-Item -LiteralPath $shell -Destination (Join-Path $out "SyncCat$extension") -Force
Copy-Item -LiteralPath $engine -Destination (Join-Path $out "syncthing$extension") -Force
Copy-Item -LiteralPath $agentBinary -Destination (Join-Path $out "synccat-agent$extension") -Force
Copy-Item -LiteralPath $updaterBinary -Destination (Join-Path $out "synccat-updater$extension") -Force
Copy-Item -LiteralPath $notices -Destination $out -Recurse -Force
Write-Host "SyncCat $version with Syncthing $($lock.version): $(Join-Path $out "SyncCat$extension")"
if ($PortableFolder) { Write-Output $out; return }

if ($WindowsBundles) {
    $packageRoot = Join-Path $releaseRoot "v$version"
    $prefix = "SyncCat-v$version-windows-x64"
    $zip = Join-Path $packageRoot "$prefix-portable.zip"
    $files = @('SyncCat.exe','synccat-agent.exe','syncthing.exe','synccat-updater.exe','syncthing-notices')
    Compress-Archive -LiteralPath ($files | ForEach-Object { Join-Path $out $_ }) -DestinationPath $zip -Force

    $config = Join-Path $cache ("installer-" + [guid]::NewGuid() + '.json')
    @{ version = $version } | ConvertTo-Json | Set-Content -LiteralPath $config -Encoding utf8NoBOM
    Push-Location -LiteralPath (Split-Path -Parent $desktop)
    try {
        & npx.cmd --yes '@tauri-apps/cli@2.13.0' bundle --bundles nsis --features custom-protocol --config $config --ci --no-sign
        if ($LASTEXITCODE -ne 0) { throw 'NSIS installer bundling failed.' }
    } finally {
        Pop-Location
        Remove-Item -LiteralPath $config
    }
    $installer = Join-Path (Split-Path -Parent $shell) "bundle/nsis/SyncCat_${version}_x64-setup.exe"
    $destination = Join-Path $packageRoot "$prefix-setup.exe"
    Copy-Item -LiteralPath $installer -Destination $destination -Force
    Write-Host "Windows installer: $destination"
    Write-Host "Portable package: $zip"
}
