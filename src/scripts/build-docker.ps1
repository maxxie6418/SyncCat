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
$archive = "SyncCat-v$version-linux-amd64-docker.tar.gz"
$files = @('image.tar', 'compose.yaml', 'compose.update.yaml', 'compose.nas.yaml', 'deploy.sh', 'install-updater.py', 'README.md', 'synccat-updater', '.env')
try {
    $key = (Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'desktop-update-public-key.txt')).Trim()
    if ($key -notmatch '^[A-Za-z0-9+/]{43}=$') { throw 'Invalid update public key.' }
    $previousBuildEnv = @($env:GOOS, $env:GOARCH, $env:CGO_ENABLED)
    Push-Location -LiteralPath (Join-Path $source 'agent')
    try {
        $env:GOOS = 'linux'
        $env:GOARCH = 'amd64'
        $env:CGO_ENABLED = '0'
        & go build -mod=readonly -trimpath -buildvcs=false -ldflags "-s -w -X main.appVersion=$version -X main.publicKey=$key" -o (Join-Path $stage.FullName 'synccat-updater') ./cmd/synccat-updater
        if ($LASTEXITCODE -ne 0) { throw 'Docker host updater build failed.' }
    } finally {
        $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $previousBuildEnv
        Pop-Location
    }

    & docker @context image save --output (Join-Path $stage.FullName 'image.tar') $image
    if ($LASTEXITCODE -ne 0) { throw 'Could not export the image.' }
    foreach ($name in 'compose.yaml', 'compose.update.yaml', 'compose.nas.yaml', 'deploy.sh', 'install-updater.py', 'README.md') {
        $contents = [IO.File]::ReadAllText((Join-Path $deploy $name))
        [IO.File]::WriteAllText((Join-Path $stage.FullName $name), $contents.Replace("`r`n", "`n"))
    }
    [IO.File]::WriteAllText((Join-Path $stage.FullName '.env'), "SYNCCAT_VERSION=$version`n")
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
    foreach ($file in $files + @('SHA256SUMS', $archive)) {
        $path = Join-Path $stage.FullName $file
        if (Test-Path -LiteralPath $path -PathType Leaf) { Remove-Item -LiteralPath $path -Force }
    }
    Remove-Item -LiteralPath $stage.FullName
}
