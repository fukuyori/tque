[CmdletBinding()]
param(
    [ValidateSet('amd64','arm64')][string]$Arch = 'amd64',
    [string]$OutputDirectory,
    # -Sign signs the executables in the ZIP with the certificate named by
    # CODESIGN_CERT, as build-installer.ps1 does.
    [switch]$Sign,
    [string]$TimestampUrl = 'http://timestamp.sectigo.com',
    [string]$SignToolPath,
    [ValidateSet('SubjectName','Thumbprint')][string]$CertificateSelector = 'SubjectName',
    [switch]$MachineCertificateStore
)
# Makes the Windows ZIP: tque-<version>-windows-<arch>.zip and its .sha256,
# with the client and the server as scripts/package-zip.sh does. Run
# build-release.ps1 first: this packages the executables in .work/build as
# they are.
$ErrorActionPreference = 'Stop'
$repo = Split-Path $PSScriptRoot -Parent
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $repo 'dist' }
$OutputDirectory = $PSCmdlet.GetUnresolvedProviderPathFromPSPath($OutputDirectory)
if (-not (Test-Path -LiteralPath (Join-Path $repo 'LICENSE'))) { throw 'Finalize the copyright holder and LICENSE before packaging.' }
if ((Get-Content -LiteralPath (Join-Path $repo 'LICENSE') -Raw).Contains('{{COPYRIGHT_HOLDER}}')) { throw 'LICENSE still contains an unresolved copyright holder.' }
$version = (Get-Content -LiteralPath (Join-Path $repo 'VERSION') -Raw).Trim()
if ($version -notmatch '^\d+\.\d+\.\d+$') { throw 'VERSION must be major.minor.patch' }
$programs = @('tque.exe','tque-server.exe')
foreach ($program in $programs) {
    $binary = Join-Path $repo ".work/build/$program"
    if (-not (Test-Path -LiteralPath $binary -PathType Leaf)) { throw "Run ./scripts/build-release.ps1 -Arch $Arch first: $binary does not exist." }
    # The package is named after VERSION, so an executable built before VERSION
    # changed must not go into it. collect-licenses.ps1 checks the OS and the CPU.
    if ((Get-Item -LiteralPath $binary).LastWriteTimeUtc -lt (Get-Item -LiteralPath (Join-Path $repo 'VERSION')).LastWriteTimeUtc) {
        throw "Run ./scripts/build-release.ps1 -Arch $Arch again: $binary is older than VERSION."
    }
}
if ($Sign) {
    . (Join-Path $PSScriptRoot 'signing.ps1')
    $null = Get-TqueCertificateArguments -Selector $CertificateSelector
    if ($TimestampUrl -notmatch '^https?://') { throw '-TimestampUrl is required with -Sign' }
    $SignToolPath = Resolve-TqueSignTool -Path $SignToolPath
}
$name = "tque-$version-windows-$Arch"
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$archive = Join-Path $OutputDirectory "$name.zip"
$work = Join-Path ([System.IO.Path]::GetTempPath()) ('tque-zip-' + [guid]::NewGuid().ToString('N'))
$stage = Join-Path $work $name
New-Item -ItemType Directory -Path $stage | Out-Null
# The working folder is removed at the end, also when a step fails.
try {
    foreach ($program in $programs) { Copy-Item -LiteralPath (Join-Path $repo ".work/build/$program") -Destination $stage }
    if ($Sign) {
        # Sign the copies; those in .work/build stay unsigned.
        $oldTool,$oldURL,$oldStore,$oldSelector = $env:TQUE_SIGNTOOL_PATH,$env:TQUE_SIGN_TIMESTAMP_URL,$env:TQUE_SIGN_MACHINE_STORE,$env:TQUE_SIGN_CERT_SELECTOR
        try {
            $env:TQUE_SIGNTOOL_PATH = (Resolve-Path -LiteralPath $SignToolPath).Path
            $env:TQUE_SIGN_TIMESTAMP_URL = $TimestampUrl
            $env:TQUE_SIGN_MACHINE_STORE = if ($MachineCertificateStore) { '1' } else { '0' }
            $env:TQUE_SIGN_CERT_SELECTOR = $CertificateSelector
            foreach ($program in $programs) {
                & (Join-Path $PSScriptRoot 'sign-file.ps1') -Path (Join-Path $stage $program)
                if ($LASTEXITCODE -ne 0) { throw "Executable signing failed: $program" }
            }
        } finally {
            $env:TQUE_SIGNTOOL_PATH=$oldTool; $env:TQUE_SIGN_TIMESTAMP_URL=$oldURL; $env:TQUE_SIGN_MACHINE_STORE=$oldStore
            $env:TQUE_SIGN_CERT_SELECTOR=$oldSelector
        }
    }
    foreach ($file in @('LICENSE','README.md','README.ja.md','CHANGELOG.md')) { Copy-Item -LiteralPath (Join-Path $repo $file) -Destination $stage }
    $docs = Join-Path $stage 'docs'
    New-Item -ItemType Directory -Path $docs | Out-Null
    foreach ($file in @('user-manual.md','user-manual.ja.md')) { Copy-Item -LiteralPath (Join-Path $repo "docs/$file") -Destination $docs }
    # Pictures the manuals link to.
    Copy-Item -LiteralPath (Join-Path $repo 'docs/images') -Destination $docs -Recurse
    & (Join-Path $PSScriptRoot 'collect-licenses.ps1') -OutputDirectory (Join-Path $stage 'third-party-licenses') -BinaryPath (Join-Path $stage 'tque.exe') -OS windows -Arch $Arch
    & (Join-Path $PSScriptRoot 'collect-licenses.ps1') -OutputDirectory (Join-Path $stage 'third-party-licenses-server') -BinaryPath (Join-Path $stage 'tque-server.exe') -OS windows -Arch $Arch
    # The ZIP holds one folder named like the archive, as package-zip.sh does.
    # Both files are made in the working folder and moved out only when
    # complete, so a failure while building leaves the output folder as it was.
    $tempZip = Join-Path $work "$name.zip"
    Compress-Archive -LiteralPath $stage -DestinationPath $tempZip
    $hash = (Get-FileHash -LiteralPath $tempZip -Algorithm SHA256).Hash.ToLowerInvariant()
    # Same format as sha256sum: "<hash>  <file name>".
    [System.IO.File]::WriteAllText("$tempZip.sha256", "$hash  $name.zip`n")
    # An existing ZIP and checksum of the same name are replaced, and only
    # by complete new ones. The old checksum is removed first, so a failure
    # never leaves a checksum that does not match the ZIP beside it.
    Remove-Item -LiteralPath "$archive.sha256" -Force -ErrorAction SilentlyContinue
    if (Test-Path -LiteralPath "$archive.sha256") { throw "Cannot replace the checksum: $archive.sha256" }
    Move-Item -LiteralPath $tempZip -Destination $archive -Force
    Move-Item -LiteralPath "$tempZip.sha256" -Destination "$archive.sha256" -Force
    Write-Output "Packaged: $archive"
} finally {
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
