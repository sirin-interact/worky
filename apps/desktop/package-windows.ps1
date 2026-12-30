[CmdletBinding()]
param([switch]$ReuseBuild)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$release = Join-Path $PSScriptRoot 'src-tauri/target/release'
$dist = Join-Path $root 'output/desktop'
$version = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'package.json') -Raw -Encoding UTF8 | ConvertFrom-Json).version
$portable = Join-Path $dist "Worky-$version"
$triplet = (rustc -vV | Select-String -Pattern '^host: (.+)$').Matches[0].Groups[1].Value.Trim()
if ($triplet -ne 'x86_64-pc-windows-msvc') {
    throw 'Build Windows x64 packages with the x86_64-pc-windows-msvc Rust toolchain.'
}

Push-Location -LiteralPath $root
try {
    if (git status --porcelain) { throw 'Commit the changes first: the source archive has only what is committed.' }
    if (-not $ReuseBuild) {
        pnpm run build --bundles nsis
        if ($LASTEXITCODE -ne 0) { throw 'The Tauri bundle failed.' }
    }
    $installer = Join-Path $release "bundle/nsis/Worky_${version}_x64-setup.exe"
    $setup = Join-Path $dist "Worky-$version-x64-setup.exe"
    $archive = Join-Path $dist 'Worky-Windows-x64.zip'
    $files = [ordered]@{
        'Worky.exe' = Join-Path $release 'worky.exe'
        'workyd.exe' = Join-Path $release 'workyd.exe'
        'mobile/node.exe' = Join-Path $release 'mobile/node.exe'
        'mobile/bridge.mjs' = Join-Path $release 'mobile/bridge.mjs'
        'LICENSE' = Join-Path $root 'LICENSE'
        'THIRD_PARTY_LICENSES.txt' = Join-Path $PSScriptRoot 'src-tauri/binaries/THIRD_PARTY_LICENSES.txt'
        '사용안내.txt' = Join-Path $PSScriptRoot 'WINDOWS.ko.txt'
        'tools/usage.mjs' = Join-Path $PSScriptRoot 'usage.mjs'
        'tools/src/lib/usage.ts' = Join-Path $PSScriptRoot 'src/lib/usage.ts'
    }
    foreach ($source in @($installer) + @($files.Values)) {
        if (-not (Test-Path -LiteralPath $source -PathType Leaf)) { throw "Missing $source" }
    }
    $appVersion = (Get-Item -LiteralPath $files['Worky.exe']).VersionInfo.ProductVersion
    if ($appVersion -notlike "$version*") { throw "Expected $version, found $appVersion" }

    [void][System.IO.Directory]::CreateDirectory($portable)
    foreach ($name in $files.Keys) {
        $dest = Join-Path $portable $name
        [void][System.IO.Directory]::CreateDirectory([System.IO.Path]::GetDirectoryName($dest))
        Copy-Item -LiteralPath $files[$name] -Destination $dest -Force
    }
    Copy-Item -LiteralPath $installer -Destination $setup -Force
    Add-Type -AssemblyName System.IO.Compression
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    function New-WorkyArchive {
        param([string]$Destination, [string]$Prefix, [System.Collections.IDictionary]$Paths)
        $temp = Join-Path $dist ("worky-" + [guid]::NewGuid() + ".zip")
        try {
            $zip = [System.IO.Compression.ZipFile]::Open($temp, [System.IO.Compression.ZipArchiveMode]::Create, [System.Text.Encoding]::UTF8)
            try {
                foreach ($relative in $Paths.Keys) {
                    [void][System.IO.Compression.ZipFileExtensions]::CreateEntryFromFile($zip, $Paths[$relative], "$Prefix/$relative", [System.IO.Compression.CompressionLevel]::Optimal)
                }
            } finally { $zip.Dispose() }
            [System.IO.File]::Copy($temp, $Destination, $true)
        } finally {
            if (Test-Path -LiteralPath $temp -PathType Leaf) { Remove-Item -LiteralPath $temp }
        }
    }

    # Never pack a user's extra files or test profiles from the output directory.
    New-WorkyArchive -Destination $archive -Prefix 'Worky' -Paths $files
    # The source these programs were built from, whole.
    $sourceArchive = Join-Path $dist "Worky-$version-source.zip"
    git archive --format=zip "--prefix=Worky-$version/" -o $sourceArchive HEAD
    if ($LASTEXITCODE -ne 0) { throw 'The source could not be packed.' }
    # Get-FileHash is missing when this is started from PowerShell 7, whose
    # modules hide the ones of this version.
    $sha256 = [System.Security.Cryptography.SHA256]::Create()
    $sums = foreach ($file in @($setup, $archive, $sourceArchive)) {
        $hash = [System.BitConverter]::ToString($sha256.ComputeHash([System.IO.File]::ReadAllBytes($file))).Replace('-', '').ToLowerInvariant()
        $hash + '  ' + [System.IO.Path]::GetFileName($file)
    }
    Set-Content -LiteralPath (Join-Path $dist 'SHA256SUMS.txt') -Value $sums -Encoding ASCII
    Write-Output $sums
} finally { Pop-Location }
