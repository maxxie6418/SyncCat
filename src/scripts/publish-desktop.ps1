#requires -Version 7.0
[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [string]$Artifacts,
    [Parameter(Mandatory)]
    [string]$DockerArtifacts
)

$ErrorActionPreference = 'Stop'
if ($env:GITHUB_EVENT_NAME -ne 'push' -or $env:GITHUB_REF -ne 'refs/heads/main') {
    throw 'SyncCat releases are published from a GitHub push to main.'
}

$source = Split-Path -Parent $PSScriptRoot
$version = (Get-Content -Raw -LiteralPath (Join-Path $source 'VERSION')).Trim()
$candidate = [semver]$version
$tag = "v$version"
$repo = $env:GITHUB_REPOSITORY
$existing = & gh release list --repo $repo --exclude-drafts --limit 100 --json tagName
if ($LASTEXITCODE -ne 0) { throw 'Unable to read the published versions.' }
foreach ($release in ($existing | ConvertFrom-Json)) {
    $published = $null
    if ([semver]::TryParse(($release.tagName -creplace '^v',''), [ref]$published) -and $published -ge $candidate) {
        Write-Host "$tag was built. Release $($release.tagName) is already published."
        return
    }
}

$prefix = "SyncCat-$tag-windows-x64"
$artifactRoot = (Resolve-Path -LiteralPath $Artifacts).Path
$installer = @(Get-ChildItem -LiteralPath $artifactRoot -Recurse -File -Filter "$prefix-setup.exe")
if ($installer.Count -ne 1) { throw 'Exactly one Windows installer is required.' }
$packageRoot = $installer[0].DirectoryName
$portable = Join-Path $packageRoot "$prefix-portable.zip"
if (!(Test-Path -LiteralPath $portable -PathType Leaf)) { throw 'The portable update ZIP is missing.' }
$dockerRoot = (Resolve-Path -LiteralPath $DockerArtifacts).Path
$docker = @(Get-ChildItem -LiteralPath $dockerRoot -Recurse -File -Filter "SyncCat-$tag-linux-amd64-docker.tar.gz")
if ($docker.Count -ne 1) { throw 'Exactly one Docker archive for the release version is required.' }
$publicKey = (Get-Content -Raw -LiteralPath (Join-Path $PSScriptRoot 'desktop-update-public-key.txt')).Trim()
Push-Location -LiteralPath (Join-Path $source 'agent')
try {
    & go run -ldflags "-X main.publicKey=$publicKey" ./cmd/synccat-updater sign --version $tag --stage $packageRoot --docker $docker[0].FullName
    if ($LASTEXITCODE -ne 0) { throw 'Unable to sign the release update manifest.' }
} finally { Pop-Location }

$draft = & gh release view $tag --repo $repo --json isDraft,targetCommitish 2>$null
if ($LASTEXITCODE -eq 0) {
    $draft = $draft | ConvertFrom-Json
    if (!$draft.isDraft -or $draft.targetCommitish -ne $env:GITHUB_SHA) {
        throw "Release $tag already exists for a different publish state or commit."
    }
} else {
    $notes = @(Select-String -LiteralPath (Join-Path (Split-Path -Parent $source) 'CHANGELOG.md') -SimpleMatch "[$tag]" |
        ForEach-Object Line) -join "`n"
    if (!$notes) { $notes = "SyncCat $tag · Windows x64 and Docker Linux amd64" }
    $options = @()
    if ($candidate.PreReleaseLabel) { $options += '--prerelease' }
    & gh release create $tag --repo $repo --draft --target $env:GITHUB_SHA --title "SyncCat $tag" --notes $notes @options
    if ($LASTEXITCODE -ne 0) { throw 'Unable to create the draft release.' }
}
$assets = @($installer[0].FullName, $portable, (Join-Path $packageRoot 'synccat-update.json'), $docker[0].FullName)
& gh release upload $tag @assets --repo $repo --clobber
if ($LASTEXITCODE -ne 0) { throw 'Release assets did not finish uploading. The release remains a draft.' }
& gh release edit $tag --repo $repo --draft=false
if ($LASTEXITCODE -ne 0) { throw 'Unable to publish the SyncCat release.' }
