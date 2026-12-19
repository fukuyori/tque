# Builds tque and tque-server (.exe on Windows) into .work/build, replacing
# earlier ones; dist holds packages only. They are not signed:
# build-installer.ps1 and package-zip.ps1 package these files without building
# again, and sign their own copies with -Sign.
[CmdletBinding()]
param(
    [ValidateSet('windows','darwin','linux')][string]$OS = 'windows',
    [ValidateSet('amd64','arm64')][string]$Arch = 'amd64',
    [string]$OutputDirectory
)
$ErrorActionPreference = 'Stop'
if ($OS -eq 'darwin' -and $Arch -eq 'amd64') { throw 'macOS on Intel is not supported; use -Arch arm64.' }
$repo = Split-Path $PSScriptRoot -Parent
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $repo '.work/build' }
$OutputDirectory = $PSCmdlet.GetUnresolvedProviderPathFromPSPath($OutputDirectory)
$version = (Get-Content -LiteralPath (Join-Path $repo 'VERSION') -Raw).Trim()
if ($version -notmatch '^\d+\.\d+\.\d+$') { throw 'VERSION must be major.minor.patch' }
$extension = if ($OS -eq 'windows') { '.exe' } else { '' }
$output = Join-Path $OutputDirectory "tque$extension"
$previousOS, $previousArch, $previousCGO = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
Push-Location $repo
try {
    New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
    $env:GOOS = $OS; $env:GOARCH = $Arch; $env:CGO_ENABLED = '0'
    & go build -mod=readonly -trimpath -ldflags '-s -w' -o $output .
    if ($LASTEXITCODE -ne 0) { throw 'Release build failed' }
    Write-Output "Built tque $version ($OS/$Arch): $output"
    # The server gets its version from VERSION through -X (go:embed cannot
    # reach it). On Windows it has no console window.
    $serverOutput = Join-Path $OutputDirectory "tque-server$extension"
    $serverFlags = "-s -w -X main.version=$version"
    if ($OS -eq 'windows') { $serverFlags += ' -H windowsgui' }
    & go build -mod=readonly -trimpath -ldflags $serverFlags -o $serverOutput ./cmd/tque-server
    if ($LASTEXITCODE -ne 0) { throw 'Server release build failed' }
    Write-Output "Built tque-server $version ($OS/$Arch): $serverOutput"
} finally {
    $env:GOOS = $previousOS; $env:GOARCH = $previousArch; $env:CGO_ENABLED = $previousCGO
    Pop-Location
}
