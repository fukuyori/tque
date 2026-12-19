[CmdletBinding()]
param(
    [ValidateSet('amd64','arm64')][string]$Arch = 'amd64',
    [switch]$Sign,
    [string]$TimestampUrl = 'http://timestamp.sectigo.com',
    [string]$SignToolPath,
    [ValidateSet('SubjectName','Thumbprint')][string]$CertificateSelector = 'SubjectName',
    [switch]$MachineCertificateStore,
    [string]$ISCCPath = 'ISCC.exe'
)
$ErrorActionPreference = 'Stop'
$repo = Split-Path $PSScriptRoot -Parent
if (-not (Test-Path -LiteralPath (Join-Path $repo 'LICENSE'))) { throw 'Finalize the copyright holder and LICENSE before packaging.' }
if ((Get-Content -LiteralPath (Join-Path $repo 'LICENSE') -Raw).Contains('{{COPYRIGHT_HOLDER}}')) { throw 'LICENSE still contains an unresolved copyright holder.' }
if ($Sign) {
    . (Join-Path $PSScriptRoot 'signing.ps1')
    $null = Get-TqueCertificateArguments -Selector $CertificateSelector
    if ($TimestampUrl -notmatch '^https?://') { throw '-TimestampUrl is required with -Sign' }
    $SignToolPath = Resolve-TqueSignTool -Path $SignToolPath
}
$binary = Join-Path $repo '.work/build/tque-server.exe'
if (-not (Test-Path -LiteralPath $binary -PathType Leaf)) { throw "Run ./scripts/build-release.ps1 -Arch $Arch first: $binary does not exist." }
# The package is named after VERSION, so an executable built before VERSION
# changed must not go into it. collect-licenses.ps1 checks the OS and the CPU.
if ((Get-Item -LiteralPath $binary).LastWriteTimeUtc -lt (Get-Item -LiteralPath (Join-Path $repo 'VERSION')).LastWriteTimeUtc) {
    throw "Run ./scripts/build-release.ps1 -Arch $Arch again: $binary is older than VERSION."
}
$work = Join-Path $repo ('.work/installer-' + [guid]::NewGuid().ToString('N'))
$stage = Join-Path $work 'stage'
New-Item -ItemType Directory -Path $stage | Out-Null
# The working folder is removed at the end, also when a step fails.
try {
$version = (Get-Content -LiteralPath (Join-Path $repo 'VERSION') -Raw).Trim()
# The installer is for the server PC only; the ZIP holds the client.
Copy-Item -LiteralPath $binary -Destination $stage
foreach ($file in @('LICENSE','README.md','README.ja.md','CHANGELOG.md')) { Copy-Item -LiteralPath (Join-Path $repo $file) -Destination $stage }
$docsStage = Join-Path $stage 'docs'
New-Item -ItemType Directory -Path $docsStage | Out-Null
foreach ($file in @('user-manual.md','user-manual.ja.md')) { Copy-Item -LiteralPath (Join-Path $repo "docs/$file") -Destination $docsStage }
# Pictures the manuals link to.
Copy-Item -LiteralPath (Join-Path $repo 'docs/images') -Destination $docsStage -Recurse
& (Join-Path $PSScriptRoot 'collect-licenses.ps1') -OutputDirectory (Join-Path $stage 'third-party-licenses') -BinaryPath (Join-Path $stage 'tque-server.exe') -OS windows -Arch $Arch
$output = Join-Path $repo 'dist'
New-Item -ItemType Directory -Force -Path $output | Out-Null
$arguments = @('/Qp',"/DAppVersion=$version","/DTargetArch=$Arch","/DStageDir=$stage","/DOutputPath=$output")
$oldTool,$oldURL,$oldStore = $env:TQUE_SIGNTOOL_PATH,$env:TQUE_SIGN_TIMESTAMP_URL,$env:TQUE_SIGN_MACHINE_STORE
$oldSelector = $env:TQUE_SIGN_CERT_SELECTOR
try {
    if ($Sign) {
        $env:TQUE_SIGNTOOL_PATH = (Resolve-Path -LiteralPath $SignToolPath).Path
        $env:TQUE_SIGN_TIMESTAMP_URL = $TimestampUrl
        $env:TQUE_SIGN_MACHINE_STORE = if ($MachineCertificateStore) { '1' } else { '0' }
        $env:TQUE_SIGN_CERT_SELECTOR = $CertificateSelector
        $helper = Join-Path $PSScriptRoot 'sign-file.ps1'
        # Sign the copy; .work/build/tque-server.exe stays unsigned.
        & $helper -Path (Join-Path $stage 'tque-server.exe')
        if ($LASTEXITCODE -ne 0) { throw 'Executable signing failed: tque-server.exe' }
        $shellPath = (Get-Command powershell.exe).Source
        # Inno's quoted filename substitution; the certificate value is inherited, not interpolated.
        $signCommand = '$q' + $shellPath + '$q -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $q' + $helper + '$q -Path $f'
        $arguments += '/DEnableSigning=1'
        $arguments += '/Stque_sign=' + $signCommand
    }
    $arguments += (Join-Path $repo 'installer/tque.iss')
    & $ISCCPath @arguments
    if ($LASTEXITCODE -ne 0) { throw 'Installer compilation/signing failed' }
    if ($Sign) {
        & $SignToolPath verify /q /pa (Join-Path $output "tque-server-$version-windows-$Arch-setup.exe")
        if ($LASTEXITCODE -ne 0) { throw 'Installer signature verification failed' }
    }
} finally {
    $env:TQUE_SIGNTOOL_PATH=$oldTool; $env:TQUE_SIGN_TIMESTAMP_URL=$oldURL; $env:TQUE_SIGN_MACHINE_STORE=$oldStore
    $env:TQUE_SIGN_CERT_SELECTOR=$oldSelector
}
} finally {
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
