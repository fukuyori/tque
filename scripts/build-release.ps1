[CmdletBinding()]
param(
    [ValidateSet('windows','darwin','linux')][string]$OS = 'windows',
    [ValidateSet('amd64','arm64')][string]$Arch = 'amd64',
    [string]$OutputDirectory,
    # -Sign signs tque.exe and tque-server.exe (Windows only) with the
    # certificate named by CODESIGN_CERT, as build-installer.ps1 does.
    [switch]$Sign,
    [string]$TimestampUrl = 'http://timestamp.sectigo.com',
    [string]$SignToolPath,
    [ValidateSet('SubjectName','Thumbprint')][string]$CertificateSelector = 'SubjectName',
    [switch]$MachineCertificateStore
)
$ErrorActionPreference = 'Stop'
$repo = Split-Path $PSScriptRoot -Parent
if ($Sign) {
    if ($OS -ne 'windows') { throw '-Sign is only supported with -OS windows' }
    . (Join-Path $PSScriptRoot 'signing.ps1')
    $null = Get-TqueCertificateArguments -Selector $CertificateSelector
    if ($TimestampUrl -notmatch '^https?://') { throw '-TimestampUrl is required with -Sign' }
    $SignToolPath = Resolve-TqueSignTool -Path $SignToolPath
}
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
    # The server gets its version from VERSION through -X (go:embed cannot
    # reach it). On Windows it has no console window.
    $serverOutput = Join-Path $OutputDirectory "tque-server-$OS-$Arch$extension"
    $serverFlags = "-s -w -X main.version=$version"
    if ($OS -eq 'windows') { $serverFlags += ' -H windowsgui' }
    & go build -mod=readonly -trimpath -ldflags $serverFlags -o $serverOutput ./cmd/tque-server
    if ($LASTEXITCODE -ne 0) { throw 'Server release build failed' }
    Write-Output "Built tque-server $version ($OS/$Arch): $serverOutput"
} finally {
    $env:GOOS = $previousOS; $env:GOARCH = $previousArch; $env:CGO_ENABLED = $previousCGO
    Pop-Location
}
if ($Sign) {
    $oldTool,$oldURL,$oldStore,$oldSelector = $env:TQUE_SIGNTOOL_PATH,$env:TQUE_SIGN_TIMESTAMP_URL,$env:TQUE_SIGN_MACHINE_STORE,$env:TQUE_SIGN_CERT_SELECTOR
    try {
        $env:TQUE_SIGNTOOL_PATH = (Resolve-Path -LiteralPath $SignToolPath).Path
        $env:TQUE_SIGN_TIMESTAMP_URL = $TimestampUrl
        $env:TQUE_SIGN_MACHINE_STORE = if ($MachineCertificateStore) { '1' } else { '0' }
        $env:TQUE_SIGN_CERT_SELECTOR = $CertificateSelector
        foreach ($file in @($output, $serverOutput)) {
            & (Join-Path $PSScriptRoot 'sign-file.ps1') -Path $file
            if ($LASTEXITCODE -ne 0) { throw "Signing failed: $file" }
            Write-Output "Signed: $file"
        }
    } finally {
        $env:TQUE_SIGNTOOL_PATH=$oldTool; $env:TQUE_SIGN_TIMESTAMP_URL=$oldURL; $env:TQUE_SIGN_MACHINE_STORE=$oldStore
        $env:TQUE_SIGN_CERT_SELECTOR=$oldSelector
    }
}
