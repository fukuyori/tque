[CmdletBinding()]
param(
    [ValidateSet('windows','darwin','linux')][string]$OS = 'windows',
    [ValidateSet('amd64','arm64')][string]$Arch = 'amd64',
    [string]$OutputDirectory
)
$ErrorActionPreference = 'Stop'
$repo = Split-Path $PSScriptRoot -Parent
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $repo 'dist' }
$OutputDirectory = $PSCmdlet.GetUnresolvedProviderPathFromPSPath($OutputDirectory)
$version = (Get-Content -LiteralPath (Join-Path $repo 'VERSION') -Raw).Trim()
if ($version -notmatch '^\d+\.\d+\.\d+$') { throw 'VERSION must be major.minor.patch' }
$extension = if ($OS -eq 'windows') { '.exe' } else { '' }
$output = Join-Path $OutputDirectory "tque-$OS-$Arch$extension"
$previousOS, $previousArch, $previousCGO = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
Push-Location $repo
try {
    New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
    $env:GOOS = $OS; $env:GOARCH = $Arch; $env:CGO_ENABLED = '0'
    & go build -mod=readonly -trimpath -ldflags '-s -w' -o $output .
    if ($LASTEXITCODE -ne 0) { throw 'Release build failed' }
    Write-Output "Built tque $version ($OS/$Arch): $output"
    if ($OS -eq 'windows') {
        # The server runs on Windows only; it has no console window and gets
        # its version from VERSION through -X (go:embed cannot reach it).
        $serverOutput = Join-Path $OutputDirectory "tque-server-$OS-$Arch.exe"
        & go build -mod=readonly -trimpath -ldflags "-s -w -H windowsgui -X main.version=$version" -o $serverOutput ./cmd/tque-server
        if ($LASTEXITCODE -ne 0) { throw 'Server release build failed' }
        Write-Output "Built tque-server $version ($OS/$Arch): $serverOutput"
    }"
} finally {
    $env:GOOS = $previousOS; $env:GOARCH = $previousArch; $env:CGO_ENABLED = $previousCGO
    Pop-Location
}
