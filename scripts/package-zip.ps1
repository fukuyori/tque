[CmdletBinding()]
param(
    [ValidateSet('amd64','arm64')][string]$Arch = 'amd64',
    [string]$OutputDirectory,
    # -Sign signs tque.exe in the ZIP with the certificate named by
    # CODESIGN_CERT (through build-release.ps1 -Sign).
    [switch]$Sign,
    [string]$TimestampUrl = 'http://timestamp.sectigo.com',
    [string]$SignToolPath,
    [ValidateSet('SubjectName','Thumbprint')][string]$CertificateSelector = 'SubjectName',
    [switch]$MachineCertificateStore
)
# Builds the Windows client ZIP: tque-<version>-windows-<arch>.zip and its
# .sha256, with the same contents as scripts/package-zip.sh. The ZIP carries
# the client only; tque-server.exe ships in the Windows installer.
$ErrorActionPreference = 'Stop'
$repo = Split-Path $PSScriptRoot -Parent
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $repo 'dist' }
$OutputDirectory = $PSCmdlet.GetUnresolvedProviderPathFromPSPath($OutputDirectory)
if (-not (Test-Path -LiteralPath (Join-Path $repo 'LICENSE'))) { throw 'Finalize the copyright holder and LICENSE before packaging.' }
if ((Get-Content -LiteralPath (Join-Path $repo 'LICENSE') -Raw).Contains('{{COPYRIGHT_HOLDER}}')) { throw 'LICENSE still contains an unresolved copyright holder.' }
$version = (Get-Content -LiteralPath (Join-Path $repo 'VERSION') -Raw).Trim()
if ($version -notmatch '^\d+\.\d+\.\d+$') { throw 'VERSION must be major.minor.patch' }
$name = "tque-$version-windows-$Arch"
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$archive = Join-Path $OutputDirectory "$name.zip"
$work = Join-Path ([System.IO.Path]::GetTempPath()) ('tque-zip-' + [guid]::NewGuid().ToString('N'))
$stage = Join-Path $work $name
New-Item -ItemType Directory -Path $stage | Out-Null
# The working folder is removed at the end, also when a step fails.
try {
    $build = Join-Path $work 'build'
    $releaseArgs = @{ OS = 'windows'; Arch = $Arch; OutputDirectory = $build }
    if ($Sign) {
        $releaseArgs += @{ Sign = $true; TimestampUrl = $TimestampUrl; CertificateSelector = $CertificateSelector; MachineCertificateStore = $MachineCertificateStore }
        if ($SignToolPath) { $releaseArgs.SignToolPath = $SignToolPath }
    }
    & (Join-Path $PSScriptRoot 'build-release.ps1') @releaseArgs
    Copy-Item -LiteralPath (Join-Path $build "tque-windows-$Arch.exe") -Destination (Join-Path $stage 'tque.exe')
    foreach ($file in @('LICENSE','README.md','README.ja.md','CHANGELOG.md')) { Copy-Item -LiteralPath (Join-Path $repo $file) -Destination $stage }
    $docs = Join-Path $stage 'docs'
    New-Item -ItemType Directory -Path $docs | Out-Null
    foreach ($file in @('user-manual.md','user-manual.ja.md')) { Copy-Item -LiteralPath (Join-Path $repo "docs/$file") -Destination $docs }
    # Pictures the manuals link to.
    Copy-Item -LiteralPath (Join-Path $repo 'docs/images') -Destination $docs -Recurse
    & (Join-Path $PSScriptRoot 'collect-licenses.ps1') -OutputDirectory (Join-Path $stage 'third-party-licenses') -BinaryPath (Join-Path $stage 'tque.exe') -OS windows -Arch $Arch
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
