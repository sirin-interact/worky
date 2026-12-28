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
        'LICENSE' = Join-Path $root 'LICENSE'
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
    $sourceArchive = Join-Path $dist "Worky-$version-source.zip"
    $sourceFiles = [ordered]@{}
    foreach ($name in @(
        '.gitignore', '.gitattributes', 'LICENSE', 'README.md', 'CONTRIBUTING.md', 'package.json',
        'pnpm-lock.yaml', 'pnpm-workspace.yaml', 'daemon/go.mod', 'daemon/go.sum',
        'packages/protocol/README.md', 'packages/protocol/package.json', 'packages/protocol/tsconfig.json',
        'packages/protocol/testdata/frames.json', 'apps/desktop/README.md', 'apps/desktop/WINDOWS.ko.txt',
        'apps/desktop/tsconfig.json', 'apps/desktop/vite.config.ts', 'apps/desktop/package.json',
        'apps/desktop/index.html', 'apps/desktop/prepare-daemon.mjs', 'apps/desktop/usage.mjs',
        'apps/desktop/package-windows.ps1', 'apps/desktop/tests/smoke.py', 'apps/desktop/tests/agent_fixtures.py', 'apps/desktop/src-tauri/build.rs',
        'apps/desktop/src-tauri/Cargo.toml', 'apps/desktop/src-tauri/Cargo.lock',
        'apps/desktop/src-tauri/tauri.conf.json', 'apps/desktop/src-tauri/tauri.workyd.json',
        'apps/desktop/src-tauri/capabilities/default.json'
    )) {
        $sourceFiles[$name] = Join-Path $root $name
    }
    foreach ($directory in @('apps/desktop/src', 'apps/desktop/src-tauri/src', 'apps/desktop/src-tauri/icons',
                              'packages/protocol/src', 'daemon/cmd', 'daemon/internal')) {
        foreach ($entry in Get-ChildItem -LiteralPath (Join-Path $root $directory) -Recurse -File | Sort-Object FullName) {
            if ($entry.Extension -notin '.ts', '.tsx', '.css', '.go', '.rs', '.png', '.ico', '.icns', '.svg') { continue }
            if ($entry.Attributes -band [System.IO.FileAttributes]::ReparsePoint) { throw "Unexpected link $entry" }
            $relative = $entry.FullName.Substring($root.Length + 1).Replace('\', '/')
            $sourceFiles[$relative] = $entry.FullName
        }
    }
    New-WorkyArchive -Destination $sourceArchive -Prefix "Worky-$version" -Paths $sourceFiles
    $sums = foreach ($file in @($setup, $archive, $sourceArchive)) {
        $hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash.ToLowerInvariant()
        $hash + '  ' + [System.IO.Path]::GetFileName($file)
    }
    Set-Content -LiteralPath (Join-Path $dist 'SHA256SUMS.txt') -Value $sums -Encoding ASCII
    Write-Output $sums
} finally { Pop-Location }
