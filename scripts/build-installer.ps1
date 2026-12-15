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
& (Join-Path $PSScriptRoot 'build-release.ps1') -OS windows -Arch $Arch
$stage = Join-Path $repo ('dist/installer-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $stage | Out-Null
Copy-Item -LiteralPath (Join-Path $repo "dist/tque-windows-$Arch.exe") -Destination (Join-Path $stage 'tque.exe')
Copy-Item -LiteralPath (Join-Path $repo "dist/tque-server-windows-$Arch.exe") -Destination (Join-Path $stage 'tque-server.exe')
foreach ($file in @('LICENSE','README.md','README.ja.md','CHANGELOG.md')) { Copy-Item -LiteralPath (Join-Path $repo $file) -Destination $stage }
$docsStage = Join-Path $stage 'docs'
New-Item -ItemType Directory -Path $docsStage | Out-Null
foreach ($file in @('user-manual.md','user-manual.ja.md')) { Copy-Item -LiteralPath (Join-Path $repo "docs/$file") -Destination $docsStage }
& (Join-Path $PSScriptRoot 'collect-licenses.ps1') -OutputDirectory (Join-Path $stage 'third-party-licenses') -BinaryPath (Join-Path $stage 'tque.exe') -OS windows -Arch $Arch
# The server links more modules (SQLite, systray); collect them separately.
& (Join-Path $PSScriptRoot 'collect-licenses.ps1') -OutputDirectory (Join-Path $stage 'third-party-licenses-server') -BinaryPath (Join-Path $stage 'tque-server.exe') -OS windows -Arch $Arch
$version = (Get-Content -LiteralPath (Join-Path $repo 'VERSION') -Raw).Trim()
$output = Join-Path $repo 'dist'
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
        foreach ($exe in @('tque.exe','tque-server.exe')) {
            & $helper -Path (Join-Path $stage $exe)
            if ($LASTEXITCODE -ne 0) { throw "Executable signing failed: $exe" }
        }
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
        & $SignToolPath verify /q /pa (Join-Path $output "tque-$version-windows-$Arch-setup.exe")
        if ($LASTEXITCODE -ne 0) { throw 'Installer signature verification failed' }
    }
} finally {
    $env:TQUE_SIGNTOOL_PATH=$oldTool; $env:TQUE_SIGN_TIMESTAMP_URL=$oldURL; $env:TQUE_SIGN_MACHINE_STORE=$oldStore
    $env:TQUE_SIGN_CERT_SELECTOR=$oldSelector
}
