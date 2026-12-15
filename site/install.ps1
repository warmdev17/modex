<#
.SYNOPSIS
    Installs prebuilt modex.exe and modex-host.exe natively on Windows.
.DESCRIPTION
    Resolves the specified or latest published Modex release (or pre-release
    containing the matching Windows archive), verifies its SHA-256 checksum
    before extracting, safely extracts modex.exe and modex-host.exe, and performs
    a rename-aside swap into <Prefix>\bin without restarting running supervisors.
#>
[CmdletBinding()]
param(
    [string]$Version = '',
    [string]$Prefix = '',
    [switch]$SkipPath
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

# Ensure TLS 1.2+ on Windows PowerShell 5.1.
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

function Resolve-SafeLocalPath {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Value,
        [Parameter(Mandatory = $true)]
        [string]$Name
    )
    if ([string]::IsNullOrWhiteSpace($Value)) {
        throw "$Name must not be empty."
    }
    if ($Value -match "[\r\n\0]") {
        throw "$Name must be single-line."
    }
    if ($Value.StartsWith('\\')) {
        throw "$Name must be a local drive path, not a UNC path."
    }
    if ($Value -notmatch '^[A-Za-z]:\\') {
        throw "$Name must be a drive-rooted Windows path (e.g. C:\Users\you\.local)."
    }
    $segments = $Value -split '[\\/]+'
    if ($segments -contains '..') {
        throw "$Name must not contain '..' traversal segments."
    }
    return [System.IO.Path]::GetFullPath($Value)
}

function Normalize-PathEntry {
    param([string]$Entry)
    if ($null -eq $Entry) {
        return ''
    }
    return $Entry.Trim().TrimEnd('\', '/').ToLowerInvariant()
}

function Get-TargetWindowsArch {
    try {
        $archEnum = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture
        switch ($archEnum.ToString().ToLowerInvariant()) {
            'x64' { return 'amd64' }
            'arm64' { return 'arm64' }
            default { throw "Unsupported Windows architecture: $archEnum" }
        }
    } catch [System.Management.Automation.RuntimeException] {
        $raw = if (-not [string]::IsNullOrWhiteSpace($env:PROCESSOR_ARCHITEW6432)) {
            $env:PROCESSOR_ARCHITEW6432
        } else {
            $env:PROCESSOR_ARCHITECTURE
        }
        switch (($raw + '').Trim().ToUpperInvariant()) {
            'AMD64' { return 'amd64' }
            'ARM64' { return 'arm64' }
            default { throw "Unsupported Windows architecture '$raw' (expected AMD64 or ARM64)." }
        }
    }
}

function Resolve-ReleaseTag {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Arch
    )
    $apiUrl = if (-not [string]::IsNullOrWhiteSpace($env:MODEX_RELEASES_API)) {
        $env:MODEX_RELEASES_API.Trim()
    } else {
        'https://api.github.com/repos/warmdev17/modex/releases?per_page=20'
    }
    if ($apiUrl -notmatch '^https://') {
        throw "Releases API URL must use https://"
    }
    $headers = @{
        'Accept'     = 'application/vnd.github+json'
        'User-Agent' = 'modex-installer'
    }
    $releases = Invoke-RestMethod -Uri $apiUrl -Headers $headers -Method Get
    foreach ($rel in @($releases)) {
        if ($null -eq $rel) { continue }
        if ($rel.draft -eq $true) { continue }
        $tag = ($rel.tag_name + '').Trim()
        if ($tag -notmatch '^v[0-9][0-9A-Za-z.+-]*$') { continue }
        $wantAsset = "modex_$($tag.Substring(1))_windows_$Arch.zip"
        foreach ($asset in @($rel.assets)) {
            if ($null -ne $asset -and ($asset.name + '') -eq $wantAsset) {
                return $tag
            }
        }
    }
    throw "No published GitHub release contains modex_*_windows_$Arch.zip; pass -Version v..."
}

function Install-Executable {
    param(
        [Parameter(Mandatory = $true)]
        [string]$Source,
        [Parameter(Mandatory = $true)]
        [string]$Destination
    )
    if (Test-Path -LiteralPath $Destination -PathType Container) {
        throw "Executable destination '$Destination' is a directory."
    }
    $destDir = Split-Path -Parent $Destination
    if (-not (Test-Path -LiteralPath $destDir)) {
        New-Item -ItemType Directory -Path $destDir -Force | Out-Null
    }
    $stamp = [DateTime]::UtcNow.ToString('yyyyMMddHHmmssfff') + '-' + ([System.Guid]::NewGuid().ToString('N').Substring(0, 6))
    $staged = "$Destination.stage.$stamp"
    $backup = "$Destination.old.$stamp"
    Copy-Item -LiteralPath $Source -Destination $staged -Force

    $movedOld = $false
    try {
        if (Test-Path -LiteralPath $Destination) {
            Move-Item -LiteralPath $Destination -Destination $backup -Force
            $movedOld = $true
        }
        Move-Item -LiteralPath $staged -Destination $Destination -Force
    } catch {
        if ($movedOld -and -not (Test-Path -LiteralPath $Destination) -and (Test-Path -LiteralPath $backup)) {
            Move-Item -LiteralPath $backup -Destination $Destination -Force -ErrorAction SilentlyContinue
        }
        if (Test-Path -LiteralPath $staged) {
            Remove-Item -LiteralPath $staged -Force -ErrorAction SilentlyContinue
        }
        throw
    }

    $destName = Split-Path -Leaf $Destination
    Get-ChildItem -LiteralPath $destDir -Filter "$destName.old.*" -File -ErrorAction SilentlyContinue | ForEach-Object {
        Remove-Item -LiteralPath $_.FullName -Force -ErrorAction SilentlyContinue
    }
}

$arch = Get-TargetWindowsArch
if ([string]::IsNullOrWhiteSpace($Version)) {
    if (-not [string]::IsNullOrWhiteSpace($env:MODEX_VERSION)) {
        $Version = $env:MODEX_VERSION.Trim()
    } else {
        $Version = Resolve-ReleaseTag -Arch $arch
    }
}
$Version = $Version.Trim()
if ($Version -notmatch '^v[0-9][0-9A-Za-z.+-]*$') {
    throw "Invalid Modex release version '$Version' (expected e.g. v0.1.0-dev.91)."
}

if ([string]::IsNullOrWhiteSpace($Prefix)) {
    if ([string]::IsNullOrWhiteSpace($env:USERPROFILE)) {
        throw 'USERPROFILE is not set; pass -Prefix explicitly.'
    }
    $Prefix = Join-Path $env:USERPROFILE '.local'
}
$resolvedPrefix = Resolve-SafeLocalPath -Value $Prefix -Name '-Prefix'
$binDir = Join-Path $resolvedPrefix 'bin'
$binClient = Join-Path $binDir 'modex.exe'
$binHost = Join-Path $binDir 'modex-host.exe'

$downloadRoot = if (-not [string]::IsNullOrWhiteSpace($env:MODEX_DOWNLOAD_BASE)) {
    $env:MODEX_DOWNLOAD_BASE.Trim().TrimEnd('/')
} else {
    'https://github.com/warmdev17/modex/releases/download'
}
if ($downloadRoot -notmatch '^https://') {
    throw 'Download base URL must use https://'
}

$assetName = "modex_$($Version.Substring(1))_windows_$arch.zip"
$baseUrl = "$downloadRoot/$Version"
$workDir = Join-Path ([System.IO.Path]::GetTempPath()) ('modex-install-' + [System.Guid]::NewGuid().ToString('N'))

try {
    New-Item -ItemType Directory -Path $workDir -Force | Out-Null
    $archivePath = Join-Path $workDir 'archive.zip'
    $checksumPath = Join-Path $workDir 'checksums.txt'
    $stageExtract = Join-Path $workDir 'extract'
    New-Item -ItemType Directory -Path $stageExtract -Force | Out-Null

    $dlHeaders = @{ 'User-Agent' = 'modex-installer' }
    Invoke-WebRequest -Uri "$baseUrl/$assetName" -OutFile $archivePath -Headers $dlHeaders -UseBasicParsing
    try {
        Invoke-WebRequest -Uri "$baseUrl/checksums.txt" -OutFile $checksumPath -Headers $dlHeaders -UseBasicParsing
    } catch {
        if (Test-Path -LiteralPath $checksumPath) {
            Remove-Item -LiteralPath $checksumPath -Force -ErrorAction SilentlyContinue
        }
        Invoke-WebRequest -Uri "$baseUrl/SHA256SUMS.txt" -OutFile $checksumPath -Headers $dlHeaders -UseBasicParsing
    }

    $expectedHashes = @()
    foreach ($line in Get-Content -LiteralPath $checksumPath) {
        if ($line -match '^\s*([0-9a-fA-F]{64})\s+\*?(.+?)\s*$') {
            $entryHash = $Matches[1].ToLowerInvariant()
            $entryName = $Matches[2].Trim()
            if ($entryName -eq $assetName) {
                $expectedHashes += $entryHash
            }
        }
    }
    if ($expectedHashes.Count -ne 1) {
        throw "Expected a unique checksum entry for '$assetName', found $($expectedHashes.Count)."
    }

    $actualHash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actualHash -ne $expectedHashes[0]) {
        throw "Checksum mismatch for $assetName (expected $($expectedHashes[0]), got $actualHash); nothing installed."
    }

    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $zip = [System.IO.Compression.ZipFile]::OpenRead($archivePath)
    try {
        foreach ($binName in @('modex.exe', 'modex-host.exe')) {
            $entry = $zip.Entries | Where-Object { $_.FullName -eq $binName -or $_.FullName -eq "./$binName" } | Select-Object -First 1
            if ($null -eq $entry -or $entry.Length -le 0) {
                throw "Archive $assetName is missing required binary '$binName'."
            }
            $outBin = Join-Path $stageExtract $binName
            $inStream = $entry.Open()
            try {
                $outStream = [System.IO.File]::Create($outBin)
                try {
                    $inStream.CopyTo($outStream)
                } finally {
                    $outStream.Dispose()
                }
            } finally {
                $inStream.Dispose()
            }
            $item = Get-Item -LiteralPath $outBin -Force
            if ($item.Attributes -band [System.IO.FileAttributes]::ReparsePoint) {
                throw "Refusing reparse-point binary '$binName'."
            }
        }
    } finally {
        $zip.Dispose()
    }

    Install-Executable -Source (Join-Path $stageExtract 'modex.exe') -Destination $binClient
    Install-Executable -Source (Join-Path $stageExtract 'modex-host.exe') -Destination $binHost
} finally {
    if (Test-Path -LiteralPath $workDir) {
        Remove-Item -LiteralPath $workDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}

if (-not $SkipPath) {
    $normBin = Normalize-PathEntry $binDir
    $userPathRaw = [Environment]::GetEnvironmentVariable('Path', 'User')
    $userEntries = @()
    if (-not [string]::IsNullOrEmpty($userPathRaw)) {
        $userEntries = @($userPathRaw -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
    }
    $hasUser = $false
    foreach ($entry in $userEntries) {
        if ((Normalize-PathEntry $entry) -eq $normBin) {
            $hasUser = $true
            break
        }
    }
    if (-not $hasUser) {
        $updatedUser = (@($userEntries) + $binDir) -join ';'
        [Environment]::SetEnvironmentVariable('Path', $updatedUser, 'User')
        Write-Host "Added '$binDir' to User PATH. Open a new terminal to pick it up everywhere."
    }

    $procEntries = @()
    if (-not [string]::IsNullOrEmpty($env:Path)) {
        $procEntries = @($env:Path -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
    }
    $hasProc = $false
    foreach ($entry in $procEntries) {
        if ((Normalize-PathEntry $entry) -eq $normBin) {
            $hasProc = $true
            break
        }
    }
    if (-not $hasProc) {
        $env:Path = (@($binDir) + $procEntries) -join ';'
    }
}

Write-Host "Installed $Version in $binDir (existing services were not restarted)."
Write-Host 'Next: modex doctor'
Write-Host 'Then configure a project service: modex service install --workspace C:\path\to\project && modex service start'
Write-Host 'Optional Cloud Relay login: modex-host.exe --login'
