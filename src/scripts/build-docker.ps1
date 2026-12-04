#requires -Version 7.0
param(
    [string]$DockerContext,
    [string]$ReleaseRoot,
    [switch]$ImageOnly
)

$ErrorActionPreference = 'Stop'
$source = Split-Path -Parent $PSScriptRoot
$repo = Split-Path -Parent $source
$deploy = Join-Path $source 'deploy/docker'
if (!$ReleaseRoot) { $ReleaseRoot = Join-Path $repo 'releases' }
$version = (Get-Content -Raw -LiteralPath (Join-Path $source 'VERSION')).Trim()
if ($version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$') { throw 'Invalid SyncCat Docker version.' }
$image = "synccat:v$version"
$context = @()
if ($DockerContext) { $context = @('--context', $DockerContext) }

& docker @context build --platform linux/amd64 --tag $image --label "org.opencontainers.image.version=$version" --file (Join-Path $deploy 'Dockerfile') $source
if ($LASTEXITCODE -ne 0) { throw 'SyncCat Docker build failed.' }
if ($ImageOnly) { return }

$release = New-Item -ItemType Directory -Force (Join-Path $ReleaseRoot "v$version/linux-amd64/docker")
$stage = New-Item -ItemType Directory (Join-Path ([IO.Path]::GetTempPath()) ("synccat-docker-" + [guid]::NewGuid()))
try {
    $archive = "SyncCat-v$version-linux-amd64-docker.tar.gz"
    & docker @context image save --output (Join-Path $stage.FullName 'image.tar') $image
    if ($LASTEXITCODE -ne 0) { throw 'Could not export the image.' }
    foreach ($name in 'compose.yaml', 'deploy.sh', 'README.md') {
        Copy-Item -LiteralPath (Join-Path $deploy $name) -Destination $stage.FullName
    }
    [IO.File]::WriteAllText((Join-Path $stage.FullName '.env'), "SYNCCAT_VERSION=$version`n")
    $files = @('image.tar', 'compose.yaml', 'deploy.sh', 'README.md', '.env')
    $sums = foreach ($file in $files) {
        $digest = (Get-FileHash -LiteralPath (Join-Path $stage.FullName $file) -Algorithm SHA256).Hash.ToLowerInvariant()
        "$digest  $file"
    }
    [IO.File]::WriteAllText((Join-Path $stage.FullName 'SHA256SUMS'), ($sums -join "`n") + "`n")
    & tar -czf (Join-Path $stage.FullName $archive) -C $stage.FullName @files SHA256SUMS
    if ($LASTEXITCODE -ne 0) { throw 'Could not create the Docker release archive.' }
    $archivePath = Join-Path $release.FullName $archive
    Move-Item -LiteralPath (Join-Path $stage.FullName $archive) -Destination $archivePath -Force
    Write-Output $archivePath
} finally {
    foreach ($file in 'image.tar', 'compose.yaml', 'deploy.sh', 'README.md', '.env', 'SHA256SUMS', $archive) {
        $path = Join-Path $stage.FullName $file
        if (Test-Path -LiteralPath $path -PathType Leaf) { Remove-Item -LiteralPath $path -Force }
    }
    Remove-Item -LiteralPath $stage.FullName
}
